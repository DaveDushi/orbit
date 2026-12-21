package agent

// The agent messages a person or an external agent for its driver (send_direct_message): POST
// …/agent-tools/message, for agent sessions of the driver of a running thread only. The agent opens (or reuses) the
// DM between its own bot user and the target and posts only the text there as itself. A reply of the
// target in the thread of that message goes back into the thread where the driver asked ("Cody replied: …") and
// answers the agent there when it waits (agent_relays; recordInput, relayReply). A relay takes that one reply, then
// closes; after relayLifetimeMs it closes with a note. A reply there that mentions the agent (or comes while the agent
// works in that thread) is the target's own instruction to the agent, as their agent; the relay stays open. Any other
// message of the target in the DM is the target's own message to the agent, never sent to the driver (an external
// agent target may also answer at top level).
//
// To the driver themselves (messageDriver): the text goes into the driver's own DM with the agent, so a run in a
// channel thread can tell them something private there. Rules for anyone else: the target is a member of the
// workspace, never a guest, a suspended or deleted account, or the agent itself; the target has not blocked the driver. An agent target must be one the driver may use (its card's "Who can
// use this agent"), and an external one that takes DMs. The driver approves each message (ask_all), or an "Always
// allow" rule or risky_only lets it run; every sent message is audited.
//
// A message to an agent that runs in Orbit (the default agent or an internal custom agent) is not a DM: a run of it in
// the shared DM would read the driver's private memory. It becomes a handover (HandOverFunc, scheduled.HandOver):
// the receiver takes the text as its own job at once, for the same driver, with its own memory, and answers in its own
// place. Like the handover tool, it asks no approval; the handover's depth and rate caps stop loops.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// MessageTool is the agent's tool that messages someone for the driver.
const MessageTool = "send_direct_message"

// relayLifetimeMs is how long a target's replies go back into the driver's thread.
const relayLifetimeMs = 24 * 60 * 60 * 1_000

// maxDirectMessageChars is the longest text one call sends.
const maxDirectMessageChars = 4_000

// relayQuoteChars is the characters of a quoted message that a relayed reply shows.
const relayQuoteChars = 300

// refusedRelay marks an agent_inputs row of a target's reply: Orbit relays it itself (listInputs).
const refusedRelay = "relay"

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/message", s.directMessageCall)
		r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agent-tools/agents", s.agentsCall)
	})
}

// ApprovesMessage belongs to a workspace, like the Drive (the same table; the tool tells them apart).
func ApprovesMessage(workspaceID string) Approves { return Approves{"message", workspaceID} }

// MessagePolicy is the approval rule of a message to a person or to an agent: one rule each, so "Always allow" for
// agents never covers people. Not risky: it stays inside Orbit, and risky_only lets it run.
func MessagePolicy(workspaceID id.ID, toAgent bool) *Policy {
	if toAgent {
		return OrbitPolicy(workspaceID, MessageTool+":agent", "Message agents for you", "")
	}
	return OrbitPolicy(workspaceID, MessageTool+":person", "Message people for you", "")
}

type directMessageBody struct {
	Tool           string  `json:"tool"`
	To             string  `json:"to"`
	Text           string  `json:"text"`
	WaitForReply   bool    `json:"wait_for_reply" default:""`
	CallID         string  `json:"call_id" default:""`
	ConversationID string  `json:"conversation_id"`
	RootMessageID  *string `json:"root_message_id"`
}

// messageTarget is a resolved target.
type messageTarget struct {
	userID id.ID
	name   string
	// agent: "" for a person, else the agent profile's kind (external or internal).
	agent string
}

// HandOverFunc hands text over to receiver, an Orbit agent, for driver; sender is the session's custom agent (nil:
// the default agent) in its running thread conversation/root. refusal is the text the model reads when refused.
type HandOverFunc func(ctx context.Context, workspaceID, driver id.ID, sender *id.ID, receiver id.ID, text,
	conversation string, root *string) (result map[string]any, refusal string, err error)

// SetHandOver sets how a message to another Orbit agent becomes a handover.
func (s *Service) SetHandOver(handOver HandOverFunc) {
	if s != nil {
		s.handOver = handOver
	}
}

