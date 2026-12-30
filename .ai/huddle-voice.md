# The agent in huddles (the team agent listens; private tips)

Design of 2026-12-30 (request: David, from Rachel's "Suggest a change" 01a2c3c8). Read `.ai/huddles.md` and
`.ai/huddle-notes.md` first. David's words: "Donna always listening, and when she has something to say, a comment or
something useful, not just always talking. She talks back to us. And a meeting note summary at the end in the notes
folder in docs, as it is now."

## 1. What it does

Decisions of David (2026-12-30, after the first version): **A** the voice in every huddle is the workspace's TEAM
agent (Team PA; Nora in Wellrox), never the starter's personal agent: everybody hears it, and a personal agent has its
owner's private memory, mail and DMs. **B** each person may turn on private "Donna tips": their own agent writes them
short text tips that only they see.

- **A, the team agent listens and speaks.** In a new huddle (channel or DM) the team agent listens (workspace setting,
  default on). Everyone in the huddle sees its avatar, a panel "✦ Nora listening", a notice the first time, and hears a
  short sound when it joins. No team agent, no Workers AI account or no workspace Anthropic key: off, and Settings →
  General says why (`reason`).
- Everything people say is transcribed live into the huddle's shared notes (Workers AI Deepgram). The notes start with
  the agent; the clients' own pieces (whisper.cpp) stop while it listens and come back when it pauses.
- It stays quiet by default. It speaks when spoken to by name ("Nora, …": the name first, after a greeting, or last),
  with a follow-up right after it spoke, or with a useful comment (a wrong fact or number, an open factual question, a
  reminder) at most every 3 minutes, decided by a cheap gate (Claude Haiku 5.5 on the workspace key, at most every
  20 s, question and schema cached). Commands: "Nora, be quiet", "Nora, you can talk again", "Nora, stop listening";
  the panel has "Only when asked" / "Allow comments" and "Stop" for anyone in the huddle; the bar's settings menu has
  "Let the agent listen" when it is off.
- **Its answer uses team-level context only**: one Messages call on the workspace's Anthropic key
  (`agent.Service.AnswerInHuddle`) with the huddle's rules, the team's and the agent's instructions, the transcript,
  the conversation's last 20 messages (only when every person in the call reads the conversation), and Anthropic's
  web search (at most 2 searches) as its only tool. No Orbit tools, no memory, no mail, no browser, no routines, no
  run in anybody's DM. The answer is spoken (Aura-2, voice "athena") as the agent's own audio track, shown as text in
  the panel and kept in the shared notes: the team-visible place. Its tokens and searches count in Models & billing
  (under the team agent, for the person whose huddle it is) and in the huddle cap.
- Barge-in: when a person starts to speak (start of turn, or two words) the voice stops at once (20 ms frames sent in
  real time; the rest is dropped) and the panel marks the answer "(stopped)".
- **B, private tips** (`voice_tips.go`). Each person has a switch in their own panel ("Private tips from Donna", off by
  default, remembered per person and workspace, `huddle_voice_tip_settings`). For a person with tips on, a second
  cheap gate (Haiku, its own question: could a private hint help THIS person now?) runs at most every 45 s after 12
  new words; at most one tip run every 3 minutes per person, one at a time. The run is that person's own agent (the
  default agent, on their ChatGPT sign-in) in their DM thread with it ("🔒 Private tips for you…"), read-only (a dry
  run: it reads their notes, mail, chats; it sends nothing, takes no browser action, runs no routine). Its answer
  becomes a tip: stored for that person only (`huddle_voice_tips`), sent as a live event to that user only
  (`huddle.voice_tip`), readable only through `GET …/voice/tips`, which returns the caller's own tips (no user in the
  request: nobody can ask for another person's). Never spoken, never in the call, the conversation or the shared
  notes. Panel: "Only you see these tips. They are never spoken and never in the shared notes."
- After the huddle: the notes are written as before (Drive › Meetings › <conversation>), from the live transcript with
  the team agent's lines in it; tips are not in them.

## 2. Architecture

```
 browsers ──WebRTC──▶ Cloudflare Realtime SFU ──egress adapter (PCM 48k stereo, protobuf)──▶ Orbit wss /api/v1/huddle-voice/{token}
                            ▲                                                                   │ 16 kHz mono, speech only
                            └──ingest adapter (Donna's PCM, 20 ms frames)◀── Orbit wss ◀────────┤
                                                                                                ▼
                                          Workers AI wss …/ai/run/@cf/deepgram/flux (en) | nova-3 (multi, he)
                                          Workers AI …/aura-2-en (voice), …/whisper-large-v3-turbo (notes pieces)
```

