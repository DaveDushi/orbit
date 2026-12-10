package push

// Fork: mail notifications (docs/mail-notifications.md). A message the ingest files into a mailbox's Inbox notifies
// each reader (member) of that mailbox: an inbox item (one for each thread, moved up and unread again by each new
// message) and a push, as a chat message does. No push for Spam or Trash, for a message from an address of one of the
// reader's own mailboxes (a local send), or for bulk mail (the inbox item only).

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// mailSenderChars is the most of the sender's address an inbox item keeps (actor_github_login).
const mailSenderChars = 100

// MailDelivered notifies the readers of each mailbox that got the message in its Inbox. Errors are logged: the
// mail is stored, and the mail app shows it.
func (s *Service) MailDelivered(ctx context.Context, delivered mailstore.Delivered) {
	if err := s.mailDelivered(ctx, delivered); err != nil {
		slog.Warn("mail push", "error", err.Error())
	}
}

func (s *Service) mailDelivered(ctx context.Context, delivered mailstore.Delivered) error {
	pool := s.database.Pool()
	var fromName, fromAddr sql.NullString
	var subject, snippet string
	err := pool.QueryRowContext(ctx, "SELECT from_name, from_addr, subject, snippet FROM mail_messages "+
		"WHERE id = $1 AND workspace_id = $2", delivered.MessageID.String(), delivered.WorkspaceID.String()).
		Scan(&fromName, &fromAddr, &subject, &snippet)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	sender := strings.ToLower(strings.TrimSpace(fromAddr.String))
	notice := mailNotice(fromName.String, sender, subject, snippet)
	for _, delivery := range delivered.Deliveries {
		readers, err := s.mailReaders(ctx, delivered.WorkspaceID, delivery.ThreadID, sender)
		if err != nil {
			return err
		}
		tag := "mail:" + delivery.ThreadID.String()
		n := notice
		n.Tag = tag
		n.URL = "/mail/t/" + delivery.ThreadID.String() + "?workspace=" + delivered.WorkspaceID.String()
		var listed []id.ID
		var pushed []id.ID
		for _, r := range readers {
			if r.own {
				slog.Info("push skipped", "user_id", r.userID.String(), "kind", string(Mail), "tag", tag,
					"reason", "the reader sent it from one of their own mailboxes")
				continue
			}
			// A guest has no inbox.
			if !r.guest {
				listed = append(listed, r.userID)
			}
			if delivered.Bulk {
				slog.Info("push skipped", "user_id", r.userID.String(), "kind", string(Mail), "tag", tag,
					"reason", "bulk mail (List-Unsubscribe or Precedence)")
				continue
			}
			pushed = append(pushed, r.userID)
		}
		// The inbox first: it shows the message when the push arrives.
		s.listMail(ctx, delivered.WorkspaceID, delivery.ThreadID, sender, listed)
		for _, userID := range pushed {
			if err := s.Notify(ctx, userID, Mail, n); err != nil {
				slog.Warn("mail push", "error", err.Error())
			}
		}
	}
	return nil
}

// mailNotice is the title and the body of a new mail's notification: "Ada Lovelace · Mail" (the address without a
// name), and the subject with the start of the text on one line. The snippet is plain text already.
func mailNotice(name, address, subject, snippet string) Notice {
	who := strings.Join(strings.Fields(name), " ")
	if who == "" {
		who = address
	}
	if who == "" {
		who = "Someone"
	}
	subject = strings.Join(strings.Fields(subject), " ")
	if subject == "" {
		subject = "(no subject)"
	}
	body := subject
	if text := strings.Join(strings.Fields(snippet), " "); text != "" {
		body += " — " + text
	}
	return Notice{Title: who + " · Mail", Body: short(body, bodyChars), Sound: Mail.sound()}
}

// mailReader is a member of the mailbox of a thread in its Inbox.
type mailReader struct {
	userID id.ID
	guest  bool
	// own: sender is an address of a mailbox the reader is a member of.
	own bool
}

// mailReaders is the members of the thread's mailbox, while the thread is in its Inbox and the mailbox is active;
// none for Spam, Trash or Archive. Only the members of that one mailbox: no admin of the workspace is added.
func (s *Service) mailReaders(ctx context.Context, workspaceID, threadID id.ID, sender string) ([]mailReader, error) {
	rows, err := s.database.Pool().QueryContext(ctx,
		"SELECT ms.user_id, ms.role, "+
			"EXISTS (SELECT 1 FROM mail_addresses a JOIN mail_domains d ON d.id = a.domain_id "+
			"JOIN mailbox_members own ON own.mailbox_id = a.mailbox_id "+
			"JOIN memberships om ON om.id = own.membership_id "+
			"WHERE om.user_id = ms.user_id AND a.local_part || '@' || d.name = $1) AS own "+
			"FROM mail_threads t JOIN mailboxes mb ON mb.id = t.mailbox_id "+
			"JOIN mailbox_members mm ON mm.mailbox_id = t.mailbox_id "+
			"JOIN memberships ms ON ms.id = mm.membership_id AND ms.workspace_id = t.workspace_id "+
			"WHERE t.id = $2 AND t.workspace_id = $3 AND t.folder = 'inbox' AND mb.status = 'active' "+
			"ORDER BY ms.user_id", sender, threadID.String(), workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var readers []mailReader
	for rows.Next() {
		var userID, role string
		var own db.Flag
		if err := rows.Scan(&userID, &role, &own); err != nil {
			return nil, err
		}
		parsed, err := id.Parse(userID)
		if err != nil {
			continue
		}
		readers = append(readers, mailReader{userID: parsed, guest: role == "guest", own: bool(own)})
	}
	return readers, rows.Err()
}

// listMail writes the inbox item of the thread for each user: one item for each thread, moved up and unread again
// by a new message. The sender's address stands for the actor. The items are pushed already. A failure costs the
// item only.
func (s *Service) listMail(ctx context.Context, workspaceID, threadID id.ID, sender string, users []id.ID) {
	if len(users) == 0 {
		return
	}
	actor := short(sender, mailSenderChars)
	if actor == "" {
		actor = "unknown sender"
	}
	now := timestamp.Now()
	var changed []id.ID
	for _, userID := range users {
		key := workspaceID.String() + ":" + userID.String() + ":mail_received:" + threadID.String()
		if _, err := s.database.Pool().ExecContext(ctx,
			"INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_github_login, kind, "+
				"mail_thread_id, dedupe_key, created_at, pushed_at) "+
				"VALUES ($1, $2, $3, $4, 'mail_received', $5, $6, $7, $8) "+
				"ON CONFLICT (dedupe_key) DO UPDATE SET actor_github_login = excluded.actor_github_login, "+
				"created_at = excluded.created_at, read_at = NULL",
			id.New(), workspaceID, userID, actor, threadID, key, now, now); err != nil {
			slog.Warn("mail inbox item", "error", err.Error())
			continue
		}
		changed = append(changed, userID)
	}
	if len(changed) > 0 {
		s.hub.Signal(workspaceID, live.Users(changed...), "inbox", map[string]any{"type": "changed"})
	}
}