// errTarget is a refusal the model reads.
type errTarget struct{ detail string }

func (e *errTarget) Error() string { return e.detail }

// resolveTarget finds the member named by to (a user id, <@id>, or a display name, with or without @) and checks
// that the driver may message them. sender is the agent's bot user.
func resolveTarget(ctx context.Context, q db.Querier, workspaceID, driver, sender id.ID, to string) (*messageTarget, error) {
	wanted := strings.TrimSpace(to)
	wanted = strings.TrimSuffix(strings.TrimPrefix(wanted, "<@"), ">")
	wanted = strings.TrimSpace(strings.TrimPrefix(wanted, "@"))
	if wanted == "" {
		return nil, &errTarget{"Name the person or agent to message."}
	}
	query := "SELECT u.id, u.display_name, m.role, u.suspended_at, u.deleted_at, p.kind FROM memberships m " +
		"JOIN users u ON u.id = m.user_id LEFT JOIN agent_profiles p ON p.user_id = u.id AND p.deleted_at IS NULL " +
		"WHERE m.workspace_id = $1 AND "
	args := []any{workspaceID}
	if parsed, err := id.Parse(wanted); err == nil {
		query += "u.id = $2"
		args = append(args, parsed)
	} else {
		query += "lower(u.display_name) = lower($2)"
		args = append(args, wanted)
	}
	rows, err := q.QueryContext(ctx, query+" LIMIT 3", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type found struct {
		target          messageTarget
		role            string
		suspended, gone sql.NullInt64
	}
	var matches []found
	for rows.Next() {
		var (
			f    found
			kind sql.NullString
		)
		if err := rows.Scan(&f.target.userID, &f.target.name, &f.role, &f.suspended, &f.gone, &kind); err != nil {
			return nil, err
		}
		f.target.agent = kind.String
		matches = append(matches, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	switch {
	case len(matches) == 0:
		return nil, &errTarget{fmt.Sprintf("No member of this workspace is named %q.", wanted)}
	case len(matches) > 1:
		return nil, &errTarget{fmt.Sprintf("Several members are named %q: give the user id (list_members).", wanted)}
	}
	match := matches[0]
	target := &match.target
	switch {
	case target.userID == driver:
		// The driver: messageDriver posts in their DM with the agent.
		return target, nil
	case target.userID == sender:
		return nil, &errTarget{"That is you: do it yourself."}
	case match.role == "guest":
		return nil, &errTarget{target.name + " is a guest: agents never message guests."}
	case match.suspended.Valid || match.gone.Valid:
		return nil, &errTarget{target.name + "'s account is suspended or deleted."}
	}
	var blocked db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM user_blocks WHERE blocker_id = $1 "+
		"AND blocked_id IN ($2, $3))", target.userID, driver, sender).Scan(&blocked); err != nil {
		return nil, err
	}
	if blocked {
		return nil, &errTarget{target.name + " does not take messages from the driver."}
	}
	if target.agent == "" {
		// The default agent's bot user (one user in every workspace) is an Orbit agent; the sender is not it here.
		var bot db.Flag
		if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_bot WHERE user_id = $1)",
			target.userID).Scan(&bot); err != nil {
			return nil, err
		}
		if !bot {
			return target, nil
		}
		target.agent = "internal"
	}
	// An agent: the driver must be on its card's list; an unusable agent is like an unknown member.
	may, err := MayUse(ctx, q, target.userID, driver)
	if err != nil {
		return nil, err
	}
	if !may {
		return nil, &errTarget{fmt.Sprintf("No member of this workspace is named %q.", wanted)}
	}
	if target.agent != "external" {
		// An Orbit agent: a handover (directMessageCall).
		return target, nil
	}
	dms, err := externalDmsAllowed(ctx, q, target.userID)
	if err != nil {
		return nil, err
	}
	if dms == nil || !*dms {
		return nil, &errTarget{target.name + " does not take direct messages (its card)."}
	}
	return target, nil
}

// requesterKey carries the driver a bot user opens a DM for: MayUse checks the driver's access, not the bot's.
type requesterKey struct{}

type requesterFor struct{ bot, requester id.ID }