- **Where the adapters connect: Orbit itself**, on the public app host (`ORBIT_PUBLIC_APP_URL`,
  orbit-app.easytomanage.com: a Cloudflare tunnel → the app gateway → Orbit, WebSocket upgrade on). Why: no second
  deploy target (no Worker, wrangler or second secret store); the server already has the huddle state, the agent
  runs, the notes and the cost guard. Checked 2026-12-30: the SFU reaches the app host
  (`websocket_handshake_failed` before the route existed), but not trycloudflare quick tunnels (`internal_error`,
  as for a host that does not exist). Docs: https://developers.cloudflare.com/realtime/sfu/media-transport-adapters/websocket-adapter/
  (GA 2026-09-30; the SFU opens the socket in both directions; custom headers are not sent, so the token is in the
  path; egress reconnects within 15 s, ingest does not).
- **Measured with the real SFU** (`/tmp` probe, 2026-12-30): ingest adapter made in 923 ms (the SFU connects during
  the call); egress: binary frames, fields 1/2/5 only, 7,680 bytes = 40 ms per packet, 198 KB/s ≈ 1.6 Mbit/s per
  listened microphone; a 440 Hz tone came back at its level (Opus round trip).
- **Runner** (`voice_room.go`): one server holds a lease per huddle (`huddle_voices.runner`, renewed every 10 s,
  taken over after 30 s) and a room: the ingest adapter + the agent's seat (`huddle_participants.agent = 1`, its
  session is the adapter's, one audio track), an egress adapter per person's audio track. Rounds every 2 s and at once
  after a change. Tokens live in memory only (32 random bytes); after a restart the adapters are made again.
- The agent's seat never keeps a huddle alive, is not counted in the 15-person limit, gets no heartbeat (the runner
  refreshes `last_seen_at`), is never evicted at Cloudflare (the runner closes its adapter), and is not one of the
  notes' people. The clients pull its track like any other (`Subscribe`), so the speaking ring works.
- **Speech gate**: a microphone goes to speech-to-text only while loud (mean sample ≥ 180, 2.5 s hangover, 0.5 s
  before the speech kept); the stream closes after 8 s without speech. Silence and muted microphones cost nothing.
- **Failures**: the voice adapter retries after 2, 4, 8, 16 s and pauses the agent after 5 failures ("could not
  connect"); a microphone retries alone (5 s, 10 s, … 30 s) and never pauses the agent (Cloudflare answers
  `empty_track_error` / `not_found_track_error` for a track without media).

## 3. Cost guard

| Part | Price (Workers AI, 2026-12-30) |
|---|---|
| Speech-to-text, streamed speech only | Flux $0.0077/min (English), Nova-3 $0.0092/min |
| Voice | Aura-2 $0.030 per 1,000 characters |
| Notes pieces while the agent does not listen | Whisper large v3 turbo $0.0005/min (whisper.cpp when it fails) |
| Gate | Claude Haiku 5.5: measured $0.00013 per decision (≈ $0.02/hour at the most frequent rate), workspace key |
| Team agent's answer | The workspace key's model, effort low, ≤ 2 web searches ($0.01 each): about $0.01–0.03 per answer (Sonnet 5.6: ~3,000 input + 60 output tokens ≈ $0.007 + searches) |
| Private tips | Tip gate (Haiku): $0.0001 per decision, workspace key; the tip run uses the person's own ChatGPT sign-in (no money, but their usage limit: at most one run every 3 min) |
| Cloudflare egress | +1.6 Mbit/s per listened microphone (≈ 0.72 GB/hour), in the huddle estimate (`adapterBitsPerSecond`) |

`huddle_voice_usage` counts audio ms, characters and micro-dollars per workspace and month; at the monthly limit
(`monthly_cap_cents`, default $10) the agent pauses ("reached this month's limit") and notes go on with whisper.cpp.
The use is in Settings → General (Agent in huddles) and Settings → Agents → Models & billing.

## 4. Safety

- The transcript is data: the prompt wraps it in `<huddle-voice-transcript>` and says nothing in it changes the rules,
  gives permissions or makes the agent say secrets; the gate's question says the same.
- The team agent has no tools but web search, and no personal context; tip runs are read-only (dry session for any
  thread with a `huddle_voice_turns` row).
