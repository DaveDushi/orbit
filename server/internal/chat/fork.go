package chat

// Fork: chat features of the Rust fork that upstream lacks: deleting a DM for good (repositories/chat/
// conversations.rs delete_dm, dm_deletion), "Can read this channel" on a webhook (webhooks.rs set_webhook_read)
// and the caller's sent actions on an agent card (interactions.rs sent_agent_actions).

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// purgeChatDriveFolders deletes the Drive folders of a conversation that is deleted for good, in its transaction,
// and returns how many Drive nodes went. nil deletes none; the Drive package (S5) sets it with SetChatDrivePurge.
var purgeChatDriveFolders func(ctx context.Context, tx *sql.Tx, workspaceID, conversationID id.ID,
	now timestamp.Millis) (int64, error)

// SetChatDrivePurge sets how a DM deleted for good purges its Drive folders (drive::purge_chat_folders).
func SetChatDrivePurge(purge func(ctx context.Context, tx *sql.Tx, workspaceID, conversationID id.ID,
	now timestamp.Millis) (int64, error)) {
	purgeChatDriveFolders = purge
}

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, h *routes) {
		const ws = "/api/v1/workspaces/{workspace_id}"
		r.Handle("GET "+ws+"/chat/conversations/{conversation_id}/deletion", h.dmDeletion)
		r.Handle("DELETE "+ws+"/chat/conversations/{conversation_id}", h.deleteDm)
		r.Handle("PUT "+ws+"/chat/conversations/{conversation_id}/webhooks/{webhook_id}/read", h.setWebhookRead)
		r.Handle("GET "+ws+"/chat/messages/{message_id}/actions", h.listSentActions)
	})
}

// located is the webhook with its read URL on the hooks origin, when its secret can read the channel.
func (h *routes) located(webhook WebhookRecord) WebhookRecord {
	webhook.MessagesURL = nil
	if webhook.Events || webhook.CanRead {
		url := strings.TrimRight(h.services.PublicOrigin, "/") + "/api/v1/hooks/chat/" + webhook.ID.String() +
			"/messages"
		webhook.MessagesURL = &url
	}
	return webhook
}

// ---- deleting a DM ------------------------------------------------------------------------------------------

// DmDeletionRecord is what deleting a DM for good removes.
type DmDeletionRecord struct {
	// Messages and thread replies.
	Messages int64 `json:"messages"`
	// Files sent in it and the files of its Drive folder.
	Files int64 `json:"files"`
}

// requireDeletableDm: a DM can be deleted for good by a workspace owner or admin who is in it, when every other
// person of the DM (its dm_key, also those whose member row went with their membership) is gone from the workspace
// or suspended.
func (s *Store) requireDeletableDm(ctx context.Context, q db.Querier, a *accessInfo) error {
	if _, err := a.requireMember(); err != nil {
		return err
	}
	if a.actor.Role != policy.Owner && a.actor.Role != policy.Admin {
		return forbidden("Only workspace owners and admins can delete a conversation.")
	}
	const notGone = "Only a direct message whose other people are all deleted or suspended can be deleted."
	if a.conversation.Kind != KindDm || a.conversation.SelfDm {
		return forbidden(notGone)
	}
	var dmKey string
	if err := q.QueryRowContext(ctx, "SELECT dm_key FROM chat_conversations WHERE id = $1", a.conversation.ID).
		Scan(&dmKey); err != nil {
		return err
	}
	others := []id.ID{}
	for _, text := range strings.Split(dmKey, ",") {
		userID, err := id.Parse(text)
		if err != nil {
			return err
		}
		if userID != a.actor.UserID {
			others = append(others, userID)
		}
	}
	var active int64
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM memberships ms JOIN users u ON u.id = ms.user_id "+
		"WHERE ms.workspace_id = $1 AND u.suspended_at IS NULL AND ms.user_id "+s.inIDs(2),
		a.conversation.WorkspaceID, idList(others)).Scan(&active); err != nil {
		return err
	}
	if active > 0 {
		return forbidden(notGone)
	}
	return nil
}

