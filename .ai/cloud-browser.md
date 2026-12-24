# Cloud browser (2026-12-20)

David (2026-12-20): "build the self-hosted cloud browser now". Agents need a browser when the person's computer is
closed, and the person wants to use or watch it from the phone. This file is the design, with its sources; the user
guide is [`docs/cloud-browser.md`](../docs/cloud-browser.md).

## Summary

- **One Chromium per person** (chrome-headless-shell, the Chromium build that Playwright and Puppeteer use for
  headless runs) on the Orbit VM, started on demand, stopped after 10 idle minutes, at most 3 at the same time.
- **A separate host service** `orbit-cloud-browser.service` (user `orbit-browser`, the same `orbit` binary:
  `orbit cloud-browser-host`) runs the browsers. Orbit talks to it over a Unix socket (`/run/orbit-cloud-browser.sock`,
  group `orbit`, peer uid checked). The host has no access to Orbit's database, app key or files.
- **Each browser is in its own sandbox**: `bwrap` (bubblewrap) with new user, network, PID, IPC and UTS namespaces,
  read-only `/usr`, only its own profile directory writable, its own cgroup (memory, CPU, tasks) under the delegated
  cgroup of the host service. Chromium's own sandbox stays on inside it (tested: nested user namespaces work).
- **No network in the sandbox** except a pipe to the host's **filtering proxy** (a small forwarder in the sandbox
  listens on the sandbox's own loopback and passes each connection to a Unix socket). The proxy resolves the name,
  refuses every address that is not public (loopback, private, link-local, CGNAT, metadata `169.254.169.254`,
  multicast, reserved, IPv6 ULA …: `files.IsPublicIP`), and connects to the address it checked (no DNS rebinding).
  So no internal service of the VM (Orbit `:8080`, Postgres, Mailpit, the sandbox broker, Docker) can be reached,
  and there is no UDP at all (WebRTC cannot leak).
- **Profile encrypted at rest**: when the browser stops, the host packs the profile (cookies, local storage,
  IndexedDB, preferences, downloads; not the caches) and seals it with ChaCha20-Poly1305 (`platform/secretbox`)
  under a key that Orbit derives from its app key and the user id and sends only with each start. The plain profile
  exists only while that person's browser runs. "Clear cloud browser data" deletes both.
- **Live view over HTTPS only**: CDP `Page.startScreencast` JPEG frames (only while someone watches, only when the
  page changes, acknowledged one by one, so a slow phone gets fewer frames, not a queue) and input events (mouse,
  touch as mouse and wheel, keys, text for paste and the phone keyboard) over an Orbit WebSocket
  (`/api/v1/cloud-browser/live`), which Orbit passes to the host. Web, desktop (the same web page) and iPhone.
- **Agents**: the same browser tools. The server picks the backend per step: the person's desktop app when it is
  open (and the person allows it), otherwise the cloud browser. Per-person setting: **Desktop first** (default) /
  **Cloud only** / **Desktop only**.
- **Same safety rules as the desktop**: the run's consent, per-site consent, "Never allow" sites, routine grants,
  never typing into password, one-time-code or payment fields (`agent.js` detection, the same file as the desktop),
  masked fields in every picture, an audit row per step. Questions are normal approval cards in the chat
  (2026-12-22, below); the desktop app asks in its own bar.
- **Human checks (captcha, 2FA)**: after each agent step the host looks for a captcha frame or a one-time-code field;
  the step then waits up to 90 s for the person to solve it in the live view ("Needs you" banner); if they do not,
  the tool result tells the agent to ask the driver and stop.

## Why not …

