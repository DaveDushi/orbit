# Move into thread

Asked by David on 2026-12-17: "drag Scott's message on top of mine and boom, it's a thread", then let a cheap model
suggest the next related messages. Server: `server/internal/chat/thread_moves.go` (+ `routes_thread_moves.go`,
tests in `thread_moves_test.go`); model check: `server/internal/agent/thread_suggest.go` → sidecar
`POST /thread-suggest` (`apps/agent/src/thread-suggest.ts`).

## Rules (server-enforced)

- Both messages are in the same conversation (any other id is 404, also one the caller can read elsewhere).
- Moved message: `kind = message`, not deleted, not a card (`blocks`: agent questions, handovers, integrations' cards),
  not a huddle's "Huddle notes" message, in the main list (`thread_root_id IS NULL`), and **without replies of its
  own**: such a message is refused (409, "Move its replies first"). We do not move replies along: threads do not nest,
  and flattening two threads silently loses where each reply belonged.
- Target: the same kinds; a reply (an "also in channel" row) means its root. It becomes a thread root if it has none.
- Who: a member of the open conversation who is the author of every moved message, or the author of the target, or a
  manager of the channel (`requireManage`: its creator, workspace owners and admins; never in a DM, where only authors
  move). An integration's message has no author here.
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
- Undo (`POST …/thread-moves/undo`): only messages with `moved_by`, all of one thread, same people; they go back to the
  main list at their time. A root left without replies loses its thread state (a deleted root is removed).

## Related-messages check

After a drag or a picker move (not after a Review move), the client calls `POST …/chat/threads/{root}/suggestions`.
The server builds the state: the root, its newest 30 replies and the next 20 main-list messages after the root that
the caller may move into it (same rules), from that one conversation only. Candidates get short ids (`m1`…).

- **Model (David, 2026-12-17):** a decision (`server/internal/agent/decide.go`, `Service.Decide(question, state,
  schema)`): Claude Haiku (`claude-haiku-5-5`) with the **workspace's Anthropic key** (`agent_model_keys`). One
  request with all candidates: one strict tool (`related_messages`, `strict: true`, candidate ids an enum `m1`…`m20`) forced with `tool_choice`, thinking
  `disabled`, `max_tokens` 1500, the question in a cached system block (tools + system are the cached prefix), the
  state as the only user message. No `temperature`: Haiku 5.5 refuses a non-default value (400); the forced strict
  tool constrains the answer. Answer per candidate: `{id, related, confidence 0..1}`.
- **Checks:** every candidate exactly once, no other id, confidence in 0–1; anything else, a non-200 or a timeout
  (20 s) → no suggestions. Suggested: `related` and `confidence >= threshold`.
- **Settings** (`agent_model_settings`, migration `20261217084235_agent_decision_settings`, no UI yet):
  `thread_suggest_threshold` in percent (NULL: 60) and `decision_provider` (NULL: `anthropic`; another provider is
  one more entry in `deciders` in `decide.go`). Change with SQL on the installation for now.
- **Cost:** each decision is logged (`agent decision` with tokens and `cost_usd`) and counted in `agent_model_usage`
  as the default agent's use for the person who moved (so it counts against the workspace's monthly budget; a spent
  budget means no Haiku decision).
- **Fallback:** a workspace without a usable key (none, unreadable, budget spent) uses the earlier path: the sidecar
  runs the heartbeat check's model on the caller's own ChatGPT sign-in (`apps/agent/src/thread-suggest.ts`). Without a
  sign-in: no suggestions.

## Clients

- Web/desktop: drag handle (grip) at the start of the hover toolbar; drop on any message row (pink ring). Shift-click
  selects several (bar "N messages selected · Move to thread… · Clear", Escape clears). Menu "Move to thread…" opens a
  picker of the loaded messages. Toast "Moved N messages to thread — Undo" (10 s), then "N more messages look related —
  Review" (30 s) → dialog with checkboxes. Code: `components/messages/ThreadMove.tsx`, `useThreadMover.ts`,
  `lib/threadMove.ts`. Native drag needs real pointer steps in Playwright (`e2e/thread-move.spec.ts`).
- iPhone: long-press → "Move to thread…" (sheet of targets), an alert with Undo, then the "Related messages" sheet.
  No drag. Code: `src/components/chat/ThreadMoveSheets.tsx`, `src/data/thread-move.ts`.
- Agents: tool `move_to_thread` (as the driver, same rules, no approval: reversible and asked for by the person).
