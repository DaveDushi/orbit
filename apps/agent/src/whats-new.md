# What's new in Orbit

<!--
Donna reads this file for "what's new?" (apps/agent/src/version.ts). Every deploy adds one entry on top, before the
build: "## YYYY-MM-DD" (the deploy date), then 1-4 short "- " lines about what people can see or do. Write for team
members, not developers. Keep the 8 newest entries; the prompt shows the 5 newest.
-->

## 2026-12-14
- Desktop app 0.1.15: the Orbit browser saves your passwords like a browser ("Save passwords in Orbit browser" and "Clear saved passwords" in its menu), never while an agent drives a tab; agents never see password or card fields, also not in pictures. The agent's browser picture under its message is now a small chip (click it for the picture), "Hide browser" or Ctrl+Shift+B hides the browser while the agent goes on, and a page that does not load says "Page could not load" with its real address.
- Apps are now bookmarks: add your own sites under Apps in the sidebar (Add bookmark; only you see them). In the Orbit desktop app (0.1.14), apps and bookmarks open in its browser, in their own tab that stays open and keeps your sign-ins (also "Sign in with Orbit"). In a web browser, a site that does not allow being shown inside Orbit opens in a new tab and Orbit says why. Agents can open an app or bookmark by its name in your Orbit browser, with your usual approvals.
- Agents can now use the browser of the Orbit desktop app for you (desktop app 0.1.13 for Windows, it updates itself): ask Donna to look something up on a site, fill in a search or read a page. Turn it on in the desktop app's menu ("Let Orbit agents use this browser"). You allow each task, and the agent asks before each new site (Allow once, Always allow, Deny); manage those sites in Settings → Agentic → You → Your Orbit browser. Agents never type passwords or card details and never see Orbit's own sign-in. While it works, the browser shows a pink bar with Take control and Stop.
- Links you click in the desktop app now open in its own browser beside Orbit (desktop 0.1.12); "Open links in Orbit browser" in its menu switches back to your default browser.

## 2026-12-11
- Agents can now do almost everything you can do in Orbit: change a channel's topic, add labels or statuses, manage views, databases, members and settings, and more, with your permissions and never more (a member's agent cannot do admin things). Each change asks you first ("Always allow" per kind of change); deletes and changes to access, settings, money or sending outside Orbit ask every time. Sign-in, tokens and secrets and the agent's own settings stay yours only. Owners and admins turn it on or off per agent with the "Full app access" switch on its card; Donna always has it.
- Instant alerts for routines: a routine can now also start the moment something happens in another app, not only on its schedule. Ask Donna ("tell #sales at once when Shopify rejects a fulfillment request"), or add a trigger in Settings → Agentic → Routines → your routine → Triggers. Each event runs the routine once and posts where it posts.
- Agents can now send email for you from Orbit Mail, in your direct message with them: "send that reply", "email Carl that it ships today", or "send my draft". Each email asks you first and shows all of it (from, to, cc, bcc, subject, attachments and the whole text). "Always allow for …" on that card saves a rule per recipient address (choose which ones when there are several): later emails from that agent go without asking only when every recipient, also in Cc and Bcc, is allowed. See and remove the "Send email to …" rules in Settings → Agentic → You. The iPhone app gets the per-recipient button with its next update. After your Allow it goes out after your undo time, and Mail → Outbox → Cancel stops it until then.

## 2026-12-09
- Voice notes in chat: when the message box is empty, tap the waveform button beside the mic to record a voice message (up to 5 minutes), listen to it, then send it. Others play it with a waveform and 1×/1.5×/2× speed, and "Show transcript" shows what was said. Search finds voice notes by their words, and agents answer them; say an agent's name in the note to ask it something. The iPhone app gets voice notes with its next update.
- A pinned bar now sits under the header of a channel or DM that has pinned messages: it shows the newest pin and "N pinned". Tap the pin to jump to it (again for the next pin), "N pinned" for the list, or × to hide the bar until someone pins something new. The iPhone app gets it with its next update, with Unpin in its Pinned messages list.
- Agents can pin and unpin messages as themselves when you ask ("pin that decision"), for example to keep a summary pinned. They ask for your yes first ("Always allow" → "Pin and unpin messages for you").
- Fixed: Orbit could freeze and use a lot of memory after you replied in a thread (also in the desktop app). Reload Orbit once to get the fix.
- Desktop app 0.1.11 for Windows (it updates itself: "Restart to update"): it starts even when an earlier Orbit window got stuck, and a page that stops responding reloads by itself.

