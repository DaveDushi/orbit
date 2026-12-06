package chat

// Fork (S7): clicks and form sends on the team agent's cards (Rust repositories/chat/interactions.rs
// queue_agent_action, sent_agent_actions). Needs S4: clickAction calls QueueAgentAction first and answers {"ok":true}
// when it queued; GET …/chat/messages/{message_id}/actions answers SentAgentActions.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	formValuesMaxBytes  = 2048
	formValueMaxChars   = 2000
	cardActions         = 5 // clicks on one card that reach the agent in 30 minutes
	cardActionsWindowMs = 30 * 60 * 1000
)

// AgentCardOwner tells whether authorID is an agent's bot user in the workspace: the default agent (custom nil) or a
// live custom agent (custom set). The agent package sets it.
var AgentCardOwner = func(ctx context.Context, q db.Querier, workspaceID, authorID id.ID) (agent bool, custom *id.ID, err error) {
	return false, nil, nil
}

// AgentCardThreadKey is agent.AgentThreadKey (set by the agent package).
var AgentCardThreadKey = func(custom *id.ID, base id.ID) id.ID { return base }

// SentAction is a click or form send that a member sent from a card of the team agent.
type SentAction struct {
	BlockID string `json:"block_id"`
	// The button or form.
	ElementID string `json:"element_id"`
	// A form's values, as sent.
	Values any `json:"values"`
}

// rateLimited is the 429 of too many clicks on one card.
func rateLimited(detail string) error {
	return httpx.NewError(http.StatusTooManyRequests, "chat_rate_limited", "Too many requests", detail)
}

// findUI is the agent card with blockID among blocks.
func findUI(blocks *[]MessageBlock, blockID string) *UiBlock {
	if blocks == nil {
		return nil
	}
	for _, block := range *blocks {
		if ui, ok := block.Value.(UiBlock); ok && ui.BlockID != nil && *ui.BlockID == blockID {
			return &ui
		}
	}
	return nil
}

// formValues is the form values of a submit: only the form's fields, as text or a checkbox's true/false, and the
// required ones filled in.
func formValues(props map[string]any, values map[string]any) (map[string]any, error) {
	invalid := &InvalidError{Field: "values"}
	if values == nil {
		return nil, invalid
	}
	if encoded, err := jsonx.Marshal(values); err != nil || len(encoded) > formValuesMaxBytes {
		return nil, invalid
	}
	fields, _ := props["fields"].([]any)
	field := func(name string) map[string]any {
		for _, item := range fields {
			object, _ := item.(map[string]any)
			if fieldName, _ := object["name"].(string); fieldName == name {
				return object
			}
		}
		return nil
	}
	for name := range values {
		if field(name) == nil {
			return nil, invalid
		}
	}
	for _, item := range fields {
		object, _ := item.(map[string]any)
		name, _ := object["name"].(string)
		filled := false
		switch value := values[name].(type) {
		case nil:
		case bool:
			filled = true
		case string:
			if utf8.RuneCountInString(value) > formValueMaxChars {
				return nil, invalid
			}
			filled = strings.TrimSpace(value) != ""
		default:
			return nil, invalid
		}
		if required, _ := object["required"].(bool); required && !filled {
			return nil, invalid
		}
	}
	return values, nil
}