| Option | Why not |
|---|---|
| The agent sandbox (gVisor broker, `deploy/agent-sandbox`) | It is per thread and per call, has a 15 min call limit and routes every host through the allowlist egress proxy with Allow cards. A browser that a person drives must open any site at once; Chromium under gVisor also needs `--no-sandbox`. bwrap gives the same namespace isolation with Chromium's own sandbox kept. |
| The allowlist egress proxy (`orbit egress-proxy`) | Every new host would need an Allow card: unusable for a person's browsing. Agents still go through the per-site consent (below), so the allowlist would add nothing for them. The SSRF filter is the part that matters, and the cloud proxy has it. |
| Chromium as `orbit` inside `orbit.service` | It would share Orbit's uid, cgroup (`MemoryMin`, `OOMScoreAdjust=-800`) and crash domain. |
| Full Chrome with `--headless=new` | About twice the memory of the headless shell for the same pages, and no feature we need (we need CDP, screencast, input, profiles). |
| A paid browser service (Browserbase, Browserless) | Not self-hosted, costs money; David asked for self-hosted. |
| WebRTC for the live view | exe.dev has no inbound UDP (docs/proxy.md: only HTTPS through the proxy). JPEG frames over the existing WebSocket path work through the proxy. |
| Playwright (Node) in the host | A second runtime in production for ~25 CDP calls; the Go host is one binary, ~15 MB, and the tests are Go. |

## Processes and paths

```
phone / web ──HTTPS WebSocket──► orbit.service (judge: session, owner, settings, consent, audit)
                                     │  HTTP over /run/orbit-cloud-browser.sock (peer uid = orbit)
                                     ▼
                     orbit-cloud-browser.service  (user orbit-browser, Delegate=yes, slice limits)
                       orbit cloud-browser-host: CDP over pipes, screencast, input, agent steps, proxy, profiles
                         └─ cgroup browser-<user> (memory.max, cpu.max, pids.max)
                              └─ bwrap (user+net+pid+ipc+uts ns; ro /usr; rw /profile only)
                                   └─ orbit cloud-browser-sandbox  (127.0.0.1:3128 in the netns → proxy socket)
                                        └─ chrome-headless-shell --remote-debugging-pipe --proxy-server=127.0.0.1:3128
```

| Path | What |
|---|---|
| `/opt/orbit-browser/chrome-<version>/` | Chromium headless shell (Chrome for Testing build), read-only. |
| `/var/lib/orbit-cloud-browser/profiles/<user>.sealed` | The sealed profile (0600, `orbit-browser`). |
| `/var/lib/orbit-cloud-browser/run/<user>/` | The plain profile and downloads, only while the browser runs; removed at stop. |
| `/run/orbit-cloud-browser.sock` | Orbit → host API (socket unit, `orbit-browser:orbit` 0660). |
| `deploy/cloud-browser/` | `setup.sh` (user, dirs, units, Chromium copy), units, README. |

## Limits (Admin → Cloud browser)

| Setting | Default | Range |
|---|---|---|
| On/off | off | |
| Who may use it | everyone (members, not guests) / installation admins / chosen people | |
| At most at the same time | 3 | 1–10 |
| Idle stop | 10 min | 2–120 |
| RAM per browser | 1024 MB | 512–4096 |

The host also has hard caps in its unit (all browsers together): `MemoryMax=4G`, `CPUQuota=200%`,
`TasksMax=2048`. Per browser: `cpu.max` 1 CPU, `pids.max` 512, `memory.swap.max` 0. When all slots are taken, a new
start stops the browser that was idle the longest (only one idle 2 minutes or more), else it says "all cloud browsers
are busy". At most 10 tabs; downloads at most 50 MB each and 200 MB in all.

## Agent steps on the cloud browser

Orbit's `browserCall` (`server/internal/agent/browser.go`) checks the tool, the arguments, the run and the routine as
before; then it picks the backend:

| Setting | Desktop app open | Desktop closed |
|---|---|---|
| Desktop first | desktop | cloud (if the person may use it), else "desktop offline" |
| Cloud only | cloud | cloud |
| Desktop only | desktop | "desktop offline" |

