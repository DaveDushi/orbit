package agent

// The agent posts in a channel as itself, for its driver (post_in_channel): POST …/agent-tools/post, for agent
// sessions of the driver of a running thread only. It starts a new message in the channel (or replies in one of its
// threads); the message's author is the agent's bot user, never the driver.
//
// Rules: the channel is not a DM, not archived, and the driver can see it (a public channel, or a private one they
// are in; any other channel answers as an unknown one). The agent works there: the default agent everywhere, a
// custom agent in its card's channels (or every channel). The agent joins a public channel it is not in; a private
// channel needs the agent as a member already. No @channel or @here. The driver approves each post (ask_all), or an
// "Always allow" rule or risky_only lets it run; every post is audited.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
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

// PostTool is the agent's tool that posts in a channel as the agent.
const PostTool = "post_in_channel"

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/post", s.channelPostCall)
	})
}

// PostPolicy is the approval rule of a channel post. Not risky: it stays inside Orbit, and risky_only lets it run.
func PostPolicy(workspaceID id.ID) *Policy {
	return OrbitPolicy(workspaceID, PostTool, "Post in channels for you", "")
}

type channelPostBody struct {
	Tool           string  `json:"tool"`
	Channel        string  `json:"channel"`
	Text           string  `json:"text"`
	ThreadRootID   *string `json:"thread_root_id"`
	CallID         string  `json:"call_id" default:""`
	ConversationID string  `json:"conversation_id"`
	RootMessageID  *string `json:"root_message_id"`
}

// postChannel is a resolved channel.
type postChannel struct {
	id          id.ID
	name        string
	public      bool
	agentMember bool
}

// resolveChannel finds the channel named by wanted (its id, #name or name) that the driver can see; nil when there is
// none, so a channel the driver cannot see answers like an unknown one.
func resolveChannel(ctx context.Context, q db.Querier, workspaceID, driver, agentUser id.ID,
	wanted string) (*postChannel, error) {
	wanted = strings.TrimSpace(wanted)
	wanted = strings.TrimSuffix(strings.TrimPrefix(wanted, "<#"), ">")
	wanted = strings.TrimSpace(strings.TrimPrefix(wanted, "#"))
	if strings.HasPrefix(wanted, "channel(") && strings.HasSuffix(wanted, ")") {
		wanted = strings.TrimSuffix(strings.TrimPrefix(wanted, "channel("), ")")
	}
	if wanted == "" {
		return nil, nil
	}
	query := "SELECT c.id, c.name, c.kind, EXISTS (SELECT 1 FROM chat_members m WHERE m.conversation_id = c.id " +
		"AND m.user_id = $3) FROM chat_conversations c WHERE c.workspace_id = $1 AND c.kind <> 'dm' " +
		"AND c.archived_at IS NULL AND (c.kind = 'public' OR EXISTS (SELECT 1 FROM chat_members m " +
		"WHERE m.conversation_id = c.id AND m.user_id = $2)) AND "
	args := []any{workspaceID, driver, agentUser}
	if parsed, err := id.Parse(wanted); err == nil {
		query += "c.id = $4"
		args = append(args, parsed)
	} else {
		query += "lower(c.name) = lower($4)"
		args = append(args, wanted)
	}
	var (
		channel postChannel
		name    sql.NullString
		kind    string
		member  db.Flag
	)
	err := q.QueryRowContext(ctx, query+" ORDER BY c.created_at LIMIT 1", args...).Scan(&channel.id, &name, &kind,
		&member)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	channel.name, channel.public, channel.agentMember = name.String, kind == "public", bool(member)
	return &channel, nil
}

