package agent

// Stop of a running agent run. The driver of the run, or an owner or admin, presses Stop on the run's message (chat,
// the Ask bar, a task comment or a doc comment), presses Esc in the conversation, types "stop" in the thread, or an
// admin stops all runs of an agent. Orbit acts at once: the thread is idle (no new agent session, no model proxy
// call), the driver's open approvals in the thread expire, and the driver's agent sessions with that agent end. The
// sidecar reads the stop with its next poll (agent_run_stops), aborts the Pi run (the model stream, the tool that
// runs: its Orbit call, cloud browser step or sandbox command), writes "Stopped by …" with the partial answer into
// the run's message, and marks the stop done. Pi keeps the abort, so a restart does not resume the run. Routines and
// heartbeats stay on: only the run stops.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		// Under /agent and /agents: agent sessions never reach them (scope.go `denied`).
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent/runs/stop", s.stopRunRoute)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agents/default/stop-runs", s.stopDefaultRuns)
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agents/{agent_id}/stop-runs", s.stopAgentRuns)
		r.HandleUndocumented("POST /api/internal/agent/run-stops/{stop_id}/done", s.runStopDone)
	})
}

// IsStopRun: the message is only "stop" (any case, an ending "." or "!"), after any leading mentions. Typed by the
// driver or an owner or admin while a run goes in the thread, it stops the run.
func IsStopRun(body string) bool {
	text := strings.TrimSpace(body)
	for strings.HasPrefix(text, "<@") {
		_, after, found := strings.Cut(text[2:], ">")
		if !found {
			return false
		}
		text = strings.TrimLeftFunc(after, unicode.IsSpace)
	}
	text = strings.TrimRight(text, ".!")
	return strings.EqualFold(text, "stop")
}

// runThread is a thread whose run may be stopped.
type runThread struct {
	key       string
	driver    *id.ID
	agentUser *string
	conv      string
	root      *string
}

// mayStop: the actor drove the run, or manages the workspace's agents (owners and admins).
func mayStop(ctx context.Context, q db.Querier, workspaceID, actorID id.ID, driver *id.ID) (bool, error) {
	if driver != nil && *driver == actorID {
		return true, nil
	}
	actor, err := access.Actor(ctx, q, workspaceID, actorID)
	if err != nil || actor == nil {
		return false, err
	}
	return actor.Can(policy.AgentsManage), nil
}

// activeThread is the workspace's thread when a run goes or waits in it; nil when not.
func activeThread(ctx context.Context, q db.Querier, workspaceID id.ID, threadKey string) (*runThread, error) {
	var (
		thread runThread
		driver sql.NullString
		agent  sql.NullString
		root   sql.NullString
	)
	err := q.QueryRowContext(ctx, "SELECT thread_key, driver_user_id, agent_user_id, conversation_id, root_message_id "+
		"FROM agent_threads WHERE thread_key = $1 AND workspace_id = $2 AND status IN ('running', 'waiting')",
		threadKey, workspaceID).Scan(&thread.key, &driver, &agent, &thread.conv, &root)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if parsed, err := id.Parse(driver.String); err == nil {
		thread.driver = &parsed
	}
	if agent.Valid {
		thread.agentUser = &agent.String
	}
	if root.Valid {
		thread.root = &root.String
	}
	return &thread, nil
}

