# What's new in Orbit

<!--
Donna reads this file for "what's new?" (apps/agent/src/version.ts). Every deploy adds one entry on top, before the
build: "## YYYY-MM-DD" (the deploy date), then 1-4 short "- " lines about what people can see or do. Write for team
members, not developers. Keep the 8 newest entries; the prompt shows the 5 newest.
-->

## 2026-12-03
- Agents show as online in chat (web and, with its next update, iPhone) while they can answer; one goes offline when its model usage limit is reached or its connection is missing.
- Chat messages can now be up to 20,000 characters (admins change this in Admin → Limits). Pictures from other sites in docs load through Orbit, so those sites do not see who reads them.
- Docs: type /Inline math or /Math for formulas, and audio, video, PDF and text files now show inside the page. Web Account settings → Appearance has Font, Text size and Per app colors; Home shows your Apps; Settings → Import lists the importers.
- External agents (Settings → Agents, an agent's card): tick Drive to let it read and add files in Drive, and with Docs it now also reads the docs of the global teamspaces.
- Docs databases (web; read-only in the iPhone app with its next update): "+" → New database, or /database in a page. Table, board, list, calendar, gallery, timeline and form views, filters, sorts, templates, relations and formulas; agents read and add rows.
- Chat: "Hide conversation" in a DM's … menu hides it until the next message. When everyone else in a DM is removed or suspended, an owner or admin can delete it for everyone.
- Agents can send you files in chat: Donna posts a Drive file or a chart she made, and external agents send and receive files.

## 2026-12-02
- External agents (Settings → Agents, an external agent's card → Push): the push can now start a LogicPair routine. Choose **LogicPair routine trigger**, paste the routine's trigger URL and LogicPair's event signing secret, and each message for the agent starts the routine, which reads it with wait_for_messages.
- Members: you can no longer change a project's settings, icon, access and member list, statuses and labels, or delete or restore it, unless an owner or admin gives you that right (Settings → Roles → Project access). You still work in your projects as before. If you created a project, you get the right to it back after the owner confirms. Owners and admins see no change.
- Owners and admins: new page Settings → Roles. Make a custom role with extra permissions (for example manage projects, see private projects, moderate comments) and give it to a member in Members, or give one member rights in one project. In the iPhone app, the page comes with its next update.

## 2026-11-25
- iPhone app, from its next update: Account settings → Appearance has Font (Noto Sans, Geist, Inter, IBM Plex Sans, System, Literata, Mono), Text size (Small to Extra large) and, with the New UI layout, Per app colors: own colors for Docs, Chat and Tasks (first Notion, Slack and Linear).
- iPhone chat: a message shows up to 3 cards for its links and task keys (an Orbit task or Docs page, or another site's preview), and a typed task key such as GEN-12 opens its task. Only projects you can see get a link or a card.
- Help on touch screens: on the web, tap the small (i) icon to see its help; in the iPhone app, tap a settings card's underlined title.
- API and MCP: GET /tasks and list_tasks take view_id to list the tasks of a saved view that you can see, inside the token's projects.

## 2026-11-23
- Your own AI clients (MCP) and API tokens can do more: task relations, activity, trash and restore, milestones, cycles, labels, bulk changes, saved views, notifications, files up to 1 MiB, doc comments, versions, search and favorites, and due dates. Everything stays inside the projects and permissions you approved.
- New access level **Manage** for Tasks and Docs (Settings → API tokens, and the consent page of a client): other deletes, project setup, and moving, trashing and locking docs. Tokens and connections you already have do not get it: make a new token or connect again. Deleting a task forever through them now needs **Manage** too, and still an owner or admin (moving it to the trash needs only Write). In the iPhone app, the level comes with its next update.
- Fix: the buttons on an agent's internet access card work again, also on older cards, and a new **Allow all** button answers every site on the card at once. A plain "yes" typed in the chat also allows the one site that waits.
- Agent tools: each connected service's tool list (Settings → Agentic → Workspace → Connected services) has a filter box and **Turn all on** / **Turn all off** buttons. With a filter, they change only the tools shown ("Turn on 5 shown"). Also in the iPhone app with its next update.

## 2026-11-22
- Projects can have their own icon: in Project settings → General, use **Upload icon** to pick a picture (PNG, JPEG or WebP, cropped to a square). It shows in place of the color dot in the sidebar, on tasks, in pickers, filters and the docs sidebar. **Remove** brings the color back. In the iPhone app, icons come with its next update.

## 2026-11-21
- On a phone, dialogs (for example New channel or Report) now open at the bottom of the screen and move up above the keyboard while you type, so the fields and buttons stay in view. A long dialog scrolls, and its buttons stay at the bottom.
- Fix: a click on the small (i) icon beside a field name shows its tip and no longer jumps into the field.

## 2026-11-19
- External agents: owners and admins can add an agent that runs outside Orbit (Settings → Agentic → Agents → New agent → External agent), for example Claude Code, Codex or your own server. People @mention it in its channels or DM it, and it answers in the thread. It does only what its card allows (its channels, projects and permissions); connect it with "Connect as" on the sign-in page, or with an agent token. A server agent can get each message at once at its **Push URL**, and replies in a thread where it answered reach it without a new @mention.
- Support email in Tasks: owners and admins connect a support address to a project (Project settings → Support email). Customer email becomes tasks in Open, and replies to them join their task. In the task, **Reply to customer** sends an email (the blue field says to whom) and moves the ticket to Pending; **Internal note** stays a normal comment. When the customer answers, the ticket is Open again. The old Mail preview page is gone. This team's support mailbox is not connected yet.
- Donna and every other agent now work in code mode: instead of a long list of tools, each one finds the right tool by words and runs a short script with it. So agents can use many more tools (for example a TikTok Ads server with 40 tools) and answer with shorter requests. While an agent works, its message shows each step (for example "Searching tasks"). Writes still need your yes in the thread, and imports and bulk changes still show one plan and need one **yes**, as before. Agent sandbox (built, off): custom agents show a new **Sandbox** tool and an Internet access page; sandboxes are off on this server for now. Routines in chat: ask Donna (or another agent) to change, rename, pause, resume or delete a routine; she shows each change as old → new and does it after your **yes**. Only the person who made a routine changes it; owners and admins can also pause or delete anyone's.
- Chat: **Report** a message from its menu (a reason and a note); owners and admins see reports in Settings → Reports and can delete the message. **Block** a person from their profile card: their messages collapse for you and they cannot DM you (Settings → Blocked people to undo). Agents now show a readable @handle from their name (for example @research-bot) instead of a long agent-… code. In the iPhone app, Report and Block come with its next update. New: the Terms of Service and Privacy Policy are at /terms and /privacy, also without signing in; the links are under the sign-in form and in your account menu.

## 2026-11-18
- Imports with one yes: when you ask Donna to import a file (for example customers into Shopify) or to change many things at once, she shows one plan with the field mapping and samples, and runs all of it after one **yes**. The thread shows the progress; reply **stop** to end it. Large files: Donna reads a whole spreadsheet or CSV of tens of thousands of rows, or a long PDF or Word file, in one go, and answers questions about it in one reply.
- Owners and admins can suspend a member (Settings → Members → Manage → Suspend member): they are signed out everywhere and cannot sign in until **Resume member**, with the same password. Their data stays. Removing a suspended member from the workspace also lifts that suspension, so their Orbit account is not locked.
- GitHub: a synced task links to its issue ("GitHub issue #12"), and when you remove a label such as owner:<name> from the issue, the person that label's rule assigned leaves the task too (people assigned by hand stay). Fix: in the dark theme, the red mic of the Ask Donna box stays red under the pointer.
- One navigation on the computer: the Classic / New UI choice in Appearance is gone. The sidebar changes with the area (Docs, Chat, Drive, Tasks, Settings) with Back on top, keeps one width on every page (drag its right edge to resize), and a custom theme colours the whole app. Fixes: in chat, Enter sends again on laptops with a touch screen (Shift+Enter makes a new line); on a phone, the rows of Project settings → Rules stack, so long label and owner names fit.