// forRequester is ctx in which the bot's DM rules (MayUse) are the requester's.
func forRequester(ctx context.Context, bot, requester id.ID) context.Context {
	return context.WithValue(ctx, requesterKey{}, requesterFor{bot, requester})
}

// Viewer is whose agent access applies to actor in ctx: the driver when actor is the bot user that sends for them.
func Viewer(ctx context.Context, actor id.ID) id.ID {
	if as, ok := ctx.Value(requesterKey{}).(requesterFor); ok && as.bot == actor {
		return as.requester
	}
	return actor
}

func (s *Service) directMessageCall(c *httpx.Ctx) error {
	var body directMessageBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	if body.Tool != MessageTool {
		return refusedJSON(c, "Unknown tool.")
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	if scope != nil && scope.Tools != nil && !containsString(scope.Tools, MessageTool) {
		return refusedJSON(c, "This agent's tools do not include send_direct_message.")
	}
	pool := s.db.Pool()
	// The driver's running thread of this agent: where the replies go.
	originConversation, err := id.Parse(body.ConversationID)
	if err != nil {
		return refusedJSON(c, "Unknown conversation.")
	}
	var originRoot *id.ID
	base := originConversation
	if body.RootMessageID != nil {
		root, err := id.Parse(*body.RootMessageID)
		if err != nil {
			return refusedJSON(c, "Unknown thread.")
		}
		originRoot, base = &root, root
	}
	threadKey := AgentThreadKey(driver.Agent, base)
	var running db.Flag
	if err := pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_threads WHERE thread_key = $1 "+
		"AND workspace_id = $2 AND conversation_id = $3 AND driver_user_id = $4 AND status = 'running')", threadKey,
		driver.WorkspaceID, originConversation, driver.UserID).Scan(&running); err != nil {
		return unavailable(err)
	}
	if !running {
		return integrationProblem(http.StatusForbidden, "agent_run_required", "Tools run only in a thread whose current run the caller drives.")
	}
	if mail, err := mailBeatPlace(ctx, pool, body.ConversationID); err != nil {
		return unavailable(err)
	} else if mail {
		return refusedJSON(c, mailBeatRefusal)
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || utf8.RuneCountInString(text) > maxDirectMessageChars {
		return refusedJSON(c, "Give the message text (at most 4000 characters).")
	}
	sender, err := s.poster(ctx, driver.WorkspaceID, driver.Agent)
	if err != nil {
		return unavailable(err)
	}
	target, err := resolveTarget(ctx, pool, driver.WorkspaceID, driver.UserID, sender, body.To)
	var refusal *errTarget
	if errors.As(err, &refusal) {
		return refusedJSON(c, refusal.detail+" Nothing was sent.")
	}
	if err != nil {
		return unavailable(err)
	}
	if target.userID == driver.UserID {
		return s.messageDriver(c, driver, sender, text, body, originConversation)
	}
	if target.agent != "" && target.agent != "external" {
		return s.handOverMessage(c, driver, target, text, body)
	}
	what := "person"
	if target.agent != "" {
		what = "agent"
	}
	arguments := map[string]any{"to": target.userID.String(), "text": text, "wait_for_reply": body.WaitForReply}
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Send a direct message: " + Canonical(arguments)})
	}
	policy := MessagePolicy(driver.WorkspaceID, target.agent != "")
	approval, err := Approve(ctx, s.db, ApprovesMessage(driver.WorkspaceID.String()), driver.UserID,
		body.ConversationID, body.RootMessageID, MessageTool, Hash(Canonical(arguments)), policy)
	if err != nil {
		return unavailable(err)
	}
	senderName, err := displayName(ctx, pool, sender)
	if err != nil {
		return unavailable(err)
	}
	if !approval.Granted {
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": fmt.Sprintf("Orbit: send a direct message as %s to %s (%s), on your behalf:\n%s", senderName,
				target.name, what, quoted(text)), "expires_at": approval.ExpiresAt}))
	}
	dm, err := s.chat.OpenDm(forRequester(ctx, sender, driver.UserID), driver.WorkspaceID, sender, []id.ID{target.userID})
	if err != nil {
		if chat.IsUnavailable(err) {
			return unavailable(err)
		}
		slog.Warn("agent direct message refused", "step", "open", "error", err.Error())
		return refusedJSON(c, "Orbit refused the direct message with "+target.name+". Nothing was sent.")
	}
	// Only a reply in the thread of this message goes back to the driver (openRelay): say so.
	driverName, err := displayName(ctx, pool, driver.UserID)
	if err != nil {
		return unavailable(err)
	}
	footer := fmt.Sprintf("\n\n_Reply in this thread to answer %s (mention me in it to ask me instead); other messages "+
		"go to me as usual._", driverName)
	nonce := "dm:" + approval.ID
	if body.CallID != "" {
		nonce = "dm:" + body.CallID
	}
	message, err := s.chat.Send(forRequester(ctx, sender, driver.UserID), driver.WorkspaceID, sender, chat.SendInput{ConversationID: dm,
		Body: text + footer, Nonce: truncate(nonce, 64)}, true)
	if err != nil {
		if chat.IsUnavailable(err) {
			return unavailable(err)
		}
		slog.Warn("agent direct message refused", "step", "send", "error", err.Error())
		return refusedJSON(c, "Orbit refused the direct message with "+target.name+". Nothing was sent.")
	}
	var agentColumn *id.ID
	if driver.Agent != nil {
		agentColumn = driver.Agent
	}
	now := timestamp.Now()
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// An external agent reads its DMs from its inputs (wait_for_messages, push), as a person's DM to it.
		if target.agent == "external" {
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, "+
				"thread_key, root_message_id, author_id, kind, created_at, agent_user_id) VALUES ($1, $2, $3, $4, NULL, "+
				"$5, 'instruction', $6, $7) ON CONFLICT (message_id) DO NOTHING", message.ID, driver.WorkspaceID, dm,
				AgentThreadKey(&target.userID, dm), sender, message.CreatedAt, target.userID); err != nil {
				return err
			}
		}
		wait := int64(0)
		if body.WaitForReply {
			wait = 1
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_relays (id, workspace_id, dm_conversation_id, "+
			"sent_message_id, sender_user_id, target_user_id, requester_user_id, agent_user_id, origin_conversation_id, "+
			"origin_root_message_id, origin_thread_key, wait_for_reply, created_at, expires_at) VALUES ($1, $2, $3, $4, "+
			"$5, $6, $7, $8, $9, $10, $11, $12, $13, $14)", id.New(), driver.WorkspaceID, dm, message.ID, sender,
			target.userID, driver.UserID, agentColumn, originConversation, originRoot, threadKey, wait, now,
			int64(now)+relayLifetimeMs); err != nil {
			return err
		}
		request := c.RequestID()
		if request == "" {
			request = "agent-message"
		}
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_message.sent", Outcome: audit.Success, ResourceType: "chat_conversation", ResourceID: &dm,
			RequestID: request, Metadata: map[string]any{"tool": MessageTool, "approval_id": approval.ID,
				"requested_by": driver.UserID.String(), "sender_user_id": sender.String(),
				"target_user_id": target.userID.String(), "target_kind": what, "message_id": message.ID.String(),
				"conversation_id": body.ConversationID, "root_message_id": body.RootMessageID}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		// The message is out: say so, so the model does not send it again.
		slog.Warn("agent direct message relay", "error", err.Error())
		return c.OK(map[string]any{"status": "ok", "result": map[string]any{"sent_to": target.name,
			"conversation_id": dm, "message_id": message.ID, "relay": false,
			"note": "Sent, but Orbit cannot bring the reply back here: do not wait for it."}})
	}
	return c.OK(map[string]any{"status": "ok", "result": map[string]any{"sent_to": target.name,
		"target_user_id": target.userID, "kind": what, "conversation_id": dm, "message_id": message.ID,
		"relay": true}})
}

