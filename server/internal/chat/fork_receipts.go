package chat

// fork_receipts.go (fork): read receipts in DMs and group DMs, as in Microsoft Teams. Under the sender's own
// messages the apps show Sent (stored), Delivered (a client of the recipient received it) or Seen (the recipient read
// it; in a group DM: every other member). Channels have none.
//
// Two positions per member, not rows per message: delivered_message_id (the newest message when a client of the
// member last said "received", POST …/chat/delivered) and seen_message_id (the newest message the member read: a read
// of the conversation, a message the member sent, or an agent that took the message for a run). Both only move
// forward. A changed position goes to the other members as a "receipts" signal (not a numbered chat event: older
// apps ignore the topic); an app reads the positions again when it opens a DM.
//
// Privacy (Teams' rule): a person with "Send read receipts" off (users.chat_read_receipts = 0) records no seen
// position and sees no one's: they still see Delivered.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// ReceiptsTopic is the live topic of receipt signals.
const ReceiptsTopic = "receipts"

// maxDeliveredBatch is the most DMs one "received" call moves; the next call takes the rest.
const maxDeliveredBatch = 200

// ReceiptRecord is how far another member of a DM got.
type ReceiptRecord struct {
	UserID             id.ID             `json:"user_id"`
	DeliveredMessageID *id.ID            `json:"delivered_message_id"`
	DeliveredAt        *timestamp.Millis `json:"delivered_at"`
	// Null when that member or the caller has read receipts off.
	SeenMessageID *id.ID            `json:"seen_message_id"`
	SeenAt        *timestamp.Millis `json:"seen_at"`
}

// ReceiptsRecord is the receipts of a conversation for the caller.
type ReceiptsRecord struct {
	ConversationID id.ID `json:"conversation_id"`
	// The conversation shows receipts: a DM with someone else or a group DM (never a channel or the self DM).
	Enabled bool `json:"enabled"`
	// The caller sees Seen: their own "Send read receipts" is on.
	Seen    bool            `json:"seen"`
	Members []ReceiptRecord `json:"members"`
}

// receiptChange is a member whose position moved in a conversation.
type receiptChange struct {
	conversationID id.ID
	userID         id.ID
}

// receiptsDm is the condition that the conversation c shows receipts: a DM or group DM with someone else.
const receiptsDm = "c.kind = 'dm' AND c.dm_key LIKE '%,%'"