// runningThreadOf: the driver runs this agent's thread conversation/root now.
func (s *Service) runningThreadOf(ctx context.Context, driver *Driver, conversation string, root *string) (bool, error) {
	conversationID, err := id.Parse(conversation)
	if err != nil {
		return false, nil
	}
	base := conversationID
	if root != nil {
		parsed, err := id.Parse(*root)
		if err != nil {
			return false, nil
		}
		base = parsed
	}
	var running db.Flag
	err = s.db.Pool().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_threads WHERE thread_key = $1 "+
		"AND workspace_id = $2 AND conversation_id = $3 AND driver_user_id = $4 AND status = 'running')",
		AgentThreadKey(driver.Agent, base), driver.WorkspaceID, conversationID, driver.UserID).Scan(&running)
	return bool(running), err
}

// mailBeatPlace: a Team PA mail beat ran in the conversation (a group DM of a shared mailbox's readers). Its thread
// holds that mail, so no run there posts anywhere else (scheduled/mail_checks.go).
func mailBeatPlace(ctx context.Context, q db.Querier, conversation string) (bool, error) {
	var found db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_wake_runs w JOIN agent_inputs i "+
		"ON i.message_id = w.id WHERE w.mailbox_id IS NOT NULL AND i.conversation_id = $1)", conversation).Scan(&found)
	return bool(found), err
}

// mailBeatRefusal is the answer to a post from a mail beat's place.
const mailBeatRefusal = "This conversation holds a shared mailbox's mail, for its readers only: answer here, " +
	"never in another channel or DM. Nothing was sent."