// messageDriver posts text as the agent in the driver's own DM with it (opened when missing), from a run elsewhere (a
// channel thread, a group DM): what only the driver may read (their mail, their private data) goes there, never into a
// shared thread. No approval: it is the driver's own private DM. The driver's answer there is a new message to the
// agent in that DM, so nothing comes back into this thread.
func (s *Service) messageDriver(c *httpx.Ctx, driver *Driver, sender id.ID, text string, body directMessageBody,
	origin id.ID) error {
	ctx := c.Context()
	dm, err := s.chat.OpenDm(ctx, driver.WorkspaceID, driver.UserID, []id.ID{sender})
	if err != nil {
		if chat.IsUnavailable(err) {
			return unavailable(err)
		}
		slog.Warn("agent message to its driver refused", "step", "open", "error", err.Error())
		return refusedJSON(c, "Orbit could not open the driver's DM with you. Nothing was sent.")
	}
	if dm == origin {
		return refusedJSON(c, "That is the driver, and this is your DM with them: answer them here. Nothing was sent.")
	}
	if scope := agentctx.Of(ctx); scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Send the driver a private message in their DM " +
			"with you: " + text})
	}
	nonce := "dm-driver:" + Hash(body.ConversationID+"\n"+text)
	if body.CallID != "" {
		nonce = "dm-driver:" + body.CallID
	}
	message, err := s.chat.Send(ctx, driver.WorkspaceID, sender, chat.SendInput{ConversationID: dm, Body: text,
		Nonce: truncate(nonce, 64)}, true)
	if err != nil {
		if chat.IsUnavailable(err) {
			return unavailable(err)
		}
		slog.Warn("agent message to its driver refused", "step", "send", "error", err.Error())
		return refusedJSON(c, "Orbit refused the message in the driver's DM with you. Nothing was sent.")
	}
	now := timestamp.Now()
	request := c.RequestID()
	if request == "" {
		request = "agent-message"
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_message.sent", Outcome: audit.Success, ResourceType: "chat_conversation", ResourceID: &dm,
			RequestID: request, Metadata: map[string]any{"tool": MessageTool, "requested_by": driver.UserID.String(),
				"sender_user_id": sender.String(), "target_user_id": driver.UserID.String(), "target_kind": "driver",
				"message_id": message.ID.String(), "conversation_id": body.ConversationID,
				"root_message_id": body.RootMessageID}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent message to its driver audit", "error", err.Error())
	}
	driverName, err := displayName(ctx, s.db.Pool(), driver.UserID)
	if err != nil {
		driverName = "the driver"
	}
	return c.OK(map[string]any{"status": "ok", "result": map[string]any{"sent_to": driverName, "kind": "driver",
		"conversation_id": dm, "message_id": message.ID, "relay": false,
		"note": "Sent to their private DM with you; they answer you there. Here, say only that you sent it to " +
			"their DM, never its private content."}})
}

