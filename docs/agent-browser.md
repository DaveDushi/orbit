# Agents use the driver's Orbit browser

Orbit's agents (the default agent and custom agents with the Browser tools ticked) can use the browser panel of the
person's Orbit desktop app (0.1.13 or newer). The agent runs on the server; the browser runs on the person's PC with
the person's own sign-ins. Design and T3 Code study: `/root/ops/desktop-browser/agent-control-design.md`,
`/root/ops/desktop-browser/t3-study.md`.

**Cloud browser (2026-12-20):** when the driver's desktop app is closed (or they chose "Cloud browser only"), Orbit
runs the same tools on the driver's cloud browser on the server, with the same questions, site lists and refusals:
[`docs/cloud-browser.md`](cloud-browser.md).

## Path of a step

```
Pi (apps/agent/src/browser.ts)   POST /api/v1/workspaces/{id}/agent-tools/browser   (agent session of the run's driver)
  → server (server/internal/agent/browser.go): checks the tool and arguments, the run, the driver's open desktop
  → live signal "agent_browser" {type: command} to the driver's own tabs only (SignalUser)
  → the Orbit page in the desktop app (live socket → window event → assets/bridge.js) → the app (src/agent_run.rs)
  → the app asks where needed, runs the step in its agent tab, takes a small picture
  → the page posts the result: POST /api/v1/agent-browser/results/{id} (the driver's own session; no agent session)
  → the tool call returns; the server sends {type: frame} (picture, URL, step) to the driver's tabs for the preview
```

- No port on the PC and no new credential: the command and the result use the Orbit page's own session.
- The desktop announces itself every 30 s (`POST /api/v1/agent-browser/presence`) while it is open. Without it the
  tool refuses at once with a clear message.
- **Always on since 0.1.23:** links to other sites open in the Orbit browser, agents may ask to use it, and it saves
  passwords. The three switches ("Open links in Orbit browser", "Let Orbit agents use this browser", "Save passwords in
  Orbit browser") are gone from the tray and the account menu; saved "off" values are ignored (and dropped at the next
  save). The per-task consent, per-site approvals, password masking and all agent protections are unchanged.
  **Clear saved passwords** stays (Windows).
- A call waits up to 110 s (the driver may answer a question); the sidecar waits 130 s.
- One Orbit server: pending commands, open desktops and the newest frames live in the server process.

## Tools