func (s *Service) channelPostCall(c *httpx.Ctx) error {
	var body channelPostBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	if body.Tool != PostTool {
		return refusedJSON(c, "Unknown tool.")
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	if scope != nil && scope.Tools != nil && !containsString(scope.Tools, PostTool) {
		return refusedJSON(c, "This agent's tools do not include post_in_channel.")
	}
	running, err := s.runningThreadOf(ctx, driver, body.ConversationID, body.RootMessageID)
	if err != nil {
		return unavailable(err)
	}
	if !running {
		return integrationProblem(http.StatusForbidden, "agent_run_required", "Tools run only in a thread whose current run the caller drives.")
	}
	if mail, err := mailBeatPlace(ctx, s.db.Pool(), body.ConversationID); err != nil {
		return unavailable(err)
	} else if mail {
		return refusedJSON(c, mailBeatRefusal)
	}
	text := strings.TrimSpace(body.Text)
	if text == "" || utf8.RuneCountInString(text) > maxDirectMessageChars {
		return refusedJSON(c, "Give the text to post (at most 4000 characters).")
	}
	for _, token := range []string{"<!channel>", "<!here>", "<!everyone>"} {
		if strings.Contains(text, token) {
			return refusedJSON(c, "Agents never post @channel or @here. Nothing was posted.")
		}
	}
	var threadRoot *id.ID
	if body.ThreadRootID != nil && strings.TrimSpace(*body.ThreadRootID) != "" {
		parsed, err := id.Parse(strings.TrimSpace(*body.ThreadRootID))
		if err != nil {
			return refusedJSON(c, "Unknown thread_root_id: give the id of a message in that channel.")
		}
		threadRoot = &parsed
	}
	pool := s.db.Pool()
	sender, err := s.poster(ctx, driver.WorkspaceID, driver.Agent)
	if err != nil {
		return unavailable(err)
	}
	channel, err := resolveChannel(ctx, pool, driver.WorkspaceID, driver.UserID, sender, body.Channel)
	if err != nil {
		return unavailable(err)
	}
	if channel == nil {
		return refusedJSON(c, fmt.Sprintf("No channel %q that the driver can see (or it is archived). Nothing was posted.",
			strings.TrimSpace(body.Channel)))
	}
	if driver.Agent != nil {
		live, err := liveAgent(ctx, pool, driver.WorkspaceID, *driver.Agent)
		if err != nil {
			return unavailable(err)
		}
		if live == nil {
			return refusedJSON(c, "This agent was deleted.")
		}
		allowed, err := allowedIn(ctx, pool, live, channel.id)
		if err != nil {
			return unavailable(err)
		}
		if !allowed {
			names, err := channelNames(ctx, pool, live)
			if err != nil {
				return unavailable(err)
			}
			where := "none"
			if len(names) > 0 {
				where = "#" + strings.Join(names, ", #")
			}
			return refusedJSON(c, fmt.Sprintf("You do not work in #%s: your card's channels are %s. An owner or admin "+
				"adds channels on your card in Settings → Agentic → Agents. Nothing was posted.", channel.name, where))
		}
	}
	if !channel.public && !channel.agentMember {
		return refusedJSON(c, fmt.Sprintf("#%s is private and you are not in it: someone in it must add you first. "+
			"Nothing was posted.", channel.name))
	}
	arguments := map[string]any{"channel": channel.id.String(), "text": text}
	if threadRoot != nil {
		arguments["thread_root_id"] = threadRoot.String()
	}
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Post in #" + channel.name + ": " + Canonical(arguments)})
	}
	policy := PostPolicy(driver.WorkspaceID)
	approval, err := Approve(ctx, s.db, ApprovesMessage(driver.WorkspaceID.String()), driver.UserID,
		body.ConversationID, body.RootMessageID, PostTool, Hash(Canonical(arguments)), policy)
	if err != nil {
		return unavailable(err)
	}
	if !approval.Granted {
		senderName, err := displayName(ctx, pool, sender)
		if err != nil {
			return unavailable(err)
		}
		where := "#" + channel.name
		if threadRoot != nil {
			where = "a thread of #" + channel.name
		}
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action":     fmt.Sprintf("Orbit: post in %s as %s, on your behalf:\n%s", where, senderName, quoted(text)),
			"expires_at": approval.ExpiresAt}))
	}
	now := timestamp.Now()
	if !channel.agentMember {
		// A public channel of the agent's: it joins with everything read, as for a routine or the team beat.
		if _, err := pool.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, "+
			"last_read_message_id, read_count, joined_at) SELECT c.id, $2, c.workspace_id, 'mentions', NULL, "+
			"c.message_count, $3 FROM chat_conversations c WHERE c.id = $1 AND c.kind = 'public' "+
			"ON CONFLICT (conversation_id, user_id) DO NOTHING", channel.id, sender, now); err != nil {
			return unavailable(err)
		}
	}
	nonce := "post:" + approval.ID
	if body.CallID != "" {
		nonce = "post:" + body.CallID
	}
	message, err := s.chat.Send(ctx, driver.WorkspaceID, sender, chat.SendInput{ConversationID: channel.id,
		ThreadRootID: threadRoot, Body: text, Nonce: truncate(nonce, 64)}, true)
	if err != nil {
		if chat.IsUnavailable(err) {
			return unavailable(err)
		}
		slog.Warn("agent channel post refused", "error", err.Error())
		if threadRoot != nil {
			return refusedJSON(c, "Orbit refused the post: thread_root_id must be the first message of a thread in #"+
				channel.name+". Nothing was posted.")
		}
		return refusedJSON(c, "Orbit refused the post in #"+channel.name+". Nothing was posted.")
	}
	request := c.RequestID()
	if request == "" {
		request = "agent-post"
	}
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, driver.WorkspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, driver.WorkspaceID, audit.Entry{ActorID: &driver.UserID,
			Action: "agent_post.sent", Outcome: audit.Success, ResourceType: "chat_conversation", ResourceID: &channel.id,
			RequestID: request, Metadata: map[string]any{"tool": PostTool, "approval_id": approval.ID,
				"requested_by": driver.UserID.String(), "sender_user_id": sender.String(),
				"message_id": message.ID.String(), "conversation_id": body.ConversationID,
				"root_message_id": body.RootMessageID}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent channel post audit", "error", err.Error())
	}
	result := map[string]any{"channel": "#" + channel.name, "conversation_id": channel.id, "message_id": message.ID}
	if message.ThreadRootID != nil {
		result["thread_root_id"] = message.ThreadRootID
	}
	return c.OK(map[string]any{"status": "ok", "result": result})
}