// handOverMessage hands a message to an Orbit agent over as its own job (HandOverFunc).
func (s *Service) handOverMessage(c *httpx.Ctx, driver *Driver, target *messageTarget, text string,
	body directMessageBody) error {
	if s.handOver == nil {
		return refusedJSON(c, target.name+" is an Orbit agent, and handovers are off on this server. Nothing was sent.")
	}
	if scope := agentctx.Of(c.Context()); scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Hand a job over to " + target.name + ": " + text})
	}
	result, refusal, err := s.handOver(c.Context(), driver.WorkspaceID, driver.UserID, driver.Agent, target.userID,
		text, body.ConversationID, body.RootMessageID)
	if err != nil {
		return unavailable(err)
	}
	if refusal != "" {
		return refusedJSON(c, "Orbit did not hand this over to "+target.name+": "+refusal+" Nothing was sent.")
	}
	result["kind"] = "handover"
	return c.OK(map[string]any{"status": "ok", "result": result})
}

// workspaceAgent is an agent of the workspace as list_members shows it.
type workspaceAgent struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	// Kind: internal (runs in Orbit) or external (runs elsewhere, connected by API).
	Kind string `json:"kind"`
	// Role: personal_pa (the default agent), team_pa, or nil.
	Role *string `json:"role"`
	// CanAsk: send_direct_message reaches it for this driver (a handover for an internal one).
	CanAsk bool `json:"can_ask"`
}

