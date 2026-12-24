# Move into thread

Asked by David on 2026-12-17: "drag Scott's message on top of mine and boom, it's a thread", then let a cheap model
suggest the next related messages. Server: `server/internal/chat/thread_moves.go` (+ `routes_thread_moves.go`,
tests in `thread_moves_test.go`); model check: `server/internal/agent/thread_suggest.go` → sidecar
`POST /thread-suggest` (`apps/agent/src/thread-suggest.ts`).

## Rules (server-enforced)

- Both messages are in the same conversation (any other id is 404, also one the caller can read elsewhere).
- Moved message: `kind = message`, not deleted, not a card (`blocks`: agent questions, handovers, integrations' cards),
  not a huddle's "Huddle notes" message (an agent's answer counts as normal once its run ended: its only block is the
  `agent_activity` with status `done`/`failed`; a `working` one cannot move or take a move), in the main list (`thread_root_id IS NULL`), and **without replies of its
  own**: such a message is refused (409, "Move its replies first"). We do not move replies along: threads do not nest,
  and flattening two threads silently loses where each reply belonged.
- Target: the same kinds; a reply (an "also in channel" row) means its root. It becomes a thread root if it has none.
- Who (David, 2026-12-24): any member who can post in the conversation (a member, not archived, a DM not blocked)
  moves any normal message there, people's and agents' answers alike; the "Moved here by X" mark, Undo and the audit
  entry show who did it. Undo has the same rule. Before, only the two authors and the channel's managers could.
- 1–50 messages per move; a refused message refuses the whole move.

## What a move changes

- The message keeps its id, author, time, reactions, files, edits and pin; `thread_root_id` is set and
  `moved_by`/`moved_at` (migration `20261217074225_chat_thread_moves`) give the "Moved here by X" mark. Threads order
  replies by id (= original time), so a moved reply can be older than later ones or than its root.
- Counters: out of the main list as a delete takes it out (`uncountMain`, main mentions), into the thread as a reply
  at its original time (`countReply`, thread mentions): unread for followers whose cursor is before it, read for the
  others. The mover's thread state becomes fully read. No push, no inbox item.
- Followers: the moved messages' authors and the root's author follow the thread (all read) unless they have a row.
- Events: per message `message.deleted` (old place), `message.created` (new place), `message.updated` (restores quotes),
  then the root's `message.updated`; states via `counted`/`replied`. Old iPhone builds handle these without new code.
- Audit: `chat_message.moved_to_thread` / `chat_message.moved_out_of_thread` on the root, with the message ids.
- Undo (`POST …/thread-moves/undo`): only messages with `moved_by`, all of one thread, any member who can post; they go back to the
  main list at their time. A root left without replies loses its thread state (a deleted root is removed).

## Related-messages check

After a drag or a picker move (not after a Review move), the client calls `POST …/chat/threads/{root}/suggestions`.
The server builds the state: the root, its newest 30 replies and up to 50 main-list messages after the root that can
move (people's and finished agent answers; no cards, system rows or messages with replies), until 24 h after the
thread's newest message, from that one conversation only. Candidates get short ids (`m1`…`m50`). Each line has its
minutes after the root, its author (`(agent)` for an agent's answer, `(integration)` for a webhook) and the message
it quotes, if any (marked when that message is in the thread).

- **Model (David, 2026-12-17):** a decision (`server/internal/agent/decide.go`, `Service.Decide(question, state,
  schema)`): Claude Haiku (`claude-haiku-5-5`) with the **workspace's Anthropic key** (`agent_model_keys`). One
  request with all candidates: one strict tool (`related_messages`, `strict: true`, candidate ids an enum `m1`…`m50`) forced with `tool_choice`, thinking
  `disabled`, `max_tokens` 4000, the question in a cached system block (tools + system are the cached prefix), the
  state as the only user message. No `temperature`: Haiku 5.5 refuses a non-default value (400); the forced strict
  tool constrains the answer. Answer per candidate: `{id, related, confidence 0..1}`.
- **Checks:** every candidate exactly once, no other id, confidence in 0–1; anything else, a non-200 or a timeout
  (20 s) → no suggestions. Suggested: `related` and `confidence >= threshold`.
- **Settings** (`agent_model_settings`, migration `20261217084235_agent_decision_settings`, no UI yet):
  `thread_suggest_threshold` in percent (NULL: 50, tuned 2026-12-24, see Eval) and `decision_provider` (NULL: `anthropic`; another provider is
  one more entry in `deciders` in `decide.go`). Change with SQL on the installation for now.
- **Cost:** each decision is logged (`agent decision` with tokens and `cost_usd`) and counted in `agent_model_usage`
  as the default agent's use for the person who moved (so it counts against the workspace's monthly budget; a spent
  budget means no Haiku decision).
- **Fallback:** a workspace without a usable key (none, unreadable, budget spent) uses the earlier path: the sidecar
  runs the heartbeat check's model on the caller's own ChatGPT sign-in (`apps/agent/src/thread-suggest.ts`). Without a
  sign-in: no suggestions.

## Eval (2026-12-24)

`server/internal/agent/thread_suggest_eval_test.go` (build tag `eval`, real Haiku with a workspace key; how to run in
its header): 6 channels where people and the agent talk about several topics (release, incident, a customer order next
to a campaign, offsite, a PR with short replies, a busy channel with the topic 20–33 messages later); one message is
moved, by the root's author and by another member; 2 runs each.

| | recall (root author) | recall (other member) | precision |
|---|---|---|---|
| Before (main d48e9bcea, threshold 0.6) | 42% (30/72) | 0% (move refused) | 100% |
| After (threshold 0.3–0.6 the same; 0.7 loses one) | 97% (70/72) | 97% (70/72) | 100% |

Causes before: candidates were only messages the caller could move (the mover's own when they did not write the
root), agents' answers were never candidates (they have a block), the window was the next 20 messages, and the prompt
said "when in doubt, it does not belong". The two misses after are borderline ("Can we have one day without
laptops?" in the offsite talk). Cost: about $0.0003 per check (24 checks $0.0066).

## Clients

- Web/desktop: drag handle (grip) at the start of the hover toolbar of every movable message (also others' and
  finished agent answers); drop on any movable message row (pink ring). Shift-click
  selects several (bar "N messages selected · Move to thread… · Clear", Escape clears). Menu "Move to thread…" opens a
  picker of the loaded messages. Toast "Moved N messages to thread — Undo" (10 s), then "N more messages look related —
  Review" (30 s) → dialog with checkboxes, all ticked, and "Select all". Code: `components/messages/ThreadMove.tsx`, `useThreadMover.ts`,
  `lib/threadMove.ts`. Native drag needs real pointer steps in Playwright (`e2e/thread-move.spec.ts`).
- iPhone: long-press → "Move to thread…" (sheet of targets), an alert with Undo, then the "Related messages" sheet (all ticked, "Select all").
  No drag. Code: `src/components/chat/ThreadMoveSheets.tsx`, `src/data/thread-move.ts`.
- Agents: tool `move_to_thread` (as the driver, same rules, no approval: reversible and asked for by the person).
