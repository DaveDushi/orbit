# Orbit desktop: the Orbit web UI in a native window

The app shows the team's real Orbit web UI (the server's own pages) in a system web view, and adds what a
browser tab cannot do well: a tray icon, OS notifications, an unread badge on the taskbar or Dock icon,
downloads to the Downloads folder, links to other sites in its own browser panel (or the default browser), and
"Start with Windows".
Windows is the main target, macOS second. Design history: `/root/orbit-designs/desktop-rune.md` (native
Rune, then GPUI chat screens until 2026-11-09; both are gone, see git history before this change).

This is its own Cargo workspace, excluded from the root one: it has its own `rust-toolchain.toml` (1.99.1;
Orbit pins 1.97.1), `Cargo.lock` and `target/`.

| Crate | What |
|---|---|
| `orbit-desktop` | The app. `shell.rs`: the main window (tao + wry), tray (`tray-icon`), notifications (`notify-rust`), badge, downloads. `instance.rs`: one app per person. `app_id.rs`: the Windows AppUserModelID. `build.rs`: the icon in `Orbit.exe`. `bridge.rs` + `assets/bridge.js`: the script the web view runs on the server's pages and the messages it sends. `route.rs`: links and download names. `browser.rs` + `panel.rs` + `assets/browser.html`: the Orbit browser panel (0.1.12). `agent.rs` + `agent_run.rs` + `control.rs` + `assets/agent.js`: agents use the Orbit browser (0.1.13). `settings.rs`: server, autostart flag, window place. `autostart.rs`: the OS entries. `signin.rs` + `check.rs`: the gateway sign-in window and `--check-gateway`. |
| `orbit-client` | The `/api/v1` types `--check-gateway` reads, the blocking HTTP client and sockets, the gateway rules, the hand-off of gateway cookies (`cookies.rs`), the update check (`update.rs`) and the contract test of the sign-in routes against `packages/api/src/generated/openapi.json`. The app uses `update.rs` and the server address rules; `--check-gateway` uses the rest. |

## How it works

- **Server.** The first start shows a small start page that asks for the server (`orbit.example.com`;
  `http://` only for this computer); the release build fills in the workflow's `server` input
  (`ORBIT_DEFAULT_SERVER`). Change server… (tray or account menu) shows it again, with Cancel.