func deletionCounts(ctx context.Context, q db.Querier, conversationID id.ID) (DmDeletionRecord, error) {
	var counts DmDeletionRecord
	err := q.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM chat_messages WHERE conversation_id = $1 "+
		"AND kind = 'message') AS messages, (SELECT COUNT(*) FROM chat_message_files WHERE conversation_id = $1) "+
		"+ (SELECT COUNT(*) FROM drive_nodes WHERE chat_conversation_id = $1 AND blob_id IS NOT NULL) AS files",
		conversationID).Scan(&counts.Messages, &counts.Files)
	return counts, err
}

// DmDeletion is what deleting the DM for good removes, for the confirm: the checks of DeleteDm.
func (s *Store) DmDeletion(ctx context.Context, workspaceID, actorID, conversationID id.ID) (DmDeletionRecord, error) {
	tx, err := s.db.Pool().BeginTx(ctx, nil)
	if err != nil {
		return DmDeletionRecord{}, err
	}
	defer tx.Rollback()
	a, err := loadAccess(ctx, tx, workspaceID, actorID, conversationID)
	if err != nil {
		return DmDeletionRecord{}, err
	}
	if err := s.requireDeletableDm(ctx, tx, a); err != nil {
		return DmDeletionRecord{}, err
	}
	return deletionCounts(ctx, tx, conversationID)
}

// DeleteDm deletes a DM for everyone, forever: its messages and threads, reactions, files (their blobs go when
// nothing else refers to them) and its Drive folder.
func (s *Store) DeleteDm(ctx context.Context, workspaceID, actorID, conversationID id.ID,
	requestID string) (*Written[struct{}], error) {
	now := timestamp.Now()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	a, err := loadAccess(ctx, tx, workspaceID, actorID, conversationID)
	if err != nil {
		return nil, err
	}
	if err := s.requireDeletableDm(ctx, tx, a); err != nil {
		return nil, err
	}
	counts, err := deletionCounts(ctx, tx, conversationID)
	if err != nil {
		return nil, err
	}
	// The readers before the rows go: the event cannot find them afterwards.
	members, err := memberIDs(ctx, tx, conversationID)
	if err != nil {
		return nil, err
	}
	// The messages first, in one statement: their search rows, reactions, mentions, files, notifications and agent
	// inputs go with them (triggers and ON DELETE CASCADE).
	if _, err := tx.ExecContext(ctx, "DELETE FROM chat_messages WHERE conversation_id = $1", conversationID); err != nil {
		return nil, err
	}
	driveNodes := int64(0)
	if purgeChatDriveFolders != nil {
		if driveNodes, err = purgeChatDriveFolders(ctx, tx, workspaceID, conversationID, now); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM chat_conversations WHERE id = $1 AND workspace_id = $2",
		conversationID, workspaceID); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "chat_conversation.deleted",
		Outcome: audit.Success, ResourceType: "chat_conversation", ResourceID: &conversationID, RequestID: requestID,
		Metadata: map[string]any{"kind": "dm", "messages": counts.Messages, "files": counts.Files,
			"drive_nodes": driveNodes}, Now: now}); err != nil {
		return nil, err
	}
	e := &events{}
	for _, userID := range members {
		e.user(userID, ConversationRemoved{ConversationID: conversationID})
	}
	return finish(ctx, tx, e, struct{}{})
}

func (h *routes) dmDeletion(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	conversationID, err := pathID(c, "conversation_id")
	if err != nil {
		return err
	}
	counts, err := h.store.DmDeletion(c.Context(), k.workspaceID, k.actorID, conversationID)
	return read(c, counts, err)
}

func (h *routes) deleteDm(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	conversationID, err := pathID(c, "conversation_id")
	if err != nil {
		return err
	}
	return writeEvents(c, h, k, func(ctx context.Context) (*Written[struct{}], error) {
		return h.store.DeleteDm(ctx, k.workspaceID, k.actorID, conversationID, c.RequestID())
	})
}

// ---- "Can read this channel" --------------------------------------------------------------------------------