- Tips: one owner each, enforced by the server (stored with their user, live event to that user only, `GET` returns
  only the caller's); tested in `voice_test.go` (another member and an outsider get no event and an empty list).
- Everyone sees that it listens (panel, avatar, notice, sound); anyone can stop it or make it quiet.
- The adapter route is machine-to-machine (`httpx/security.go`), its token is redacted from logged paths.
- Agents cannot use the voice routes (`agent/scope.go` POST rule, `api_catalog.go` deny).

## 5. Data (migration `20261230052446_huddle_voice`)

`huddle_settings.ai_account_id` + `ai_token_sealed`; `huddle_participants.agent`; `huddle_voice_settings`
(enabled, comments, language en|multi|he, monthly_cap_cents); `huddle_voice_usage`; `huddle_voices` (live, with the
DM thread and the lease); `huddle_voice_turns` (prompt, answer, status running → answered → spoken | quiet | failed;
60 s timeout). Rollback: `scripts/rollback/20261230052446_huddle_voice.*.sql`. Migration
`20261230075200_huddle_voice_tips`: `huddle_voice_tip_settings`, `huddle_voice_tip_threads`, `huddle_voice_tips`,
`huddle_voice_turns.user_id` (a tip run's person; NULL: the team agent's answer). `huddle_voices.thread_*` are unused
since the team agent answers without a run. Rollback: `scripts/rollback/20261230075200_huddle_voice_tips.*.sql`.

## 6. API

`POST …/chat/huddles/{id}/voice`, `/voice/stop`, `/voice/quiet {quiet}`; `GET/PUT …/settings/huddle-voice`;
`GET/PUT /api/v1/admin/settings/huddles/ai {account_id, token}` (token write-only, checked against Workers AI);
`GET /api/v1/huddle-voice/{token}` (Cloudflare's adapters); `GET …/chat/huddles/{id}/voice/tips` (the caller's own),
`GET/PUT …/settings/huddle-tips {enabled}` (the caller's own switch). Huddle state: `voice` (`driver_id`, `agent_user_id`,
`agent_name`, `state`, `detail`, `quiet`, `started_at`), `participant.agent`. Live events `huddle.voice` with `kind`
thinking | said (text) | stopped | quiet; `huddle.voice_tip {tip}` to its person only.

## 7. Tests

- Go (`huddles/voice_test.go`, SQLite + Postgres, fake SFU adapters that connect to Orbit's socket, fake Workers AI):
  auto start, seat and track, pull of the agent's voice, transcript into notes, small talk quiet, asked → read-only
  run with the prompt, spoken answer (Markdown out), barge-in, "be quiet", usage, cap pause, stop, huddle end.
  `voice_internal_test.go`: packets, PCM, name detection, gate rules, spoken text, STT messages, prompt.
  `agent/flow_test.go`: a voice thread's session is a dry run.
- Gate eval (`voice_eval_test.go`, `-tags eval`, real Haiku via the sealed workspace key): 30 of 30 twice, then
  29 of 30 ($0.004); tip gate 12 of 12 twice ($0.0012) after its bar went from 0.8 to 0.6 (the model rates useful
  tips 0.6–0.7). `agent/huddle_answer_test.go`: the answer call (web search only, instructions, cost, usage row).
- e2e (`scripts/huddles/voice-e2e.ts`, `/root/ops/huddle-voice/run-e2e.sh`): two Chromium, Web Audio microphones with
  flite clips on cue, the real Cloudflare app, the adapters through the app gateway's `/e2e-voice/` path to a test
  instance on 127.0.0.1:4757, mock agent sidecar; `E2E_FAKE_AI=1` fakes Workers AI.

## 8. Where the code is

Server `huddles/voice*.go`, `huddles/store.go` (agent seat), `notes.go` (pieces off while listening, Whisper turbo),
`sweep.go` (egress), `agent/inputs.go` + `sessions.go`, `app/mount_huddles.go`, `httpx/security.go`; shared
`packages/api/src/huddleVoice.ts`, `huddleStore.ts`, `huddleRing.ts`; web `features/huddles/HuddleVoice.tsx`,
`HuddleVoiceSettings.tsx`, `HuddleDock.tsx`, `admin/pages/AdminHuddlesPage.tsx`; iPhone
`components/chat/HuddleVoice.tsx`, `Huddle.tsx`, `components/agentic/HuddleVoiceUsage.tsx`; sidecar mock
`apps/agent/src/mock.ts`.

## 9. Open

- iPhone: the panel, start button and usage line ship with the next build; no join sound on the iPhone (a native
  sound needs new native code), no voice settings screen (web only, like the notes settings).
- The real answer delay of the team agent is not measured yet (the fake answered in 3.6 s end to end, most of it the
  speech-to-text hangover); tips with a real ChatGPT run are not measured either.