// agentsCall lists the workspace's agents for the driver's run (list_members marks them): the default agent and every
// live custom agent, with kind, role and whether the driver's agent can ask it.
func (s *Service) agentsCall(c *httpx.Ctx) error {
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	pool := s.db.Pool()
	list := []workspaceAgent{}
	personal, team := "personal_pa", "team_pa"
	bot, err := BotUserID(ctx, pool)
	if err != nil {
		return unavailable(err)
	}
	if bot != nil {
		name, err := displayName(ctx, pool, *bot)
		if err != nil {
			return unavailable(err)
		}
		list = append(list, workspaceAgent{UserID: bot.String(), Name: name, Kind: "internal", Role: &personal, CanAsk: true})
	}
	rows, err := pool.QueryContext(ctx, "SELECT p.user_id, u.display_name, p.kind, p.allow_dms, "+
		"EXISTS (SELECT 1 FROM agent_team_pa t WHERE t.workspace_id = p.workspace_id AND t.agent_user_id = p.user_id) "+
		"FROM agent_profiles p JOIN users u ON u.id = p.user_id WHERE p.workspace_id = $1 AND p.deleted_at IS NULL "+
		"AND u.deleted_at IS NULL ORDER BY p.created_at LIMIT 200", driver.WorkspaceID)
	if err != nil {
		return unavailable(err)
	}
	type row struct {
		agent  workspaceAgent
		dms    db.Flag
		teamPA db.Flag
	}
	var found []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.agent.UserID, &r.agent.Name, &r.agent.Kind, &r.dms, &r.teamPA); err != nil {
			rows.Close()
			return unavailable(err)
		}
		found = append(found, r)
	}
	if err := rows.Close(); err != nil {
		return unavailable(err)
	}
	for _, r := range found {
		agentID, err := id.Parse(r.agent.UserID)
		if err != nil {
			continue
		}
		may, err := MayUse(ctx, pool, agentID, driver.UserID)
		if err != nil {
			return unavailable(err)
		}
		if r.agent.Kind != "external" {
			r.agent.Kind = "internal"
		}
		r.agent.CanAsk = may && (r.agent.Kind == "internal" || bool(r.dms))
		if r.teamPA {
			r.agent.Role = &team
		}
		list = append(list, r.agent)
	}
	return c.OK(map[string]any{"agents": list})
}

func displayName(ctx context.Context, q db.Querier, user id.ID) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", user).Scan(&name)
	return name, err
}

// quoted is text as a Markdown quote.
func quoted(text string) string {
	return "> " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n> ")
}

func truncate(text string, n int) string {
	if len(text) > n {
		return text[:n]
	}
	return text
}

// openRelay is the open relay that message answers (in the transaction that sends it), or nil. Only a reply of the
// relay's target in the thread of the relayed message counts: a top-level message in the DM is the target's own
// message to the agent, and it must never go into the sender's thread. An external agent target (never the agent's
// own input) may also answer at top level; that takes its newest open relay. A relay takes one reply only.
func openRelay(ctx context.Context, tx *sql.Tx, input chat.AgentInput) (*id.ID, error) {
	message := input.Message
	var relay id.ID
	var err error
	if message.ThreadRootID != nil {
		err = tx.QueryRowContext(ctx, "SELECT id FROM agent_relays WHERE dm_conversation_id = $1 AND "+
			"sent_message_id = $2 AND target_user_id = $3 AND closed_at IS NULL AND answered_at IS NULL AND expires_at > $4",
			input.ConversationID, *message.ThreadRootID, message.AuthorID, int64(message.CreatedAt)).Scan(&relay)
	} else {
		err = tx.QueryRowContext(ctx, "SELECT r.id FROM agent_relays r JOIN agent_profiles p ON p.user_id = r.target_user_id "+
			"AND p.workspace_id = r.workspace_id AND p.kind = 'external' WHERE r.dm_conversation_id = $1 AND "+
			"r.target_user_id = $2 AND r.closed_at IS NULL AND r.answered_at IS NULL AND r.expires_at > $3 "+
			"ORDER BY r.created_at DESC LIMIT 1", input.ConversationID, message.AuthorID, int64(message.CreatedAt)).Scan(&relay)
	}
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &relay, nil
}