// SetWebhookRead lets the webhook's secret read the channel at its read URL, without events, or stops it. Only the
// channel's creator and workspace owners and admins; each change is in the audit log.
func (s *Store) SetWebhookRead(ctx context.Context, workspaceID, actorID, conversationID, webhookID id.ID, canRead bool,
	requestID string) (WebhookRecord, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return WebhookRecord{}, err
	}
	defer tx.Rollback()
	a, err := loadAccess(ctx, tx, workspaceID, actorID, conversationID)
	if err != nil {
		return WebhookRecord{}, err
	}
	if err := a.requireManage(); err != nil {
		return WebhookRecord{}, err
	}
	before, err := loadWebhook(ctx, tx, conversationID, webhookID)
	if err != nil {
		return WebhookRecord{}, err
	}
	if before.CanRead == canRead {
		return before, tx.Commit()
	}
	flag := int64(0)
	action := "chat_webhook.read_off"
	if canRead {
		flag, action = 1, "chat_webhook.read_on"
	}
	if _, err := tx.ExecContext(ctx, "UPDATE chat_webhooks SET can_read = $1 WHERE id = $2", flag, webhookID); err != nil {
		return WebhookRecord{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: action,
		Outcome: audit.Success, ResourceType: "chat_webhook", ResourceID: &webhookID, RequestID: requestID,
		Metadata: map[string]any{"conversation_id": conversationID.String(), "name": before.Name},
		Now:      timestamp.Now()}); err != nil {
		return WebhookRecord{}, err
	}
	webhook, err := loadWebhook(ctx, tx, conversationID, webhookID)
	if err != nil {
		return WebhookRecord{}, err
	}
	return webhook, tx.Commit()
}

type webhookReadBody struct {
	CanRead bool `json:"can_read"`
}

func (h *routes) setWebhookRead(c *httpx.Ctx) error {
	var body webhookReadBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, conversationID, webhookID, err := h.webhookPath(c)
	if err != nil {
		return err
	}
	webhook, err := h.store.SetWebhookRead(c.Context(), k.workspaceID, k.actorID, conversationID, webhookID,
		body.CanRead, c.RequestID())
	return read(c, h.located(webhook), err)
}

// ---- sent actions on an agent card --------------------------------------------------------------------------

// SentAction is a click or form send of the caller on a card of the team agent.
type SentAction struct {
	BlockID string `json:"block_id"`
	// The button or form.
	ElementID string `json:"element_id"`
	// A form's values, as sent.
	Values map[string]any `json:"values"`
}

// SentAgentActions is the caller's clicks and form sends on a card of the team agent, oldest first: the card shows
// them as sent.
func (s *Store) SentAgentActions(ctx context.Context, workspaceID, actorID, messageID id.ID) ([]SentAction, error) {
	a, message, err := s.loadMessageAccess(ctx, s.db.Pool(), workspaceID, actorID, messageID)
	if err != nil {
		return nil, err
	}
	if _, err := a.requireMember(); err != nil {
		return nil, err
	}
	if message.Deleted {
		return nil, ErrNotFound
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT action FROM agent_inputs WHERE card_message_id = $1 "+
		"AND author_id = $2 ORDER BY created_at, message_id", message.ID, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sent := []SentAction{}
	for rows.Next() {
		var text *string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		if text == nil {
			continue
		}
		var action struct {
			Card struct {
				BlockID   *string `json:"block_id"`
				ElementID *string `json:"element_id"`
			} `json:"card"`
			Values json.RawMessage `json:"values"`
		}
		if json.Unmarshal([]byte(*text), &action) != nil || action.Card.BlockID == nil || action.Card.ElementID == nil {
			continue
		}
		next := SentAction{BlockID: *action.Card.BlockID, ElementID: *action.Card.ElementID}
		var values map[string]any
		if json.Unmarshal(action.Values, &values) == nil && values != nil {
			next.Values = values
		}
		sent = append(sent, next)
	}
	return sent, rows.Err()
}

func (h *routes) listSentActions(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	messageID, err := pathID(c, "message_id")
	if err != nil {
		return err
	}
	sent, err := h.store.SentAgentActions(c.Context(), k.workspaceID, k.actorID, messageID)
	return read(c, sent, err)
}
