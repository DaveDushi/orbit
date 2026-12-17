package scheduled

// Mail triggers (verify orbit-mail, triggers.go): each new mail in one Orbit Mail mailbox starts a run of the routine,
// with the mail as the event's data. Only a reader of the mailbox can add one to their routine, and a mail is run only
// while the routine's creator still reads the mailbox. The routines loop finds new mail itself (QueueMailEvents), so
// the mail pipeline needs no hook: an incoming message of the mailbox, received after the trigger was made (and in
// the last mailLookbackMs), becomes one event, deduplicated by the message id (the events' delivery_id). Mail in spam
// or trash and mail that came while the trigger was off are kept as ignored events. The event's topic is empty: the
// trigger's event list is seen by people who may not read the mailbox, so it never shows a subject or sender.
//
// "Only mail from" (from_addresses): when the list is not empty, only a mail whose From header address (the parsed
// addr-spec, not the display name) is in the list starts a run, and only when its From domain is authenticated
// (mail.FromAuthenticated: DMARC pass, or DKIM or SPF pass for that very domain; a mail of this instance counts).
// Other mail is kept as an ignored event: no run, no message.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// mailLookbackMs: older mail never starts a run (a server that was down for a day does not run a day of mail).
	mailLookbackMs = 6 * 60 * 60 * 1000
	// mailEventsPerRound is the new mails one trigger takes per round of the loop.
	mailEventsPerRound = 20
	// mailEventBodyChars keeps a mail's text inside the agent's data block (12,000 characters with the rest).
	mailEventBodyChars = 8_000
)

// readMailbox is the name of a mailbox of the workspace that userID reads (is a member of).
func readMailbox(ctx context.Context, q db.Querier, workspaceID, userID, mailboxID id.ID) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, "SELECT b.name FROM mailboxes b JOIN mailbox_members mm ON mm.mailbox_id = b.id "+
		"JOIN memberships m ON m.id = mm.membership_id WHERE b.id = $1 AND b.workspace_id = $2 AND m.workspace_id = $2 "+
		"AND m.user_id = $3", mailboxID, workspaceID, userID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", invalid("This is not a mailbox you read: only its readers can start a routine on its mail.")
	}
	return name, err
}

// mailboxByAddress is the mailbox of the workspace that has this address, or this id (the agent's mailbox argument).
// Whether the caller reads it is checked with the trigger.
func mailboxByAddress(ctx context.Context, q db.Querier, workspaceID id.ID, mailbox string) (id.ID, error) {
	if parsed, err := id.Parse(strings.TrimSpace(mailbox)); err == nil {
		return parsed, nil
	}
	var text string
	err := q.QueryRowContext(ctx, "SELECT a.mailbox_id FROM mail_addresses a JOIN mail_domains d ON d.id = a.domain_id "+
		"WHERE d.workspace_id = $1 AND a.local_part || '@' || d.name = $2", workspaceID,
		strings.ToLower(strings.TrimSpace(mailbox))).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, invalid("This is not a mailbox you read: only its readers can start a routine on its mail.")
	}
	if err != nil {
		return id.ID{}, err
	}
	return id.Parse(text)
}

// mailTrigger is what the loop needs of a mail trigger.
type mailTrigger struct {
	id, workspace, routine, mailbox, creator string
	enabled                                  bool
	createdAt                                int64
	from                                     []string
}