// queueRelay queues a reply of a relay's target for listInputs to bring back (refused = relay; the action names
// the relay), and closes the relay so it takes no other message. Reports whether the message is a relayed reply.
func queueRelay(ctx context.Context, tx *sql.Tx, input chat.AgentInput) (bool, error) {
	if !input.IsDm {
		return false, nil
	}
	message := input.Message
	relay, err := openRelay(ctx, tx, input)
	if err != nil || relay == nil {
		return false, err
	}
	var threadKey string
	var sender id.ID
	var root, agentUser sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT origin_thread_key, origin_root_message_id, agent_user_id, sender_user_id "+
		"FROM agent_relays WHERE id = $1", *relay).Scan(&threadKey, &root, &agentUser, &sender); err != nil {
		return false, err
	}
	// A reply that mentions the agent is its author's instruction to the agent, not an answer for the requester; so is
	// a reply while the agent works in this thread for someone (it steers or answers that run). The agent runs for the
	// replier as usual (recordInput; pendingInputs names the relay), and the relay stays open for a plain reply.
	if message.ThreadRootID != nil {
		if slices.Contains(message.Mentions.UserIDs, sender) {
			return false, nil
		}
		var agentColumn *id.ID
		if parsed, err := id.Parse(agentUser.String); agentUser.Valid && err == nil {
			agentColumn = &parsed
		}
		var busy db.Flag
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_threads WHERE thread_key = $1 "+
			"AND status IN ('running', 'waiting'))", AgentThreadKey(agentColumn, *message.ThreadRootID)).Scan(&busy); err != nil {
			return false, err
		}
		if busy {
			return false, nil
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_relays SET closed_at = $1 WHERE id = $2 AND closed_at IS NULL",
		int64(message.CreatedAt), *relay); err != nil {
		return false, err
	}
	action, _ := json.Marshal(map[string]any{"type": "relay", "relay_id": relay.String()})
	_, err = tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
		"root_message_id, author_id, kind, created_at, action, agent_user_id, refused) VALUES ($1, $2, $3, $4, $5, $6, "+
		"'answer', $7, $8, $9, $10) ON CONFLICT (message_id) DO NOTHING", message.ID, input.WorkspaceID,
		input.ConversationID, threadKey, nullString(root), message.AuthorID, message.CreatedAt, string(action),
		nullString(agentUser), refusedRelay)
	return err == nil, err
}

// relayReply brings one queued reply back into the driver's thread as the agent, then answers the agent there when
// it waits for this reply. The posted message has a fixed nonce, so a retry after a failure posts it once.
func (s *Service) relayReply(ctx context.Context, input PendingInput) {
	err := func() error {
		var action struct {
			RelayID string `json:"relay_id"`
		}
		messageID, err := id.Parse(input.MessageID)
		if err != nil {
			return err
		}
		if json.Unmarshal(input.Action, &action) != nil {
			_, err := acknowledge(ctx, s.db.Pool(), messageID)
			return err
		}
		pool := s.db.Pool()
		var (
			workspaceID, sender, target, conversation id.ID
			root, agentUser                           sql.NullString
			threadKey                                 string
			wait                                      int64
			answered                                  sql.NullInt64
		)
		if err := pool.QueryRowContext(ctx, "SELECT workspace_id, sender_user_id, target_user_id, "+
			"origin_conversation_id, origin_root_message_id, origin_thread_key, agent_user_id, wait_for_reply, answered_at "+
			"FROM agent_relays WHERE id = $1", action.RelayID).Scan(&workspaceID, &sender, &target, &conversation, &root,
			&threadKey, &agentUser, &wait, &answered); err != nil {
			if isNoRows(err) {
				_, err = acknowledge(ctx, pool, messageID)
			}
			return err
		}
		var rootID *id.ID
		if root.Valid {
			parsed, err := id.Parse(root.String)
			if err != nil {
				return err
			}
			rootID = &parsed
		}
		body := fmt.Sprintf("**%s** replied:\n%s", input.AuthorName, quoted(input.Body))
		if strings.TrimSpace(input.Body) == "" {
			body = fmt.Sprintf("**%s** replied with a file in our direct message.", input.AuthorName)
		}
		// A quote reply names the message it answers, so the requester (and the waiting agent) knows which one.
		if input.ReplyTo != nil {
			body += fmt.Sprintf("\n\n_In reply to %s's message:_\n%s", input.ReplyTo.AuthorName,
				quoted(truncateRunes(input.ReplyTo.Text(), relayQuoteChars)))
		}
		posted, err := s.chat.Send(ctx, workspaceID, sender, chat.SendInput{ConversationID: conversation,
			ThreadRootID: rootID, Body: body, Nonce: truncate("relay:"+input.MessageID, 64)}, true)
		if err != nil && !chat.IsUnavailable(err) {
			// The thread is gone or closed: nothing to bring the reply to.
			slog.Warn("agent relay refused", "error", err.Error())
			_, err = acknowledge(ctx, pool, messageID)
			return err
		}
		if err != nil {
			return err
		}
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// The first reply answers the agent when its thread still waits for this target.
		if wait == 1 && !answered.Valid {
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, "+
				"thread_key, root_message_id, author_id, kind, created_at, agent_user_id) SELECT $1, $2, $3, $4, $5, $6, "+
				"'answer', $7, $8 WHERE EXISTS (SELECT 1 FROM agent_threads WHERE thread_key = $4 AND status = 'waiting' "+
				"AND waiting_for_user_id = $6) ON CONFLICT (message_id) DO NOTHING", posted.ID, workspaceID, conversation,
				threadKey, nullString(root), target, posted.CreatedAt, nullString(agentUser)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_relays SET answered_at = $1 WHERE id = $2 AND answered_at IS NULL",
			timestamp.Now(), action.RelayID); err != nil {
			return err
		}
		if _, err := acknowledge(ctx, tx, messageID); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		// Tried again on the next poll.
		slog.Warn("agent relay", "error", err.Error())
	}
}

