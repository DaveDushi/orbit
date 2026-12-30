# Huddles (audio calls with optional video and screen share)

Design of 2026-12-16 (request: David, coordinator Jean a249c63d). Slack-style huddles in channels and DMs. The media
goes through Cloudflare Realtime; Orbit does the signaling, the access rules and the state.

## 1. Why Cloudflare, and which product

The production VM sits behind the exe.dev HTTPS proxy and has no open UDP port, so no media server can run on it
(a self-hosted LiveKit was refused for this reason). Cloudflare carries the media from its edge.

| Option | What it is | Price | Decision |
|---|---|---|---|
| **Realtime SFU** (sessions/tracks HTTPS API, app id + app secret) | A plain SFU: one WebRTC connection per client, tracks pushed and pulled by name. Rooms, permissions, state and UI are ours. | $0.05 per GB sent from Cloudflare to clients; the first 1,000 GB each month are free (shared with TURN). Data sent to Cloudflare is free. | **Used.** It fits: Orbit has the members, the conversations, a live socket and its own UI, and the same browser API works in the desktop web views and in `react-native-webrtc`. |
| **RealtimeKit** (meeting SDK, UI kit, presets) | A hosted meeting product on top of the SFU: its own participants, tokens, UI components, recording. | Free in beta; after GA $0.002 per participant minute (audio/video), $0.0005 (audio only). No free tier is documented after GA, and one user reported charges during the beta. | Not used: a second identity and room model beside Orbit's, a per-minute price with no free tier, and its SDK does not match our UI or the desktop web views. |
| **TURN** (short-lived credentials from a TURN key) | A relay for clients whose network blocks UDP. | Same $0.05 per GB, same shared 1,000 GB; TURN ↔ SFU traffic is not charged twice. STUN is free. | **Used when a TURN key is saved** (optional): Orbit mints credentials for each join. Without a key the clients use Cloudflare STUN only. |