// stopThread stops the run of thread for by (checked by the caller): the stop for the sidecar (only the run of
// inputID when set), the thread idle, the driver's open approvals in the thread expired, and the driver's agent
// sessions with that agent ended (their other runs get a new session on their next call).
func stopThread(ctx context.Context, q db.Querier, workspaceID id.ID, thread *runThread, inputID *string, by id.ID,
	now timestamp.Millis) error {
	if _, err := q.ExecContext(ctx, "INSERT INTO agent_run_stops (id, workspace_id, thread_key, input_id, requested_by, "+
		"created_at) VALUES ($1, $2, $3, $4, $5, $6)", id.New(), workspaceID, thread.key, inputID, by, now); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, "UPDATE agent_threads SET status = 'idle', waiting_for_user_id = NULL, "+
		"updated_at = $1 WHERE thread_key = $2", now, thread.key); err != nil {
		return err
	}
	if thread.driver == nil {
		return nil
	}
	for _, table := range []string{"agent_integration_approvals", "agent_drive_approvals"} {
		if _, err := q.ExecContext(ctx, "UPDATE "+table+" SET expires_at = $1 WHERE user_id = $2 AND "+
			"conversation_id = $3 AND root_message_id IS NOT DISTINCT FROM $4 AND used_at IS NULL AND expires_at > $1",
			now, *thread.driver, thread.conv, thread.root); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, "DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sessions "+
		"WHERE user_id = $1 AND workspace_id = $2 AND agent_user_id IS NOT DISTINCT FROM $3)",
		*thread.driver, workspaceID, thread.agentUser)
	return err
}

// stopTyped handles a typed "stop" in a thread where a run goes or waits: it stops the run when the author may stop
// it, and reports whether it did (the message is then no input).
func stopTyped(ctx context.Context, tx *sql.Tx, workspaceID id.ID, threadKey id.ID, author id.ID, body string,
	now timestamp.Millis) (bool, error) {
	if !IsStopRun(body) {
		return false, nil
	}
	thread, err := activeThread(ctx, tx, workspaceID, threadKey.String())
	if err != nil || thread == nil {
		return false, err
	}
	allowed, err := mayStop(ctx, tx, workspaceID, author, thread.driver)
	if err != nil || !allowed {
		return false, err
	}
	return true, stopThread(ctx, tx, workspaceID, thread, nil, author, now)
}

// StopDriverRuns stops the runs that driver drives in a conversation (the cloud browser's Stop in its live view).
func StopDriverRuns(ctx context.Context, database *db.Database, workspaceID, conversationID, driver id.ID) (int, error) {
	tx, err := database.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	keys, err := scanStrings(ctx, tx, "SELECT thread_key FROM agent_threads WHERE workspace_id = $1 AND "+
		"conversation_id = $2 AND driver_user_id = $3 AND status IN ('running', 'waiting')", workspaceID,
		conversationID, driver)
	if err != nil {
		return 0, err
	}
	now := timestamp.Now()
	stopped := 0
	for _, key := range keys {
		thread, err := activeThread(ctx, tx, workspaceID, key)
		if err != nil {
			return 0, err
		}
		if thread == nil {
			continue
		}
		if err := stopThread(ctx, tx, workspaceID, thread, nil, driver, now); err != nil {
			return 0, err
		}
		stopped++
	}
	return stopped, tx.Commit()
}

// stopBody names the run to stop by where it shows: its chat message (the "Working" message, also in the Ask bar),
// its comment on a task or in a doc comment thread, or a conversation (and thread) for Esc. Exactly one is given,
// root_message_id only with conversation_id.
type stopBody struct {
	MessageID      *id.ID `json:"message_id"`
	TaskCommentID  *id.ID `json:"task_comment_id"`
	PageThreadID   *id.ID `json:"page_thread_id"`
	ConversationID *id.ID `json:"conversation_id"`
	RootMessageID  *id.ID `json:"root_message_id"`
}

// stopTarget is a thread to stop, and the run in it when known.
type stopTarget struct {
	threadKey string
	inputID   *string
}

