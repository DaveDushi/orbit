# Huddle notes (a built-in "Granola" for huddles)

Design of 2026-12-16 (request: David, "hell yea build it!", coordinator Jean a249c63d). Read `.ai/huddles.md` first:
the media of a huddle goes through Cloudflare Realtime and never touches the VM; Orbit does the signaling.

## 1. What others do (research)

| Product | How the transcript is made | Output | Control and consent |
|---|---|---|---|
| **Granola** | No bot joins the call: the app on the person's computer listens to the device's microphone and output, transcribes in real time and deletes the audio. | The person types rough notes during the meeting; "Enhance notes" merges them with the transcript into notes after it. Templates per meeting type (1:1, customer call, interview). Notes are private until shared. | Nothing tells the others; Granola and reviewers advise to say it at the start. |
| **Slack AI huddle notes** | Slack takes the live audio and the messages of the huddle thread. | A canvas after the huddle: people, topics, action items, the transcript. Anyone of the channel or DM can read it; the transcript is not in search. | Someone in the huddle turns it on; everybody gets a notice when notes start, stop or are cancelled; anyone in the huddle can pause, resume or delete them. Off in huddles with external people. Paid add-on. |
| **Zoom AI Companion** | The host clicks "Start summary"; it needs no recording, but makes a transcript by default. | Summary with next steps, sent after the meeting. | Some organisations make every participant accept an AI disclaimer to stay in the meeting. |
| **Teams intelligent recap** | Needs transcription turned on by the admin (a Copilot license can summarise without a saved transcript, in scheduled meetings only). | Recap: notes, tasks, mentions. | Admin policy. |

