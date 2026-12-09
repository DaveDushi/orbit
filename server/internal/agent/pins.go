package agent

// The agent pins and unpins chat messages as itself, for its driver (pin_message, unpin_message): POST
// …/agent-tools/pin, for agent sessions of the driver of a running thread only. The pin's author (pinned_by and the
// "pinned a message" row) is the agent's bot user, never the driver. list_pins reads GET …/chat/conversations/{id}/pins
// with the driver's session.
//
// Rules: the driver may pin there (chat's own rules: a live message in a conversation the driver is a member of, not
// archived; anything else answers as the chat route does). The agent works there: the default agent everywhere, a
// custom agent in its card's channels (or every channel) and in DMs it is in. The agent joins a public channel it is
// not in; a private channel or a DM needs it as a member already. The driver approves each change (ask_all), or an
// "Always allow" rule or risky_only lets it run; every change is audited. Agent sessions never pin as the driver
// (Allows refuses PUT …/chat/messages/{id}/pin).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// The agent's pin tools.
const (
	PinTool   = "pin_message"
	UnpinTool = "unpin_message"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/pin", s.pinCall)
	})
}

// PinPolicy is the approval rule of a pin or an unpin: one rule for both. Not risky: it stays inside Orbit and is
// undone with one click, so risky_only lets it run.
func PinPolicy(workspaceID id.ID) *Policy {
	return OrbitPolicy(workspaceID, PinTool, "Pin and unpin messages for you", "")
}

type pinCallBody struct {
	Tool           string  `json:"tool"`
	MessageID      string  `json:"message_id"`
	CallID         string  `json:"call_id" default:""`
	ConversationID string  `json:"conversation_id"`
	RootMessageID  *string `json:"root_message_id"`
}

// pinPlace is the conversation of a message, for the agent's rules and its answers.
type pinPlace struct {
	kind        string
	name        string
	agentMember bool
}

func (p pinPlace) label() string {
	if p.kind == "dm" {
		return "this direct message"
	}
	return "#" + p.name
}

