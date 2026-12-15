# Voice notes in chat

Recorded audio messages, like WhatsApp or Slack clips, in channels, DMs and threads (web, desktop app, iPhone app).
Dictation (the mic beside Send, which types words) is separate and does not change.

## What people see

- **Record:** the waveform button beside the mic ("Record a voice note") shows while the message box is empty. A tap
  starts the recording in place of the text field: a red dot, the time (`0:12 / 5:00`), a live waveform, Cancel
  (trash) and Stop (red square). Esc cancels on the web. At 5:00 the recording stops by itself.
- **Check:** after Stop, the recording plays in the box (play/pause, waveform with seek, time, 1× / 1.5× / 2×), with
  Delete, Record again and Send. A recording under 0.7 s is dropped ("too short").
- **Message:** a voice note shows as a player, not as a file: play/pause, waveform (click, drag or tap to seek; arrow
  keys move 5 s), time, speed. Under it "Transcribing…", then "Show transcript". A note with a reply quote or in a
  thread behaves as any message.
- **Microphone errors** say what to do: blocked by the browser (site settings), no microphone, microphone in use,
  browser without recording, and in the iPhone app "Microphone access is off" with Open Settings.
- **Notifications:** push and the inbox say "🎤 Voice note (0:42)"; the inbox adds the start of the transcript once
  it is ready (the push goes out at once, before the transcript).
- **Search** finds a voice note by the words of its transcript (all words must be in it), for the people who can read
  the conversation.

## Formats

| Client | Records | Plays |
|---|---|---|
| Safari, Chrome/Edge with an AAC encoder (Windows, Mac) | `audio/mp4` (AAC) | the recording |
| Chrome on Linux, Chrome's default MP4 | `audio/mp4` with Opus, or `audio/webm` (Opus) | the recording; the M4A copy once it exists |
| Firefox | `audio/ogg` or `audio/webm` (Opus) | the recording |
| Desktop app (WebView2, WKWebView) | as Edge / Safari (`getUserMedia`; the Windows app already allows the microphone for the server) | the recording |
| iPhone app (expo-audio) | M4A (AAC, mono, 64 kbit/s) | AAC only: a WebM, Ogg or Opus note waits for its M4A copy ("Preparing the voice note…") |

The server makes an M4A (AAC, mono, 64 kbit/s, ffmpeg) copy of every note whose codec is not AAC (ffprobe decides,
not the type: Chrome's `audio/mp4` is Opus), because AVPlayer on the iPhone cannot play WebM, Ogg or Opus. Clients
play `voice.play_url` (the copy once it exists, `…/chat/files/{id}/voice`); `voice.play_mime` is `audio/mp4` for the
copy and for an AAC recording.

## Transcription

whisper.cpp on the server (`whisper-cli`, the multilingual `base` model, q5_1, CPU, 2 threads at `nice 19`) as the
`chat.voice` job. Decision 2026-12-09: no paid API (the user's rule), and the desktop app's local Whisper only runs
while a desktop app is open, while iPhone notes need a transcript too. About 1 s of CPU per 1–2 s of speech; a
5-minute note takes about a minute. The language is detected (`-l auto`). Without the program or the model a note
is `skipped` (no transcript; it still plays).

Install on the server (done on the production VM 2026-12-09):

```bash
git clone --depth 1 --branch v1.8.2 https://github.com/ggml-org/whisper.cpp.git && cd whisper.cpp
cmake -B build -DCMAKE_BUILD_TYPE=Release -DBUILD_SHARED_LIBS=OFF -DWHISPER_BUILD_TESTS=OFF -DWHISPER_SDL2=OFF
cmake --build build -j 2 --target whisper-cli
install -d /usr/local/lib/orbit-whisper /usr/local/share/orbit/whisper
install -m 755 build/bin/whisper-cli /usr/local/lib/orbit-whisper/whisper-cli   # a folder of its own: ggml reads every file of its folder at start
curl -L -o /usr/local/share/orbit/whisper/ggml-base-q5_1.bin \
  https://huggingface.co/ggerganov/whisper.cpp/resolve/main/ggml-base-q5_1.bin   # sha256 422f1ae4…8898
```

Settings (all optional, read by the previews settings; an unknown `ORBIT_MEDIA_*` key stops the server):
`ORBIT_MEDIA_WHISPER` (default `/usr/local/lib/orbit-whisper/whisper-cli`), `ORBIT_MEDIA_WHISPER_MODEL` (default
`/usr/local/share/orbit/whisper/ggml-base-q5_1.bin`; `ggml-small-q5_1.bin` is better for Hebrew and slower),
`ORBIT_MEDIA_WHISPER_THREADS` (2), `ORBIT_MEDIA_WHISPER_TIMEOUT_SECONDS` (600).

## Agents

The transcript is what agents read. A voice note to an agent (its DM, or a thread where it works) waits in the
agent's queue until the transcript is ready (at most 10 minutes), and the agent gets the transcript with the file. A
voice note in a channel that says an agent's name ("Donna, can you…", or its @handle) reaches that agent once the
transcript is ready, as a typed @mention would; only agents the speaker may use.

External agents (MCP `wait_for_messages` and push, also the Jean bridge) get a voice note as text: the event waits
for the transcript (at most 2 minutes) and its `text` is `🎤 Voice note (0:42): <transcript>` (`(transcript not
ready)` after the wait). The audio stays in the event's `files`; with `chat:read` it has `download_path`
(`docs/mcp.md`).

## Data and API

- Upload: `POST /api/v1/workspaces/{id}/chat/files?voice_duration_ms=42000&voice_waveform=<base64url>`. The server
  checks the bytes (MP4/M4A, WebM or Ogg audio; a video type of sound only is stored as `audio/*`), at most 10 MB and
  305 s, and a waveform of at most 64 levels. Anything else is `422 invalid_voice_note` / `invalid_query`.
- `chat_message_files.voice_duration_ms`, `voice_waveform` (the uploader's measure); `chat_voice_notes` (one row for
  each stored blob, so a forward shares it): status, transcript, language, measured length and `blob_id` = the M4A
  copy (counted by `BlobReferenceCount`, so reconcile keeps it).
- `ChatFileRecord.voice` (`VoiceNoteRecord`): `duration_ms`, `waveform`, `play_url`, `play_mime`,
  `transcript_status` (`pending`, `ready`, `failed`, `skipped`), `transcript`, `language`. The record, the copy and the
  transcript are only for people who can read the conversation (the chat file rules).
- `NotificationRecord.chat_voice`: `duration_ms` and the first 160 characters of the transcript.
- Migration `20261209183828_chat_voice_notes`; rollback SQL in `scripts/rollback/`.
- The server's `Permissions-Policy` allows the microphone for Orbit's own pages (`microphone=(self)`); it was `()`,
  which blocked recording (and Chrome's dictation) in browsers.
