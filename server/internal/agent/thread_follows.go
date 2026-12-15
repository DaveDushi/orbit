package agent

// Threads that agents follow (docs/agent.md, "Threads the agent follows"). An agent follows a chat thread once a
// person mentioned it there (in the root or a reply) or it replied there. A person's later reply in the thread then
// wakes it without a mention: the input is marked `followed`, and the agent first asks a cheap model whether the
// reply is for it (apps/agent/src/reply-check.ts); an external agent gets the event with `followed_thread` and decides
// itself. One agent per reply: the one that was active last in the thread. Following ends when a person stops it
// ("@Agent stop following", the thread menu) or after followIdle without the agent's activity there.

import (
	"context"
	"database/sql"
	"regexp"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// followIdle: following ends after 7 days without a mention of the agent or a reply by it in the thread.
	followIdle int64 = 7 * 24 * 60 * 60 * 1000
	// followWakesPerHour caps the un-mentioned wakes of one thread.
	followWakesPerHour int64 = 20
)

// stopFollowingText is a message (without its mention tokens) that only asks the agent to stop following.
var stopFollowingText = regexp.MustCompile(`(?i)^(please\s+)?(stop\s+(following|replying|answering|responding)|unfollow)` +
	`(\s+(here|(in|to|on)?\s*this\s+thread))?(,?\s*please)?[\s.!]*$`)

var mentionToken = regexp.MustCompile(`<[@#!][^>]*>`)

// IsStopFollowing reports whether body asks the mentioned agent to stop following the thread.
func IsStopFollowing(body string) bool {
	return stopFollowingText.MatchString(strings.TrimSpace(mentionToken.ReplaceAllString(body, "")))
}

// noteFollow starts or refreshes agent's follow of a thread. A mention starts it again after a stop; an agent's own
// reply only refreshes a follow that is not stopped (or starts one).
func noteFollow(ctx context.Context, tx *sql.Tx, workspaceID, conversationID, root, agent id.ID, mention bool,
	now int64) error {
	query := "INSERT INTO agent_thread_follows (conversation_id, root_message_id, agent_user_id, workspace_id, " +
		"active_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT (conversation_id, root_message_id, agent_user_id) " +
		"DO UPDATE SET active_at = excluded.active_at"
	if mention {
		query += ", stopped_at = NULL"
	}
	_, err := tx.ExecContext(ctx, query, conversationID, root, agent, workspaceID, now)
	return err
}

// stopFollow stops the agent's follow of a thread (every agent's when agent is nil); the number stopped.
func stopFollow(ctx context.Context, q db.Querier, conversationID, root id.ID, agent *id.ID, now int64) (int64, error) {
	var (
		result sql.Result
		err    error
	)
	if agent != nil {
		// Kept as stopped, so the agent's next reply does not start it again.
		result, err = q.ExecContext(ctx, "INSERT INTO agent_thread_follows (conversation_id, root_message_id, "+
			"agent_user_id, workspace_id, active_at, stopped_at) SELECT c.id, $2, $3, c.workspace_id, $4, $4 "+
			"FROM chat_conversations c WHERE c.id = $1 ON CONFLICT (conversation_id, root_message_id, agent_user_id) "+
			"DO UPDATE SET stopped_at = excluded.stopped_at WHERE agent_thread_follows.stopped_at IS NULL",
			conversationID, root, *agent, now)
	} else {
		result, err = q.ExecContext(ctx, "UPDATE agent_thread_follows SET stopped_at = $3 WHERE conversation_id = $1 "+
			"AND root_message_id = $2 AND stopped_at IS NULL AND active_at >= $4", conversationID, root, now,
			now-followIdle)
	}
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// followingAgent is the agent that gets a person's un-mentioned reply in a thread: among the live agents that follow
// it, the one active there last. A thread whose root an agent posted counts as followed by that agent (a routine's
// or heartbeat's message, an external agent's post) unless it was stopped. Nil when none, or when the thread had
// followWakesPerHour such wakes in the last hour.
func followingAgent(ctx context.Context, tx *sql.Tx, workspaceID, conversationID, root id.ID, live func(id.ID) bool,
	now int64) (*id.ID, error) {
	var rootAuthor id.ID
	var rootAt int64
	switch err := tx.QueryRowContext(ctx, "SELECT author_id, created_at FROM chat_messages WHERE id = $1 "+
		"AND conversation_id = $2", root, conversationID).Scan(&rootAuthor, &rootAt); {
	case isNoRows(err):
		return nil, nil
	case err != nil:
		return nil, err
	}
	if live(rootAuthor) && rootAt >= now-followIdle {
		// The root's author follows from the root on; a row of its own (a reply, a stop) takes over.
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_thread_follows (conversation_id, root_message_id, "+
			"agent_user_id, workspace_id, active_at) VALUES ($1, $2, $3, $4, $5) ON CONFLICT "+
			"(conversation_id, root_message_id, agent_user_id) DO NOTHING", conversationID, root, rootAuthor,
			workspaceID, rootAt); err != nil {
			return nil, err
		}
	}
	followers, err := scanIDs(ctx, tx, "SELECT agent_user_id FROM agent_thread_follows WHERE conversation_id = $1 "+
		"AND root_message_id = $2 AND stopped_at IS NULL AND active_at >= $3 ORDER BY active_at DESC, agent_user_id",
		conversationID, root, now-followIdle)
	if err != nil {
		return nil, err
	}
	for _, agent := range followers {
		if !live(agent) {
			continue
		}
		var wakes int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_inputs WHERE root_message_id = $1 "+
			"AND followed = 1 AND created_at >= $2", root, now-60*60*1000).Scan(&wakes); err != nil {
			return nil, err
		}
		if wakes >= followWakesPerHour {
			return nil, nil
		}
		return &agent, nil
	}
	return nil, nil
}

