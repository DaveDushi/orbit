package mailstore

// Fork: mail notifications (docs/mail-notifications.md). The ingest tells a listener (push.MailDelivered) of each
// message it filed, after the commit; reading a thread in the mail app reads its inbox items.

import (
	"bufio"
	"bytes"
	"context"
	"log/slog"
	"net/textproto"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Delivered is a received message the ingest filed now: the mailboxes and threads that got it.
type Delivered struct {
	WorkspaceID id.ID
	MessageID   id.ID
	Deliveries  []Delivery
	// Bulk: a mailing list or marketing message (List-Unsubscribe, or Precedence bulk, list or junk).
	Bulk bool
}

// OnDelivered sets the listener of filed messages; set once at start, before the ingest jobs run.
func (s *Store) OnDelivered(listener func(ctx context.Context, delivered Delivered)) {
	s.delivered = listener
}

// notifyDelivered tells the listener; nothing when there is none or no mailbox got the message.
func (s *Store) notifyDelivered(ctx context.Context, delivered Delivered) {
	if s.delivered != nil && len(delivered.Deliveries) > 0 {
		s.delivered(ctx, delivered)
	}
}

// IsBulk is whether the headers of raw mark a mailing list or marketing message: a List-Unsubscribe header, or
// Precedence bulk, list or junk. Only the header block is read.
func IsBulk(raw []byte) bool {
	header, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil && len(header) == 0 {
		return false
	}
	if header.Get("List-Unsubscribe") != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(header.Get("Precedence"))) {
	case "bulk", "list", "junk":
		return true
	}
	return false
}

// noReplyLocals are the local parts of senders that never read a reply (no-reply and bounce addresses).
var noReplyLocals = []string{"noreply", "no-reply", "donotreply", "do-not-reply", "mailer-daemon"}

// BulkMessage is whether a received message is bulk for the PAs' mail checks: IsBulk, or a no-reply sender.
func BulkMessage(raw []byte, from *mail.Mailbox) bool {
	if IsBulk(raw) {
		return true
	}
	if from == nil {
		return false
	}
	local, _, _ := strings.Cut(strings.ToLower(from.Address), "@")
	return slices.Contains(noReplyLocals, local)
}

// ReadMailItems marks the user's unread inbox items of these threads read (the user read them in the mail app).
// Only the user's own items change. A failure costs the read mark only.
func (s *Store) ReadMailItems(ctx context.Context, workspaceID, userID id.ID, threadIDs []id.ID) {
	if len(threadIDs) == 0 {
		return
	}
	query := db.NewSqlBuilder("UPDATE notifications SET read_at = ")
	query.PushBind(int64(timestamp.Now())).Push(" WHERE workspace_id = ").PushBind(workspaceID.String()).
		Push(" AND recipient_user_id = ").PushBind(userID.String()).
		Push(" AND read_at IS NULL AND mail_thread_id IN (")
	list := query.Separated(", ")
	for _, threadID := range threadIDs {
		list.PushBind(threadID.String())
	}
	query.Push(")")
	result, err := s.database.Pool().ExecContext(ctx, query.SQL(), query.Args()...)
	if err != nil {
		slog.Warn("mail inbox items read", "error", err.Error())
		return
	}
	if changed, err := result.RowsAffected(); err == nil && changed > 0 {
		live.Of(s.database).Signal(workspaceID, live.Users(userID), "inbox", map[string]any{"type": "changed"})
	}
}