// QueueAgentAction queues a click by actorID on a card of the team agent as the agent's input, in the card's thread.
// false: the message is not an agent's, so the click is an integration's. What the click does comes from the stored
// card; only form values come from the member.
func (s *Store) QueueAgentAction(ctx context.Context, workspaceID, actorID, messageID id.ID, blockID, elementID string,
	values map[string]any) (bool, error) {
	now := timestamp.Now()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	access, message, err := s.loadMessageAccess(ctx, tx, workspaceID, actorID, messageID)
	if err != nil {
		return false, err
	}
	if message.Bot != nil {
		return false, nil
	}
	isAgent, custom, err := AgentCardOwner(ctx, tx, workspaceID, message.AuthorID)
	if err != nil || !isAgent {
		return false, err
	}
	if access.actor.IsGuest() {
		return false, forbidden("Guests cannot use the agent.")
	}
	if custom != nil {
		may, err := hooks.AgentMayUse(ctx, tx, *custom, actorID)
		if err != nil {
			return false, err
		}
		if !may {
			return false, forbidden("Only the people on this agent's list can use it.")
		}
	}
	if _, err := access.requireMember(); err != nil {
		return false, err
	}
	if err := access.requireOpen(); err != nil {
		return false, err
	}
	if message.Deleted {
		return false, ErrNotFound
	}
	card := findUI(message.Blocks, blockID)
	if card == nil {
		return false, ErrNotFound
	}
	if card.Live {
		return false, &ConflictError{Detail: "The agent is still writing this card. Try again when it is done."}
	}
	spec, _ := card.Spec.(map[string]any)
	elements, _ := spec["elements"].(map[string]any)
	element, ok := elements[elementID].(map[string]any)
	if !ok {
		return false, ErrNotFound
	}
	props, _ := element["props"].(map[string]any)
	if props == nil {
		props = map[string]any{}
	}
	text := func(key string) string { value, _ := props[key].(string); return value }
	var action map[string]any
	switch kind, _ := element["type"].(string); {
	case kind == "Button" && text("action") == "reply":
		if len(values) > 0 {
			return false, &InvalidError{Field: "values"}
		}
		action = map[string]any{"type": "button", "action": "reply", "label": text("label"), "params": props["params"]}
	case kind == "Form":
		label := text("submit_label")
		if label == "" {
			label = "Send"
		}
		formed, err := formValues(props, values)
		if err != nil {
			return false, err
		}
		action = map[string]any{"type": "form", "action": "submit_form", "label": label, "values": formed}
	default:
		return false, &InvalidError{Field: "action_id"}
	}
	action["card"] = map[string]any{"message_id": message.ID.String(), "block_id": blockID, "title": card.Title,
		"element_id": elementID}
	var recent int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_inputs WHERE card_message_id = $1 AND created_at > $2",
		message.ID, now.Int64()-cardActionsWindowMs).Scan(&recent); err != nil {
		return false, err
	}
	if recent >= cardActions {
		return false, rateLimited("This card took 5 clicks in the last 30 minutes. Write to the agent instead.")
	}
	threadKey, root := message.ID, &message.ID
	switch {
	case message.ThreadRootID != nil:
		threadKey, root = *message.ThreadRootID, message.ThreadRootID
	case access.conversation.Kind == KindDm:
		threadKey, root = message.ConversationID, nil
	}
	threadKey = AgentCardThreadKey(custom, threadKey)
	encoded, err := jsonx.Marshal(action)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
		"root_message_id, author_id, kind, created_at, card_message_id, action, agent_user_id) "+
		"VALUES ($1, $2, $3, $4, $5, $6, 'action', $7, $8, $9, $10)", id.New(), workspaceID, message.ConversationID,
		threadKey, root, actorID, now, message.ID, string(encoded), custom); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// SentAgentActions is what actorID sent from the agent's card on messageID, oldest first.
func (s *Store) SentAgentActions(ctx context.Context, workspaceID, actorID, messageID id.ID) ([]SentAction, error) {
	access, message, err := s.loadMessageAccess(ctx, s.db.Pool(), workspaceID, actorID, messageID)
	if err != nil {
		return nil, err
	}
	if _, err := access.requireMember(); err != nil {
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
		var raw *string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var action map[string]any
		if raw == nil || json.Unmarshal([]byte(*raw), &action) != nil {
			continue
		}
		card, _ := action["card"].(map[string]any)
		blockID, okBlock := card["block_id"].(string)
		elementID, okElement := card["element_id"].(string)
		if !okBlock || !okElement {
			continue
		}
		entry := SentAction{BlockID: blockID, ElementID: elementID}
		if object, ok := action["values"].(map[string]any); ok {
			entry.Values = object
		}
		sent = append(sent, entry)
	}
	return sent, rows.Err()
}