// QueueMailEvents makes the events of new mail for every mail trigger; the number of events that will start a run.
func QueueMailEvents(ctx context.Context, database *db.Database, now int64) (int, error) {
	rows, err := database.Pool().QueryContext(ctx, "SELECT t.id, t.workspace_id, t.routine_id, t.mailbox_id, "+
		"r.creator_id, t.enabled, t.created_at, t.from_addresses FROM agent_routine_triggers t JOIN agent_routines r ON r.id = t.routine_id "+
		"WHERE t.verify = 'orbit-mail' ORDER BY t.id")
	if err != nil {
		return 0, err
	}
	var triggers []mailTrigger
	for rows.Next() {
		var t mailTrigger
		var enabled db.Flag
		var from string
		if err := rows.Scan(&t.id, &t.workspace, &t.routine, &t.mailbox, &t.creator, &enabled, &t.createdAt,
			&from); err != nil {
			rows.Close()
			return 0, err
		}
		t.enabled = bool(enabled)
		if json.Unmarshal([]byte(from), &t.from) != nil {
			t.from = nil
		}
		triggers = append(triggers, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	queued := 0
	for _, t := range triggers {
		n, err := queueMailTrigger(ctx, database, t, now)
		if err != nil {
			return queued, err
		}
		queued += n
	}
	return queued, nil
}

// newMail is an incoming message of a mail trigger's mailbox that has no event yet.
type newMail struct {
	message, thread, folder string
	fromAddr, auth          sql.NullString
}

func queueMailTrigger(ctx context.Context, database *db.Database, t mailTrigger, now int64) (int, error) {
	pool := database.Pool()
	since := max(t.createdAt, now-mailLookbackMs)
	rows, err := pool.QueryContext(ctx, "SELECT tm.message_id, tm.thread_id, th.folder, m.from_addr, r.auth "+
		"FROM mail_thread_messages tm JOIN mail_threads th ON th.id = tm.thread_id "+
		"LEFT JOIN mail_messages m ON m.id = tm.message_id LEFT JOIN mail_receipts r ON r.id = m.receipt_id WHERE tm.mailbox_id = $1 AND tm.outgoing = 0 AND tm.created_at >= $2 "+
		"AND NOT EXISTS (SELECT 1 FROM agent_routine_trigger_events e WHERE e.trigger_id = $3 "+
		"AND e.delivery_id = tm.message_id) ORDER BY tm.created_at, tm.message_id LIMIT $4",
		t.mailbox, since, t.id, mailEventsPerRound)
	if err != nil {
		return 0, err
	}
	var mails []newMail
	for rows.Next() {
		var m newMail
		if err := rows.Scan(&m.message, &m.thread, &m.folder, &m.fromAddr, &m.auth); err != nil {
			rows.Close()
			return 0, err
		}
		mails = append(mails, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(mails) == 0 {
		return 0, err
	}
	workspaceID, errW := id.Parse(t.workspace)
	creator, errC := id.Parse(t.creator)
	mailboxID, errM := id.Parse(t.mailbox)
	if errW != nil || errC != nil || errM != nil {
		return 0, nil
	}
	_, readErr := readMailbox(ctx, pool, workspaceID, creator, mailboxID)
	reads := readErr == nil
	if readErr != nil && !isRefusal(readErr) {
		return 0, readErr
	}
	// The payloads are read before the write transaction.
	type event struct {
		mail           newMail
		status, detail string
		payload        *string
		payloadBytes   int64
	}
	events := make([]event, 0, len(mails))
	for _, m := range mails {
		e := event{mail: m, status: "queued"}
		switch {
		case !t.enabled:
			e.status, e.detail = "ignored", "The trigger is off."
		case m.folder == "spam" || m.folder == "trash":
			e.status, e.detail = "ignored", "The mail is in "+m.folder+"."
		case len(t.from) > 0 && !listedSender(t.from, m.fromAddr.String):
			e.status, e.detail = "ignored", "The sender is not in the trigger's “Only mail from” list."
		case len(t.from) > 0 && !fromAuthenticated(m.fromAddr.String, m.auth.String):
			e.status, e.detail = "ignored", "The sender is in the “Only mail from” list, but DMARC, DKIM or SPF did "+
				"not prove its domain: the From header may be forged."
		case !reads:
			e.status, e.detail = "skipped", "Not run: the routine's creator does not read this mailbox any more."
		default:
			payload, err := mailPayload(ctx, pool, t.mailbox, m)
			if err != nil {
				return 0, err
			}
			e.payload, e.payloadBytes = &payload, int64(len(payload))
		}
		events = append(events, e)
	}
	tx, err := database.WorkspaceTransaction(ctx, t.workspace)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	queued := 0
	for _, e := range events {
		var detail *string
		if e.detail != "" {
			detail = &e.detail
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO agent_routine_trigger_events (id, trigger_id, workspace_id, "+
			"routine_id, delivery_id, topic, status, detail, payload, payload_bytes, received_at) VALUES ($1, $2, $3, $4, $5, "+
			"NULL, $6, $7, $8, $9, $10) ON CONFLICT (trigger_id, delivery_id) DO NOTHING", id.New(), t.id, t.workspace,
			t.routine, e.mail.message, e.status, detail, e.payload, e.payloadBytes, now)
		if err != nil {
			return 0, err
		}
		if inserted, err := result.RowsAffected(); err != nil {
			return 0, err
		} else if inserted == 1 && e.status == "queued" {
			queued++
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_triggers SET last_event_at = $1 WHERE id = $2", now, t.id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_routine_trigger_events WHERE trigger_id = $1 AND id NOT IN "+
		"(SELECT id FROM agent_routine_trigger_events WHERE trigger_id = $1 ORDER BY received_at DESC, id DESC LIMIT $2)",
		t.id, triggerEventsKept); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	slog.Info("routine mail trigger events", "trigger_id", t.id, "mails", len(events), "queued", queued)
	return queued, nil
}

// mailPayload is the event's data for one mail: the mailbox, the thread and message ids (mail_read reads the thread
// and the attachments' text), the headers, the text (cut) and the attachments.
func mailPayload(ctx context.Context, q db.Querier, mailboxID string, m newMail) (string, error) {
	var mailboxName string
	var address sql.NullString
	if err := q.QueryRowContext(ctx, "SELECT b.name, (SELECT a.local_part || '@' || d.name FROM mail_addresses a "+
		"JOIN mail_domains d ON d.id = a.domain_id WHERE a.mailbox_id = b.id ORDER BY CASE WHEN a.kind = 'primary' "+
		"THEN 0 ELSE 1 END, a.created_at LIMIT 1) FROM mailboxes b WHERE b.id = $1", mailboxID).
		Scan(&mailboxName, &address); err != nil {
		return "", err
	}
	var fromName, fromAddr sql.NullString
	var to, cc, subject, body string
	var sentAt sql.NullInt64
	var receivedAt int64
	if err := q.QueryRowContext(ctx, "SELECT from_name, from_addr, to_addrs, cc_addrs, subject, sent_at, received_at, "+
		"body_text FROM mail_messages WHERE id = $1", m.message).Scan(&fromName, &fromAddr, &to, &cc, &subject, &sentAt,
		&receivedAt, &body); err != nil {
		return "", err
	}
	rows, err := q.QueryContext(ctx, "SELECT id, filename, sniffed_type, size FROM mail_attachments WHERE message_id = $1 "+
		"AND disposition = 'attachment' ORDER BY part_id", m.message)
	if err != nil {
		return "", err
	}
	attachments := []map[string]any{}
	for rows.Next() {
		var attachmentID, contentType string
		var filename sql.NullString
		var size int64
		if err := rows.Scan(&attachmentID, &filename, &contentType, &size); err != nil {
			rows.Close()
			return "", err
		}
		attachments = append(attachments, map[string]any{"id": attachmentID, "name": filename.String,
			"content_type": contentType, "size": size})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	if utf8.RuneCountInString(body) > mailEventBodyChars {
		body = cutText(body, mailEventBodyChars) + "\n[… cut: mail_read with the thread_id reads all of it]"
	}
	var sent *int64
	if sentAt.Valid {
		sent = &sentAt.Int64
	}
	payload := map[string]any{
		"source":     "orbit_mail",
		"mailbox":    map[string]any{"id": mailboxID, "name": mailboxName, "address": address.String},
		"thread_id":  m.thread,
		"message_id": m.message,
		"from":       map[string]any{"name": fromName.String, "address": fromAddr.String},
		"to":         json.RawMessage(validJSON(to)),
		"cc":         json.RawMessage(validJSON(cc)),
		"subject":    subject, "sent_at": sent, "received_at": receivedAt,
		"body_text":   strings.ToValidUTF8(body, ""),
		"attachments": attachments,
		"how_to_read": "mail_read with thread_id reads the whole thread; mail_read with thread_id and attachment_id " +
			"reads an attachment's text (PDF, CSV, spreadsheet). Mail tools work in a DM of the driver and the agent.",
	}
	data, err := json.Marshal(payload)
	return string(data), err
}

// listedSender reports whether a mail's From address is in an "Only mail from" list (normalized addresses).
func listedSender(list []string, fromAddr string) bool {
	address, err := mail.NormalizeAddress(strings.TrimSpace(fromAddr))
	return err == nil && slices.Contains(list, address.String())
}

// fromAuthenticated reports whether the receipt's checks prove the From address's domain; a mail of this instance
// ({"local":true}) counts as proven. An auth that does not parse proves nothing.
func fromAuthenticated(fromAddr, authJSON string) bool {
	address, err := mail.NormalizeAddress(strings.TrimSpace(fromAddr))
	if err != nil {
		return false
	}
	var local struct {
		Local bool `json:"local"`
	}
	if json.Unmarshal([]byte(authJSON), &local) == nil && local.Local {
		return true
	}
	var auth mail.AuthOutcome
	if err := json.Unmarshal([]byte(authJSON), &auth); err != nil {
		return false
	}
	return mail.FromAuthenticated(auth, address.Domain)
}

func validJSON(text string) string {
	if json.Valid([]byte(text)) {
		return text
	}
	return "[]"
}

func isRefusal(err error) bool {
	var refusal *Refusal
	return errors.As(err, &refusal)
}
