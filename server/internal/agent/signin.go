package agent

// The sign-in card in the thread: when a tool of an MCP server needs a sign-in (none yet, or a refresh the server
// refused), the call answers sign_in_required and the sidecar posts a card for the driver (nonce
// `signin:<integration_id>:…`). Its button starts the same Connect as Settings, bound to the card: only the driver it
// mentions may start it, and only an owner or admin (the sign-in is the integration's shared one). After the
// sign-in, the driver's run in the card's thread goes on (an `action` input of type sign_in).

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// SignInNoncePrefix starts the nonce of the agent's sign-in card; ConnectNoncePrefix that of its Connect card for a
// catalog entry the workspace has not added yet (connect:<catalog_id>:…, connectors.go).
const (
	SignInNoncePrefix  = "signin:"
	ConnectNoncePrefix = "connect:"
)

// signInPage is where a sign-in that started from a card ends: a page that closes itself.
const signInPage = "/agent-sign-in"

// signInThread is the card a sign-in started from, sealed in its pending state.
type signInThread struct {
	MessageID      string  `json:"message_id"`
	ConversationID string  `json:"conversation_id"`
	Root           *string `json:"root_message_id"`
	ThreadKey      string  `json:"thread_key"`
	Agent          *string `json:"agent_user_id"`
}

// needsSignIn is whether a failed call of i only needs a sign-in: the saved one (ref) ended (its refresh was
// refused), or an MCP server called without any credential answered 401.
func needsSignIn(i *Integration, ref *connRef, err error) bool {
	var outbound *OutboundError
	if errors.As(err, &outbound) && outbound.kind == outReconnect {
		return true
	}
	return i.Kind == "mcp" && ref == nil && i.sealedSecret == nil && i.oauthSealedClient == nil && isStatus(err, 401)
}

// cardSignsIn is whether the card's nonce and body ask user to sign in to the integration: its own sign-in card, or a
// Connect card for the catalog entry it was added from.
func cardSignsIn(card *chat.AgentCard, integration *Integration, user id.ID) bool {
	named := ""
	if rest, ok := strings.CutPrefix(card.Nonce, SignInNoncePrefix); ok {
		named, _, _ = strings.Cut(rest, ":")
		named = strings.TrimSpace(named)
		if named != integration.ID {
			return false
		}
	} else if rest, ok := strings.CutPrefix(card.Nonce, ConnectNoncePrefix); ok {
		named, _, _ = strings.Cut(rest, ":")
		if integration.CatalogID == nil || named != *integration.CatalogID {
			return false
		}
	} else {
		return false
	}
	return named != "" && strings.HasPrefix(strings.TrimSpace(card.Body), "<@"+user.String()+">")
}

// signInCard is the thread of the card messageID, when user may sign in from it to the integration; nil when not.
func (s *Service) signInCard(ctx context.Context, workspaceID, user id.ID, integration *Integration, messageID string) (*signInThread, error) {
	parsed, err := id.Parse(messageID)
	if err != nil {
		return nil, nil
	}
	card, err := s.chat.Store().AgentCardOf(ctx, workspaceID, user, parsed)
	if err != nil {
		if errors.Is(err, chat.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if !cardSignsIn(card, integration, user) {
		return nil, nil
	}
	thread := &signInThread{MessageID: parsed.String(), ConversationID: card.ConversationID.String(),
		ThreadKey: card.ThreadKey.String()}
	if card.Root != nil {
		root := card.Root.String()
		thread.Root = &root
	}
	if card.Agent != nil {
		agent := card.Agent.String()
		thread.Agent = &agent
	}
	return thread, nil
}

// queueSignedIn queues the run of the card's thread again, as the driver who signed in: the card's "action". The
// card's message is its card_message_id, so GET …/messages/{id}/actions shows the driver it is done.
func (s *Service) queueSignedIn(ctx context.Context, workspaceID, user id.ID, integration *Integration, thread *signInThread) error {
	action := map[string]any{"type": "sign_in", "integration": integration.Name, "slug": integration.Slug,
		"card": map[string]any{"message_id": thread.MessageID, "block_id": "sign_in", "element_id": "sign_in",
			"title": "Sign in to " + integration.Name}}
	_, err := s.db.Pool().ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, "+
		"thread_key, root_message_id, author_id, kind, created_at, card_message_id, action, agent_user_id) "+
		"VALUES ($1, $2, $3, $4, $5, $6, 'action', $7, $8, $9, $10)", id.New(), workspaceID, thread.ConversationID,
		thread.ThreadKey, thread.Root, user, timestamp.Now(), thread.MessageID, Canonical(action), thread.Agent)
	return err
}

// signInRequired is the call's answer when the driver must sign in first. ref is the sign-in that ended (nil: there
// is none). scope: "personal" (the driver's own account, which they may always connect) or "team" (the shared one:
// can_sign_in only for owners and admins; else the sidecar tells the driver to ask one). reconnect: a sign-in ended.
func (s *Service) signInRequired(c *httpx.Ctx, driver *Driver, i *Integration, ref *connRef) error {
	actor, err := access.Actor(c.Context(), s.db.Pool(), driver.WorkspaceID, driver.UserID)
	if err != nil {
		return unavailable(err)
	}
	personal := ref.personal() || (ref == nil && i.ConnectMode != "team")
	can := personal || (actor != nil && actor.Can(policy.AgentsManage))
	detail := "The sign-in to " + i.Name + " is missing or has ended."
	// Read now: this call's refresh may have marked it after i was loaded.
	var reason *string
	if ref != nil {
		where, args := ref.where(1)
		if err := s.db.Pool().QueryRowContext(c.Context(), "SELECT oauth_invalid_reason FROM "+ref.table()+
			" WHERE "+where+" AND oauth_invalid_at IS NOT NULL", args...).Scan(&reason); err != nil &&
			!errors.Is(err, sql.ErrNoRows) {
			return unavailable(err)
		}
	}
	if reason != nil {
		detail = "The sign-in to " + i.Name + " has ended. The service said: " + *reason + "."
	}
	scope := "team"
	if personal {
		scope = "personal"
	}
	return c.OK(map[string]any{"status": "sign_in_required", "integration_id": i.ID, "integration": i.Name,
		"can_sign_in": can, "detail": detail, "reason": reason, "scope": scope, "reconnect": ref != nil,
		"catalog_id": i.CatalogID})
}
