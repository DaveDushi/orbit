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
The server sends the root, its newest 30 replies and the next 20 main-list messages after the root that the caller may
move into it (same rules) to the sidecar, which runs the heartbeat check's model (`triageModel`: the admin's heartbeat
model, else the cheapest ChatGPT model) on the **caller's own ChatGPT sign-in**. Only messages of that one conversation,
which the caller can read, are sent. No sign-in, agent off or a failure → `available: false`, no suggestions. The
answer's ids are kept only when they are candidates. Nothing moves without the person's click.

## Clients

- Web/desktop: drag handle (grip) at the start of the hover toolbar; drop on any message row (pink ring). Shift-click
  selects several (bar "N messages selected · Move to thread… · Clear", Escape clears). Menu "Move to thread…" opens a
  picker of the loaded messages. Toast "Moved N messages to thread — Undo" (10 s), then "N more messages look related —
  Review" (30 s) → dialog with checkboxes. Code: `components/messages/ThreadMove.tsx`, `useThreadMover.ts`,
  `lib/threadMove.ts`. Native drag needs real pointer steps in Playwright (`e2e/thread-move.spec.ts`).
- iPhone: long-press → "Move to thread…" (sheet of targets), an alert with Undo, then the "Related messages" sheet.
  No drag. Code: `src/components/chat/ThreadMoveSheets.tsx`, `src/data/thread-move.ts`.
- Agents: tool `move_to_thread` (as the driver, same rules, no approval: reversible and asked for by the person).