func (s *Service) pinCall(c *httpx.Ctx) error {
	var body pinCallBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	if body.Tool != PinTool && body.Tool != UnpinTool {
		return refusedJSON(c, "Unknown tool.")
	}
	pin := body.Tool == PinTool
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	if scope != nil && scope.Tools != nil && !containsString(scope.Tools, body.Tool) {
		return refusedJSON(c, "This agent's tools do not include "+body.Tool+".")
	}
	running, err := s.runningThreadOf(ctx, driver, body.ConversationID, body.RootMessageID)
	if err != nil {
		return unavailable(err)
	}
	if !running {
		return integrationProblem(http.StatusForbidden, "agent_run_required", "Tools run only in a thread whose current run the caller drives.")
	}
	messageID, err := id.Parse(strings.TrimSpace(body.MessageID))
	if err != nil {
		return refusedJSON(c, "Give message_id: the id of a chat message (read_messages shows it).")
	}
	// The driver's rights first: a message the driver cannot pin answers as in chat.
	message, err := s.chat.PinTarget(ctx, driver.WorkspaceID, driver.UserID, messageID)
	if err != nil {
		return pinRefusal(c, err, "the driver")
	}
	pool := s.db.Pool()
	sender, err := s.poster(ctx, driver.WorkspaceID, driver.Agent)
	if err != nil {
		return unavailable(err)
	}
	place, err := loadPinPlace(ctx, pool, message.ConversationID, sender)
	if err != nil {
		return unavailable(err)
	}
	if driver.Agent != nil {
		live, err := liveAgent(ctx, pool, driver.WorkspaceID, *driver.Agent)
		if err != nil {
			return unavailable(err)
		}
		if live == nil {
			return refusedJSON(c, "This agent was deleted.")
		}
		allowed, err := allowedIn(ctx, pool, live, message.ConversationID)
		if err != nil {
			return unavailable(err)
		}
		if !allowed {
			return refusedJSON(c, fmt.Sprintf("You do not work in %s: an owner or admin adds channels on your card "+
				"in Settings → Agentic → Agents. Nothing was changed.", place.label()))
		}
	}
	if !place.agentMember && place.kind != "public" {
		return refusedJSON(c, fmt.Sprintf("You are not in %s: someone in it must add you first. Nothing was changed.",
			place.label()))
	}
	result := map[string]any{"conversation": place.label(), "conversation_id": message.ConversationID,
		"message_id": message.ID, "pinned": pin}
	if message.Pinned == pin {
		return c.OK(map[string]any{"status": "ok", "result": result, "unchanged": true})
	}
	verb := "Pin"
	if !pin {
		verb = "Unpin"
	}
	arguments := map[string]any{"message_id": message.ID.String()}
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": verb + " a message in " + place.label() + ": " +
			Canonical(arguments)})
	}
	policy := PinPolicy(driver.WorkspaceID)
	approval, err := Approve(ctx, s.db, ApprovesMessage(driver.WorkspaceID.String()), driver.UserID,
		body.ConversationID, body.RootMessageID, body.Tool, Hash(Canonical(arguments)), policy)
	if err != nil {
		return unavailable(err)
	}
	if !approval.Granted {
		author, err := displayName(ctx, pool, message.AuthorID)
		if err != nil {
			return unavailable(err)
		}
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": fmt.Sprintf("Orbit: %s this message of %s in %s, on your behalf:\n%s", strings.ToLower(verb),
				author, place.label(), quoted(truncateRunes(message.Body, 300))),
			"expires_at": approval.ExpiresAt}))
	}
	now := timestamp.Now()
	if !place.agentMember {
		// A public channel: the agent joins with everything read, as for a channel post.
		if _, err := pool.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, "+
			"last_read_message_id, read_count, joined_at) SELECT c.id, $2, c.workspace_id, 'mentions', NULL, "+
			"c.message_count, $3 FROM chat_conversations c WHERE c.id = $1 AND c.kind = 'public' "+
			"ON CONFLICT (conversation_id, user_id) DO NOTHING", message.ConversationID, sender, now); err != nil {
			return unavailable(err)
		}
	}
	if _, err := s.chat.SetPinned(ctx, driver.WorkspaceID, sender, message.ID, pin); err != nil {
		return pinRefusal(c, err, "you")
	}
	request := c.RequestID()
	if request == "" {
		request = "agent-pin"
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_pin." + map[bool]string{true: "pinned", false: "unpinned"}[pin], Outcome: audit.Success,
			ResourceType: "chat_message", ResourceID: &message.ID, RequestID: request,
			Metadata: map[string]any{"tool": body.Tool, "approval_id": approval.ID,
				"requested_by": driver.UserID.String(), "agent_user_id": sender.String(),
				"chat_conversation_id": message.ConversationID.String(), "conversation_id": body.ConversationID,
				"root_message_id": body.RootMessageID}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent pin audit", "error", err.Error())
	}
	return c.OK(map[string]any{"status": "ok", "result": result})
}

// loadPinPlace is the conversation's kind and name, and whether agentUser is a member.
func loadPinPlace(ctx context.Context, q db.Querier, conversationID, agentUser id.ID) (pinPlace, error) {
	var (
		place  pinPlace
		name   *string
		member db.Flag
	)
	err := q.QueryRowContext(ctx, "SELECT c.kind, c.name, EXISTS (SELECT 1 FROM chat_members m "+
		"WHERE m.conversation_id = c.id AND m.user_id = $2) FROM chat_conversations c WHERE c.id = $1",
		conversationID, agentUser).Scan(&place.kind, &name, &member)
	if name != nil {
		place.name = *name
	}
	place.agentMember = bool(member)
	return place, err
}

// pinRefusal answers a refusal of chat's rules for who ("the driver" or "you"); other errors are 503.
func pinRefusal(c *httpx.Ctx, err error, who string) error {
	if chat.IsUnavailable(err) {
		return unavailable(err)
	}
	if errors.Is(err, chat.ErrNotFound) {
		return refusedJSON(c, "No message with that id that the driver can see (or it was deleted, or it is a "+
			"system row). Nothing was changed.")
	}
	var forbidden *chat.ForbiddenError
	if errors.As(err, &forbidden) {
		return refusedJSON(c, fmt.Sprintf("Orbit refused it for %s: %s Nothing was changed.", who, forbidden.Detail))
	}
	return refusedJSON(c, "Orbit refused it: "+err.Error()+" Nothing was changed.")
}