Sources: [SFU pricing](https://developers.cloudflare.com/realtime/sfu/platform/pricing/),
[RealtimeKit pricing](https://developers.cloudflare.com/realtime/realtimekit/pricing/),
[TURN FAQ](https://developers.cloudflare.com/realtime/turn/faq/),
[TURN credentials](https://developers.cloudflare.com/realtime/turn/generate-credentials/),
[SFU API (OpenAPI)](https://developers.cloudflare.com/realtime/static/realtime-api-2024-05-21.yaml),
[connection patterns](https://developers.cloudflare.com/realtime/sfu/get-started/connection-patterns/),
[negotiation and reconnect](https://developers.cloudflare.com/realtime/sfu/concepts/negotiation/),
[sessions and tracks](https://developers.cloudflare.com/realtime/sfu/concepts/sessions-tracks/),
[limits](https://developers.cloudflare.com/realtime/sfu/platform/limits/),
[best practices](https://developers.cloudflare.com/realtime/sfu/best-practices/),
[Orange Meets](https://github.com/cloudflare/orange) (Cloudflare's reference app),
[Slack huddles](https://slack.com/help/articles/4402059015315).

### Cost: the free tier and the guard

Estimated egress = receivers × received tracks × bit rate. Orbit sets these limits in the client: microphone Opus
(about 32 kbit/s, counted as 40), camera 640×360 at 15 fps with at most 400 kbit/s, screen at most 3,000 kbit/s (1,500 until 2026-12-16).

| Huddle | Egress per hour |
|---|---|
| 3 people, audio | about 0.1 GB |
| 15 people, audio | about 3.8 GB |
| 3 people, audio + 3 cameras | about 1.2 GB |
| 15 people, audio + 4 cameras + 1 screen | about 37 GB |

1,000 GB is about 10,000 hours of a 3-person audio huddle. To hold the "free tier by default" rule also in the bad
case, Orbit keeps an **estimate** of the month's egress (`huddle_usage`, an upper bound from the published tracks and
the number of receivers) and refuses new joins and new video or screen tracks when the estimate reaches the cap
(default 900 GB, Admin → Huddles). Running audio goes on. A cap above 1,000 GB is a cost decision of the admin. The
real number is in the Cloudflare dashboard (Realtime → usage); the estimate is higher than the real use. The
estimate is counted in stretches: the sweeper counts every 15 s, and every change of a huddle (a join, a publish, an
unpublish, a removal) first counts the time up to it with the state before the change, so a short call counts too.

No paid plan is needed. A Cloudflare account with Realtime turned on can be billed for use above 1,000 GB, so the cap
stays below it.

## 2. Architecture

```
 Browser / desktop web view / iPhone                Orbit (Go, one VM, HTTPS only)            Cloudflare Realtime
 ┌──────────────────────────────┐   HTTPS /api/v1   ┌───────────────────────────────┐  HTTPS  ┌──────────────────┐
 │ HuddleCall (@orbit/api/huddle)│──join, publish──▶│ huddles routes                │────────▶│ SFU API           │
 │  one RTCPeerConnection        │  subscribe, …    │  auth + membership + IDOR     │ app     │ rtc.live.cloud…   │
 │  mic / camera / screen        │◀─SDP, ICE servers│  Cloudflare client (secret)   │ secret  │ sessions, tracks  │
 │                               │                  │  huddles + participants (DB)  │────────▶│ TURN credentials  │
 │                               │◀── live socket ──│  live hub: topic "huddle"     │         └──────────────────┘
 │                               │   huddle.updated │  sweeper (stale, usage)       │                 ▲
 └──────────────┬───────────────┘                   └───────────────────────────────┘                 │
                └────────────── WebRTC media (UDP, or TURN over TCP/TLS 443) ─────────────────────────┘
```

- Media never touches the VM. Orbit talks to Cloudflare only over HTTPS, before or after its database transactions
  (never inside one).
- One Cloudflare **session** = one `RTCPeerConnection` = one **participant** row. A client publishes its microphone
  (and camera, screen) to its session and pulls the other participants' tracks into the same session.
- The Cloudflare session id and the track names are **server-side only**. A client names things by Orbit ids:
  huddle id, participant id and a track kind (`audio`, `video`, `screen`). The server maps them and refuses anything
  outside the caller's own huddle. This follows Cloudflare's rule "avoid an unrestricted SFU proxy".
- State changes reach the clients on the existing live socket, as numbered events of the new topic `huddle` (replayed
  after a reconnect; a `resync` reads `GET …/chat/huddles` again).

## 3. Data model (migration `20261216…_huddles`, SQLite and Postgres)

Rows exist only while a huddle is live; the history is in the audit log.

| Table | Columns |
|---|---|
| `huddles` | `id`, `workspace_id` (FK, cascade), `conversation_id` (FK, cascade, **unique**: one live huddle per conversation), `started_by`, `started_at`, `peak_participants`, `usage_at` (the time up to which the egress estimate is counted) |
| `huddle_participants` | `id` (the public participant id), `huddle_id` (FK, cascade), `workspace_id`, `user_id` (FK, cascade), `session_id` (Cloudflare, never in an answer), `muted` 0/1, `joined_at`, `last_seen_at`; unique `(huddle_id, user_id)` |
| `huddle_tracks` | `id` (the public id of the publication: a new one each time the kind is published again, so a client knows that what it pulled is over), `participant_id` (FK, cascade), `kind` (`audio`/`video`/`screen`), `track_name` (Cloudflare, server only), `mid`; primary key `(participant_id, kind)` |
| `huddle_settings` | one row (`id = 1`): `app_id`, `app_secret` (sealed with the app key), `turn_key_id`, `turn_key_token` (sealed), `egress_cap_gb`, `updated_at` |
| `huddle_usage` | `month` (`YYYY-MM`, primary key), `egress_bytes` (estimate) |

Rules: a person is in a huddle once (a join from a second device replaces the first: the first device sees that its
participant id is gone and stops); a person is in one huddle of a workspace at a time (a join leaves the other).

## 4. API (session-authenticated, under `/api/v1/workspaces/{workspace_id}/chat`)

| Route | Does |
|---|---|
| `GET /huddles` | `{enabled, items}`: the live huddles of conversations the caller can read; `enabled` is false when no Cloudflare app is saved. |
| `POST /conversations/{conversation_id}/huddle` | Join, or start when none is live. Members only. Answers `{huddle, participant_id, ice_servers}`. |
| `POST /huddles/{huddle_id}/publish` | `{participant_id, offer, tracks: [{mid, kind}]}` → `{answer, tracks}`: publishes the caller's tracks. |
| `POST /huddles/{huddle_id}/unpublish` | `{participant_id, kinds}`: closes the caller's tracks. |
| `POST /huddles/{huddle_id}/subscribe` | `{participant_id, tracks: [{participant_id, kind}]}` → `{offer, tracks: [{participant_id, kind, mid}]}`: pulls tracks of other participants of the same huddle. |
| `POST /huddles/{huddle_id}/renegotiate` | `{participant_id, answer}`: the answer to a subscribe offer. |
| `POST /huddles/{huddle_id}/restart` | `{participant_id, offer}` → `{answer}`: an ICE restart of the caller's connection (5c). Cloudflare takes it on `tracks/new` with `autoDiscover` and no tracks; an offer that adds media is refused (422) and what it published is closed. |
| `POST /huddles/{huddle_id}/unsubscribe` | `{participant_id, mids}`: closes pulled tracks. |
| `POST /huddles/{huddle_id}/state` | `{participant_id, muted}`: what the others see. |
| `POST /huddles/{huddle_id}/ringing` | A device of the caller shows their ring: the person who calls sees "Ringing" (10c). 404 without an invitation. |
| `POST /huddles/{huddle_id}/heartbeat` | `{participant_id}` every 15 s → `{huddle}`. Checks membership again; a removed member is taken out. |
| `POST /huddles/{huddle_id}/leave` | `{participant_id}`. The huddle ends when the last participant leaves. |
| `GET/PUT/DELETE /api/v1/admin/settings/huddles` | Installation admins: app id, app secret, TURN key id and token (write-only), egress cap; the answer has the month's estimate. `PUT` checks the credentials against Cloudflare first. |

Errors: `404 huddle_not_found` (unknown id, another workspace, a conversation the caller cannot read, or a
participant that is not the caller's: all the same answer), `403 chat_forbidden` (not a member of the channel),
`409 huddles_off`, `409 huddle_full` (15 people), `409 huddle_quota_reached`, `502 huddle_unavailable` (Cloudflare
did not answer or refused).

Live events (topic `huddle`, to the readers of the conversation): `{type: "huddle.updated", huddle}` and
`{type: "huddle.ended", huddle_id, conversation_id}`. A huddle is
`{id, conversation_id, started_by, started_at, participants: [{id, user_id, joined_at, muted, tracks: [{id, kind}]}],
invites: [{user_id, invited_by, state, ring_until, rung, busy}]}` (`invites`: 10c).

## 5. Signaling flows

- **Join**: the server checks access, creates a Cloudflare session (`POST sessions/new`) and mints TURN credentials
  (`generate-ice-servers`, TTL 6 h) at the same time, then writes the participant in one workspace transaction and publishes
  `huddle.updated`. The client makes its `RTCPeerConnection` with the ICE servers.
- **Publish** (client offer): `addTransceiver(track, sendonly)` → `createOffer` → `publish` → the server calls
  `tracks/new` with `location: local` and a new track name → the client applies the answer. The server records the
  track and publishes `huddle.updated`.
- **Subscribe** (SFU offer): the client asks for `{participant, kind}` pairs it sees in the huddle state → the server
  maps them to `{sessionId, trackName}` of the same huddle and calls `tracks/new` with `location: remote` → the client
  applies the offer, answers, and sends the answer through `renegotiate`.
- **One queue per call**: every mutation of the session (publish, subscribe, close) runs in order and ends only after
  its SDP exchange (Cloudflare answers 406 to overlapping exchanges).
- **Mute**: `track.enabled = false` (the sender keeps sending silence, so Cloudflare does not collect the track after
  30 s without media) and `state {muted}` for the others' UI.
- **Camera or screen off**: stop the track and `unpublish`; on again is a new publish.
- **Speaking**: client-side only, from `getStats()` audio levels (remote `inbound-rtp`, own `media-source`), polled
  4 times a second with a hold time. No server traffic.
- **Reconnect**: first an ICE restart of the same session (5c); when that does not bring the connection back in 20 s,
  the client drops it and joins again: a new session and participant id, publishes its tracks again and pulls again.
  At most 5 tries with backoff, then the call ends with a message. Every request of the connection gives up after
  15 s (on a lost network a `fetch` hung for minutes and the call never came back).
- **Devices**: `enumerateDevices`, `replaceTrack` for a new microphone or camera (no renegotiation), `setSinkId` for
  the speaker where the web view has it; a removed device falls back to the default one.
- **Audio quality**: `echoCancellation`, `noiseSuppression`, `autoGainControl` on the microphone; Opus at most
  32 kbit/s with in-band FEC and DTX, `priority`/`networkPriority` high (5c).
- **Bandwidth**: camera 640×360 at 15 fps, `maxBitrate` 400 kbit/s; screen `maxBitrate` 3,000 kbit/s at the screen's own size and 15 fps, `contentHint: detail`,
  `degradationPreference: maintain-resolution` (frames drop, pixels do not) and VP9 before VP8 (Cloudflare's SFU
  forwards H.264, H.265, VP8, VP9 and AV1, see [limits](https://developers.cloudflare.com/realtime/sfu/platform/limits/);
  it does not transcode, so the codec must be one every receiver decodes: VP9 is in Chrome, Edge, Firefox and Safari);
  a shared screen widens the large view and has a full-screen button, since a 2560 px screen in a 710 px box was the
  main cause of "blurry" (measured 2026-12-16); video and
  screen are pulled only while the huddle view is expanded (the small bar pulls audio only). No simulcast in this
  version: with at most 15 people and small tiles one layer is enough, and it keeps the egress estimate simple.

## 5c. Poor networks (2026-12-18)

Feedback after the first real calls (iPhone build 31, web, desktop): "The call is laggy with poor service." Production
showed no reconnects in that call (one join each, 347 s), so the media itself suffered on a weak link.

What the engine does (`packages/api/src/huddle.ts`), shared by web, desktop and iPhone:

| Measure | How |
|---|---|
| Audio first | The microphone's encoding: `maxBitrate` 32 kbit/s, `priority` and `networkPriority` `high` (the default is `low` for every sender, so audio now wins the bandwidth over cameras and screens). |
| Opus FEC + DTX | `withOpusOptions` adds `useinbandfec=1;usedtx=1` to the Opus `fmtp` of **every** SFU description (answers and the SFU's subscribe offers): the sender follows the remote `fmtp`, and each subscribe offer described the microphone again without DTX. Cloudflare's SFU does not offer RED (audio redundancy) and does not pass a receiver's loss back to the sender, so FEC protects the sender's own upload; loss on a receiver's download is concealed by the receiver. |
| Quality per link | Every 2 s from `getStats`: per participant, their audio as this person receives it (concealed share after FEC, playout delay, jitter) and the round trip; the person's own link is the worst of the upload (SFU's receiver reports) and the download. A MOS estimate (E-model, ITU-T G.107 simplified) gives good (≥ 4.0), fair, poor (< 3.6). State `quality`, shown as three bars (web: avatars when not good and every tile, numbers in the tooltip; iPhone: avatars, tap for the numbers). |
| Video before audio | The own link poor for 2 windows, or received video losing ≥ 10 % or freezing ≥ 1 s: `weak`, and the others' cameras and screens are not pulled (`videoPaused`, "Your connection is weak. Video is paused to keep the audio clear."). Back after 3 good windows; the video after 30 s stable (twice as long after each new pause, at most 4 min), or at once when the person opens the large view again on a stable link. |
| ICE restart | On `disconnected`/`failed`, or when a connection that sends audio receives nothing for 2 s (Cloudflare sends a publisher about 10 packets a second, so a quiet link is the person's own; the browser says `disconnected` only after about 5.5 s): `createOffer({iceRestart: true})` → `POST …/restart` → answer; again every 2 s, a full rejoin after 20 s (Cloudflare keeps a session 30 s without connectivity). A listener (no microphone) waits for the browser's `disconnected`. Cloudflare's own client (partytracks) makes a new session after 7 s instead. |
| TURN | Production has a TURN key (Admin → Huddles): `turns:…:443` over TCP/TLS when UDP is blocked (`E2E_RELAY=1` in the e2e). |

Measured with `scripts/huddles/network-e2e.ts` (Ben's browser in a network namespace; the build VM's kernel has no
netem, so nftables drops/limits and `nfdelay`, an NFQUEUE program in /root/ops/huddles/quality, delays; a spoken WAV
as both microphones), real Cloudflare app, before = production 75e24b7, after = this change:

| Phase (Ben's link) | Before | After |
|---|---|---|
| Clean | MOS 4.4, audio 27.8 kbit/s | MOS 4.4, audio 23–24 kbit/s (DTX) |
| 150 kbit/s, Ada's camera shown | Ben: 4.4 % audio lost, 3.8 % concealed, MOS 4.11, video 92 kbit/s | video paused + hint, 0 % lost, MOS 4.38 |
| Wi-Fi → cellular (new address) | 13.2 s without audio, full rejoin | 2.1–3.1 s, same session |
| 15 s outage | call lost (45 s+, then ended) | audio at 15.0–15.7 s, same session |
| 4 s outage | 3.8–4.1 s | 3.8–4.1 s |
| 8 % loss, 120 ± 40 ms | Ben's upload: 0.3 % concealed (FEC); his download: 7–8 % concealed | the same within the runs' spread (1.7–8 %): no RED at the SFU |

Sources: [negotiation and reconnect](https://developers.cloudflare.com/realtime/sfu/concepts/negotiation/),
[limits (30 s reuse window, codecs)](https://developers.cloudflare.com/realtime/sfu/platform/limits/),
[TURN FAQ ("ICE restart support by clients is highly recommended")](https://developers.cloudflare.com/realtime/turn/faq/),
[SFU API (`autoDiscover`, renegotiate takes answers)](https://developers.cloudflare.com/realtime/static/realtime-api-2024-05-21.yaml),
[partytracks reconnect](https://github.com/cloudflare/partykit/blob/main/packages/partytracks/src/client/PartyTracks.ts),
[WebRTC Priority Control API](https://www.w3.org/TR/webrtc-priority),
[RFC 7587 (Opus `useinbandfec`, `usedtx`)](https://www.rfc-editor.org/rfc/rfc7587),
[IANA audio/opus](https://www.iana.org/assignments/media-types/audio/opus).

## 5e. Time to connect (2026-12-22)

Feedback: "Huddles took a bit to connect." Production (Rachel starts a DM huddle 17:08:09, David joins on the web
17:08:13; request ids are UUIDv7, so they give each request's start): the server's join took 157–496 ms. Rachel's
client joined again at 17:08:36 ("replaced"), and its `publish` at 17:08:39 was refused with **429 by the iPhone
gateway** (`orbit-app-gateway`, 30 r/s + 300 burst per client address). The engine then drops the microphone, so
nobody hears that person. The gateway refused 14,623 requests that day, in bursts of 100–200 per second.

Causes and fixes:

| Cause | Fix |
|---|---|
| The engine waited for ICE gathering before the first `publish` and the listener's first answer: 800 ms each time, as the TURN-over-TLS candidates finish after ~1.4 s. Cloudflare's SFU answers `a=ice-lite`: it learns the client's address from the client's own connectivity checks, so the candidates in the offer are not needed. | No wait (`packages/api/src/huddle.ts`). The ICE restart keeps its wait (measured with it in 5c). |
| The microphone opened only after the join answered. | `getUserMedia` runs during the join request; a microphone that starts after a failed join or a Leave is stopped. |
| The server made Cloudflare's two calls one after the other. | `sessions/new` and the TURN credentials at the same time (`store.go` `join`). |
| iPhone app: every `inactive → active` (the CallKit screen, the microphone prompt, Control Center) closed and opened both live sockets, and each reopen refetched every screen's data (`invalidateQueries` also restarts requests in flight: the same task 14 times in 2 s). | Sockets open again only after the background closed them (`apps/mobile/src/live.ts`); React Query's focus is lost only in the background (`_layout.tsx`). |
| The huddle routes shared the gateway's limit with all other requests. | Own zone `huddle` (20 r/s, burst 100) in `/etc/orbit-app-gateway/nginx.conf` (host config, not in the repo; backup `nginx.conf.before-huddle-zone-20261222`). The other routes: zone `app_rest` (same 30 r/s + 300; nginx cannot change a zone's key on reload). |

Measured with `scripts/huddles/connect-e2e.ts` (two headless Chromium, fake devices, real Cloudflare app with TURN, as
production; medians in ms from the click; `E2E_SCRIPT=scripts/huddles/connect-e2e.ts` with `run-e2e.sh`):

| Step | Before | After | Relay only (no UDP), before → after |
|---|---|---|---|
| Start alone: connected | 1032 | 842 | 945 → 894 |
| Join: the joiner hears the others | 2102 | 1276 | 1894 → 1522 |
| Join: the others hear the joiner | 1976 | 1081 | 1600 → 1189 |

What is left (after): join request ~170 ms, `publish` ~300 ms (Cloudflare `tracks/new`), ICE + DTLS ~400 ms, the
pull ~500–650 ms (Cloudflare `tracks/new` with remote tracks). One SDP exchange at a time per session (Cloudflare
answers 406 to overlapping ones), so publish and pull cannot overlap. Not built: a session warmed up on the ring (a
Cloudflare session per ring, also for declined ones, for about 0.2 s).

## 5d. Audio route on the iPhone (2026-12-18)

Feedback: "On iPhone it comes in as a regular call (earpiece); I had to put it on speaker, but from within the app it
was hard to." Causes: CallKit's answer set `playAndRecord` + `voiceChat` without "default to speaker", and WebRTC sets
its own session configuration when its audio starts (no "default to speaker"), so the `expo-audio` mode that the app
set once was lost; the app's button was a grey/black volume icon only.

Now (`modules/orbit-call/ios/OrbitAudioRoute.swift`, build after 2026-12-18): a huddle starts on the loudspeaker
unless headphones, Bluetooth, a car or USB audio are connected (as Slack and Teams). The choice is an output override
that is set again after every category change (Apple: a category change clears it) and a route change; a new device
takes the sound, a removed one gives it back to the loudspeaker. The system call screen's speaker button and the app's
button change the same override, and each change comes back as an `onRoute` event, so both show the same. CallKit's
answer adds `defaultToSpeaker`. The bar has a labelled button (Speaker / Phone / the device's name, e.g. "AirPods
Pro") and the system route picker (`AVRoutePickerView`) beside it. Builds without it (`audioRoute` constant absent)
keep the old once-only mode and show the button without the picker. Lock and unlock do not change the route.

Sources: [overrideOutputAudioPort](https://developer.apple.com/documentation/avfaudio/avaudiosession/overrideoutputaudioport(_:)),
[QA1754 (speaker override, category change)](https://developer.apple.com/library/archive/qa/qa1754/_index.html),
[defaultToSpeaker](https://developer.apple.com/documentation/avfaudio/avaudiosession/categoryoptions-swift.struct/defaulttospeaker),
[CallKit speaker problem (forum)](https://developer.apple.com/forums/thread/800247).

## 6. Security

- Start and join: members of the channel or DM only (`chat` access rules: a private channel or DM the caller is not in
  answers 404; a public channel the caller has not joined answers 403; guests only in their own conversations). An
  archived channel cannot start a huddle.
- Every route checks the workspace, the huddle and that the participant id is the caller's own live participant. A
  foreign or unknown id answers exactly like a missing one.
- The app secret and the TURN key token are sealed with the app key (`secretbox`), are write-only in the admin API,
  and are sent only in `Authorization` headers to Cloudflare. No answer, live event, log line or audit entry carries
  them. Cloudflare session ids and track names stay on the server too: no answer, live event or audit entry has one
  (a log line can quote Cloudflare's own error text). Clients get only short-lived TURN credentials (6 h).
- A person who leaves, is removed or is replaced has every track of that session closed at Cloudflare
  (`tracks/close`, `force`), also what the session pulled: a client that keeps its connection open after "leave"
  hears nothing more.
- Agents: an agent session cannot use the huddle routes (`agent/scope.go`), and the routes are on the `orbit_api`
  deny list (the join answer holds credentials).
- A member who is removed from the conversation or the workspace during a huddle is taken out at the next heartbeat
  or by the sweeper: the server closes that session's tracks at Cloudflare (`tracks/close`, `force`).
- `Permissions-Policy` now allows `camera=(self)`, `microphone=(self)` and `display-capture=(self)` for Orbit's own
  pages only.
- SDP from a client is passed to Cloudflare as text (size limit 64 kB); Orbit does not parse it.

## 7. Failure modes

| Failure | What happens |
|---|---|
| Cloudflare API down or slow (10 s timeout) | The call answers `502 huddle_unavailable`; the client shows it and may retry. No database lock is held during the call. |
| Client closes the tab or loses the network | No heartbeat for 45 s: the sweeper (every 15 s, reads before it writes) removes the participant and ends an empty huddle. |
| Orbit restarts (deploy) | The media goes on (it does not pass Orbit). Heartbeats fail for some seconds; the sweeper only counts time since the server is up. The live socket reconnects and replays events. |
| Several servers on one Postgres | All state is in the database; removal is one conditional `DELETE`, so one server publishes the event. The usage interval is claimed with a compare-and-set on `huddles.usage_at`. |
| Microphone refused | The person joins as a listener (pull only) and sees why. |
| Events missed | Numbered events are replayed; after `resync` and with each heartbeat the client gets the full huddle again. |
| Quota estimate reached | No new joins, video or screen; a clear message; running audio goes on. |

## 8. Limits

15 participants per huddle; 1 camera and 1 screen track per participant; SDP at most 64 kB; heartbeat 15 s, stale
after 45 s; TURN credentials 6 h (a reconnect gets new ones); Cloudflare: 50 API calls per second per session, a track
without media is collected after 30 s.

## 9. Clients

- **Engine** (`packages/api/src/huddle.ts`, shared by web and iPhone): `HuddleCall` holds the peer connection, the
  operation queue, the reconcile of subscriptions against the huddle state, the speaking detector and the reconnect.
  The platform gives it `RTCPeerConnection`, `getUserMedia`, `getDisplayMedia` and the API calls.
- **Web and desktop**: a headphones button in the channel and DM header, a "huddle live" mark in the sidebar, and a
  floating bar that stays while the person moves through the app (participants with a speaking ring, mute, camera,
  screen share, devices, leave; it expands to show video and screens). A DM huddle and a notification link
  (`?huddle=join`) show a Join prompt; the microphone opens only after the click.
- **Desktop**: Windows (WebView2) allows microphone and camera for the server's pages (`microphone.rs`); the screen
  picker is WebView2's own. macOS (WKWebView) grants microphone and camera through wry (macOS asks once; the
  `Info.plist` has both usage texts); `getDisplayMedia` is not available in WKWebView with a capture delegate, so the
  screen button says so.
- **Out of sight** (web; desktop 0.1.28, redesign of 2026-12-17 after "this is ugly and it doesn't even show the
  video!", then "it should look like the window we have in our app"): the huddle window of the app at a small size
  (`HuddleMini.tsx` built from `HuddleParts.tsx`, which the bar in the app uses too: the same header with the
  headphones, title and status, the same tile with the pink speaking ring and the name, the same buttons). Its large
  tile: a screen of the others (it wins), else the last of the others who spoke (`miniFocus`, `nextSpeaker` in
  `miniView.ts`; the person's own voice does not move it), their camera or their avatar; the person's own camera in a
  small tile in its corner; below, mute, camera, screen, back to Orbit and leave, always shown as in the app. It
  follows the app's theme. While it is open the call pulls cameras and screens (`huddles.setMini`), as the expanded
  view does: the same egress as the large view.
  - **Browser** (Chromium): Document Picture-in-Picture with this view. It opens by itself when the person leaves
    the tab during the huddle (Media Session `enterpictureinpicture`, Chrome 120+) and closes when they come back,
    or by hand with the bar's pop-out button.
  - **Desktop 0.1.28** (`apps/desktop/.../mini.rs`): a frameless always-on-top window (Windows 11: DWM rounded
    corners and a shadow; the picture stays 16:9 (window 240 to 640 px wide, height = (width − 16) × 9/16 + 84 for the header and buttons); snaps to the work area's edges; place and width saved)
    while the main window is minimized or behind another app. **The page draws it**: the app makes the window and
    asks the page (event `orbit-huddle-mini` `open`); the page calls `window.open('about:blank#orbit-huddle-mini')`;
    the main web view's new-window handler builds the window's web view in the opener's environment and hands it over
    (WebView2 `NewWindowRequested` + `SetNewWindow`, wry `NewWindowResponse::Create`). WebView2 returns that web view
    as the opener's `WindowProxy`, so the popup is a same-origin window of the page, like a Document PiP window: the
    page renders the same React view into it, the call's own `MediaStreamTrack`s play there, and its buttons run the
    call directly. The page says `huddleMini('ready')` when it drew (it polls the popup's document: the blank page
    loads after the app answered), then the window shows without taking the focus; `drag`, `resize` (edge) and
    `show` come over the bridge. Start a screen share in Orbit's window: a click in a popup gives no user activation
    to the page that calls `getDisplayMedia`, so the desktop window has only "Stop sharing". Desktop 0.1.26 and 0.1.27
    keep their names-only window (`useDesktopWindow` still sends them the huddle).
  - Options weighed (2026-12-17): (a) Document PiP inside WebView2: WebView2 documents no support, it needs a click
    to open, and Chromium opens it by itself only on a tab switch, never on a minimize: not usable from a minimized
    window. (b) A receive-only second Cloudflare session for the mini window: a second participant per person on the
    server (access rules, egress estimate, `seatOf`), double download of every pulled track and a second connection
    to keep in step: more cost and risk than (d). (c) Frames over IPC: base64 frames through `evaluate_script` are far
    too heavy for video. (d) Chosen: a popup of the page given by the host, no server change and no extra media.
    The Edge popup blocker is off in WebView2, so the page may open it without a click (the host decides).
  - Sources: https://learn.microsoft.com/en-us/microsoft-edge/webview2/reference/win32/icorewebview2newwindowrequestedeventargs
    (`put_NewWindow`: "the top-level window of this WebView is returned as the opened WindowProxy to the opener
    script"; same environment, not navigated before; `IsUserInitiated`: "the Microsoft Edge popup blocker is disabled
    for WebView"), https://developer.chrome.com/docs/web-platform/document-picture-in-picture,
    https://developer.chrome.com/blog/automatic-picture-in-picture, wry 0.57 `NewWindowResponse::Create`.
  - Not tested on a real Windows desktop before release (the VM has none): the e2e drives the page's half with a
    fake bridge in Chromium (popup, `ready`, camera and screen video, drag, resize, back), clippy checks the Windows
    code. Check on Windows: the window shows on minimize, video plays, drag, resize keeps the picture 16:9, snap, corners.
  The huddle bar has its own error boundary (`HuddleDockError`): an error there no longer replaces the whole app with
  "Something went wrong".
- **iPhone**: `react-native-webrtc` 155 + `@config-plugins/react-native-webrtc` 15 (native code: it ships with the
  first App Store build after 2026-12-16; older builds hide the button), audio only in this version: join, leave,
  mute, speaker or earpiece, who is in the huddle and who speaks. The `audio` background mode keeps a running huddle
  alive when the app is in the background; there the live socket is closed and the 15 s heartbeat brings the huddle's
  state. The audio route: 5d; it is given back to the voice notes when the call ends. Not tested on a device before the first build: the audio route, the background and the
  return to voice notes are the things to check (section 12).
- **Push**: "X started a huddle in #channel" for every other member who did not mute the conversation (a DM as a
  direct message, a channel as a channel message, so each person's notification switches and "do not disturb"
  hold); a tap opens the conversation with the Join prompt.

## 10. Hooks for later (not built)

- Agents in a huddle: built on 2026-12-30, see `.ai/huddle-voice.md` (the agent's seat is an ingest adapter's session,
  made by the server, not the sidecar).
- Simulcast and layer choice (`tracks/update`, `preferredRid`), an active-speaker video layout. (A weak link now pauses
  the others' video instead, 5c.)
- Audio RED: Cloudflare's SFU answers without `audio/red` (checked 2026-12-18).
- A "huddle happened" message in the conversation, recordings, captions. (Transcripts and agent notes without a
  recording are built: `.ai/huddle-notes.md`.)
- The real egress from Cloudflare's analytics API instead of the estimate.

## 10a. Ringing and invitations (part 2, 2026-12-16)

Request after first use: "it should ring on the other person's device. and I should be able to add other people to
the call as well. look how slack does it".

What Slack does ([Use huddles in Slack](https://slack.com/help/articles/4402059015315)): a huddle in a DM, or an
invitation, shows the other person a pop-up with Join; a huddle in a channel only puts the headphones mark on the
channel. In a huddle, "Invite people" takes anybody of the workspace, also people outside the channel or DM; those
"won't be able to see the messages in the conversation or the huddle thread". Slack's help pages do not describe the
Decline button, the ring length or the "missed huddle" line; those are our choices, made like a phone call.

Model: one table, `huddle_invites (huddle_id, user_id, invited_by, state, ring_until)`, migration
`20261216152539_huddle_invites`. A row is both the ring and the right to join **that one huddle**; it goes with the
huddle (cascade). States: `ringing` (until `ring_until`, 30 s), `quiet` (asked in "do not disturb": no ring),
`joined`, `declined`, `missed`.

| Event | What happens |
|---|---|
| A huddle starts in a DM or group DM | An invitation and a ring for every other person of the DM (no agents, no suspended accounts). No "started" push: the ring push replaces it. A channel's start is as before: a notice, no ring. |
| "Add people" in the bar (`POST …/huddles/{id}/invite`) | Only a participant; 1 to 15 targets, each an active workspace member who is no agent (a guest only when it is in the conversation). Each gets an invitation and a ring. |
| The person joins (any device) | State `joined`; `huddle.ring_ended` (`answered`) to all their devices. |
| Decline (`POST …/huddles/{id}/decline`) | State `declined`; `huddle.ring_ended` (`declined`) to their devices; `huddle.declined` to the person who asked (a quiet toast). No missed message. |
| 30 s without an answer (sweeper, every 5 s) | State `missed`; `huddle.ring_ended` (`timeout`). In a DM: one "📞 Missed huddle" message from the caller (a normal chat message, with its push and unread mark). |
| The caller leaves and the huddle ends while it rings | `huddle.ring_ended` (`ended`), and the same missed message in a DM. |
| "Do not disturb" | No ring event and no push; the invitation still lets the person join. |

Outsiders: a person who is not in the channel or DM joins through `POST …/huddles/{id}/join` (never by the
conversation, and it never starts a huddle). Every huddle route accepts "member of the conversation **or** invited
to this huddle and still a workspace member" (`seatOf`); the conversation's routes are unchanged, so messages, files
and pins stay 404 for them. They get the huddle's live events (the readers of a private conversation's huddle are
its members plus its invited people) and see the conversation id, not its name. Their card stays after the ring
ends (it is their only way in) until the huddle ends. The next huddle of the same conversation needs a new
invitation. Without an invitation, a huddle id answers exactly like an unknown one.

Clients: `GET …/chat/huddles` also returns `rings` (the caller's open invitations), kept current by the events
`huddle.ring` and `huddle.ring_ended`. Web and desktop: the incoming card ("X is calling", Join, Decline) on every
page, with a ring made by Web Audio (a browser plays it only after the person used the page once; the card and the
system notification show in any case; in the desktop app the notification comes through the app's own bridge).
iPhone: the same card in the huddle bar, and the ring as a phone call (CallKit, 10b). An iPhone without CallKit
(builds before build 31, China) gets the ring push: `aps.sound = huddle-ring.wav` and `interruption-level:
time-sensitive`. The app does not ask for the time-sensitive entitlement (the App ID does not have the capability, and
the App Store Connect API cannot turn it on), so iOS shows that push as a normal one: no break through a Focus
([interruption levels](https://developer.apple.com/documentation/usernotifications/unnotificationinterruptionlevel/timesensitive)).

## 10b. The ring as a phone call on the iPhone (CallKit + PushKit, 2026-12-17)

Request (David): "full native iPhone call experience for huddles": a DM huddle or an invitation rings like a phone
call (lock screen, Accept / Decline), and Accept opens Orbit into the huddle with audio.

Apple's rules (sources below):

- A VoIP push (PushKit) launches or wakes the app, and the app must report an incoming call to CallKit before the
  push handler returns. Since iOS 13 an app that does not is ended, and after repeated misses iOS stops its VoIP
  pushes. While the app has an active CallKit call it need not report another one. iOS 26.4 adds a delegate with
  `mustReport`; Orbit uses the old one and always reports (one code path for every iOS).
- VoIP pushes are for calls only: Orbit sends one for a real ring and for the end of a ring that still rings on the
  phone, nothing else.
- APNs: topic `<bundle id>.voip`, `apns-push-type: voip`, `apns-priority: 10`, the same token-based `.p8` key (no
  VoIP certificate, no extra App ID capability). PushKit gives a token only to an app with the `aps-environment`
  entitlement (Push Notifications, there already) and the `voip` background mode.
- China: since 2018 the App Store asks for CallKit to be off in China (MIIT). The app does not start CallKit or PushKit
  when the phone's region is CN or the App Store storefront is CHN, and removes a token it registered before: the
  ring push stays.

Library choice: `react-native-callkeep` 4.6 + `react-native-voip-push-notification` 3.4 need PushKit code in the app
delegate (Objective-C examples; SDK 58's delegate is Swift) and leave the end-of-ring push to the app;
`expo-callkit-telecom` 1.0.1 (an Expo module, reports natively) ends a ring from the server on Android only and starts
PushKit at every launch (no China switch). Chosen: a small local Expo module, `apps/mobile/modules/orbit-call`
(Swift, about 300 lines: `OrbitCallCenter` = PushKit + CallKit, an app-delegate subscriber that starts it at launch,
`OrbitCallModule` for JavaScript). WebRTC is told about CallKit's audio session through react-native-webrtc's own
`RTCAudioSession.audioSessionDidActivate/Deactivate` (its documented CallKit hook), so the module needs no WebRTC
import.

| Step | What happens |
|---|---|
| Register | The signed-in app registers PushKit's token (`POST /api/v1/push/voip-devices`, table `push_voip_devices`, one row per token, goes with its session); remembered per account (`orbit.voip.<slot>`) so it is removed when CallKit is off, notifications are turned off on the phone, or at sign-out. |
| Ring | `HuddleRing`: for each person who wants the ring now (direct messages on), a VoIP push `{"orbit_call": {"type": "ring", huddle_id, workspace_id, conversation_id, user_id, caller, ring_seconds}}`, expiring at the ring's end, to every PushKit token of a live session. The alert ring push goes to the person's other phones only (not to a session that took the call). |
| On the phone | Reported to CallKit at once (caller name, no video, not in Recents). A second push of the same ring is dropped. After `ring_seconds` without an answer the phone ends the call itself (`unanswered`); the server marks it missed as before. |
| Accept | CallKit's answer → event to JavaScript (kept while JavaScript is not running yet) → the account the ring is for (a switch first when it is another saved account) joins the huddle by its id. CallKit activates the audio session → WebRTC is told. The app's Join on the same ring answers through CallKit. |
| Decline | CallKit's end of an unanswered call → `POST …/decline` with `{"voip_token"}` of this phone. The app's Decline on the same ring ends the CallKit call, which declines. |
| End, mute | The system's End leaves the huddle; the app's Leave (or a huddle that ends) ends the system's call; mute goes both ways. |
| Ring ends elsewhere | The huddle store reports each ring that ended **while it still rang** (`OnRingStopped`): answered (another device), declined (another device: the declining phone's token is left out), the caller left. Orbit sends `{"type": "end", reason}`; the phone ends the call as "answered elsewhere", "declined elsewhere" or "ended". A ring that timed out sends nothing. An end that finds no call (the phone was faster) is reported as a call that ends at once, as Apple asks. |
| Locked phone | Accept on the lock screen starts the app before the phone is unlocked: the keychain items are now saved "after first unlock" (`storage.ts`; old items are saved again once at the next start), and a keychain that still refuses waits for the unlock instead of showing the sign-in screen. |

Entitlements and Info.plist (`npx expo config --type introspect`): `UIBackgroundModes` `audio` → `audio`, `voip`;
entitlements without `com.apple.developer.usernotifications.time-sensitive` (unblocks build 31); `aps-environment`
and the app group stay.

Not tested on a device before build 31 (nothing here runs CallKit): the ring on a locked and an unlocked phone,
Accept from the lock screen with the app killed (audio both ways), Decline, the end when the caller hangs up or the
person answers on the web, mute and End from the call screen, a second account on the phone, and that APNs takes the
`.voip` topic with the production key (a fake-token probe answers `BadDeviceToken` for any topic, so it cannot show
this).

Sources: [Responding to VoIP notifications from PushKit](https://developer.apple.com/documentation/pushkit/responding-to-voip-notifications-from-pushkit),
[PKPushRegistryDelegate didReceiveIncomingPushWith](https://developer.apple.com/documentation/pushkit/pkpushregistrydelegate/pushregistry(_:didreceiveincomingpushwith:for:completion:)),
[PKPushType.voIP](https://developer.apple.com/documentation/pushkit/pkpushtype/voip),
[iOS 13 VoIP push requirements (forum)](https://developer.apple.com/forums/thread/117939),
[VoIP push compliance and CallKit (forum)](https://developer.apple.com/forums/thread/817976),
[ending a call with a VoIP push (forum)](https://developer.apple.com/forums/thread/818104),
[iOS 26.4 `mustReport`](https://github.com/kaishi00/hermes-conduit/pull/604),
[apns-push-type for VoIP (forum)](https://developer.apple.com/forums/thread/121083),
[token-based APNs and VoIP (forum)](https://developer.apple.com/forums/thread/64769),
[Azure: APNs VoIP headers](https://learn.microsoft.com/en-us/azure/notification-hubs/voip-apns),
[CallKit in China (forum)](https://developer.apple.com/forums/thread/103083),
[CallKit apps in China (TechCrunch)](https://techcrunch.com/2018/05/25/googles-duo-and-ciscos-webex-teams-among-the-voip-apps-pulled-from-the-china-app-store),
[runtime China check accepted by review](https://support.counterpath.com/hc/callkit-in-china),
[react-native-callkeep](https://github.com/react-native-webrtc/react-native-callkeep),
[react-native-voip-push-notification](https://github.com/react-native-webrtc/react-native-voip-push-notification),
[expo-callkit-telecom](https://expo-callkit-telecom.mfairley.com/),
[@config-plugins/react-native-callkeep](https://www.npmjs.com/package/@config-plugins/react-native-callkeep).

## 10c. The caller's side of a ring (2026-12-29)

Request (David): "When calling via huddle it should act like a real call with dial tones. Otherwise I don't know if
it's calling or not."

- **Server.** A huddle names its invitations (`Huddle.invites`: `state` = `ringing`, `quiet`, `joined`, `declined`,
  `missed`; a `ringing` past `ring_until` is reported as `missed` before the sweeper runs). `rung`: a device of the
  person took the ring: `POST …/huddles/{id}/ringing` from a client that shows the ring card (web, desktop, iPhone
  app), or an iPhone whose PushKit push APNs took (`push.HuddleCall.Took` → `Store.RingSeen`); column
  `huddle_invites.rung_at`, migration `20261229142540_huddle_ring_seen`. `busy`: the person is in another huddle of
  the workspace (the readers of the huddle see that, as a phone's "busy"). Every change of an invitation publishes
  `huddle.updated` (invite, decline, ring seen, timeout; the answer and the end did before).
- **Shared** (`packages/api/src/huddleRing.ts`): `outgoingCall(huddle, me)` = `calling` (no device took it yet),
  `ringing`, `connecting` (somebody joined, no sound published yet, at most 10 s), `declined`, `missed`, or `null`
  (no invitation of mine; somebody can be heard; an answered call that goes on alone). `ringCue` gives the sound:
  `ringback` while it waits (also in `calling`: the person hears that the call goes out), `connected` (a chirp) at the
  answer, `ended` (three beeps, 480 + 620 Hz) when nobody will answer, `stop` at a hang-up. Pattern by the device's
  region: US and CA 440 + 480 Hz, 2 s on / 4 s off; elsewhere ITU-T E.180 425 Hz, 1 s on / 4 s off. The store
  (`huddleStore.ts`) follows it from the connection on (`snapshot.outgoing`), once a second while it rings (a ring
  runs out without an event), and stops the tone at the click on Cancel call. The "X declined" toast and the iPhone
  note show only when the call does not say it itself (a group call).
- **Web and desktop.** The bar shows the called people's avatars (pulsing), "Calling Rachel…", "Calling…" /
  "Ringing…" / "Rachel is in another call", then "Rachel declined" or "No answer. Leave a message?" with Send a
  message (opens the conversation) and Close; Cancel call while it rings. The tone is Web Audio on this device only
  (`createRingbackPlayer`, `ringtone.ts`); `data-huddle-tone` on `<html>` names it (`ringback:running`) for the e2e.
  The mini window (Document PiP, desktop 0.1.28+) shows the called person and the status; desktop 0.1.26/0.1.27 get
  the status line.
- **iPhone.** The same panel in the huddle bar (Cancel call = the hang-up button). The tone is native
  (`modules/orbit-call/ios/OrbitRingback.swift`: a WAV made in memory, `AVAudioPlayer`) and plays in the audio
  session the huddle already set (WebRTC's `playAndRecord`): it takes the call's route (earpiece or loudspeaker as the
  speaker button says, or headphones) and plays with the ringer switch on silent, as a call's tone. It starts when the
  call connected (the route is set then). Builds without it show the panel without a sound. Not built: the outgoing
  call in CallKit (`CXStartCallAction`): CallKit would own the audio session of a call that WebRTC already runs, which
  no device test here can check; the call stays in the app. Not tested on a device (next iPhone build).
- **Tests.** Go `TestTheCallerSeesWhereEachRingIs` (SQLite, Postgres); `huddleRing.test.ts` and store tests in
  `huddle.test.ts`; the e2e checks "Calling…" → "Ringing…" after the callee's page took the ring, `ringback:running`
  on the caller only, the stop at decline, answer and Cancel call.

## 10d. Reconnect cue (2026-12-30)

Request (David): "When reconnecting, we can have a reconnecting sound to know that I'm not talking to the person,
like WhatsApp does."

- **When.** Two sources, both in the shared engine (`huddle.ts`), no server change:
  - *Own link*: `status === 'reconnecting'` (ICE restart, 5c, or a full rejoin of the SFU session). This is set from
    `connectionState` or from 2 s with no received bytes.
  - *Another person*: `state.peersReconnecting` (user ids). The audio packets of their pulled microphone do not grow
    for 2 s (`PEER_STALL_MS`) while the person's own link works. With DTX, a sender sends a packet about every
    400 ms in silence, and a muted microphone sends silence, so only a lost link is that quiet. Only a track that
    was heard before can stall (a new track can take time to start). The key is the user id: a person who joins
    again gets a new participant and stays "reconnecting" until their new sound arrives. A person who left is not
    reconnecting. The engine detects it on the receiver side because the person who reconnects usually has no
    network to say so. The live socket alone does not trigger the cue, because the media does not go through it.
- **Cue** (`huddleReconnect.ts`, `watchReconnect`; the store's `snapshot.reconnect`). It starts after a 1 s debounce,
  so a blip has no cue. While it shows, a soft beep plays (400 Hz, 160 ms every 1.5 s, half the ringback's level),
  with "Reconnecting…" or "Rachel is reconnecting…" (`reconnectText`). At the recovery, the beeps stop at once and
  the ring's `connected` chirp plays. When the call gives up (the existing limit: 20 s of ICE restarts, then 5
  rejoins with backoff), the three `ended` beeps play and "Call dropped: the connection to the huddle was lost." shows
  with **Rejoin**. A Leave is silent. There is no cue while the call rings out (the ringback plays then). The sound
  goes through the ring's player (`RingbackPlayer`, cue `reconnecting`). It plays on this device only, never into
  the call.
- **Web and desktop.** The bar's status line, `data-reconnect="self|peer"` on the bar, and `reconnecting:running` in
  `data-huddle-tone`. The mini windows (Document PiP and desktop) show the same status line.
- **iPhone.** The same status line. The beeps are native (`OrbitRingback.swift`, cue `reconnecting`, loops, volume
  0.3) on the call's route. Builds before 2026-12-30 (no `reconnectTone` constant) show the text only and still chirp
  and beep at the end. Not tested on a device (next iPhone build).
- **Tests.** `huddleReconnect.test.ts` (debounce, chirp, drop, quiet, text), `huddle.test.ts` (peer stall, a new
  participant, a leave, the own lost link). The `reconnect` phase of `network-e2e.ts` checks two cases: a 0.6 s blip
  has no cue, and a 7 s outage shows both sides' text and tone, then the chirp and the stop.

## 11. Where the code is

| Part | Files |
|---|---|
| Server | `server/internal/huddles/` (`cloudflare.go`, `store.go`, `settings.go`, `sweep.go`, `routes.go`, tests), `chat/fork_huddles.go` (access), `push/fork_huddle.go`, `app/mount_huddles.go`, `agent/scope.go` + `api_catalog.go` (deny), `httpx/security.go` (`Permissions-Policy`) |
| Schema | `apps/server/migrations/20261216131110_huddles.sql` (+ `postgres/`), rollback `scripts/rollback/20261216131110_huddles.*.sql` |
| Shared client | `packages/api/src/huddle.ts` (`HuddleCall`), `huddleStore.ts`, `huddleRing.ts` (caller's side, 10c), `huddleReconnect.ts` (reconnect cue, 10d), `huddle.test.ts`, `huddleRing.test.ts`, `huddleReconnect.test.ts` |
| Web, desktop | `apps/web/src/features/huddles/` (`api.ts`, `call.ts`, `events.ts`, `HuddleButton.tsx`, `HuddleDock.tsx`), `HuddleMini.tsx`, `miniView.ts`, `features/admin/pages/AdminHuddlesPage.tsx`; `apps/desktop` 0.1.25 (`microphone.rs`, `packaging/macos/Info.plist`), 0.1.28 (`mini.rs`) |
| iPhone | `apps/mobile/src/huddle.ts`, `data/huddles.ts`, `components/chat/Huddle.tsx`, `live.ts`, `app.json`; CallKit: `modules/orbit-call/` (Swift), `src/callkit.ts`, `src/data/callkit.ts`; audio route: `modules/orbit-call/ios/OrbitAudioRoute.swift` (5d) |
| CallKit server | `push/fork_voip.go` (tokens, VoIP sender), `push/fork_huddle.go` (ring, end), `huddles/rings.go` (`RingStop`), migration `20261217145739_push_voip_devices` (rollback `scripts/rollback/20261217145739_*`) |
| End-to-end | `scripts/huddles/e2e.ts`: two headless browsers with fake devices through the real Cloudflare app; `scripts/huddles/network-e2e.ts`: the same on a shaped network (5c, needs root; `E2E_SCRIPT` and `E2E_PORT` of `/root/ops/huddles/run-e2e.sh`) |

## 12. Phases

1. Server: tables, Cloudflare client, store, routes, sweeper, admin settings, push, audit, tests with a fake
   Cloudflare API (SQLite and Postgres), OpenAPI and SDK.
2. Shared engine and its tests.
3. Web: button, sidebar mark, floating bar, devices, Admin → Huddles; desktop permissions.
4. iPhone: audio huddles.
5. End-to-end: two headless browsers with fake media through the real Cloudflare app on a test instance.
6. Merge, deploy, check on production, note in #orbit-updates.
