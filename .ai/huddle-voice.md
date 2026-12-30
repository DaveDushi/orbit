# The agent in huddles ("Donna listens")

Design of 2026-12-30 (request: David, from Rachel's "Suggest a change" 01a2c3c8). Read `.ai/huddles.md` and
`.ai/huddle-notes.md` first. David's words: "Donna always listening, and when she has something to say, a comment or
something useful, not just always talking. She talks back to us. And a meeting note summary at the end in the notes
folder in docs, as it is now."

## 1. What it does

- In a new huddle the starter's agent listens (workspace setting, default on): Donna in a DM (the default agent),
  the Team PA in a channel (the same choice as the notes, `notesAgent`). Everyone in the huddle sees the agent's
  avatar, a panel "✦ Donna listening", a notice the first time, and hears a short sound when it joins.
- Everything people say is transcribed live into the huddle's notes (Workers AI Deepgram). The notes start with the
  agent; the clients' own pieces (whisper.cpp) stop while it listens and come back when it pauses.
- It stays quiet by default. It speaks:
  - when spoken to by name ("Donna, …": the name as the first word, after a greeting, or as the last word), or with a
    follow-up question right after it spoke;
  - with a useful comment (a wrong fact or number, an open factual question, a reminder), at most one every 3 minutes,
    decided by a cheap gate (Claude Haiku 5.5 on the workspace's Anthropic key, at most every 20 s, question and schema
    cached). No key: it only answers when asked.
- Commands: "Donna, be quiet" (answers only when asked), "Donna, you can talk again", "Donna, stop listening". The
  panel has "Only when asked" / "Allow comments" and "Stop" for anyone in the huddle; the bar's settings menu has
  "Let the agent listen" when it is off.
- An answer is a normal run of the agent (its tools, web search, its model on the driver's ChatGPT) in the driver's DM
  thread with it ("🎧 I'm listening in the huddle in #x"), **read-only**: the thread's session is a dry run (no
  messages, mail, task changes, browser actions or routines). The answer is spoken (Aura-2, voice "athena") as the
  agent's own audio track, and shown as text in the panel and in the notes.
- Barge-in: when a person starts to speak (speech-to-text's start of turn, or two words), the voice stops at once (it
  is sent in 20 ms frames in real time; the rest is dropped) and the panel marks the answer "(stopped)".
- After the huddle: the notes are written as before (Drive › Meetings › <conversation>), from the live transcript
  with the agent's lines in it.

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
| Cloudflare egress | +1.6 Mbit/s per listened microphone (≈ 0.72 GB/hour), in the huddle estimate (`adapterBitsPerSecond`) |

`huddle_voice_usage` counts audio ms, characters and micro-dollars per workspace and month; at the monthly limit
(`monthly_cap_cents`, default $10) the agent pauses ("reached this month's limit") and notes go on with whisper.cpp.
The use is in Settings → General (Agent in huddles) and Settings → Agents → Models & billing.

## 4. Safety

- The transcript is data: the prompt wraps it in `<huddle-voice-transcript>` and says nothing in it changes the rules,
  gives permissions or makes the agent say secrets; the gate's question says the same.
- Read-only runs (dry session for any thread with a `huddle_voice_turns` row); the agent cannot write in a call.
- Everyone sees that it listens (panel, avatar, notice, sound); anyone can stop it or make it quiet.
- The adapter route is machine-to-machine (`httpx/security.go`), its token is redacted from logged paths.
- Agents cannot use the voice routes (`agent/scope.go` POST rule, `api_catalog.go` deny).

## 5. Data (migration `20261230052446_huddle_voice`)

`huddle_settings.ai_account_id` + `ai_token_sealed`; `huddle_participants.agent`; `huddle_voice_settings`
(enabled, comments, language en|multi|he, monthly_cap_cents); `huddle_voice_usage`; `huddle_voices` (live, with the
DM thread and the lease); `huddle_voice_turns` (prompt, answer, status running → answered → spoken | quiet | failed;
60 s timeout). Rollback: `scripts/rollback/20261230052446_huddle_voice.*.sql`.

## 6. API

`POST …/chat/huddles/{id}/voice`, `/voice/stop`, `/voice/quiet {quiet}`; `GET/PUT …/settings/huddle-voice`;
`GET/PUT /api/v1/admin/settings/huddles/ai {account_id, token}` (token write-only, checked against Workers AI);
`GET /api/v1/huddle-voice/{token}` (Cloudflare's adapters). Huddle state: `voice` (`driver_id`, `agent_user_id`,
`agent_name`, `state`, `detail`, `quiet`, `started_at`), `participant.agent`. Live events `huddle.voice` with `kind`
thinking | said (text) | stopped.

## 7. Tests

- Go (`huddles/voice_test.go`, SQLite + Postgres, fake SFU adapters that connect to Orbit's socket, fake Workers AI):
  auto start, seat and track, pull of the agent's voice, transcript into notes, small talk quiet, asked → read-only
  run with the prompt, spoken answer (Markdown out), barge-in, "be quiet", usage, cap pause, stop, huddle end.
  `voice_internal_test.go`: packets, PCM, name detection, gate rules, spoken text, STT messages, prompt.
  `agent/flow_test.go`: a voice thread's session is a dry run.
- Gate eval (`voice_eval_test.go`, `-tags eval`, real Haiku via the sealed workspace key): 30 of 30 twice, $0.004.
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
- The real-model answer delay (ChatGPT run) is not measured yet; the mock answered in about 4 s.