## 2026-12-08
- Agents can now post in a channel as themselves when you ask ("post the summary in #sales", "introduce yourself in #general"), in the channels where they work. They ask for your yes first, like other changes ("Always allow" → "Post in channels for you"). They never post in your name unless you ask for a message from you.
- External agents (for example Muse) can now download any Drive file they may read, also videos and PDFs, and save their results, such as a finished video, back into a Drive folder.
- Heartbeat work days: choose which days your agents check in (Settings → Agentic → You → Heartbeat → Work days, or tell the agent "I work Sunday to Thursday"). By default they follow your time zone: Sunday to Thursday in Israel and most Gulf states, Monday to Friday elsewhere. The iPhone app gets this with its next update.
- Agents now work together: ask one agent to get another to do something ("Ask Donna to onboard you") and it hands the job over. The other agent does it with its own memory and answers you in your direct message with it. Agents also know which members are agents and who the personal PA and the Team PA are.
- Personal PA and Team PA: owners and admins can pick a Team PA in Settings → Agentic → Workspace. It checks in on the whole team once or twice a workday in a team channel (unassigned, blocked and overdue team tasks, unanswered questions), while the default agent stays everyone's personal PA. You get your personal check-ins from one of them only, and they skip what the other one already handled.
- Heartbeat is now on by default: agents you gave work in the last 14 days check in on you a few times a day in your working hours, with no setup. A cheap model looks first and the agent only acts or writes when something needs you, so most check-ins stay silent. Switch it off or change the hours in Settings → Agentic → You → Heartbeat (or say "stop checking in"); owners and admins can turn the default off per agent.
- Agents now set follow-ups for themselves whenever they promise to check on something later, and tell you when.
- Agents now follow up on their own, like a teammate: when something needs a later look ("I'll check back Friday whether Rachel answered"), the agent sets a follow-up for itself and tells you. At that time it looks again and writes to you only if there is something to say. See and cancel them in Settings → Agentic → Routines → Set by the agent.
- Settings → Agentic → Agents for members: each agent you can use shows what it does, whether it can run for you now (Ready, Needs your ChatGPT sign-in with a Connect button, Paid by the workspace, Budget used up) and a Message button that opens your direct message with it. Owners and admins write the one-line description on the agent's card. The iPhone app gets this with its next update.
- An agent that runs on your own ChatGPT now answers with a "Connect ChatGPT" link when you have not connected it; in a direct message, send your message again after you connect.

## 2026-12-07
- Pictures in chat: open one and use the arrow keys (or Previous/Next, or a swipe) to go through all pictures of the conversation; the bar shows "3 / 12". The iPhone app gets this with its next update.
- Settings → Agentic → You → Approvals: choose "Ask for everything" or "Ask only for risky actions" for what agents do for you. When an agent asks for a "yes", the question can offer "Always allow" for that kind of action; remove such rules on the same card. The risky actions listed there always ask.
- Apps in chat: an agent tool from an MCP server that has an app can show it in the chat as a small app (for example a form or a chart). Its writes ask you first, like the agent's own.
- Settings → Apps: an app's card shows the "Auth URL" to give the app for "Sign in with Orbit".
- Workspace agents: an owner or admin can set an Anthropic key with a monthly budget (Settings → Agentic → Workspace), and mark an agent "Workspace pays". Everyone who may use it can then use it without their own ChatGPT account.
- Ask bar: choose which agent answers you, in the bar's picker or in Settings → Agentic → You → Ask bar agent.
- Donna can message people and agents for you ("ask Cody …"). Their reply comes back into your chat with Donna.
- App panels from MCP servers now show up by themselves, also for servers that were added before apps in chat.

## 2026-12-06
- iPhone: "Sign in with Orbit" for workspace apps now works from the phone (sign in with password and 2FA; passkeys only on the computer).
- Support email can send replies through Cloudflare Email Service: in a support project's settings, the Support email card has a "Cloudflare Email Service" button that fills in the reply server.
- Settings → Agentic → Agents: choose who can use each agent (also external agents): Everyone in the workspace, or Only selected people. Others cannot message it, mention it, assign it tasks or start it. Every existing agent stays open to everyone. The iPhone app gets this with its next update.

## 2026-12-04
- Time tracking on tasks (web and, with its next update, iPhone): a task's Time property shows the time logged on it and its sub-issues. "Log time" (Shift+T on the web) adds minutes, the day, a note and billable; or write /spend 1h 30m in a comment. You edit and delete your own time; owners and admins (and custom roles with "Manage time entries" in Settings → Roles) also manage other members' time.
- Agents with a token or MCP connection can read and log time on tasks (list_time_entries, log_time).
- Tasks get your own fields (text, number, date, select, checkbox, link): add them in Settings → Task fields and pick a project's fields in its settings (Fields). Owners and admins can also turn off milestones, cycles and estimates there. New page Settings → Webhooks: owners and admins send task changes to another app.
- Settings → API & MCP is one page for MCP setup, API tokens and connected apps (old links open it). Agents connected over MCP now see pictures and SVG files in Drive, and tokens and MCP do more with tasks (fields, replies in comments, moving tasks). The iPhone app gets these pages with its next update, and fixes for switching workspaces and attaching files in chat.

## 2026-12-03
- Agents show as online in chat (web and, with its next update, iPhone) while they can answer; one goes offline when its model usage limit is reached or its connection is missing.
- Chat messages can now be up to 20,000 characters (admins change this in Admin → Limits). Pictures from other sites in docs load through Orbit, so those sites do not see who reads them.
- Docs: type /Inline math or /Math for formulas, and audio, video, PDF and text files now show inside the page. Web Account settings → Appearance has Font, Text size and Per app colors; Home shows your Apps; Settings → Import lists the importers.
- External agents (Settings → Agents, an agent's card): tick Drive to let it read and add files in Drive, and with Docs it now also reads the docs of the global teamspaces.
- Docs databases (web; read-only in the iPhone app with its next update): "+" → New database, or /database in a page. Table, board, list, calendar, gallery, timeline and form views, filters, sorts, templates, relations and formulas; agents read and add rows.
- Chat: "Hide conversation" in a DM's … menu hides it until the next message. When everyone else in a DM is removed or suspended, an owner or admin can delete it for everyone.
- Agents can send you files in chat: Donna posts a Drive file or a chart she made, and external agents send and receive files.