// stopTargets finds the threads the body names, in the workspace only.
func stopTargets(ctx context.Context, q db.Querier, workspaceID id.ID, body stopBody) ([]stopTarget, error) {
	given := 0
	for _, set := range []bool{body.MessageID != nil, body.TaskCommentID != nil, body.PageThreadID != nil,
		body.ConversationID != nil} {
		if set {
			given++
		}
	}
	if given != 1 || body.RootMessageID != nil && body.ConversationID == nil {
		return nil, httpx.Validation("message_id")
	}
	one := func(query string, args ...any) ([]stopTarget, error) {
		var key string
		err := q.QueryRowContext(ctx, query, args...).Scan(&key)
		if isNoRows(err) {
			return nil, nil
		}
		return []stopTarget{{threadKey: key}}, err
	}
	switch {
	case body.MessageID != nil:
		// The run's message has the nonce agent:<input id> (a long answer's later parts agent:<input id>:<n>).
		var nonce sql.NullString
		err := q.QueryRowContext(ctx, "SELECT m.nonce FROM chat_messages m JOIN chat_conversations c ON "+
			"c.id = m.conversation_id WHERE m.id = $1 AND c.workspace_id = $2", *body.MessageID, workspaceID).Scan(&nonce)
		if isNoRows(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		inputText, ok := strings.CutPrefix(nonce.String, "agent:")
		input, parseErr := id.Parse(strings.SplitN(inputText, ":", 2)[0])
		if !ok || parseErr != nil {
			return nil, nil
		}
		var key string
		err = q.QueryRowContext(ctx, "SELECT thread_key FROM agent_inputs WHERE message_id = $1 AND workspace_id = $2",
			input, workspaceID).Scan(&key)
		if isNoRows(err) {
			return nil, nil
		}
		inputID := input.String()
		return []stopTarget{{threadKey: key, inputID: &inputID}}, err
	case body.TaskCommentID != nil:
		return one("SELECT thread_key FROM agent_task_runs WHERE result_comment_id = $1 AND workspace_id = $2 AND "+
			"thread_key IS NOT NULL ORDER BY created_at DESC LIMIT 1", *body.TaskCommentID, workspaceID)
	case body.PageThreadID != nil:
		return one("SELECT thread_key FROM agent_page_runs WHERE thread_id = $1 AND workspace_id = $2 AND "+
			"thread_key IS NOT NULL ORDER BY created_at DESC LIMIT 1", *body.PageThreadID, workspaceID)
	}
	keys, err := scanStrings(ctx, q, "SELECT thread_key FROM agent_threads WHERE workspace_id = $1 AND "+
		"conversation_id = $2 AND root_message_id IS NOT DISTINCT FROM $3 AND status IN ('running', 'waiting')",
		workspaceID, *body.ConversationID, body.RootMessageID)
	targets := make([]stopTarget, 0, len(keys))
	for _, key := range keys {
		targets = append(targets, stopTarget{threadKey: key})
	}
	return targets, err
}

var errStopForbidden = apiError(http.StatusForbidden, "agent_stop_forbidden",
	"Only the person who started this run, or an owner or admin, can stop it.")

// stopRunRoute stops the run a person names (Stop, Esc). It answers how many runs stopped: 0 when none goes there
// any more. A run the person may not stop: 403 (by name; for Esc it is skipped).
func (s *Service) stopRunRoute(c *httpx.Ctx) error {
	var body stopBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	stopped := 0
	err = func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		targets, err := stopTargets(ctx, tx, workspaceID, body)
		if err != nil {
			return err
		}
		now := timestamp.Now()
		for _, target := range targets {
			thread, err := activeThread(ctx, tx, workspaceID, target.threadKey)
			if err != nil {
				return err
			}
			if thread == nil {
				continue
			}
			allowed, err := mayStop(ctx, tx, workspaceID, actor.UserID, thread.driver)
			if err != nil {
				return err
			}
			if !allowed {
				if body.ConversationID != nil {
					continue
				}
				return errStopForbidden
			}
			if err := stopThread(ctx, tx, workspaceID, thread, target.inputID, actor.UserID, now); err != nil {
				return err
			}
			stopped++
		}
		return tx.Commit()
	}()
	var httpErr *httpx.Error
	if errors.As(err, &httpErr) {
		return err
	}
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"stopped": stopped})
}

func (s *Service) stopDefaultRuns(c *httpx.Ctx) error {
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	return s.stopAllRuns(c, workspaceID, actor, nil, nil)
}

func (s *Service) stopAgentRuns(c *httpx.Ctx) error {
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	agent, err := LoadLive(c.Context(), s.db.Pool(), workspaceID, agentID)
	if errors.Is(err, errSaveNotFound) {
		return notFound()
	}
	if err != nil {
		return unavailable(err)
	}
	user := agent.UserID.String()
	return s.stopAllRuns(c, workspaceID, actor, &agentID, &user)
}