On the cloud, Orbit does what the desktop app does before a step (`src/agent_run.rs`): the run's question
(skipped with "Always allow" `browser:run:<agent>`, Never ask, or a routine's unattended step), the site question
for a new site (skipped for allowed sites, Never ask, a routine grant's sites; "Never allow" refuses), Take control
and Stop. During the step, the host lets only document loads to allowed sites through (CDP `Fetch` on the main
frame), as the desktop's navigation guard does. The step runs with trusted CDP input (as on Windows): `agent.js`
finds the element and says whether it is a password/payment field; the host clicks, types (`Input.insertText`) and
presses keys. Then: settle (load, 2.5 s at most), the masked frame for the preview under the agent's message, the
human-check probe.

Not on the cloud in this version (the tool says so): `browser_eval`, `browser_network_requests`,
`browser_network_response`. `browser_upload` since 2026-12-22 (section "Uploads"). Downloads land in the person's encrypted cloud profile (not in a thread's `/work`: the
browser host has no access to the agent sandbox, by design); `browser_downloads` lists and reads them as on the
desktop.

## Sources

- exe.dev: [docs](https://exe.dev/docs.md), [proxy](https://exe.dev/docs/proxy.md) (HTTPS only, WebSocket upgrades
  pass, ports 3000–9999), [internet access](https://exe.dev/docs/internet-access.md) (outbound allowed),
  [usage](https://exe.dev/docs/billing/usage.md) (outbound bandwidth counts against the monthly allowance: frames
  must stay small).
- Chrome DevTools Protocol: [Page.startScreencast / screencastFrameAck](https://chromedevtools.github.io/devtools-protocol/tot/Page/#method-startScreencast),
  [Input.dispatchMouseEvent / dispatchKeyEvent / insertText](https://chromedevtools.github.io/devtools-protocol/tot/Input/),
  [Fetch.requestPaused](https://chromedevtools.github.io/devtools-protocol/tot/Fetch/),
  [Target (flatten sessions)](https://chromedevtools.github.io/devtools-protocol/tot/Target/),
  [`--remote-debugging-pipe`](https://source.chromium.org/chromium/chromium/src/+/main:content/public/common/content_switches.cc).
- chrome-headless-shell: [Chrome for Testing](https://developer.chrome.com/blog/chrome-headless-shell).
- bubblewrap: [README](https://github.com/containers/bubblewrap); systemd cgroup delegation:
  [Delegate=](https://systemd.io/CGROUP_DELEGATION/); Go `SysProcAttr.UseCgroupFD` (clone into cgroup,
  [Go 1.20](https://go.dev/doc/go1.20#syscallpkgsyscall)).
- The desktop's behaviour this copies: [`docs/agent-browser.md`](../docs/agent-browser.md), `src/agent_run.rs`,
  `assets/agent.js`.

## Results (2026-12-20)

### Measured on the Orbit VM (chrome-headless-shell 153, real units, 1024 MB cap)

| State | Browser cgroup memory | CPU (cumulative) |
|---|---|---|
| Started, `about:blank` | 76 MB | 0.3 s (start ≈ 0.3 s) |
| Wikipedia article | 155 MB | 1.3 s |
| GitHub home | 214 MB (peak 219) | 3.8 s |
| BBC News | 310 MB (peak 316) | 10.6 s |
| 4 heavy tabs at once | hit the 1024 MB cap (peak 1024), 540 MB after 20 s quiet | 33 s |

- The host process: ~8 MB idle (socket-activated), ~40 MB with browsers. A sealed profile after 8 sites: ~2.5 MB.
- Live view frames: ~7–9 KB each on a simple page, larger on photo-heavy pages; at most ~12 per second and only on
  change and while someone watches. Bandwidth counts against exe.dev's monthly outbound allowance.
- Worst case with the defaults (3 browsers × 1 GB + host): ~3.1 GB, inside the unit's `MemoryMax=4G`; the VM had
  ~13 GB available.

### Tests

- Go (`server/internal/cloudbrowser/...`, SQLite and Postgres): SSRF decisions (loopback, private, link-local,
  metadata, CGNAT, IPv6 ULA, mapped, DNS rebinding, mixed answers, SMTP ports) and the proxy end to end; sealing
  (no plain text, another key or user refused, caches/locks/links skipped, path traversal refused); a real Chromium in
  bwrap: start, password and card refusal, the navigation gate, the concurrency limit, two starts at once, idle stop
  that seals, restart with persistent and session cookies, Clear; Orbit side: access rules, the backend choice matrix,
  questions only the owner can answer, Always allow → site list, audit row, Never allow / Orbit refused, Take over,
  Stop, agent sessions refused, the user always from the session.
- Sidecar: the browser call waits 330 s (two questions, a human check, the step).
- E2E (`apps/agent/bench/cloud-browser-e2e.ts`, a test instance with a test page allowed by `--test-allow`): the
  sidecar's real tools with the desktop offline → run question answered by the owner → open, password refused,
  `browser_steps` form → live frames → owner's address bar, Take over (agent refused), click, typing and Enter →
  idle stop after ~135 s → resume with both cookies. All passed.

### E2E setup (test instance)

```bash
# test page on 127.0.0.1:18931 (a form that sets cookies, /sent, /cookies), then the host as a transient unit:
systemd-run --unit=cbt-host -p User=orbit-browser -p Delegate=yes -p MemoryMax=4G /tmp/cbt/orbit cloud-browser-host \
  --socket /tmp/cbt/sock/host.sock --state /tmp/cbt/state --chrome /opt/orbit-browser/chrome-*/chrome-headless-shell \
  --allow-user root --test-allow 127.0.0.1:18931
# Orbit: ORBIT_ENV=development, ORBIT_APP_KEY, ORBIT_AGENT_URL=http://127.0.0.1:1, ORBIT_AGENT_SECRET,
# ORBIT_CLOUD_BROWSER_SOCKET=/tmp/cbt/sock/host.sock; migrate run + seed; serve --origin http://localhost:18930
# (not 127.0.0.1: agents never open Orbit's own site, and the test page is on 127.0.0.1)
ORBIT_AGENT_SECRET=… node apps/agent/bench/cloud-browser-e2e.ts http://127.0.0.1:18930 http://127.0.0.1:18931
```

### Lessons from the build

- systemd's `IPAddressDeny=` is a cgroup BPF filter: it also applies inside the browsers' own network namespaces (same
  cgroup tree), so denying `localhost` cut Chromium off from its in-sandbox forwarder.
- Chromium does not keep session cookies across a restart: the host saves them (and the tabs) with CDP
  `Storage.getCookies` before it closes and puts them back with `Storage.setCookies`.
- Chromium does not always send a title change (`Target.targetInfoChanged`): the host reads the target's info again
  after each load.

### Not done (open)

- `browser_eval`, the network tools and `browser_console` on the cloud browser.
- Downloads are not in a thread's `/work` (the browser host has no path to the agent sandbox, by design).
- Push notification for "Needs you" (today: the live view, a toast on other web pages, the agent's own chat message
  that the tool result asks for). Questions are approval cards since 2026-12-22 (mention push).
- iPhone: the screen ships with the next scheduled iPhone build; not tried on a device yet.
- One Orbit server: the runs' consent, Take over and Stop live in the Orbit process (as the desktop relay).

## Questions as approval cards, live thumbnail (2026-12-22)

David (iPhone build 33): "I can't approve the sites. There is no way to click approve." Cause: the cloud step asked
in memory (`Service.ask`) and showed the question only in the live view (`/cloud-browser`, a full-screen modal on the
iPhone) and as a web toast; no chat card, no push, 100 s deadline. His two tries on 2026-12-22 (07:51 and 07:54 UTC)
were refused after ~105 s each (audit `agent_browser.open` failure, host wellrox.com; Donna had no `browser:run` rule,
so the run's question came first).

Now:
- The cloud step returns the question (`agent.CloudAsk`: run, site, read, change) instead of waiting. `browserCall`
  makes it a normal approval (`Approve`, the Drive table, tool `browser_cloud`, hash of the key `site:<host>`,
  `read:<name>` or `change:<host>`) and answers `approval_required`; the sidecar's browser relay posts the card with
  `askForApproval` and ends the run. The driver's button sends "yes"; the new run calls again; `Approve` grants it
  once and the step passes with `CloudStep.Approved = key`, which also sets the run's consent.
- One card for a new site in a new run (run and site share the key `site:<host>`); a run on an allowed site asks
  kind run with the same key, so "Always allow" on a site card needs no second card for that call.
- Always allow: a site card saves the site in `agent_browser_sites` (`saveApprovalRule`, prefix `browser:site:`); a
  run or routine-change card saves `browser:run:<agent>`; a download card `browser:read:<agent>` (since 2026-12-24).
- Since 2026-12-24 (desktop 0.1.31) the desktop app's questions take the same path: its step answers status `ask`
  with the question, `browserCall` runs one loop for both browsers (`desktopStep(..., approved)`), and the upload
  rule is the same for both (docs/agent-browser.md "Since 0.1.31").
- `Policy.NoMode`: risky_only never skips a browser question. Never ask (per agent) skips them all.
- The installed iPhone build renders the card already (nonce `approve:<id>:always`, body starting with the
  driver's mention): no new iPhone build needed for the fix.
- Live thumbnail: `/api/v1/cloud-browser/live?thumb=1` passes only the newest frame, at most one per 2 s, takes no
  input and holds no control. Web and iPhone show it under the agent's message while the run works and its newest
  step ran on the cloud browser; a tap opens `/cloud-browser`.

## Passwords from the phone (2026-12-22)

David, away from his laptop: he must sign in to sites in the cloud browser from the iPhone. The host's state has
`focus`: the kind of the page's focused field (`focusJS`: text, password, new-password, username, email, tel, url,
number, search, code; never the value), read 150 ms after each tap and after Tab/Enter, cleared when the main frame
loads. The iPhone's typing bar remounts with that kind (`fieldKeyboard`, `@orbit/api/cloudBrowser`):
`secureTextEntry`, `textContentType` password / newPassword / username / oneTimeCode (Password AutoFill),
`autoCorrect` and `spellCheck` off, and opens (autoFocus) when the page has a field. The web shows a typing bar on touch
screens (`pointer: coarse`) while a field has focus (input type password, autocomplete current-password). Typed text
goes `{t: "text"}` over the live socket → Orbit passes it through → host `Input.insertText`; nothing logs it
(tests: `TestLiveViewPassword` real Chromium, `TestLiveTypingIsNotLogged` Orbit side, also the thumbnail socket takes
no input). Agents still never type into password fields and never see their values.
Test instance scripts: /root/ops/cloud-browser-approve (e2e.ts, app.ts for the Expo web preview of the iPhone app).

## No picture on the iPhone (2026-12-22)

David (iPhone build 34, Donna working): the full-screen cloud browser showed the address, the tab count and "Donna is
working", but stayed on "Starting your cloud browser…"; the thumbnail showed nothing either. The socket, the auth and
the network path (`orbit-app.easytomanage.com`) were fine: a bearer client got frames there. Three host/Orbit causes:

- The cast did not follow a new tab: `newTab` (the agent's `browser_open` on a tab with a page, the owner's address bar
  with no tab) and `restoreSession` set `b.active` without `syncCast`, so the cast stayed on the old, still tab. And
  `Page.startScreencast` on a tab whose first page has not committed fails ("Not attached to an active page") and was
  never tried again. Now both call `syncCast`, and every page load of a tab calls it again (cheap when nothing changed).
- The ack throttle let ~33 frames a second through (Chrome keeps two frames in flight; the wait counted from the last
  sent ack): ~86 KB each, ~2.8 MB/s on David's page. Acks now take slots `frameEvery` apart: ≤ ~12 a second.
- The iPhone app turns each frame into an image on its one JS thread: native base64 → `ArrayBuffer` → `btoa` again,
  ~27 ms per 86 KB frame in Hermes (CLI measurement). At ~33 a second that thread never caught up. Orbit's live socket
  now passes a bearer session (the app; the web uses the cookie) only the newest frame, at most 5 a second
  (`appFrameEvery`, `pacer`; the thumbnail uses the same pacer at one per 2 s).

Also: `Manager.Start` right after a stop returned the ended browser ("the browser is closed") until a goroutine removed
it; Start now drops an ended browser itself. Server-only fix: the installed iPhone build gets the frames.
Tests: `TestLiveViewFollowsTheActiveTab` (real Chromium: the agent's new tab, restart + address bar, frame rate),
`TestPacerSendsTheNewestFrameAtMostOncePerInterval`. Test instance scripts: /tmp/cbif/scripts (rate.ts, phone.ts).

## Uploads (2026-12-22)

David (via Donna): upload 45 product photos from Drive to a listing site without the Windows app. `browser_upload`
keeps its name; on the cloud browser it takes a batch:

- **Sources:** `drive` + `file_ids` (or `file_id`), up to 100: each must be a live file the driver may read
  (`Repository.Node` as the driver; another person's or another workspace's file is "Drive item is not available");
  `work` + `work_paths`: the sidecar reads each file with a sandbox run (no symlinks, ≤ 50 MB) and stages it as the
  driver (`POST /api/v1/workspaces/{ws}/agent-tools/browser/files`, multipart, agent sessions only; kept 30 min, at most
  600 MB per driver and 2 GB on the server, used once, then deleted); the call carries the tokens (`staged`).
  `pc` is refused on the cloud. The desktop app still takes one Drive `file_id` (Orbit refuses more or `work`).
- **Checks before anything moves:** ≤ 50 MB per file, ≤ 500 MB per call, no programs or scripts
  (`blockedUploadTypes`: .exe, .msi, .bat, .ps1, .js, .sh, .jar …).
- **Question:** `CloudAsk` kind `upload`, key `upload:<page site>:<digest of the files>`; card "Upload 45 files
  (product-01.jpg, …, and 40 more; 7.4 MiB) to <site>". It is also the run's question (one card), and its yes adds the page's site to the run's sites: the form's send
  then passes the gate (production check 2026-12-22: without it Donna's click on Upload was refused in the new run). Always allow saves
  `browser:upload:<agent>:<site>` (`Approve`'s rule check then grants later batches at once); Never ask skips it; Deny
  closes it (the same call asks again). No page open: refused ("Open the page with the file field first").
- **Copy:** after the yes, `Service.sendUploads` streams each file (Drive: `drive.Service.OpenFile` → bucket GET;
  work: the staged file) to the host, `PUT /v1/browsers/{user}/uploads/{batch}/{index}?name=`, one after the other,
  and the live view's banner says "Copying file i of n". The host keeps `<run>/uploads/<batch>/<index>/<name>`
  (safe name; ≤ 50 MB per file and 500 MB per batch, all batches ≤ 1 GB, a batch lives 1 h; never sealed into the
  profile; gone at stop), which bwrap shows read-only as `/uploads`. The step gets only `ref` and `batch`.
- **Step (host):** `agent.js mark_upload` on the ref; an `<input type=file>` gets `DOM.setFileInputFiles` (one file
  for a field without `multiple`, else refused: one call per file). Any other element (the page's "Add photos"
  button): `Page.setInterceptFileChooserDialog`, a trusted click, `Page.fileChooserOpened` (5 s) → the files on its
  `backendNodeId`; no chooser → refused. Then the step settles like a click (the site's own upload starts).
- **Audit:** `agent_browser.upload` with `files` (the summary), `file_names` (all) and `host`.
- Tests: `TestAgentUploadsIntoFileFields` (real Chromium: 45 files through the page's own fetch, the upload button's
  chooser, a one-file field, a plain button, names that leave the folder, a 50 MB+1 file, uploads not sealed),
  `TestAgentUploadsFilesToTheCloudBrowser` (SQLite + Postgres: card, Deny, Always allow, 45 files in order, the audit
  row, another workspace's file, a program, 101 files, `pc`, staged /work files once and only by agent sessions).
  E2E on a test instance: `/root/ops/cloud-browser-upload` (`env.sh`, `page.ts`, `e2e.ts`: the sidecar's real
  `browser_upload`, Drive on a local versitygw S3, 45 JPEGs byte for byte, Deny, Always allow, a /work file).

## Hidden file fields (2026-12-23)

David (via Donna): on https://etm.nextstepgroup.com/MasterStyleDetails/221 → Images → Fall, `browser_extract` showed
"Upload New Images", but `browser_snapshot({all:true})` had no file field and no ref for the button (Tab skipped it):
the site hides its `<input type=file>` and shows a clickable text without a role. The outline listed only visible
elements of `INTERACTIVE` (no `cursor:pointer` or `onclick` elements), and only the top document. Now (`agent.js`, so
also the desktop's next release):

- **Outline:** clickable elements without a role (`[onclick]`, the outermost `cursor:pointer` element, a label of a
  file field; ≤ 80 characters of text, no real control inside) are `clickable "…" [ref]`; elements whose class or id
  names a drop zone (Dropzone.js `dropzone`/`dz-clickable`, FilePond, Uppy, Fine Uploader, `drop-area`,
  `drag-and-drop` …) are `drop-zone "…" [ref]`. After the outline (never cut), every file field it did not show (hidden,
  in a same-origin frame, in an open shadow root; at most 10) is one line: `file-field "…" [ref] hidden (display:none |
  visibility:hidden | opacity:0 | hidden attribute | 0×0 | inside a hidden part | tiny | off-screen) [in a frame | in a
  shadow root] accepts "image/*" multiple|one file near "<its button's text>" (ref=…)`. This is the diagnostic Donna
  asked for (no separate tool: she already calls `browser_snapshot`, and a new tool would need the desktop too).
- **`browser_upload` (host `putFiles`):** a file-field ref (also hidden, in a frame or a shadow root: the element goes
  to the host as a remote object, `DOM.setFileInputFiles` by `objectId`; Chromium fires `input` and `change`); any
  other ref: a trusted click with `Page.setInterceptFileChooserDialog` (3 s), the files on the chooser's
  `backendNodeId` (also a field the click only made); no chooser: the field behind the ref (`uploadField`: itself,
  its label's, inside it, an ancestor ≤ 3 up with exactly one field, or the page's only field); no field: a drop
  (`agent.js drop`: the host fills a detached holder field, the page gets `dragenter`/`dragover`/`drop` with a
  `DataTransfer` of those files; it counts as a drop zone only when a handler cancels `dragover`).
- **One-file fields:** the batch goes in one file at a time (the chooser is clicked again, or the field set again),
  with a settle and up to 5 s of network quiet after each; the result says so, and that a site that uploads only on
  send keeps only the last file. If the step's time runs out (15 s before the 100 s step deadline) or a later file
  fails, the result names how many did not go in.
- Limits: the drop is a page event (`isTrusted` false); a site that checks it, or a zone inside a closed shadow root or
  a cross-origin frame, is not reached. Clickables inside shadow roots get no ref (only their file fields do).
- Tests: `TestAgentUploadsIntoHiddenFields` (real Chromium: hidden field + `<span>` trigger, the hidden field itself,
  label around an `opacity:0` field, a field made only on the click, a frame, a shadow root, a drop zone without a
  field, 5 files into a one-file field; the outline lines), `TestAgentUploadsIntoFileFields` (a one-file field now
  takes two files one by one).

## Screenshots (2026-12-23)

David (via Donna) on ETM → Images → Winter: `browser_screenshot` showed a white band above the page, then only white
1280×800 pictures after End, while `browser_snapshot` and `browser_inspect` still read the page. Causes (host):

- **Clip in document coordinates.** `capture` sent `Page.captureScreenshot` a clip at `x:0, y:0`; CDP reads a clip
  in document coordinates (Playwright adds the scroll offset for the same reason), so a scrolled page gave the top
  of the document, which Chromium had not painted: white. Now the clip starts at `Page.getLayoutMetrics`
  `cssVisualViewport.pageX/pageY` (`scrolled`). An inner scroll box (the window does not scroll) had no problem.
- **Captures leak into the screencast.** Each capture paints its clip once, and `Page.startScreencast` sends that
  paint as a frame: the live view showed the half-size preview (640×400), element pictures, and, with the old clip,
  white frames. Frames whose `metadata.deviceWidth/Height` is not the whole view now stay in the host.
- **Lost last frame.** Chrome drops the frames it paints while two are not acked, and the acks are paced (≤ 12/s),
  so the end of a scroll could be lost and the live view kept a picture from the middle of it. `trailFrame` sends a
  fresh capture 300 ms after the last frame when none came after it; the next ≤ 2 frames (the capture's own paint)
  get no trail, so a still page gets no frames.

Added: `browser_screenshot` `ref` (cloud browser): `elementBoxJS` scrolls the element into view (`nearest`; also inner
boxes and same-origin frames), the picture is its box + 8 px, cut to the viewport, masked like the full picture. The
desktop app ignores `ref` (whole tab). `share: true` (sidecar): posts the masked JPEG as the agent's chat file
(`uploadAgentFile` + `postMessage`) only in the driver's DM with the agent (`canReadPrivate`), never in a channel or
group DM, and not in a routine's dry run; the model still gets the image. Before, an agent could not attach a browser
picture at all (the image went only to the model; `send_chat_files` takes Drive or /work files).

Tests: `TestScreenshotsShowTheView` (real Chromium, a viewer watching the whole time: long page + End, hover, an
element, an inner scroll box under a fixed header, a sticky header, a lazy picture; colors at known points, the
picture equals the newest live frame, every live frame is the whole view, a still page gets ≤ 1 frame in 2 s);
`browser.test.ts` (share in a DM, not in a channel / group DM / dry run; `ref` reaches Orbit). Open: the owner's
wheel over an inner scroll box sometimes does not scroll it in headless Chromium (wheel events reach the page; seen
in ~1 of 6 test runs), not yet looked into.

Live since 75f4e1e (2026-12-23 15:20 UTC, setup.sh rerun). Production check as David (temp session, his DM with
Donna, public site only, `/root/ops/cloud-browser-screenshot/prod`): Donna opened the-internet.herokuapp.com/large,
pressed End and shared the bottom of the page (1280×800, the table's last rows and the footer), then shared the
checkboxes of /checkboxes by ref (984×74). Pictures: `/root/ops/demos/cloud-screenshot/`.

## The agent's own tab (2026-12-24)

David: "When an agent is using the browser I want to also be able to use the browser on a different tab, or have it in
the background." The host had one `active` tab for the owner's live view and the agent's steps, and Orbit dropped all
owner input while an agent worked. Now (host `browser.go` / `agent.go`, Orbit `routes.go`):

- `Browser.agentTab` is separate from `active` (the owner's tab). `tab.agent` marks the agent's tabs (its new tabs and
  their popups; a `browser_tabs` switch adopts a tab, never the one the owner looks at while watching). Steps, settle,
  the human-check probe, dialogs and the navigation gate (`Fetch`) act on agent tabs only: the owner browses any site
  in their own tabs during a step. `followAgentLocked`: the live view moves to the agent's tab only when the owner has
  no page in front (none, empty, or an agent tab). Saved sessions keep which tabs were the agent's.
- State `tabs[].agent`: the agent's current tab. Orbit reads it from the host's state messages: owner input passes
  unless the tab in front is the agent's (`OwnerInputPasses`; tab actions always pass). Web and iPhone block input only
  there (`agentHoldsFront`), mark the tab (avatar on web, "<name>'s tab" on iPhone), add **Watch**, and Take over also
  switches to the agent's tab (`takeOverInputs`). `control.agent.agent_id` gives the avatar.
- The thumbnail socket (`?thumb=1` → host `?view=agent`) shows the agent's tab: the cast's frames when the cast is
  that tab, else a capture of it every 2 s (`watchAgentTab`); with only thumbnails watching, the cast is the agent's tab.
- Tests: `TestAgentWorksInItsOwnTab` (real Chromium), `TestOwnerInputWaitsOnlyOnTheAgentsTab`, the silent-desktop
  fallback in `TestAgentStepsOnTheCloudBrowser`; e2e `/root/ops/agent-browser-background-tab` (e2e.ts).
