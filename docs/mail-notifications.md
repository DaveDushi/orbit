# Mail notifications

New mail in a mailbox's **Inbox** notifies each reader (member) of that mailbox, as a chat message does.

## When

After the `mail.ingest` job commits a received message (`mailstore.Store.OnDelivered` → `push.MailDelivered`), for
each mailbox that got it:

| Case | Inbox item (bell) | Push |
| --- | --- | --- |
| Thread in Inbox | yes | yes |
| Thread in Spam, Trash or Archive, or the mailbox is suspended | no | no |
| `From` is an address of a mailbox the reader is a member of (the reader's own send, also a local send) | no | no |
| Bulk: a `List-Unsubscribe` header, or `Precedence: bulk`, `list` or `junk` | yes | no (`push skipped`, reason "bulk mail") |
| The reader turned off **New mail in my mailboxes** (Settings → Notifications), or set do not disturb | yes | no |

Only the members of the mailbox are notified: an admin who does not read the mailbox gets nothing. A guest gets the
push but no inbox item (a guest has no Activity).

## What

- Push (web, desktop app, iPhone): title `<sender name or address> · Mail`, body `<subject> — <start of the text>`
  (plain text, one line, 180 characters at most), tag `mail:<thread id>` (a new message replaces the thread's
  notification and alerts again), URL `/mail/t/<thread id>?workspace=<id>`. The at-tab rule is the chat rule: at an
  open tab the tab shows it and browsers get no push; iPhones always get it. Logs: `push sent` / `push skipped` with
  `kind=mail` and the tag (no subject or text).
- Inbox item: kind `mail_received`, one for each thread and reader (`mail_thread_id`), moved up and unread again by
  each new message; `actor_github_login` holds the sender's address. The list shows it only to clients that ask with
  `?mail=true` (the web), and only while the user still reads the mailbox. Reading the thread in the mail app
  (`PATCH …/mail/threads/{id}` or `…/bulk` with `read: true`) reads the user's item.
- iPhone app (no mail screens yet): a tap opens Home in the mail's workspace; the app badge leaves mail items out.
- Agents: `mail_read` reads a thread without marking it read for the person (`GetThread` writes nothing).

Migration `20261210191104_mail_notifications` (kind `mail_received`, `notifications.mail_thread_id`,
`notification_prefs.mail`); rollback SQL in `scripts/rollback/`.