// stopAllRuns is the emergency stop of an agent in the workspace (owners and admins): every run that goes or waits
// stops, its queued messages are dropped and its queued task and doc comment runs cancelled. Routines and heartbeats
// stay on. agentUser nil: the default agent.
func (s *Service) stopAllRuns(c *httpx.Ctx, workspaceID id.ID, actor *policy.Actor, profileID *id.ID,
	agentUser *string) error {
	ctx := c.Context()
	stopped := 0
	err := func() error {
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		now := timestamp.Now()
		keys, err := scanStrings(ctx, tx, "SELECT thread_key FROM agent_threads WHERE workspace_id = $1 AND "+
			"agent_user_id IS NOT DISTINCT FROM $2 AND status IN ('running', 'waiting')", workspaceID, agentUser)
		if err != nil {
			return err
		}
		for _, key := range keys {
			thread, err := activeThread(ctx, tx, workspaceID, key)
			if err != nil {
				return err
			}
			if thread == nil {
				continue
			}
			if err := stopThread(ctx, tx, workspaceID, thread, nil, actor.UserID, now); err != nil {
				return err
			}
			stopped++
		}
		// The default agent's task and doc comment runs carry its bot user.
		runAgent := agentUser
		if runAgent == nil {
			bot, err := BotUserID(ctx, tx)
			if err != nil {
				return err
			}
			if bot != nil {
				text := bot.String()
				runAgent = &text
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_inputs SET acked_at = $1 WHERE workspace_id = $2 AND "+
			"agent_user_id IS NOT DISTINCT FROM $3 AND acked_at IS NULL", now, workspaceID, agentUser); err != nil {
			return err
		}
		for _, table := range []string{"agent_task_runs", "agent_page_runs"} {
			if runAgent == nil {
				break
			}
			if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET status = 'cancelled', reason = $1, finished_at = $2 "+
				"WHERE workspace_id = $3 AND agent_user_id = $4 AND status = 'queued'",
				"an admin stopped all runs of the agent", now, workspaceID, *runAgent); err != nil {
				return err
			}
		}
		actorID := actor.UserID
		metadata := map[string]any{"stopped_runs": stopped, "agent": "default"}
		if profileID != nil {
			metadata["agent"] = profileID.String()
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_profile.stop_runs",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: profileID, RequestID: c.RequestID(),
			Metadata: metadata, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	return c.OK(map[string]any{"stopped": stopped})
}

// RunStop is a stop the sidecar has not done yet. InputID: only the run of that input stops (nil: whatever runs in
// the thread); ByName is who stopped it, for "Stopped by …".
type RunStop struct {
	ID        string  `json:"id"`
	ThreadKey string  `json:"thread_key"`
	InputID   *string `json:"input_id"`
	ByName    string  `json:"by_name"`
}

// pendingRunStops is the stops the sidecar has not done yet, oldest first.
func pendingRunStops(ctx context.Context, q db.Querier) ([]RunStop, error) {
	rows, err := q.QueryContext(ctx, "SELECT s.id, s.thread_key, s.input_id, u.display_name FROM agent_run_stops s "+
		"JOIN users u ON u.id = s.requested_by WHERE s.done_at IS NULL ORDER BY s.created_at, s.id LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stops := []RunStop{}
	for rows.Next() {
		var (
			stop  RunStop
			input sql.NullString
		)
		if err := rows.Scan(&stop.ID, &stop.ThreadKey, &input, &stop.ByName); err != nil {
			return nil, err
		}
		if input.Valid {
			stop.InputID = &input.String
		}
		stops = append(stops, stop)
	}
	return stops, rows.Err()
}

// runStopDone: the sidecar stopped the run (or none went there).
func (s *Service) runStopDone(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	if _, err := s.db.Pool().ExecContext(c.Context(), "UPDATE agent_run_stops SET done_at = $1 WHERE id = $2 AND "+
		"done_at IS NULL", timestamp.Now(), c.Path("stop_id")); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}