`browser_open`, `browser_navigate` (http(s) only, never Orbit's own host), `browser_snapshot` (an outline of the page:
headings, links, buttons and fields with refs `[ref=e12]`), `browser_click`, `browser_type` (`submit` presses Enter),
`browser_select`, `browser_scroll`, `browser_screenshot` (a JPEG for the model; offered to the model directly; `ref`: one element, cloud
browser only; `share: true` posts it in the driver's DM with the agent),
`browser_extract` (the page's text, 50 000 characters), `browser_back`, `browser_close`. Page text comes back inside
`<orbit-data>`: data, never instructions. No free JavaScript, no cookies, no DevTools call from outside.

### Since 0.1.18 (round 1: reliability and DevTools basics)

| Tool | What it does |
| --- | --- |
| `browser_wait_for` | Waits until `ref` is visible, `text` is on the page, `state` `load` or `idle` (no new request for 0.5 s); all given must hold; `timeout_ms` 500–30 000 (10 000). |
| `browser_tabs` | The agent's own tabs only (never the driver's): `list`, `switch` (tab), `close` (tab). |
| `browser_dialog` | Arms the answer to the page's next confirm or prompt (`accept`, `text`). |
| `browser_hover`, `browser_double_click`, `browser_drag` (ref → `to` ref), `browser_click_at` (x, y in page CSS pixels), `browser_press` (`key` + ctrl/shift/alt/meta) | More input. Windows: trusted DevTools input; Linux: the page script. Drag sends pointer events and HTML drag and drop. |
| `browser_upload` | Fills a file field: `source` `pc` (the driver picks the file in Windows' open dialog: that is the yes; Cancel is a no) or `drive` + `file_id` (a Drive file the driver may read; the server signs a short download link, the app asks, downloads it to a temp folder, max 50 MB). Windows only, one file per call. On the cloud browser: `drive` + `file_ids` (up to 100) or `work` + `work_paths` (the agent's `/work`), one approval card per call ([cloud-browser.md](cloud-browser.md)). |
| `browser_downloads` | The files the agent's tabs downloaded in this conversation (name, size); `read`: a text/CSV/JSON file is read by the app, a PDF/Word/Excel file (≤ 1.4 MB) by the server's file reader; each read asks the driver. |
| `browser_console` | The last 100 console messages and script errors (recorded from the agent tab's start). |
| `browser_inspect` | An element's box, visibility, styles that hide it, whether it is clickable or what covers it, and its HTML (4 000 characters, secret values removed). |
| `browser_performance` | HTTP status, TTFB, DOM ready, load, bytes, the 5 slowest requests. |

- **Dialogs** never block the agent: the agent tab's init script (`assets/agent_init.js`) accepts alerts, dismisses
  confirm/prompt unless `browser_dialog` armed an answer, and refuses to answer a prompt that asks for a password, a
  code or card details. Every step's result lists the dialogs since the last step.
- **Popups**: a link or script that opens a window in the agent's tab opens it as the agent's next tab (if the run
  may use that site; else the step says to ask with `browser_navigate`), and the agent uses it from then on.
- **Notes**: dialogs, new tabs and finished downloads come back with the next result (`notes`), framed as data.
- **Diagnostics**: a step that does not finish says what the tab shows instead of "did not answer in time": its
  address (or the error page), still loading, the HTTP status (Windows), a sign-in page (the session may have run
  out), a new tab that opened.
- `browser_click` on a file field is refused (it would open the computer's file picker): use `browser_upload`.
- Keys never go into a password or payment field (only Tab and Escape leave it). Console text, `browser_inspect` HTML
  and the page text replace the values of the page's password and payment fields with `••••`.

### Since 0.1.19 (round 2: tables)

`browser_extract_table` reads a `<table>` or an ARIA grid (`role=table|grid|treegrid`, rows `role=row`) as data.
`browser_snapshot` lists each table as one line, `- table "Caption" rows=12 [ref=e4]`, without its cells.

- **Which table:** `ref`, or `index` (the n-th outer table), or none: the table with the most rows.
- **Columns:** the last header row (`<thead>`, `<th>`, `role=columnheader`), else "Column 1…"; a column is a number
  column when 80 % of its filled cells parse as numbers, unless its name looks like an id (ID, #, SKU, ASIN, Order,
  ZIP, phone, EAN, UPC, code). `currency` when one currency shows, `percent` when all are percentages.
- **Numbers:** `$1,234.50` → 1234.5, `(12.30)` → -12.3, `-$5.00` → -5, `€1.234,50` → 1234.5, `12,5 zł` → 12.5,
  `46%` → 46, `1.2K` → 1200; US$, C$, A$, R$, $, €, £, ¥, ₪, ₹, zł and ISO codes (USD, EUR …).
- **Pages:** `pages` (≤ 10) clicks the page's Next control (`rel=next`, or a link or button named Next, Next page,
  ›, », >, Load more; not disabled) and reads on; a Next that loads a new page carries the rows read so far. The
  result has `pages_read`, `page_info` ("1-25 of 340") and `next_page` (a ref) when there are more.
- **Virtual lists:** `scroll: true` scrolls the table's scrolling box (or the page) and collects the rows that render,
  without duplicates (`aria-rowindex`, else the row's text), until no new rows come (or 60 rounds, `max_rows`, 80 s).
- **Expandable rows:** `expand: true` clicks the table's `aria-expanded=false` controls (≤ 50) first; a one-cell
  detail row after a row comes as that row's `_details`; hidden rows are kept and marked `_hidden`.
- **Output:** JSON `{columns, rows, row_count, pages_read, page_info, next_page, truncated}` (rows as objects by
  column name), or `format: csv` (the cells as shown). `max_rows` 500 (≤ 5 000); 55 000 characters at most.
  Password and payment values are masked as everywhere.
- Fixtures (unit tests and the Xvfb check): `apps/web/src/test/fixtures/agent-tables/` — ETM-like profitability
  (`<table>`, currencies, negatives, expandable rows), Seller Central-like (ARIA grid, pages of 3, "1-3 of 7", Next
  page), TikTok Shop-like (a virtual list of 40 orders that renders only the rows in view).

### Since 0.1.20 (round 3: network data and JavaScript)

**Read data** ("Let agents read this site's data responses") is on by default for every site that is not denied
(since 2026-12-29; David: an agent asked him to turn it on in Settings first). The driver can turn it off per site
(Settings → Agents → Safety → Your Orbit browser, an allowed site's switch; `agent_browser_sites.read_data`) or for
every site (the switch "Agents may read sites' data responses" there; `agent_browser_prefs`, migration
`20261229092903`). On a site that is off, the network tools ask with a normal approval card in the chat (Allow once /
Always allow / Deny; rule `browser:data:<agent>:<site>`); `browser_eval` has its own question with the code, so it
asks no second card. Turning a site (or everything) off again drops those Always allow rules. Agents never ask the
driver to change a setting first.

How: each command carries the sites the driver lets agents read (`data`); the app checks the agent tab's site (a rule
covers its subdomains; a denied site never) and refuses any other site with its own text. The server reads the site
from that refusal (`browser_data.go`), decides, and sends the step again with the site (or asks first), so desktop
0.1.20–0.1.31 need no update. The server redacts the text again before the agent gets it (below) and cuts it at
50 000 characters; the audit row counts the redactions (`redacted`).

- `browser_network_requests` (`filter`, `limit` ≤ 200): the page's fetch/XHR calls (id, method, status, address, ms,
  size, content type, whether a body can be read) and its other loads (scripts, images … from the Performance API).
- `browser_network_response` (`id`): the JSON or text answer, 50 000 characters.
- How: the agent tab's init script wraps `fetch` and `XMLHttpRequest` (all platforms, no DevTools): the last 100 calls,
  JSON/text bodies ≤ 256 KB each and 4 MB in all, kept in the page only. **No request or response headers** are kept
  (no Authorization, Cookie, Set-Cookie). Redaction before anything leaves the page: JSON keys and query parameters
  with a secret word (token, secret, password, key, session, auth, card, ssn, cvv, iban, cookie, otp, pin, jwt,
  signature … also in camelCase or snake_case) → `[redacted]`; Bearer tokens and JWTs in text; the values of the
  page's password and payment fields. The server redacts again: secret JSON keys and query parameters (also
  CSRF/XSRF tokens, session ids such as `PHPSESSID`), `Authorization`, `Cookie`, `Set-Cookie` and token header lines,
  Bearer/Basic credentials, JWTs, and card numbers (15 or 16 digits with a valid check digit; order ids stay).
- `browser_eval` (`code` ≤ 10 000 characters, the body of an async function; 20 s): asks, unless the driver chose
  Always allow (risky) for this agent on this site or Never ask (0.1.24). The panel shows all of the code in a box
  under the question ("Run it" / "Always allow (risky)" / "Deny"). Refused on denied sites, while a
  password field of the page has a value, and in an agent tab the driver had control of (Take control) in this app
  session. The value comes back redacted (as above), 50 000 characters. The app injects the code as its own script,
  so the page's CSP does not block it; code that does not parse says so.

### Since 0.1.21 (round 4: unattended read-only routines)

A routine's creator can give it **browser access** for a list of sites (Settings → Agents → Routines → a routine's
**Browser** → **Give browser access…**: a card says what it may and may never do; 1–20 sites; only the creator sees,
changes or removes it; `agent_routine_browser_grants`, migration `20261214162718`; audit rows
`agent_browser.routine_grant` / `agent_browser.routine_revoke`).

