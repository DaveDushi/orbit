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
  masked fields in every picture, an audit row per step. Questions show in the live view and under the agent's
  message; an unanswered question refuses the step after 100 s (the desktop does the same).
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

Not on the cloud in this version (the tool says so): `browser_upload`, `browser_eval`, `browser_network_requests`,
`browser_network_response`. Downloads land in the person's encrypted cloud profile (not in a thread's `/work`: the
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