Sources: [Granola, how to take AI meeting notes](https://www.granola.ai/blog/how-to-use-ai-to-take-meeting-notes-a-step-by-step-guide-for-2026),
[Granola, AI notepad](https://www.granola.ai/blog/what-is-an-ai-notepad),
[How does Granola work](https://zackproser.com/blog/how-does-granola-ai-work),
[Zapier on Granola](https://zapier.com/blog/granola-ai/),
[Slack: use AI to take huddle notes](https://slack.com/help/articles/31377193680019-Use-AI-to-take-huddle-notes-in-Slack),
[Engadget on Slack AI huddle notes](https://www.engadget.com/ai/slack-ai-will-generate-transcripts-and-notes-from-huddles-120026621.html),
[Teams recap without transcription](https://support.microsoft.com/teams/meetings/use-intelligent-recap-microsoft-teams-meetings-without-transcription),
[Teams recap admin](https://learn.microsoft.com/en-us/microsoftteams/intelligent-recap-calls-meetings),
[Zoom AI Companion (Stanford)](https://uit.stanford.edu/news/boost-efficiency-zoom%E2%80%99s-ai-companion),
[Zoom meeting summary (CU)](https://cu.edu/service-desk/tech-tips/posts/create-zoom-meeting-summaries-ai-companion).

Taken from them: Granola's rough notes + transcript → enhanced notes and "no bot, no recording"; Slack's "anyone in
the huddle turns it on, everybody sees it, anyone can stop it", and notes that belong to the conversation.

## 2. Speech-to-text in Orbit today (no paid provider)

| Path | Engine | Cost | Limits |
|---|---|---|---|
| Server (voice notes, `server/internal/previews/voice.go`) | whisper.cpp `whisper-cli` with `ggml-base-q5_1.bin` (Whisper base, multilingual, 5-bit), on the VM, `ORBIT_MEDIA_WHISPER*` | $0: CPU of the VM | 2 threads per run; voice notes 1 at a time (job), 5 min each. Measured on the production VM (4 cores, 2026-12-16): 11 s of speech in 7.7 s, 5.8 s with a short audio context (`-ac 768`). |
| Desktop app on Windows (`apps/desktop/.../speech.rs`) | the same model in the app (whisper-rs), downloaded once (60 MB) | $0: the person's CPU | records the default microphone (cpal); parts of about 5 s; 5 min per dictation before 0.1.27. |
| iPhone composer | Apple speech recognition | $0 | dictation only, not for long audio. |

So huddle notes need **no new provider and no key**.

## 3. Design

### 3.1 Transcript without a recording

- Each client transcribes **only its own microphone**. Nobody's audio is recorded by another client, and the
  server never gets the mixed call.
- **Web and desktop on macOS/Linux** (and the Windows app before 0.1.27): `MediaRecorder` on a clone of the call's
  microphone track; a cut every 10–20 s, in a pause when it can (a level meter, Web Audio). A piece without speech is
  not sent. Each piece (Opus in WebM/Ogg, or MP4 in Safari; at most 1 MB) goes over HTTPS to
  `POST …/chat/huddles/{id}/notes/audio`. The server writes it to a temporary folder, decodes it to 16 kHz WAV
  (ffmpeg), runs whisper.cpp, deletes the folder and stores the text. **No audio is stored**, not even in the
  database or the blob store; the request answers with the text.
- **Windows desktop app 0.1.27+**: the app's own Whisper (`speech.rs`, continuous mode) transcribes the microphone on
  the person's computer and gives the page each part's text with its time; the page sends text only
  (`POST …/notes/segments`). Older apps use the web path.
- **iPhone**: pieces of 10–20 s recorded with expo-audio (M4A, 16 kHz, metering for the pause), next to the WebRTC
  call, sent to the same audio route; the file is deleted after the send. Opt-in per person in this version
  ("Include my voice" in the notes sheet): it is not tested on a device yet, and a recorder that takes the audio
  session from WebRTC would break the call. Ships with the next build. To check on a device: the call's audio stays
  on while pieces record, and pieces arrive (the transcript page).
- Server capacity: at most 2 transcriptions at a time per server (2 threads each), the others wait up to 30 s (the request timeout is 60 s), then
  `503 notes_busy`; the client keeps up to 4 pieces and tries again. About 0.5× real time for each speaking person:
  one huddle where one person talks at a time uses about one core.
- A segment is `{user (the speaker = the caller), started_at, ended_at, text}`; the server orders them by start time.

### 3.2 Notes on and off

- A **Notes** button in the huddle bar. Anyone in the huddle can start notes. The huddle state (`huddle.notes`:
  `{id, started_by, started_at}`) carries it, so everybody, late joiners, the desktop mini window and the pop-out see
  **"Notes on"**.
- **Stop**: anyone in the huddle can stop them (Slack's rule: simple, and the person who does not want notes can end
  them). The notes also stop when the huddle ends.
- **Mute my transcription**: each person can pause their own pieces (a local switch; their client sends nothing).
  A muted microphone sends nothing either.
- **Consent**: the first time a person sees notes on (per browser/app), a short text: "Notes are on: what you say
  is turned into text (no audio is kept) and the agent writes notes for the conversation. You can pause your
  transcription." Starting notes shows the same text to the starter before it starts.
- A workspace setting turns notes off (Settings → General → "Huddle notes", owners and admins: `chat.manage`).

### 3.3 Your notes

- A **Notes** panel in the huddle bar while notes are on: the person's own rough notes, saved as they type
  (`PUT …/huddle-notes/{id}/draft`), readable only by them. The starter's rough notes go into the agent's notes
  (Granola's enhance); the panel says so to the starter. No shared notes in this version.

### 3.4 After the huddle: the agent's notes

- When notes stop (button, or the huddle ends) the server ends the notes (`status = writing`) and starts an agent
  run, as routines and task runs do: an `agent_inputs` row of kind `instruction` with `author_id` = the starter
  (their agent access and model payer, as in chat) and `message_id` = the notes id; its text is the notes' `prompt`
  (fixed instructions + the starter's rough notes + the transcript, at most 120,000 characters; a longer one keeps its
  last part and says so).
- **Which agent**: a channel's huddle → the workspace's Team PA (Nora) when one is set and the starter may use it,
  else the default agent; a DM's huddle → the starter's personal PA (the default agent, Donna). The run's first
  message goes to the starter's DM with that agent (as task runs do): the agent cannot post in a DM of people, and
  the conversation gets one clean message.
- The conversation gets **one "Huddle notes" message** from the starter at stop time ("📝 Huddle notes · being
  written by Nora…" with a link to the transcript), without a push. When the agent's answer arrives (its answer
  edit, `notify`), the server copies it into `huddle_notes.summary` and into that message and pushes it. The apps
  show the message as a card: title, people and time, the notes (collapsible), "Transcript", and "Create tasks".
- **Create tasks**: sends the clicker's own message to their DM with the agent: "Create tasks for these action
  items …" with the action items of the notes; the agent creates them with its normal tools and approvals.
- No answer after 15 minutes (agent off, no model access): the message says "The agent did not write notes" and
  keeps the transcript link (`status = failed`). Nothing said: `status = empty`, the message says so, no run.

### 3.5 Access

- A person may read a huddle's notes and transcript when they can read the conversation (chat's rules: public
  channel, or member of the private channel or DM; guests only their own conversations), **or** they were in that
  huddle while notes were on (`huddle_note_people`, for people invited from outside the conversation) and are still a
  workspace member. Everyone else: `404 huddle_notes_not_found`, the same answer as an unknown id.
- Segment ingest: only a **live participant** of that huddle, for **their own** participant id, while the notes are
  live; the speaker is always the caller.
- Drafts: only their author, only while notes are live or writing (read after too).
- **Retention**: keep by default; owners and admins set days (1–3650). The sweeper deletes older notes (segments and
  drafts go with them) and changes their message to "Huddle notes deleted after N days".
- Agents: the notes routes are readable by agent sessions (GET); the audio and segment routes are refused to them
  (`agent/scope.go`) and are on the `orbit_api` deny list (they speak as the person).

### 3.6 Search and agents

- Chat search finds the "Huddle notes" message by its notes (the message body) and by its transcript (like voice
  note transcripts: a LIKE over the segments, with the same access check as the message).
- The agents find them with `search_messages`, and read a whole transcript with the tool `read_huddle_notes`
  (`GET …/chat/huddle-notes/{id}`); also listed by `GET …/chat/huddle-notes?conversation_id=`.

### 3.7 Notes in Drive (request: David, 2026-12-18)

- When the agent's notes arrive (`done`), the server also saves **one Markdown file** to **Drive › Meetings ›
  <conversation>**: `#sales — 2026-12-18 14.05 UTC.md` (a DM: `Anna, Ben — …`). Content, notes first: title, when
  (start, end, minutes), people, a link to the "Huddle notes" message, the transcript page link, the agent's notes
  (Summary, Decisions, Action items with owners, Open questions), then `## Transcript` (`**[mm:ss] Name:** text`).
  One file, not two: the notes stay at the top, and Drive search and the agents' `drive_read` get everything in one
  read. The file is at most 1 MB; a longer transcript is cut with a pointer to the transcript page.
- Why Markdown: Drive holds files only (Docs pages are not Drive items). The web Drive viewer shows `.md` files as a
  page (the content route's text, rendered as chat renders Markdown); the iPhone opens it in the system viewer.
- **Who sees it.** Drive is one tree per workspace that every member reads, except chat folders: a node with a
  `chat_conversation_id` is seen only by the readers of that conversation (`drive.pushVisible`, `Chain`). The
  conversation's Meetings folder is such a chat folder (`chat_root = 1`, marked `chat_meetings = 1` so the chat
  uploads keep their own `Uploads › <conversation>` folder). So:
  - public channel → every workspace member (not guests: Drive has no guests), like the channel;
  - private channel → its members only; DM and group DM → its people only;
  - the top `Meetings` folder is shared (an existing top-level `Meetings` folder is reused), but a reader sees only the
    subfolders of conversations they read: names of private channels and DMs do not leak.
  The audience is exactly the audience of the "Huddle notes" message, never wider. A person invited into the huddle
  from outside the conversation reads the notes (3.5) but not the Drive file (`drive_file` is null for them). If the
  channel becomes private later, or a member leaves, the file follows the channel's rule at once. A file someone
  moves out of the Meetings folder takes the scope of its new place (Drive's rule for chat folders).
- Made once: a claim (`drive_state = 'saving'`) makes one server write it; the S3 PUT is outside every transaction.
  The folders are made on first use (one per conversation, found again by its marker, also after a rename or move;
  a trashed one is replaced). A refusal (no storage, nobody may write) ends as `failed`; a bucket error stays
  `saving` and the sweeper tries again after 5 minutes. A later edit of the agent's answer does not write a second
  file. The writer (`created_by`) is the starter, else the stopper, else one of the notes' people who reads the
  conversation.
- The message gets `· [Saved to Drive › Meetings › #sales](…/drive/<folder>)`; the apps' card shows the same link
  (web: to the folder; iPhone: the in-app folder) when the reader sees the file.
- Setting: **Save notes to Drive** (Settings → General → Huddle notes, owners and admins; default on;
  `save_to_drive`). Off: `drive_state = 'off'`, no file. Notes written before this change are `off` too.
- Retention (3.5) also moves the notes' file to the Drive trash (deleted forever after 30 days). Deleting a DM purges
  its Meetings folder with its other chat folders.
- Agents find the files with their normal Drive tools (`drive_search` "Meetings", `drive_list`, `drive_read`) as the
  person who drives them, so with the same visibility; `read_huddle_notes` also returns `drive_file`.

### 3.8 Cost per huddle hour

| Part | Cost |
|---|---|
| Speech-to-text (server whisper.cpp or the Windows app's model) | $0 in money. CPU: about 0.5 core-seconds per second of speech on the VM (2 threads, base model); about 30 CPU-minutes per hour of talk. |
| Notes (one agent run) | Input: an hour of talk is about 9,000 words ≈ 12,000 tokens, with instructions and tools ≈ 20,000–25,000 tokens; output ≈ 1,000–1,500 tokens. With the personal billing (the driver's ChatGPT plan) no extra money. With a workspace Anthropic key: about $0.08–0.10 for Claude Sonnet ($3 / $15 per million tokens), about $0.03 for Haiku. |
| Media | Unchanged (Cloudflare egress, see `.ai/huddles.md`). Audio upload to Orbit: about 32 kbit/s per speaking person ≈ 15 MB per hour, over the exe.dev HTTPS proxy. |

## 4. API (session auth, under `/api/v1/workspaces/{workspace_id}/chat`)

| Route | Does |
|---|---|
| `POST /huddles/{huddle_id}/notes` | `{participant_id}` → `{notes}`: starts notes (a participant; workspace setting on). Live event `huddle.updated`. |
| `POST /huddles/{huddle_id}/notes/stop` | `{participant_id}`: stops them; the agent run starts. |
| `POST /huddles/{huddle_id}/notes/audio?participant_id=&started_at=&ended_at=` | body: the audio piece (`audio/webm`, `audio/ogg`, `audio/mp4`, ≤ 1 MB, ≤ 30 s) → `{segment}` or `{segment: null}` (silence). |
| `POST /huddles/{huddle_id}/notes/segments` | `{participant_id, segments: [{text, started_at, ended_at}]}` (≤ 20): text from the desktop app's own model; an empty list only registers the person as present. |
| `GET /huddle-notes?conversation_id=&limit=` | The notes the caller may read, newest first (no transcript). |
| `GET /huddle-notes/{notes_id}` | Notes, people, segments (with speaker), status, summary, `drive_file` (`{node_id, name, folder_id, path}` or null). |
| `GET/PUT /huddle-notes/{notes_id}/draft` | The caller's own rough notes. |
| `GET/PUT /api/v1/workspaces/{workspace_id}/settings/huddle-notes` | `{enabled, retention_days, save_to_drive}`; PUT for owners and admins (no `save_to_drive`: kept). |

## 5. Data (migration `20261216164532_huddle_notes`)

`huddle_notes` (one row per notes run; `status` live → writing → done/failed/empty; a partial unique index keeps one
live notes per huddle), `huddle_note_segments`, `huddle_note_people`, `huddle_note_drafts`, `huddle_notes_settings`.
Rollback: `scripts/rollback/20261216164532_huddle_notes.{sqlite,postgres}.sql`.
Migration `20261218140057_huddle_notes_drive`: `drive_nodes.chat_meetings`, `huddle_notes_settings.save_to_drive`,
`huddle_notes.drive_node_id` and `drive_state`. Rollback: `scripts/rollback/20261218140057_huddle_notes_drive.*.sql`.

## 6. Tests

- Go (`server/internal/huddles/notes_test.go`, SQLite and Postgres): start, "Notes on" in the huddle state, desktop
  text and an audio piece (real ffmpeg, a fake whisper-cli), order, rough notes private, no audio or temp folder
  left, stop → the starter's instruction input with the prompt and the run's message, the agent's answer → notes and
  message, chat search by the transcript, list; ids of others and outsiders → 404 like a random id, invited
  participant reads the notes but not the channel, a removed member reads nothing; silence → `empty` without a run;
  no answer in 15 min → `failed`; retention (owners and admins only) deletes notes and segments and changes the
  message; off → 409.
- Drive (`server/internal/huddles/notes_drive_test.go`, SQLite and Postgres, fake bucket): public channel → a member
  outside the channel sees the file; private channel → members only, another member and an invited outsider see
  neither the file, the folder nor a search hit; DM → its people only; one Meetings folder and one folder per
  conversation (not the uploads folder); file content and order; the message link; setting off (and kept by a body
  without the field); a failing bucket retried by the sweeper; no second file on a second answer; retention trashes.
- Shared client (`packages/api/src/huddleNotes.test.ts`): piece cuts, speech meter, the send queue, action items.
- End-to-end (`scripts/huddles/notes-e2e.ts`, voices from `notes-e2e-voices.sh`): two Chromium processes, each with
  its own TTS WAV as microphone, in one huddle through the real Cloudflare app; Ada starts notes, both get segments
  (server whisper.cpp), stop, the sidecar (`AGENT_MOCK=1`, whose mock writes notes from the transcript) answers, the
  channel shows one card with "Create tasks", search finds it, the transcript page lists it.
  First run 2026-12-16: passed; the first segments came about 15 s after notes started (a piece is 10–20 s, then
  the server's transcription). Quality: the WAVs transcribe word for word from the file, but through the call's
  microphone processing (echo cancellation, noise suppression) and Opus the base model heard "shift" for "ship"
  and "thirsty" for "Thursday" on the synthetic voice. A larger model (`ORBIT_MEDIA_WHISPER_MODEL`, e.g. `small`,
  about 3× the CPU) is the lever if real huddles show the same.

## 7. Where the code is

| Part | Files |
|---|---|
| Server | `server/internal/huddles/notes*.go` (store, transcription, run, sweep, routes, `notes_drive.go`), `drive/repo.go` (`MeetingsFolder`), `drive/service.go` (`PutFile`), `previews/voice.go` (`TranscribeChunk`), `chat/fork_huddles.go` (card message, search), `agent/inputs.go` (prompt), `agent/scope.go` + `api_catalog.go` |
| Sidecar | `apps/agent/src/tools.ts` (`read_huddle_notes`), `profiles_core.go` catalog |
| Web, desktop | `apps/web/src/features/huddles/notes*.ts(x)`, `HuddleDock.tsx`, chat message card; `apps/desktop` 0.1.27 (`speech.rs` continuous mode, `bridge.js`) |
| iPhone | `apps/mobile/src/huddle-notes.ts`, `components/chat/Huddle.tsx` |
| End-to-end | `scripts/huddles/notes-e2e.ts` |