- **Connect page** (`assets/connect.html`, 0.1.8). An `https://` server loads through a local page that first
  checks that the server answers (`fetch`, `no-cors`: any answer counts, also the gateway's redirect), then
  loads it. Without an answer (autostart at sign-in before the network is up, a wrong address) it says
  "Cannot reach <host>", tries again after 2, 4 … 30 s and on the `online` event, and has Try again and Change
  server. Before, the web view's error page stayed and never tried again. `http://` (loopback) servers load at
  once: a page without an origin may not reach a loopback address. The choice is in
  `<config dir>/orbit-desktop/settings.json` (with the autostart flag and the window place; no secrets).
- **Sign-in.** The window loads the server. With an exe.dev gateway in front, the gateway's sign-in shows in
  the window, then Orbit's own sign-in page, like in a browser. The web view keeps its cookies in one profile
  per server (`<data dir>/orbit-desktop/gateway/<host>`, the same one the `--gateway-signin` window uses), so
  the person stays signed in after a restart. Nothing goes to the OS keychain: the web view's profile is the
  only copy (WebView2 encrypts its cookies with DPAPI; WebKit keeps them in its own store).
- **Bridge (no Orbit change needed).** `assets/bridge.js` runs before the page's scripts, on the server's own
  pages only (not on the gateway's `/__exe.dev/` pages, not in frames), and posts JSON through `window.ipc`.
  The app reads only the shapes in `bridge.rs`, clipped, and only from the server's pages.
  - Notifications: `Notification` and `ServiceWorkerRegistration.showNotification` become OS notifications;
    the permission reads "granted". Orbit's live socket already sends its `notify` signal to every open tab,
    and the web app shows it when its window is not in front (`apps/web/src/features/realtime/notify.ts`).
    So the app notifies for what the person's Orbit notification settings allow (DMs, mentions, threads),
    while it runs, also hidden in the tray. A click brings the window up and opens the message, the way the
    web app's own click does (the notice's id goes back to the bridge, which runs the page's click handler).
    Windows: the toast's sender is "Orbit" when the installer's Start-menu shortcut is there (it carries the
    AppUserModelID `Wellrox.Orbit`, which the app also sets on its process, `app_id.rs`); from the zip it is
    "Windows PowerShell" (a toast with an ID no shortcut carries does not show at all). The click works while
    the toast is up; a click on it later in the notification center starts `Orbit.exe` through the
    shortcut, which shows the running window (one instance) but does not open the message.
  - Unread badge: `navigator.setAppBadge` (the Badging API). The web app calls it with the same count as its
    favicon dot (`apps/web/src/lib/favicon.ts`, ships with the next web deploy). Until a server has that, the
    badge counts the notifications that came while the window was not in front, until it comes to the front.
    Windows: an overlay on the taskbar button, a red circle with the number (1 to 9, then 9+; a small red dot for
    `setAppBadge()` without a number), drawn at 16 px × the display scale (`src/overlay.rs`); macOS: the Dock
    badge; Linux: the Unity launcher count where there is one. The tray icon gets a red dot and its tooltip says the count.
  - Links: a click on a link to another site opens in the **Orbit browser** panel (0.1.12, below; until 0.1.23 a
    setting could send them to the default browser instead); `target="_blank"` and `window.open` too (`route.rs`). `mailto:` and `tel:` go to their OS apps; `javascript:`, `file:` and others do nothing.
    A blank popup (`window.open('about:blank')`) is the exception: it opens as the web view's own window, in the
    same profile, because the web app loads an embedded app's sign-in in it ("Sign in to app"), and the app in
    the frame reads that sign-in's cookies from this web view, not from the browser (until 0.1.2 it was refused,
    and the web app said the sign-in window was blocked).
  - Update check: the page reads `/downloads/desktop/latest.json` with its own gateway cookies (at the start,
    every 6 hours, and on Check for updates); when that version is newer, a notification, a banner at the
    bottom right of the page (the bridge draws it in a shadow root, so it needs no web deploy; × hides it until
    the app quits) and the menus say so. Windows (0.1.8): "Restart to update" loads the installer URL (only on
    the server's own origin) in the web view, so its gateway cookies apply; the download goes to the temp
    folder, then the app runs it with `/SILENT /SUPPRESSMSGBOXES /NORESTART /relaunch=1` and quits; the
    installer's `[Run]` entry with `Check: Relaunch` starts Orbit again. macOS and Linux open the download in
    the browser. A Check for updates without an update says "up to date" (or "cannot check").
  - App state and menu (0.1.8): the bridge posts `ready`; the app answers with `__orbitDesktop.setState(…)`
    (version, OS, autostart and its label, update, updating, install) and the `orbit-desktop` window event.
    The web app's account menu → Desktop app (`apps/web/src/lib/desktopApp.ts`) shows the tray's items and
    sends `{kind:"action", name}` (`autostart`, `update`, `check`, `server`, `diagnostics`, `quit`): Windows 11
    hides new tray icons behind the ^, so the tray must not be the only place. The app's own pages may send
    only `server` and `home`. It works only on the saved server's own
    pages: `orbit.wellrox.com` redirects to `orbit.easytomanage.com` since 2026-11-12, so 0.1.4 loads that saved
    server as the new one (`settings.rs` `MOVED`); before, those apps saw no update, notification or badge.
- **Orbit browser** (0.1.12, `src/panel.rs`, rules in `src/browser.rs`). Links to other sites open in a panel in the
  right half of the main window (the whole window below 760 logical px): tabs (at most 12; then a link loads in the
  front tab), back, forward, reload, an address bar (an address, a host name, or a DuckDuckGo search), "Open in your
  default browser" (closes the panel) and close (Esc; the tabs stay for the next link). Keys in the toolbar: Ctrl+L,
  Ctrl+T, F5, Alt+Left/Right. Since 0.1.23 links always open here: the switch "Open links in Orbit browser"
  (`links_outside` in `settings.json`) is gone, and the state field `links` stays `true` for older web apps.
  The pages are strangers to Orbit: their own web view profile
  (`<data dir>/orbit-desktop/browser`, own cookies and sign-ins, never Orbit's session), no bridge script, no IPC
  handler (Windows: web messages and host objects off), only `http(s)`, `about:`, `blob:` and `data:` pages (no `file:`,
  no custom scheme; `mailto:`/`tel:` go to the OS), a new window becomes a tab and a blank popup is refused (a
  sign-in that needs its opener: use "Open in your default browser"). Downloads go to the Downloads folder after a
  Yes/No question (Windows; macOS and Linux save without one). Windows and macOS shrink Orbit's page to the left half;
  on Linux Orbit's page is packed in a GTK box and cannot move, so the panel covers its right half. No remote
  debugging port: agent control (below) uses the in-process DevTools protocol of the agent's own tab (`src/control.rs`,
  `ICoreWebView2::CallDevToolsProtocolMethod`), relayed through the Orbit page's own live socket; a CDP port has no
  authentication and would give any local process the whole profile.
- **Agents use the Orbit browser** (0.1.13, `src/agent.rs` rules, `src/agent_run.rs` runner, `assets/agent.js` page
  script; whole path in `docs/agent-browser.md`). The Orbit page announces the desktop to the server every 30 s and
  relays the server's commands to the app and the results back (`bridge.js`); until 0.1.23 a switch "Let Orbit agents
  use this browser" (off by default) gated this, now the person's yes per task and site does. The app asks in the panel's pink agent bar: each run ("Allow for this task"),
  each new site ("Allow once", "Always allow", "Deny"); it refuses password and payment fields, local networks without an
  "Always allow", Orbit's own host, and a click that leads to a site the run may not use. The agent's tab is marked
  "· agent"; the bar shows the step, Take control (commands refused until Give back) and Stop. After each step a small
  JPEG of the tab goes with the result: the chat shows it under the agent's message. Windows: trusted clicks and text and
  the pictures through the tab's in-process DevTools protocol (`src/control.rs`); Linux: the page script clicks and types
  and WebKitGTK takes the picture; macOS: no picture.
- **A compact outline** (0.1.29, `assets/agent.js` `snapshot`): refs stay with their element while it is on the page,
  short text lines, regions with refs (`browser_extract` reads one: `Tool::Extract(Some(ref))`), long lists cut at 20
  items (`all: true` lists them: `Tool::Snapshot { all }`), the same link once, a 20,000-character cap. The sidecar
  returns it after each action and runs `browser_steps` (`docs/agent-browser.md`, "Since 0.1.29").
- **Apps and bookmarks** (0.1.14, `docs/apps.md`). The web app's Apps (workspace apps and the person's own bookmarks)
  open in the browser panel (`openApp` from the bridge): one tab per app (`Panel::open_app`, by the web app's key; the
  tab keeps the app's name), the panel covering the window (⤢/⤡ in the toolbar switches, `browser::layout` `wide`).
  "Sign in with Orbit" in a panel tab (`browser::app_sign_in`: `<server>/oauth/authorize?…client_id=orbit-app-…`) is
  handed to the Orbit page (`__orbitDesktop.signIn` → `POST /api/v1/apps/sign-in` with the page's session → `signedIn`
  with the app's callback), because the panel's profile has no Orbit session; when that fails, the tab goes to
  Orbit's own sign-in once.
- **Passwords and the hidden panel** (0.1.15, `docs/agent-browser.md`): the panel's tabs save and fill passwords
  (WebView2's password autosave and autofill, Windows, `panel::password_saving`; until 0.1.23 a switch "Save passwords
  in Orbit browser", `passwords_off` in `settings.json`, could turn it off); the agent's tab only under Take control. "Clear saved
  passwords" clears them from the panel's profile (`ClearBrowsingData`). Before each picture `assets/agent.js` masks
  password and payment fields (`mask`/`unmask`). The panel hides without stopping an agent (✕, Esc, Ctrl+Shift+B,
  the chat chip's Hide browser: `Panel::user_hidden`); the bridge shows a pulsing "still working" note meanwhile
  (state `panelOpen`, `agentWorking`). An error page reports the address that failed (`agent::load_failed`).
- **View modes** (0.1.16): the panel toolbar has **Full screen** (the browser covers the window, Orbit behind it;
  Esc or the side-panel button goes back; Ctrl+Shift+F on the Orbit page or in the toolbar switches) and **Side
  panel** (the right half), the active one highlighted, plus ✕ **Hide** (Ctrl+Shift+B; an agent goes on). The tabs and
  the agent bar show in both modes. The last mode is kept in `settings.json` (`browser_full`) and used each time the
  panel opens (`Panel::reveal`); until the person chooses, links open in the side panel and apps in full screen.
  No bottom panel; no draggable divider (the toolbar and the page are separate web views).
- **Voice input** (the mic in the chat composer). Windows: WebView2's `webkitSpeechRecognition` does not work in the
  app. Up to 0.1.4 it failed with `network` (runtime 153+ sends speech to a service that answers 403,
  [WebView2Feedback#5724](https://github.com/MicrosoftEdge/WebView2Feedback/issues/5724); 0.1.5 turned that off with
  `signin::WEBVIEW2_ARGS`). On a Windows 11 PC with 0.1.6 it still gave `not-allowed` without any WebView2
  permission request and without opening the microphone. 0.1.7/0.1.8 used Windows' own dictation
  (`Windows.Media.SpeechRecognition`), which needs Settings → Privacy & security → Speech → "Online speech
  recognition" (`0x80045509` without it). Since 0.1.9 the bridge script replaces the page's
  `SpeechRecognition`/`webkitSpeechRecognition` with a class that runs in the app (`src/speech.rs`): start records
  the default microphone (cpal, WASAPI) and loads the model; while it records, a second thread transcribes parts of
  about 5 s (cut at the quietest moment of their last 2 s) with whisper.cpp (`whisper-rs`) on the computer, and each
  part's text goes into the field at once, so after stop only the last part is left. No cloud, no key, no Windows
  setting. 0.1.9 took several seconds after stop: whisper.cpp always encoded a whole 30 s window, and with timestamps
  it kept decoding that window's empty rest when the speech went on to the end (a 10 s clip: 15-20 s on the build VM).
  0.1.10 sets the encoder's context to the part's length (`speech::audio_ctx`), turns off timestamps and the
  temperature fallback, limits the tokens per part, prompts each part with the text before it, and keeps the loaded
  model for the app's run: on the build VM (4 shared cores) a 10 s clip takes 0.7 s, the last part after stop
  0.4-0.9 s. The page gets the microphone's peak `level` 10 times a second (the web app's meter) and `progress`. The model is Whisper
  base, multilingual, 5-bit (`ggml-base-q5_1.bin`, 59.7 MB), downloaded at the first use from a pinned Hugging Face
  commit into `<local app data>/orbit-desktop/models/`, checked against its SHA-256 (`speech::MODEL`); it records
  meanwhile, and the web app shows the download's percent beside the mic (a web app before 0.1.10 that does not
  listen to `onprogress` gets the bridge's own small status). The page's language picks
  Whisper's (`en-US` → `en`). `.cargo/config.toml` builds ggml for AVX2 (not the CI runner's CPU) and links the C
  runtime statically (no Visual C++ Redistributable). Every step (recording device and rate, download, model load
  time, each part's transcribe time, the time from stop to the text, errors, never the words) goes to the
  diagnostics log. 0.1.27 (huddle notes, `.ai/huddle-notes.md`): the audio of a part is dropped once the part goes to
  the transcriber, so a dictation can run for a whole huddle (before: 5 minutes in all; now 5 minutes not yet
  transcribed); each `final` has the part's `start` and `end` (Unix ms), given to the page as `orbitStart`/`orbitEnd`
  on the result, and the recognizer class says `orbitHuddle = true`: the web app then sends only the text of the
  person's own microphone to Orbit (`features/huddles/notesDesktop.ts`). The app still saves "allow" for the
  microphone of the server's origin in WebView2 (`src/microphone.rs`), for `getUserMedia`. When the recognizer says
  `not-allowed`, the web app checks the microphone itself (`getUserMedia`) and tries once more, and the toast names
  the cause, the error text and the app version (`__orbitDesktop.app`). macOS: WKWebView uses Apple's speech
  recognition and needs `NSMicrophoneUsageDescription` and `NSSpeechRecognitionUsageDescription` in
  `packaging/macos/Info.plist`; wry grants the media capture, macOS asks. Linux (WebKitGTK) has no recognizer: the
  mic shows "not available".
- **Huddles** (0.1.25, `.ai/huddles.md`): a huddle's microphone and camera use `getUserMedia`, its screen share
  `getDisplayMedia`. Windows: `src/microphone.rs` saves "allow" for the microphone and the camera of the server's
  origin and answers its pages' requests; the screen share shows WebView2's own picker. macOS: wry grants microphone
  and camera, macOS asks once (`NSMicrophoneUsageDescription`, `NSCameraUsageDescription` in
  `packaging/macos/Info.plist`: without the camera text macOS stops the app, so the web app offers the camera only from
  0.1.25); WKWebView refuses `getDisplayMedia` when the app answers capture requests, so the web app says "use a
  browser" for a screen share.
- **Diagnostics log** (tray or account menu → "Open diagnostics log", `<local app data>/orbit-desktop/diagnostics.log`, 64 KB max):
  start lines (version, server), the WebView2 runtime version, the saved microphone permission, every WebView2
  permission request (kind, page, answer), the page's voice input errors (`__orbitDesktop.log`), every menu action,
  the update steps, the connect page's failures, the first close to the tray and refused `file:` pages. No message text
  and no cookies. The update check runs at the start and every 6 hours (before 0.1.6: at the start only).
  0.1.26: above 64 KB the log moves to `diagnostics.old.log` (it was deleted before). A panic on any thread writes
  `PANIC on thread … at <file:line>: <message>` and a backtrace line before the app ends (`diagnostics::log_panics`;
  a panic in a window or WebView2 callback ends the whole process). The run marker `<local app data>/orbit-desktop/running`
  is removed by a quit, an update or a restart; when the next start finds it, it logs "last run ended unexpectedly"
  (a crash in native code, a kill, or Windows shutting down). The web app's error screens log
  `page: page error: <error> in <components>` (`ErrorBoundary`).
- **Downloads.** Every download goes to the Downloads folder (the home folder when there is none), with
  " (2)", " (3)" … when the name is taken; a notification says where, and a click on it shows the file
  (Explorer `/select`, Finder `open -R`, the folder on Linux). No save dialog.
- **Navigation.** The web view refuses `file:` pages: a file dropped outside a drop zone used to replace the
  Orbit page with the file. Ctrl + / Ctrl − / Ctrl 0 and Ctrl + wheel zoom (Windows; `with_hotkeys_zoom`).
- **One instance.** The first start locks `<data dir>/orbit-desktop/instance.lock` and listens on a loopback
  port (in `instance.port`). A later start sends `show` there and ends: the running window comes to the
  front, with no second window or tray icon. A later `--hidden` start (autostart) just ends. Change server
  frees the lock before it starts the app again.
- **A WebView2 process left from an earlier start** (Windows, 0.1.11, `src/stale.rs`). When Orbit ended while its
  page hung, its `msedgewebview2.exe` could stay and hold the profile, and the next start hung (2026-12-09). The
  first start asks Restart Manager which process holds `<profile>\EBWebView\lockfile` (only the profile's own
  browser process does), gives it 3 s to end by itself, then ends it if it is `msedgewebview2.exe`. When that fails,
  a message names the WebView2 processes to end in Task Manager, and the app ends instead of hanging.
- **A page that stops responding** (Windows, 0.1.11, `src/recover.rs`). On WebView2's `ProcessFailed` "render process
  unresponsive" (it comes when the person tries to use the hung page), the app ends the renderer processes of its own
  WebView2 environment (a reload alone stays in the hung renderer) and reloads the page when the renderer is gone; a
  renderer that ends by itself (out of memory) is reloaded too. At most 3 recoveries in 10 minutes. Each step is in
  the diagnostics log.
  0.1.26: every other `ProcessFailed` goes to the log with its kind's name, reason, exit code and process description
  (a huddle's audio service is a utility process). When WebView2's browser process ends, the web view is dead: the
  app starts again (not in its first minute, so a failure at each start cannot loop).
- **Huddle mini window** (0.1.28, `src/mini.rs`; 0.1.26 and 0.1.27 had a names-only page, `assets/mini.html`). While
  the Orbit page is in a huddle and the main window is minimized, hidden or not the foreground window (checked every
  400 ms during a huddle), an always-on-top window without a title bar or taskbar button shows the app's huddle window
  at a small size: the speaker's camera or a shared screen (else their avatar), the person's own camera in a corner,
  and Mute, Camera, Stop sharing, Back to Orbit (also a double click) and Leave. The Orbit page draws it: the app makes the window (hidden)
  and dispatches `orbit-huddle-mini` (`open`) in the page; the page calls `window.open("about:blank#orbit-huddle-mini")`
  and the main web view's new-window handler builds this window's web view in the opener's environment and returns it
  (`NewWindowResponse::Create`, WebView2 `SetNewWindow`). So the popup is a same-origin window of the page and plays
  the call's own tracks (`apps/web/src/features/huddles/HuddleMini.tsx`). The page says `__orbitDesktop.huddleMini('ready')`
  once it drew, then the window shows without taking the focus (`SW_SHOWNOACTIVATE`); `drag` and `resize` (an edge)
  start the OS move and resize loops (`drag_window`, `drag_resize_window`); `show` is Back to Orbit. Windows: DWM's
  rounded corners (Windows 11) and a shadow, a subclass keeps the picture at 16:9 (`height_for`: the page's header and buttons add 84 px) between 240 and
  640 logical pixels wide
  (`WM_SIZING`) and snaps the window to the work area's edges after a move (`WM_EXITSIZEMOVE`). The window goes away
  (`close` to the page) when the main window is in front again, the huddle ends or the page reloads; Alt+F4 hides it
  until the main window was in front once more. Its place (`huddle_window`) and width (`huddle_window_width`) are
  saved; the first place is the bottom right corner. The page still reports `__orbitDesktop.huddle(state)`: the app
  needs it to know that a huddle runs. Linux builds it too (WebKitGTK `with_related_view`); macOS has none yet.
- **Window and tray.** Closing the window hides it to the tray (the first time, a notification says that Orbit
  still runs; `close_hint_shown` in the settings); Quit Orbit (tray or account menu) ends the app. macOS: ⌘W
  closes, ⌘M minimizes (Window menu). A left click on
  the tray icon (Windows) or Open Orbit shows the window. The window's place, size and maximized state are
  saved on close and quit (a minimized or maximized window saves its last normal place, not Windows'
  -32000, -32000), and come back at the next start if they still fit on a monitor.
- **Start with Windows** (macOS: Open at login; Linux: Start at login): a check item in the tray menu, off
  by default. On, it writes `HKCU\Software\Microsoft\Windows\CurrentVersion\Run\Orbit` (macOS:
  `~/Library/LaunchAgents/com.wellrox.orbit.plist`; Linux: `~/.config/autostart/orbit-desktop.desktop`)
  with `--hidden`, so the app starts in the tray. Each start writes it again while on (a moved app still starts).

## Commands

On the shared VM, run every build through `orbit-build` (see the root `AGENTS.md`), debug only. Linux needs
`libwebkit2gtk-4.1-dev` and `pkg-config` to build, and `libayatana-appindicator3-1` (or `libappindicator3-1`)
at run time for the tray. Windows needs the WebView2 runtime (Windows 10 and 11 have it).

```bash
cd apps/desktop
CARGO_INCREMENTAL=0 orbit-build cargo test --workspace     # bridge, routes, settings, autostart, gateway, contract
CARGO_INCREMENTAL=0 orbit-build cargo build -p orbit-desktop
target/debug/orbit-desktop                                  # the app (start page the first time)
target/debug/orbit-desktop --hidden                         # in the tray only
target/debug/orbit-desktop --check-gateway https://orbit.wellrox.com   # risk 4b, needs a person (below)
python3 -I scripts/fake-gateway.py PORT PASSWORD_FILE [forward|strip|reject|keepcookie|nogateway]  # local E2E server
scripts/check-gateway-smoke.sh target/debug/orbit-desktop   # --check-gateway end to end on the fake server
```

**Local check under Xvfb (2026-11-09, Linux only).** A private Orbit (`/usr/local/bin/orbit seed` + `serve`
on a fresh SQLite file in `/tmp`, port 18990, seed users only), Xvfb, `dbus-launch`, `stalonetray` (tray
host), `dunst` (notifications), `xdotool`: sign-in in the window, chat, tray menu, autostart on (entry
written), a DM from the second seed user → OS notification and a red dot on the tray icon, notification click →
the DM opens in the window, external link → `xdg-open`, two audit-log CSV exports → `orbit-audit.csv` and
`orbit-audit (2).csv`, window moved → Quit → same place at the next start, start page refuses `http://` to
another host, `--hidden` shows no window.

## Packaging (`.github/workflows/desktop.yml`)

Run by hand (Actions → Desktop → Run workflow) or push a tag `desktop-v<version>`. Jobs: Linux tests and the
`--check-gateway` smoke run; Windows release build (GUI program, no console, the Orbit icon from
`packaging/windows/orbit.ico` embedded by `build.rs`) → `Orbit.exe` in `Orbit-<version>-windows-x64.zip` and
in the installer `Orbit-<version>-windows-x64-setup.exe` (Inno Setup 6, `packaging/windows/orbit.iss`: per
user, no admin, `%LOCALAPPDATA%\Programs\Orbit`, Start-menu shortcut, optional desktop shortcut, uninstaller;
the job installs it silently, checks the files and shortcut, and uninstalls; all unsigned); macOS (`macos-14`, arm64, parked: only with the
`macos` input of a run by hand) release build → `Orbit.app` (ad-hoc
signed, `codesign -s -`) in `Orbit-<version>-macos-arm64.dmg`. Both packages run `--version` and
`scripts/check-gateway-smoke.sh` (the packaged `--check-gateway` against the fake server). The `manifest`
job writes `latest.json` (version, URLs under `<server>/downloads/desktop/`, sha256; `windows` is the
installer, `windows_zip` the zip; the macOS fields only when that job ran). It needs only the Windows job.
Publish with `deploy/desktop-downloads.sh [<run id>]` on the server: it checks the sha256 values and copies the
files to `/srv/orbit-downloads/desktop/`, which nginx serves as `/downloads/desktop/` (the nginx block is in the
script). The folder is outside the deploy, so deploys keep it. The icons come from `apps/web/public/logo.svg`
through `scripts/logo-icons.sh`.

- **Windows SmartScreen:** the exe is not signed, so on the first start Windows says "Windows protected your
  PC". Click **More info**, then **Run anyway**. Only a code-signing certificate removes this warning.
  `--check-gateway` in the package: `start /wait Orbit.exe --check-gateway https://orbit.wellrox.com` in a
  Command Prompt.
- macOS: first open needs right-click → Open (no notarization). `--check-gateway` in the package:
  `/Applications/Orbit.app/Contents/MacOS/orbit-desktop --check-gateway https://orbit.wellrox.com`.

## Open items

- **Tested on Linux only** (WebKitGTK under Xvfb). Windows and macOS build in CI (the Windows code also
  builds here with `--target x86_64-pc-windows-gnu`), but nobody has run the window, tray, toasts and their
  click, the AppUserModelID, the overlay badge, the Dock badge, the installer, autostart or WebView2
  downloads on a real machine.
- **macOS notification click**: the app waits for it the same way (notify-rust's synchronous
  `NSUserNotification` send, one waiting thread per notification until it is clicked or closed). Not tried
  on a Mac.
- **Windows: a toast clicked in the notification center** after it left the screen shows the window but does
  not open the message (no COM activator).
- **Gateway cookie lifetime**: when the exe.dev cookie expires, the gateway's sign-in shows in the window again.

## The gateway sign-in window and `--check-gateway`

`--check-gateway` signs in natively (bearer session) to answer risk 4b. When the server answers `307` to
`/__exe.dev/login` it runs `orbit-desktop --gateway-signin <server>`: a tao + wry window that loads the probe,
shows the gateway's sign-in, and when a page of the server's own origin finishes loading, writes the server's
cookies (`cookies_for_url`) as one JSON line to its stdout pipe (`orbit_client::cookies`, refuses a terminal).
Then Orbit's own sign-in: `POST /api/v1/auth/login` (+ `/login/two-factor`) without `Origin`, the token from
the body, `Authorization: Bearer` on every request and socket upgrade; secrets are `Secret`s (redacted
`Debug`/`Display`) and never go in a URL or a log. Sockets: `orbit-client/src/socket.rs` (one thread per
socket, blocking `tungstenite` with rustls/ring, backoff 1 … 30 s plus jitter, close `4401`/`4403` stop).

### Risk 4b: does the gateway pass `Authorization: Bearer` (and leave Orbit's origin rule alone)?

Not yet answered on production: it needs a person to sign in to exe.dev and to Orbit (no saved credentials).
Run on a computer with a display (macOS: `cargo build -p orbit-desktop` in `apps/desktop`):

```bash
target/debug/orbit-desktop --check-gateway https://orbit.wellrox.com
```

It probes, opens the sign-in window, then asks for the Orbit email, password (hidden) and 2FA code in the
terminal. GETs only, plus one sign-in and one sign-out; it prints no secret and revokes its session at the end
(by bearer, or with Orbit's session cookie and `Origin` when the bearer does not reach Orbit).

| Verdict | Meaning |
|---|---|
| `FORWARDED` | Orbit got the bearer on HTTP, `/live` and `/events`. The M1 design works as is. |
| `STRIPPED` | The proxy removed `Authorization`. |
| `REJECTED` | The proxy answered `401` itself: it reads `Authorization` as its own token even with valid cookies. |
| `COOKIE FORWARDED` | Sign-in got `403 origin_forbidden`: the proxy passes its own cookie to Orbit, and Orbit refuses a request without `Origin` that has any cookie (`server/internal/httpx/platform.go`). |

Options if it is not `FORWARDED` (none changes the server in M1; the user decides):
1. **Browser mode, no server change** (the web-view app since 2026-11-09 is this by nature: a browser on the server's own origin): send `Origin: <server>` and use Orbit's own session cookie
   (`__Host-orbit_session`, taken from the sign-in's `Set-Cookie`) instead of the bearer. Orbit accepts it as
   a browser session from its own origin; it fixes all three failures if the proxy forwards cookies.
2. **Small server change:** read the native session from a second header the proxy leaves alone (for example
   `X-Orbit-Session`), and let a request without `Origin` carry cookies when it has that header.
3. **Gateway:** ask exe.dev to forward `Authorization` / strip its cookie for this VM (not in our control).

**Not done in M1:** gateway cookie refresh from `Set-Cookie` (when the cookies expire the app opens the window
again); typing and presence frames; tested on Linux only (macOS and Windows build in CI).

## M0 findings (2026-11-08)

**Gateway (exe.dev proxy), seen on `orbit.wellrox.com` with GETs only:**
- No token: `307` to `/__exe.dev/login?exedev_host=…&redirect=…`, for HTTP and for WebSocket upgrades.
- Invalid or expired token in `X-Exedev-Authorization`: `401`, `text/plain` "invalid or missing authentication
  (trace …)", `WWW-Authenticate: Bearer, Basic`, for HTTP and upgrades. Orbit's own `401` is
  `application/problem+json` without `WWW-Authenticate`, so `gateway::classify` tells them apart.
- **The proxy also reads `Authorization: Bearer` as an exe.dev token** (its deprecated form, per
  https://exe.dev/docs/https-tokens-for-vms.md): Orbit's session header alone gets the proxy's `401`. Not yet known:
  whether, with a valid `X-Exedev-Authorization`, the proxy forwards `Authorization` to Orbit. `scripts/gateway-probe.sh`
  answers it (step 4: Orbit answers `403 origin_forbidden` when it did not get the header). If it strips it, Orbit
  needs another way to take the native session (M1 decision).
- Token lifetime (https://exe.dev/docs/https-api.md): the signed payload has optional `exp`/`nbf`; without `exp` the
  token never expires. `ssh exe.dev ssh-key generate-api-key --vm=<vm> --exp=30d` sets one. Revoke by removing the
  signing ssh key from exe.dev. No replay protection. An expired token gets the same `401` as a bad one.

**Notifications (macOS, ad-hoc signed):** macOS posts notifications only from a bundle (a bundle id and a `.app`
path) and asks permission on the first post. Reports say an ad-hoc-signed bundle (what the workflow makes) can get
permission; a bare binary cannot. Not tested on a Mac yet.