// closeExpiredRelays closes relays past their lifetime. One whose agent still waits gets a note in its thread, and
// the thread stops waiting.
func (s *Service) closeExpiredRelays(ctx context.Context) {
	err := func() error {
		pool := s.db.Pool()
		now := int64(timestamp.Now())
		rows, err := pool.QueryContext(ctx, "SELECT r.id, r.workspace_id, r.sender_user_id, r.target_user_id, "+
			"r.origin_conversation_id, r.origin_root_message_id, r.origin_thread_key, r.wait_for_reply, r.answered_at, "+
			"u.display_name FROM agent_relays r JOIN users u ON u.id = r.target_user_id WHERE r.closed_at IS NULL "+
			"AND r.expires_at <= $1 ORDER BY r.expires_at LIMIT 20", now)
		if err != nil {
			return err
		}
		type expired struct {
			id, workspace, sender, target, conversation id.ID
			root                                        sql.NullString
			threadKey, name                             string
			wait                                        int64
			answered                                    sql.NullInt64
		}
		var list []expired
		for rows.Next() {
			var e expired
			if err := rows.Scan(&e.id, &e.workspace, &e.sender, &e.target, &e.conversation, &e.root, &e.threadKey,
				&e.wait, &e.answered, &e.name); err != nil {
				rows.Close()
				return err
			}
			list = append(list, e)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, e := range list {
			claimed, err := pool.ExecContext(ctx, "UPDATE agent_relays SET closed_at = $1 WHERE id = $2 "+
				"AND closed_at IS NULL", now, e.id)
			if err != nil {
				return err
			}
			if n, _ := claimed.RowsAffected(); n != 1 || e.wait != 1 || e.answered.Valid {
				continue
			}
			result, err := pool.ExecContext(ctx, "UPDATE agent_threads SET status = 'idle', waiting_for_user_id = NULL, "+
				"updated_at = $1 WHERE thread_key = $2 AND status = 'waiting' AND waiting_for_user_id = $3", now,
				e.threadKey, e.target)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n != 1 {
				continue
			}
			var rootID *id.ID
			if parsed, err := id.Parse(e.root.String); e.root.Valid && err == nil {
				rootID = &parsed
			}
			if _, err := s.chat.Send(ctx, e.workspace, e.sender, chat.SendInput{ConversationID: e.conversation,
				ThreadRootID: rootID, Body: fmt.Sprintf("No answer from **%s** in 24 hours, so I stopped waiting. "+
					"Mention me to go on without it.", e.name), Nonce: truncate("relay-expired:"+e.id.String(), 64)},
				true); err != nil {
				slog.Warn("agent relay expiry note", "error", err.Error())
			}
		}
		return nil
	}()
	if err != nil {
		slog.Warn("agent relays expiry", "error", err.Error())
	}
}