// recordSeen moves userID's seen position in a DM to messageID (never back) and notes the change for the other
// members. Nothing for a channel, the self DM, or a person with read receipts off.
func recordSeen(ctx context.Context, q db.Querier, e *events, conversationID, userID id.ID, messageID *id.ID) error {
	if messageID == nil {
		return nil
	}
	result, err := q.ExecContext(ctx,
		"UPDATE chat_members SET seen_message_id = $1, seen_at = $2 "+
			"WHERE conversation_id = $3 AND user_id = $4 AND (seen_message_id IS NULL OR seen_message_id < $1) "+
			"AND EXISTS (SELECT 1 FROM chat_conversations c WHERE c.id = $3 AND "+receiptsDm+") "+
			"AND EXISTS (SELECT 1 FROM users u WHERE u.id = $4 AND u.chat_read_receipts = 1)",
		*messageID, timestamp.Now(), conversationID, userID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	e.receipts = append(e.receipts, receiptChange{conversationID, userID})
	return nil
}

// Receipts is the positions of the other members of a conversation the caller is a member of.
func (s *Store) Receipts(ctx context.Context, workspaceID, actorID, conversationID id.ID) (*ReceiptsRecord, error) {
	pool := s.db.Pool()
	a, err := loadAccess(ctx, pool, workspaceID, actorID, conversationID)
	if err != nil {
		return nil, err
	}
	if _, err := a.requireMember(); err != nil {
		return nil, err
	}
	record := &ReceiptsRecord{ConversationID: conversationID, Members: []ReceiptRecord{}}
	if a.conversation.Kind != KindDm || a.conversation.SelfDm {
		return record, nil
	}
	members, err := receiptRows(ctx, pool, conversationID)
	if err != nil {
		return nil, err
	}
	record.Enabled = true
	for _, m := range members {
		if m.userID == actorID {
			record.Seen = m.sends
		}
	}
	for _, m := range members {
		if m.userID != actorID {
			record.Members = append(record.Members, m.record(record.Seen))
		}
	}
	return record, nil
}

// receiptRow is one member's positions and setting.
type receiptRow struct {
	userID             id.ID
	deliveredMessageID *id.ID
	deliveredAt        *timestamp.Millis
	seenMessageID      *id.ID
	seenAt             *timestamp.Millis
	sends              bool
}

// record is the row as a viewer sees it: the seen position only when both send read receipts.
func (r receiptRow) record(viewerSees bool) ReceiptRecord {
	record := ReceiptRecord{UserID: r.userID, DeliveredMessageID: r.deliveredMessageID, DeliveredAt: r.deliveredAt}
	if viewerSees && r.sends {
		record.SeenMessageID, record.SeenAt = r.seenMessageID, r.seenAt
	}
	return record
}

func receiptRows(ctx context.Context, q db.Querier, conversationID id.ID) ([]receiptRow, error) {
	rows, err := q.QueryContext(ctx,
		"SELECT m.user_id, m.delivered_message_id, m.delivered_at, m.seen_message_id, m.seen_at, u.chat_read_receipts "+
			"FROM chat_members m JOIN users u ON u.id = m.user_id WHERE m.conversation_id = $1 "+
			"ORDER BY m.joined_at, m.user_id", conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []receiptRow
	for rows.Next() {
		var r receiptRow
		var sends db.Flag
		if err := rows.Scan(&r.userID, &r.deliveredMessageID, &r.deliveredAt, &r.seenMessageID, &r.seenAt,
			&sends); err != nil {
			return nil, err
		}
		r.sends = bool(sends)
		list = append(list, r)
	}
	return list, rows.Err()
}

// MarkDelivered: a client of the caller is connected and has every message of its DMs. Moves the delivered
// position of each DM with a newer message (at most maxDeliveredBatch) to its newest message.
func (s *Store) MarkDelivered(ctx context.Context, workspaceID, actorID id.ID) ([]receiptChange, error) {
	if _, err := loadActor(ctx, s.db.Pool(), workspaceID, actorID); err != nil {
		return nil, err
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	conversations, err := scanIDs(ctx, tx,
		"SELECT m.conversation_id FROM chat_members m JOIN chat_conversations c ON c.id = m.conversation_id "+
			"WHERE m.workspace_id = $1 AND m.user_id = $2 AND "+receiptsDm+" AND c.last_message_at IS NOT NULL "+
			"AND (m.delivered_at IS NULL OR c.last_message_at >= m.delivered_at) "+
			"ORDER BY c.last_message_at DESC LIMIT $3",
		workspaceID, actorID, int64(maxDeliveredBatch))
	if err != nil {
		return nil, err
	}
	now := timestamp.Now()
	var changes []receiptChange
	for _, conversationID := range conversations {
		newest, err := newestMainID(ctx, tx, conversationID)
		if err != nil {
			return nil, err
		}
		if newest == nil {
			continue
		}
		var moved db.Flag
		if err := tx.QueryRowContext(ctx,
			"SELECT delivered_message_id IS NULL OR delivered_message_id < $1 FROM chat_members "+
				"WHERE conversation_id = $2 AND user_id = $3", *newest, conversationID, actorID).Scan(&moved); err != nil {
			return nil, err
		}
		// delivered_at moves also when the position stays (the newest message was deleted): the next call skips it.
		if _, err := tx.ExecContext(ctx,
			"UPDATE chat_members SET delivered_at = $1, delivered_message_id = CASE "+
				"WHEN delivered_message_id IS NULL OR delivered_message_id < $2 THEN $2 ELSE delivered_message_id END "+
				"WHERE conversation_id = $3 AND user_id = $4", now, *newest, conversationID, actorID); err != nil {
			return nil, err
		}
		if moved {
			changes = append(changes, receiptChange{conversationID, actorID})
		}
	}
	return changes, tx.Commit()
}

// SeenByAgent: an agent took messageID for a run (or a steer). In a DM or group DM the message counts as seen
// by the agent, and the other members are told.
func (s *Store) SeenByAgent(ctx context.Context, agentUserID, messageID id.ID) error {
	var conversationID, workspaceID id.ID
	err := s.db.Pool().QueryRowContext(ctx,
		"SELECT c.id, c.workspace_id FROM chat_messages m JOIN chat_conversations c ON c.id = m.conversation_id "+
			"WHERE m.id = $1 AND (m.thread_root_id IS NULL OR m.also_in_channel = 1) AND "+receiptsDm,
		messageID).Scan(&conversationID, &workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	e := &events{}
	if err := recordSeen(ctx, tx, e, conversationID, agentUserID, &messageID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.signalReceipts(ctx, workspaceID, e.receipts)
	return nil
}

// ReadReceiptsEnabled is whether the user sends (and sees) read receipts.
func (s *Store) ReadReceiptsEnabled(ctx context.Context, userID id.ID) (bool, error) {
	var on db.Flag
	err := s.db.Pool().QueryRowContext(ctx, "SELECT chat_read_receipts FROM users WHERE id = $1", userID).Scan(&on)
	return bool(on), err
}

// SetReadReceipts turns the user's read receipts on or off (one row of the user's own: no shared write lock).
func (s *Store) SetReadReceipts(ctx context.Context, userID id.ID, on bool) error {
	_, err := s.db.Pool().ExecContext(ctx, "UPDATE users SET chat_read_receipts = $1 WHERE id = $2", db.Flag(on), userID)
	return err
}

// receiptSignal is the frame of a moved position.
type receiptSignal struct {
	Type           string        `json:"type"`
	ConversationID id.ID         `json:"conversation_id"`
	Receipt        ReceiptRecord `json:"receipt"`
}

// signalReceipts tells the other members of each conversation the member's new position, each as they may see it.
// Read after the commit, outside a transaction; a failure only costs the live update.
func (s *Store) signalReceipts(ctx context.Context, workspaceID id.ID, changes []receiptChange) {
	hub := live.Of(s.db)
	for _, change := range changes {
		rows, err := receiptRows(ctx, s.db.Pool(), change.conversationID)
		if err != nil {
			slog.Warn("chat receipts for the live socket", "error", err.Error())
			return
		}
		var changed *receiptRow
		for i := range rows {
			if rows[i].userID == change.userID {
				changed = &rows[i]
			}
		}
		if changed == nil {
			continue
		}
		var seeing, blind []id.ID
		for _, r := range rows {
			switch {
			case r.userID == change.userID:
			case r.sends:
				seeing = append(seeing, r.userID)
			default:
				blind = append(blind, r.userID)
			}
		}
		for _, group := range []struct {
			users []id.ID
			sees  bool
		}{{seeing, true}, {blind, false}} {
			if len(group.users) > 0 {
				hub.Signal(workspaceID, live.Users(group.users...), ReceiptsTopic, receiptSignal{
					Type: "receipt", ConversationID: change.conversationID, Receipt: changed.record(group.sees)})
			}
		}
	}
}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, h *routes) {
		const ws = "/api/v1/workspaces/{workspace_id}"
		r.HandleUndocumented("GET "+ws+"/chat/conversations/{conversation_id}/receipts", h.receipts)
		r.HandleUndocumented("POST "+ws+"/chat/delivered", h.delivered)
		r.HandleUndocumented("GET "+ws+"/chat/read-receipts", h.readReceiptsSetting)
		r.HandleUndocumented("PUT "+ws+"/chat/read-receipts", h.setReadReceiptsSetting)
	})
}

func (h *routes) receipts(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	conversationID, err := pathID(c, "conversation_id")
	if err != nil {
		return err
	}
	record, err := h.store.Receipts(c.Context(), k.workspaceID, k.actorID, conversationID)
	return read(c, record, err)
}

// delivered: the caller's client has every message of its DMs (it connected, or a message came on its socket).
func (h *routes) delivered(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	changes, err := h.store.MarkDelivered(context.WithoutCancel(c.Context()), k.workspaceID, k.actorID)
	if err != nil {
		return problem(err)
	}
	h.store.signalReceipts(c.Context(), k.workspaceID, changes)
	return c.NoContent()
}

type readReceiptsBody struct {
	Enabled bool `json:"enabled"`
}

func (h *routes) readReceiptsSetting(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	if _, err := loadActor(c.Context(), h.store.db.Pool(), k.workspaceID, k.actorID); err != nil {
		return problem(err)
	}
	on, err := h.store.ReadReceiptsEnabled(c.Context(), k.actorID)
	return read(c, readReceiptsBody{Enabled: on}, err)
}

func (h *routes) setReadReceiptsSetting(c *httpx.Ctx) error {
	var body readReceiptsBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	if _, err := loadActor(c.Context(), h.store.db.Pool(), k.workspaceID, k.actorID); err != nil {
		return problem(err)
	}
	if err := h.store.SetReadReceipts(c.Context(), k.actorID, body.Enabled); err != nil {
		return problem(err)
	}
	return c.OK(body)
}
