# Cloud browser

Each person can have their own browser on the Orbit server: agents use it when the person's Orbit desktop app is
closed, and the person uses or watches it from the web, the desktop app or the iPhone. Design, sources and numbers:
[`.ai/cloud-browser.md`](../.ai/cloud-browser.md). Install: [`deploy/cloud-browser/README.md`](../deploy/cloud-browser/README.md).

## For people

- **Open it:** sidebar → **Cloud browser** (`/cloud-browser`), or Settings → Agents → Safety → Cloud browser → **Open
  cloud browser**; iPhone: the same card, or **Open cloud browser** under an agent's message. Opening it starts it (about
  half a second; the first page a few seconds).
- **Use it:** the address bar (words search DuckDuckGo; an address without `http://` gets `https://`), back, forward,
  reload, tabs (at most 10). Web and desktop: click, scroll with the wheel, type, paste. iPhone: the page fits the
  screen, pinch to zoom, tap to click, drag to scroll, the bottom field types into the page (⌫ and Return work), Tab.
- **Sign-ins stay:** cookies (also session cookies), site storage, open tabs and downloads are saved encrypted when the
  browser stops, and come back at the next start. **Clear cloud browser data** (the card, or the page's **Clear
  data**) signs out of every site and deletes it all.
- **Stops by itself** after the idle time (Admin, default 10 minutes). The page says so; **Start cloud browser** opens
  it again.
- **Browser for agents** (Settings → Agents → Safety → Cloud browser): **Desktop app first, then cloud browser**
  (default) · **Cloud browser only** · **Desktop app only**.

## When an agent works in it

- **The agent works in its own tab** (2026-12-24), marked with its avatar in the tab strip; your tabs stay yours. Its
  steps never change the tab you look at, unless you have no page of your own in front (then the live view follows
  it). You browse, type and open sites in your other tabs while it works; open its tab (**Watch**) to see it.
- In the agent's tab the live view shows "<Agent> is working · step" with **Take over** and **Stop**: there your clicks
  and keys do nothing until you take over (Take over also brings its tab to the front); agent steps wait (refused)
  until you **Give back**. Closing your last live view gives control back. The thumbnail under the agent's message
  always shows the agent's tab.
- **Questions** are normal approval cards in the chat, under the agent's message, on web, desktop and iPhone (with
  the mention's push and inbox entry): "I need your approval to use your cloud browser: Open example.com" with
  **Allow** / **Always allow** / **Deny**. A new site asks one card (it also allows the run); a new run on an allowed
  site asks "Use it for this task"; reading a download asks too. The agent stops and waits; your answer starts it
  again (the card stays open 30 minutes). **Always allow** on a site saves it in your allowed sites; on the run, the
  rule "Browser: <agent> uses your Orbit browser". "Never allow" sites, Never ask (per agent) and routine grants are
  the same lists as for the desktop app; "Ask only for risky actions" does not skip browser questions.
- **Needs you:** after a step that lands on a captcha ("verify you are human", reCAPTCHA, hCaptcha, Cloudflare
  Turnstile …) or a one-time-code field, the step waits up to 90 s; the live view says "Needs you" with **Take over**
  and **Done**. If nobody does it, the agent is told to ask you and stop. Agents never solve captchas or type codes.
- Never: typing into password, one-time-code or payment fields (refused; take over and type them yourself), opening
  Orbit itself.
- **Typing passwords yourself** (phone and tablet): tap the field in the picture. The typing bar follows the page's
  field: a password field gives a hidden, secure keyboard without autocorrect or predictions, with iOS Password
  AutoFill (username fields too); a code field the number pad. Type or paste, then Return. The text goes only over
  your own live-view socket to your browser: Orbit never logs it, never stores it, and agents never see it (their
  outline and pictures mask password fields). Pictures for the agent mask those fields.
- **Uploads** (`browser_upload`): the agent puts files into a page's file field: Drive files you can read
  (`file_ids`, up to 100 in one call) or files it made in its private `/work` (`work_paths`). One card per call names
  the files, their total size and the site ("Upload 45 files (product-01.jpg, …, and 40 more; 210 MB) to
  shop.example"): **Allow** / **Always allow** (uploads to that site for this agent, rule "Browser: <agent> uploads
  files to <site>") / **Deny** (nothing moves). Only after the yes Orbit copies the files to your browser (the live
  view shows "Copying file 12 of 45") and sets them on the field, or on the field behind the page's own upload button.
  Sites often hide the real file field: the agent's page outline lists hidden fields too (`file-field … hidden
  (display:none) … near "Upload New Images"`), clickable texts without a role (`clickable "Upload New Images"`) and
  drop zones (`drop-zone`). The agent can give any of these: Orbit clicks the button and fills the file chooser it
  opens, or fills the field near it, or drops the files on a drop zone. A field that takes one file gets the files of
  one call one after the other (still one card).
  Each file at most 50 MB, at most 500 MB per call; programs and scripts are refused; files you cannot read in Drive
  and other people's files are refused. The copies stay in your browser's run folder (never in the saved profile)
  for an hour or until it stops. Each call is an audit row `agent_browser.upload` with the file names and the site.
- Not on the cloud browser yet: `browser_eval`, `browser_network_requests` / `_response`, `browser_console` (the
  tools say so). Downloads (≤ 50 MB each, 200 MB in all) stay in the person's encrypted cloud
  profile; `browser_downloads` lists and reads them after a yes.
- Under the agent's message the preview shows the step's picture and **Open cloud browser**; while the agent works
  there, a live thumbnail (one frame every 2 s at most) shows the cloud browser, and a tap or click opens it full size
  with **Take over** and **Stop**. Only the browser's owner gets it. Each step is an audit
  row `agent_browser.<tool>` as for the desktop.

## For admins (Admin → Cloud browser)

On/off (off by default) · who may use it (every member but guests / installation admins / chosen people) · at most at
the same time (3; a new start stops the one idle the longest, if idle ≥ 2 min, else "all cloud browsers are in use") ·
idle stop (10 min) · memory per browser (1024 MB; a page over it crashes its tab, not the server). "Running now"
lists the browsers with memory and CPU time. Changes are audit rows `instance.cloud_browser_updated`.

## Safety, in short

The browser host (`orbit-cloud-browser.service`, user `orbit-browser`) has no access to Orbit's database, files or app
key. Each browser runs in bwrap with its own user, network, PID and IPC namespaces and no network but a filtering
proxy that refuses every non-public address (Orbit's ports, Postgres, the VM's own address, `169.254.169.254`,
private and link-local ranges, also through DNS names that point there) and SMTP ports; there is no UDP. Only the
owner's own session reaches their browser: every route takes the user from the session, agent sessions are refused
on the owner routes, and an agent acts only on its driver's browser.