// StopThreadFollows stops every agent's follow of a thread (the thread menu); the number stopped. The caller checked
// that the person can read the root.
func StopThreadFollows(ctx context.Context, database *db.Database, workspaceID, root id.ID) (int64, error) {
	var conversationID id.ID
	err := database.Pool().QueryRowContext(ctx, "SELECT m.conversation_id FROM chat_messages m "+
		"JOIN chat_conversations c ON c.id = m.conversation_id WHERE m.id = $1 AND c.workspace_id = $2",
		root, workspaceID).Scan(&conversationID)
	if isNoRows(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// One atomic statement on the thread's own rows.
	return stopFollow(ctx, database.Pool(), conversationID, root, nil, timestamp.Now().Int64())
}

// ThreadFollowers is the agents that follow a thread now, the one active last first. The caller checked that the
// person can read the root.
func ThreadFollowers(ctx context.Context, q db.Querier, workspaceID, root id.ID) ([]id.ID, error) {
	return scanIDs(ctx, q, "SELECT f.agent_user_id FROM chat_messages m JOIN agent_thread_follows f "+
		"ON f.conversation_id = m.conversation_id AND f.root_message_id = m.id WHERE m.id = $1 AND f.workspace_id = $2 "+
		"AND f.stopped_at IS NULL AND f.active_at >= $3 ORDER BY f.active_at DESC, f.agent_user_id",
		root, workspaceID, timestamp.Now().Int64()-followIdle)
}

// The thread menu: which agents follow a thread, and "Stop agent replies in this thread".
func (s *Service) threadFollowers(c *httpx.Ctx) error {
	workspaceID, root, err := s.readableThread(c)
	if err != nil {
		return err
	}
	agents, err := ThreadFollowers(c.Context(), s.db.Pool(), workspaceID, root)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"agent_user_ids": agents})
}

func (s *Service) stopThreadFollows(c *httpx.Ctx) error {
	workspaceID, root, err := s.readableThread(c)
	if err != nil {
		return err
	}
	stopped, err := StopThreadFollows(c.Context(), s.db, workspaceID, root)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"stopped": stopped})
}

// readableThread is the workspace and root of the path, when the person can read the root.
func (s *Service) readableThread(c *httpx.Ctx) (id.ID, id.ID, error) {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	root, err := pathID(c, "root_message_id")
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	if s.chat == nil {
		return id.ID{}, id.ID{}, notFound()
	}
	readable, err := s.chat.Store().CanReadMessage(c.Context(), workspaceID, actor.UserID, root)
	if err != nil {
		return id.ID{}, id.ID{}, unavailable(err)
	}
	if !readable {
		return id.ID{}, id.ID{}, notFound()
	}
	return workspaceID, root, nil
}

// ReplyCheck is the sidecar's log of a followed reply's check: the model, the decision and the tokens (no content).
type ReplyCheck struct {
	Model   string `json:"model"`
	Respond bool   `json:"respond"`
	Tokens  int64  `json:"tokens"`
	Invalid bool   `json:"invalid"`
}

func (s *Service) recordReplyCheck(c *httpx.Ctx) error {
	var body ReplyCheck
	if !DecodeAxumLoose(c, &body) {
		return nil
	}
	if err := s.SidecarOnly(c); err != nil {
		return err
	}
	messageID, err := pathID(c, "message_id")
	if err != nil {
		return err
	}
	flag := func(b bool) int64 {
		if b {
			return 1
		}
		return 0
	}
	model := body.Model
	if len(model) > 100 {
		model = model[:100]
	}
	// One atomic statement: the log row of a followed input that exists.
	if _, err := s.db.Pool().ExecContext(c.Context(), "INSERT INTO agent_reply_checks (message_id, workspace_id, "+
		"agent_user_id, model, respond, invalid, tokens, created_at) SELECT i.message_id, i.workspace_id, "+
		"COALESCE(i.agent_user_id, (SELECT user_id FROM agent_bot WHERE id = 1)), $2, $3, $4, $5, $6 "+
		"FROM agent_inputs i WHERE i.message_id = $1 AND i.followed = 1 ON CONFLICT (message_id) DO NOTHING",
		messageID, model, flag(body.Respond), flag(body.Invalid), max(body.Tokens, 0), timestamp.Now()); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}