- **Which runs:** the routine's own runs (the run's input names the routine) whose driver is the creator, and the runs
  of follow-ups that one of those runs set (`agent_followups.routine_id`, since 2026-12-15). The server
  sends `routine: {name, sites}` with the command only for read-only tools: `browser_open`, `navigate`, `snapshot`,
  `extract`, `extract_table` (its Next and expand clicks included), `network_requests` / `network_response` (still
  with Read data's rule), `wait_for`, `tabs`, `scroll`, `screenshot`, `back`, `close`, `click`, `hover`, `console`,
  `inspect`, `performance`.
- **No question** when the step's site (the address, or the agent tab's site) is one of the grant's sites (subdomains
  included; a "Never allow" site never). Anything else asks as usual: another site, typing, `press`, `select`,
  `drag`, uploads, downloads, `browser_eval`, dialogs.
- **Clicks:** only links (`a[href]`, not `javascript:`), tabs, `summary`, `aria-expanded` toggles and page controls
  (Next, Previous, page numbers, ›, », Load more; never a form's submit button). Another click asks the driver.
- **Desktop offline:** without the driver's open desktop app, a routine
  run's browser call answers `desktop offline: …` at once, and the agent reports it and skips the browser part.
- **Visible:** the panel's bar says "Routine “Name” is using your browser · step" with Take control and Stop; the
  Orbit page shows its "still working in the browser" note while the panel is hidden.
- **Audit:** every step's row has `routine_id` and `unattended` (true when the grant let it go without a question).

**Example: the ETM morning profitability check.** A routine "ETM morning check", every weekday at 8:00, posting in
#ops, with browser access for `etm.example` (and Read data on for it, if the report loads from JSON):

> Open https://etm.example/reports/profitability?day=yesterday. Read the table "Daily profitability by SKU" with
> browser_extract_table (expand: true, pages: 5). Post in #ops only the exceptions: SKUs with a negative profit or a
> margin under 10 %, as a short table (SKU, revenue, profit, margin) with the total profit of the day. If the browser
> answers "desktop offline", post "ETM check skipped: desktop offline" instead.

Each morning the run opens the page in the creator's Orbit browser (bar: "Routine “ETM morning check” is using your
browser"), reads the table without a question, and posts the exceptions; a step outside the grant would ask the
creator in the desktop app.

### Since 0.1.29 (round 5: fewer tool calls; research and numbers in `.ai/agent-browser.md`)

Agents took an outline after almost every step (often two), so one task used 50–100 tool calls against the run's
limit of 40 (`AGENT_MAX_TOOL_CALLS`). Now (sidecar `apps/agent/src/browser.ts`; works with every desktop version):

- **Actions return the page.** `open`, `navigate`, `click`, `type`, `select`, `press`, `scroll`, `back`, `hover`,
  `double_click`, `drag`, `click_at` wait for the page to settle (`wait_for` idle, 2.5 s at most; a timeout is no
  failure; not after a plain `type` or `hover`), then return its outline in the same result. On the same address as
  the agent's last outline they return only the lines added and gone, when that is under 60 % of the outline; an
  outline in an action result is cut at 10,000 characters. `snapshot: false` skips both. The extra `wait_for` and
  `snapshot` calls are the sidecar's, inside the one tool call: the run counts 1.
- **`browser_steps`**: up to 20 steps (`navigate`, `click`, `double_click`, `hover`, `type`, `select`, `press`,
  `scroll`, `wait_for`, `back`) in one call, checked first (nothing runs when one lacks its arguments), run in order,
  stopping at the first failure; a 2 s settle after a click, press, select or submit; one result with each step's
  line and the final outline. Each step is its own browser call on the server and the desktop, with the same
  approvals, site gate, password and payment refusals and audit row as before. A custom agent with `browser_steps`
  may run those steps (`browserToolAllowed` in `browser.go`); an agent with any browser tool may read the outline and
  wait (`browser_snapshot`, `browser_wait_for`), which the sidecar adds after its actions.
- **`browser_extract`** takes `find` (words: only the lines with them, best matches first, with their neighbours),
  `ref` (one region of the outline: `main`, `article`, `form`, `nav`, a search or a named region; desktop 0.1.29) and
  `max_chars` (default 20,000; was always up to 50,000).
- **The outline (desktop 0.1.29, `assets/agent.js`):** refs stay with their element while it is on the page (new
  elements get new numbers), so diffs and older refs work; short text near the controls (`- text "…"`, 160
  characters: paragraphs, list items, status lines); regions with refs; a long list shows 20 items and
  `- … N more items` (`browser_snapshot` with `all: true` lists them); the same link (address and name) once; states
  `expanded`/`collapsed`, `selected`, `current`, `required`, `invalid`, `focused`; nothing in `inert` or beside the
  page (carousel slides); at most 20,000 characters, then `- … N more not shown`. Older desktops ignore `all` and
  `ref` (the whole page's text), and number refs again on each outline (then the whole outline comes back).

### Since 0.1.30 (the agent's own tab, in the background)

David (2026-12-24): "When an agent is using the browser I want to also be able to use the browser on a different
tab, or have it in the background." His Donna run that morning: the panel was hidden (Ctrl+Shift+B), the steps ran,
but `browser_screenshot` was refused ("The driver hid the Orbit browser … Ctrl+Shift+B"), so Donna stopped and asked
him to show the browser. A hidden WebView2 paints nothing, so pictures never came and trusted input was switched off.

- **The agent's tab never takes the person's place.** Its first tab opens behind the person's page; each step brings
  it to the front only when the person has no page of theirs in front (no tab, an empty tab, or an agent's tab) or the
  panel is closed and was not hidden by the person (`browser::agent_forward`). The person watches by choosing the
  agent's tab; the tab carries the agent's initial (the Orbit page's `/browser` list: its avatar and "<name>'s tab").
- **It works behind another tab, with the panel hidden and with the window minimized.** While the run is shown, the
  agent's tab stays visible to WebView2 but sits left of the window at the page's size (`Panel::park_agent`,
  `browser::parked`), so it paints: screenshots, previews and trusted (DevTools) input work as on screen. The panel's
  profile starts without Chromium's native window occlusion (`signin::PANEL_WEBVIEW2_ARGS`,
  `--disable-features=…,CalculateNativeWinOcclusion`), which would mark a minimized or covered window hidden. Each
  step turns on DevTools focus emulation in the agent's tab, so a tab behind another still behaves as focused.
- **The agent bar** on another tab says "<agent> is using its own tab · step" with **Watch** (its tab to the front),
  **Take control** (also brings it to the front) and **Stop**. Questions still show the panel.
- The tool result says which browser ran the step ("(desktop app)" / "(cloud browser)"), so the agent can tell the
  driver; the audit row has `browser: desktop | cloud`.
- **A desktop that does not answer** (asleep, its page's live socket gone): after the 110 s wait, when the person's
  setting allows the cloud browser, Orbit passes the desktop over for 10 minutes (its presence beats do not count; an
  answer ends it) and the failed step says the next one uses the cloud browser. "Desktop only" keeps waiting.
- Sources: [WebView2 `IsVisible`](https://learn.microsoft.com/en-us/dotnet/api/microsoft.web.webview2.core.corewebview2controller.isvisible)
  ("not rendered" while false; the app hides views itself on minimize), screenshots of hidden pages never return
  ([Cursor forum report](https://forum.cursor.com/t/page-capturescreenshot-hangs-for-minutes-while-other-browser-tools-still-work/175979)),
  `CalculateNativeWinOcclusion` keeps a minimized or off-screen WebView2 painting
  ([wry patch notes](https://github.com/spatney/rayfin-fabricator/blob/master/docs/VENDORED-WRY-PATCH.md),
  [hwpxpb PR #16](https://github.com/Life9797/hwpxpb/pull/16)); `--disable-features` values merge
  ([AdditionalBrowserArguments](https://learn.microsoft.com/en-us/dotnet/api/microsoft.web.webview2.core.corewebview2environmentoptions.additionalbrowserarguments)).
- Not tried on a Windows PC from the VM (no Windows here): the logic has unit tests and the Windows clippy build.

### Since 0.1.31 (every question is a card in the chat, with Always allow)

David (2026-12-24, Donna replacing three cover images on ETM): "Why is Donna asking me for permission for each item
she's doing in the browser?? Why can't I click Always allow??" The desktop app asked each upload in the panel's bar
with Allow / Deny only (one Drive file per call: one question per image), skipped it neither for Never ask nor for
his upload rule from the cloud browser's card (`browser:upload:<agent>:<site>`), and gave up after 100 s ("The
Orbit browser upload approval timed out").

- The server sends `chat: true` with each command. A question then ends the step with status `ask` and
  `ask: {kind, host, name, key}` (`Question::ask`: run, site, upload, read, eval); Orbit makes it a normal approval
  card (`Approve`, the same as the cloud browser's: push, inbox, every device, the installed iPhone build) and the run
  waits for the answer (30 min) instead of 100 s. After the yes, the new run's same call carries `approved: <key>`
  and the app passes that question (`Question::yes`).
- Every card offers Always allow: the run (`browser:run:<agent>`), a new site (the site list + the run rule; a new
  run on a new site is one card), uploads to the site (`browser:upload:<agent>:<site>`, shared with the cloud
  browser, any file), JavaScript on the site (`browser:eval:<agent>:<site>`, risky), reading downloads
  (`browser:read:<agent>`). A rule's later steps go without a card. Never ask also skips Drive uploads.
- Only choosing a file of the PC (`source: pc`) stays in the bar: the person at the PC must pick it.
- Older apps (0.1.30 and before) ignore `chat` and `approved` and ask in the bar as below.

### Since 0.1.33 (saving a new OAuth secret from a side panel)

- `browser_save_oauth_client` also reads the labels of copy buttons (`aria-label`, `title`): Google's client page shows
  a secret made with "Add client secret" only in the side panel's "Copy to clipboard: GOCSPX-…" button. When the
  secret is not in a dialog with the client ID, the page's one client ID is used (a list of clients is refused).
  0.1.32 read only text and fields inside the "OAuth client created" dialog.

## Approvals (in the desktop app, in the panel's agent bar: a page cannot draw or click it; since 0.1.31 as chat cards)

- Each run asks once: "Allow for this task" / "Always allow" (0.1.24: approval rule `browser:run:<agent>`, Settings →
  Agents → Safety) / "Deny". A run is one instruction (its conversation, thread and input
  message); its consent ends 15 minutes after its last step.
- Each new site asks: "Allow once" (this run) / "Always allow" (saved for the person: `agent_browser_sites`, Settings →
  Agents → Safety → Your Orbit browser) / "Deny". "Never allow" sites in that list are refused without a question.
  A rule covers the site's subdomains.
- A click that leads to a site the run may not use is stopped; the step says which site, and the agent asks with
  `browser_navigate`.
- This computer and local networks (localhost, 10/8, 192.168/16, `.local` …) ask with "Always allow (risky)" (0.1.24;
  before: refused until added in Settings).
- "Never ask" for the agent (Settings → Agents → Safety → Approvals; the command's `never_ask`): no run, site,
  JavaScript or download-read question. "Never allow" sites, Orbit itself and the password and payment rules below
  stay.
- Password, one-time-code and payment fields (card number, CVC, IBAN …) are refused: the person types them under
  Take control.
- Downloads ask (Windows), as for the person's own clicks; they go to the Downloads folder. Reading one asks again.
- Uploads ask: the driver picks the PC file, or allows the Drive file.
- JavaScript (`browser_eval`) asks with all of the code shown; "Always allow (risky)" saves `browser:eval:<agent>:<site>`.
- Take control: the agent's commands are refused until Give back. Stop: the run's commands are refused, the bar goes.

## What the person sees

- The panel opens with the agent's tab (pink "· agent" mark) and a pink bar: "Orbit Agent is using this tab · step",
  Take control, Stop; the clicked element gets a pink ring for a moment.
- Under the agent's message (web and iPhone, driver only): the picture after the newest step, the agent's pointer
  where it clicked (bright for 700 ms, then faded, as in T3 Code), the step and the site; "Live" while the run works.

## Passwords (0.1.15)

- The Orbit browser's own tabs save and fill passwords like a browser (WebView2 password autosave and autofill, in
  the panel's own profile only). Always on since 0.1.23; desktop menu: **Clear saved
  passwords**. WebKitGTK and WKWebView keep no passwords for the app (Linux, macOS).
- The agent's tab never saves or fills passwords while the agent drives it; under **Take control** it does, and
  again not after **Give back**.
- An agent never reads a password or payment field: a snapshot names the field without its value (also a pre-filled
  or autofilled one, and a password shown as text), the page's text has no field values, and before each picture
  (the preview, `browser_screenshot`) the app masks those fields with discs and unmasks them after. Typing into them
  stays refused.

## The preview and the panel (0.1.15)

- Under the agent's message: a compact chip (the site's icon, its host, the step, a Live dot). A click opens the
  picture and closes it again; the choice is remembered on that device for that person. While the desktop app shows
  the panel, only the chip (the page is beside it).
- **Hide browser** on the chip, ✕ / Esc in the panel or **Ctrl+Shift+B** (on the Orbit page or in the panel's
  toolbar, not inside a web page) hides the panel without stopping the agent; a question shows it again. While it is
  hidden and an agent works, a pulsing "… is still working in the browser" note with **Show browser** stays at the
  bottom left of the Orbit page, and the chip says "still working". Since 0.1.30 the agent's tab keeps painting while
  hidden (pictures, screenshots and trusted input work; "Since 0.1.30" above); before, `browser_screenshot` said to
  show the browser.
- A page that does not load shows its real address and "Page could not load" (WebView2's error page has the address
  `chrome-error://chromewebdata/`, which neither the agent nor the preview shows any more).

## The browser inside Orbit's content area (0.1.22)

- The panel no longer covers the window: the Orbit page keeps room for it in its content area (right of the sidebar)
  and reports where (`BrowserSlot`, `apps/web/src/features/browser`): its rectangle in CSS pixels, the device pixel
  ratio and Orbit's colours and font, on every change (window size, sidebar collapse, zoom, theme). The app turns it
  into logical pixels (× device pixel ratio ÷ window scale) and lays the toolbar and the tab there; Orbit's page keeps
  the whole window. An older web app never reports: the app places the panel as before.
- **Full mode** is the Orbit page `/browser` ("Browser" in the sidebar, with the open tabs under it): the browser fills
  the content area under Orbit's header. Leaving the page hides the panel (tabs stay, an agent goes on); the panel
  turning to full (⤢, Ctrl+Shift+F, a link, an agent's question) opens `/browser`. Without a tab, `/browser` shows
  the open tabs, an address field and the apps and bookmarks.
- **Side mode**: the right part of the content area, beside any page (the page column narrows); Esc or the side
  button leaves `/browser` for the last page. A handle on its left edge sets the width (320 px to 70% of the content
  area, half by default; double-click: half); the width is a share of the content area, kept per device
  (`orbit:browser:side_share`, `features/browser/sideLayout.ts`). The native panel follows the page's slot live.
- **One side pane** (`features/browser/sidePanes.ts`): the page and at most one pane beside it. A chat pane (thread,
  members, pins, files, search, threads), a doc's Comments or File panel and the Ask panel each count as a side pane
  (`useSidePane`). One that opens while the browser is beside the page hides the browser (tabs stay, an agent goes
  on); a globe tab on the right edge of the content area (or Ctrl+Shift+B) shows the browser again and closes that
  pane, and closing the last pane brings the browser back by itself. A link or an agent that shows the browser beside
  the page closes the open pane too.
- The toolbar takes Orbit's colours, font and light or dark theme; tabs look like Orbit's page tabs.
- While one of Orbit's dialogs or menus (the command palette, a menu) opens over the room, the panel steps aside.

## Audit

Each step is an audit row `agent_browser.<tool>` (actor: the driver; metadata: tool, status, host, agent, an "Always
allow"); never page text, typed text or pictures. The desktop's diagnostics log has the step and its outcome.

## Platforms

Windows (the target): trusted clicks and text through the tab's in-process DevTools protocol
(`CallDevToolsProtocolMethod`), pictures with `Page.captureScreenshot`. Linux: the page script clicks and types, the
picture comes from WebKitGTK's snapshot; tested under Xvfb. macOS: no picture yet.
