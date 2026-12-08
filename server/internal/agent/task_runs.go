package agent

// Agent runs on tasks (Rust agent/task_runs.rs). A person who assigns a task to an agent, mentions an agent in a
// comment on a task, or comments on a task an agent is assigned to queues a run in the transaction of that write
// (TaskAssigned, TaskCommented, set as hooks for tasks). The driver of the run is that person: Orbit queues it as
// their agent input in their DM with the agent. The agent writes its progress and result into one comment on the
// task, as itself (writeTaskComment). One run per task; unassigning or deleting cancels (CancelTaskRuns).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

const (
	causeAssigned  = "assigned"
	causeMentioned = "mentioned"
	causeCommented = "commented"
	// postRetryMs: a claimed run whose header and input were not written is posted again after this long.
	postRetryMs = 30_000
	// commentMaxChars is the longest comment the agent writes.
	commentMaxChars = 60_000
)

// isAgentUser: userID is an agent's bot user (the default agent's, or a custom agent's, deleted ones too).
func isAgentUser(ctx context.Context, q db.Querier, userID id.ID) (bool, error) {
	donna, err := BotUserID(ctx, q)
	if err != nil || donna != nil && *donna == userID {
		return err == nil, err
	}
	var exists db.Flag
	err = q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles WHERE user_id = $1)", userID).Scan(&exists)
	return bool(exists), err
}

// usableTaskAgents is the live agents driver may use: the default agent's bot and the usable custom agents.
func usableTaskAgents(ctx context.Context, q db.Querier, workspaceID, driver id.ID) ([]id.ID, error) {
	donna, err := BotUserID(ctx, q)
	if err != nil {
		return nil, err
	}
	custom, err := usableAgents(ctx, q, workspaceID, driver)
	if err != nil {
		return nil, err
	}
	var out []id.ID
	if donna != nil {
		out = append(out, *donna)
	}
	return append(out, custom...), nil
}

// isLiveAgent: agent is the default agent or a custom agent of the workspace that is not deleted.
func isLiveAgent(ctx context.Context, q db.Querier, workspaceID, agent id.ID) (bool, error) {
	donna, err := BotUserID(ctx, q)
	if err != nil {
		return false, err
	}
	if donna != nil && *donna == agent {
		return true, nil
	}
	live, err := liveAgent(ctx, q, workspaceID, agent)
	return live != nil, err
}

// agentsAmong is the agents among candidates (of live) that see the task, each once, in order.
func agentsAmong(ctx context.Context, q db.Querier, live []id.ID, taskID id.ID, candidates []id.ID) ([]id.ID, error) {
	var agents []id.ID
	for _, candidate := range candidates {
		if slices.Contains(agents, candidate) || !slices.Contains(live, candidate) {
			continue
		}
		sees, err := access.UserSeesTask(ctx, q, taskID, candidate)
		if err != nil {
			return nil, err
		}
		if sees {
			agents = append(agents, candidate)
		}
	}
	return agents, nil
}

// mayDrive: actor may start a run on the task and drive it: a person, not an agent, who sees the task. automated:
// the write came through an agent session or a service-account token.
func mayDrive(ctx context.Context, q db.Querier, taskID, actor id.ID, automated bool) (bool, error) {
	if automated {
		return false, nil
	}
	agent, err := isAgentUser(ctx, q, actor)
	if err != nil || agent {
		return false, err
	}
	return access.UserSeesTask(ctx, q, taskID, actor)
}

// queueTaskRun queues a run of agent on the task for driver. A queued run of the same agent and driver takes the
// newer comment instead.
func queueTaskRun(ctx context.Context, q db.Querier, workspaceID, taskID, agent, driver id.ID, cause string,
	commentID *id.ID, now timestamp.Millis) error {
	var joined string
	err := q.QueryRowContext(ctx, "SELECT id FROM agent_task_runs WHERE task_id = $1 AND agent_user_id = $2 "+
		"AND driver_user_id = $3 AND status = 'queued'", taskID, agent, driver).Scan(&joined)
	switch {
	case err == nil:
		if commentID != nil {
			_, err = q.ExecContext(ctx, "UPDATE agent_task_runs SET cause = $1, comment_id = $2 WHERE id = $3",
				cause, commentID, joined)
		}
		return err
	case !isNoRows(err):
		return err
	}
	_, err = q.ExecContext(ctx, "INSERT INTO agent_task_runs (id, workspace_id, task_id, agent_user_id, driver_user_id, "+
		"cause, comment_id, status, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, 'queued', $8)",
		id.New(), workspaceID, taskID, agent, driver, cause, commentID, now)
	return err
}

// TaskAssigned runs in the transaction that changes a task's assignees: removed agents' runs on the task stop; each
// added live agent that sees the task gets a run driven by actor, when actor may drive one.
func TaskAssigned(ctx context.Context, q db.Querier, workspaceID, taskID, actor id.ID, added, removed []id.ID,
	automated bool, now timestamp.Millis) error {
	if len(removed) > 0 {
		if err := CancelTaskRuns(ctx, q, taskID, removed, "I was unassigned from this task", now); err != nil {
			return err
		}
	}
	if len(added) == 0 {
		return nil
	}
	live, err := usableTaskAgents(ctx, q, workspaceID, actor)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(added, func(userID id.ID) bool { return slices.Contains(live, userID) }) {
		return nil
	}
	agents, err := agentsAmong(ctx, q, live, taskID, added)
	if err != nil || len(agents) == 0 {
		return err
	}
	if may, err := mayDrive(ctx, q, taskID, actor, automated); err != nil || !may {
		return err
	}
	for _, agent := range agents {
		if err := queueTaskRun(ctx, q, workspaceID, taskID, agent, actor, causeAssigned, nil, now); err != nil {
			return err
		}
	}
	return nil
}

// TaskCommented runs in the transaction that writes a comment: the agents it mentions, and the agents assigned to
// the task, get a run driven by its author, when the author may drive one.
func TaskCommented(ctx context.Context, q db.Querier, workspaceID, taskID, author, commentID id.ID, mentioned []id.ID,
	automated bool, now timestamp.Millis) error {
	if automated {
		return nil
	}
	live, err := usableTaskAgents(ctx, q, workspaceID, author)
	if err != nil {
		return err
	}
	assignees, err := scanIDs(ctx, q, "SELECT user_id FROM task_assignees WHERE task_id = $1", taskID)
	if err != nil {
		return err
	}
	involved := slices.ContainsFunc(append(slices.Clone(mentioned), assignees...),
		func(userID id.ID) bool { return slices.Contains(live, userID) })
	if !involved {
		return nil
	}
	if may, err := mayDrive(ctx, q, taskID, author, automated); err != nil || !may {
		return err
	}
	mentionedAgents, err := agentsAmong(ctx, q, live, taskID, mentioned)
	if err != nil {
		return err
	}
	assignedAgents, err := agentsAmong(ctx, q, live, taskID, assignees)
	if err != nil {
		return err
	}
	for _, agent := range append(slices.Clone(mentionedAgents), assignedAgents...) {
		cause := causeCommented
		if slices.Contains(mentionedAgents, agent) {
			cause = causeMentioned
		}
		comment := commentID
		if err := queueTaskRun(ctx, q, workspaceID, taskID, agent, author, cause, &comment, now); err != nil {
			return err
		}
	}
	return nil
}

// CancelTaskRuns cancels the queued and running runs on the task (of agents only, when not nil). A running run's
// input is acknowledged, its thread idle and its driver's agent sessions with that agent deleted.
func CancelTaskRuns(ctx context.Context, q db.Querier, taskID id.ID, agents []id.ID, reason string, now timestamp.Millis) error {
	type run struct{ id, workspaceID, agent, driver, status string }
	var thread sql.NullString
	rows, err := q.QueryContext(ctx, "SELECT id, workspace_id, agent_user_id, driver_user_id, status, thread_key "+
		"FROM agent_task_runs WHERE task_id = $1 AND status IN ('queued', 'running')", taskID)
	if err != nil {
		return err
	}
	var runs []run
	var threads []sql.NullString
	for rows.Next() {
		var r run
		if err := rows.Scan(&r.id, &r.workspaceID, &r.agent, &r.driver, &r.status, &thread); err != nil {
			rows.Close()
			return err
		}
		runs = append(runs, r)
		threads = append(threads, thread)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	donna, err := BotUserID(ctx, q)
	if err != nil {
		return err
	}
	for i, r := range runs {
		if agents != nil && !slices.ContainsFunc(agents, func(agent id.ID) bool { return agent.String() == r.agent }) {
			continue
		}
		if _, err := q.ExecContext(ctx, "UPDATE agent_task_runs SET status = 'cancelled', reason = $1, finished_at = $2 "+
			"WHERE id = $3", reason, now, r.id); err != nil {
			return err
		}
		if r.status != "running" {
			continue
		}
		if _, err := q.ExecContext(ctx, "UPDATE agent_inputs SET acked_at = $1 WHERE message_id = $2 AND acked_at IS NULL",
			now, r.id); err != nil {
			return err
		}
		if threads[i].Valid {
			if _, err := q.ExecContext(ctx, "UPDATE agent_threads SET status = 'idle', waiting_for_user_id = NULL, "+
				"updated_at = $1 WHERE thread_key = $2", now, threads[i].String); err != nil {
				return err
			}
		}
		// The default agent's sessions have no agent.
		var custom *string
		if donna == nil || donna.String() != r.agent {
			custom = &r.agent
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sessions "+
			"WHERE user_id = $1 AND workspace_id = $2 AND agent_user_id IS NOT DISTINCT FROM $3)",
			r.driver, r.workspaceID, custom); err != nil {
			return err
		}
	}
	return nil
}

// CancelProjectTaskRuns cancels the runs on every task of a project that goes to the trash.
func CancelProjectTaskRuns(ctx context.Context, q db.Querier, projectID id.ID, now timestamp.Millis) error {
	taskIDs, err := scanIDs(ctx, q, "SELECT DISTINCT r.task_id FROM agent_task_runs r JOIN tasks t ON t.id = r.task_id "+
		"WHERE t.project_id = $1 AND r.status IN ('queued', 'running')", projectID)
	if err != nil {
		return err
	}
	for _, taskID := range taskIDs {
		if err := CancelTaskRuns(ctx, q, taskID, nil, "the task's project was deleted", now); err != nil {
			return err
		}
	}
	return nil
}

// threadReported is what a reported thread state means for its task run: a running run whose thread is no longer
// running is done; a cancelled run's thread stays idle. Returns the state to store.
func threadReported(ctx context.Context, database *db.Database, threadKey id.ID, status string) (string, error) {
	var runID, runStatus string
	err := database.Pool().QueryRowContext(ctx, "SELECT id, status FROM agent_task_runs WHERE thread_key = $1 "+
		"ORDER BY created_at DESC LIMIT 1", threadKey).Scan(&runID, &runStatus)
	if isNoRows(err) {
		return status, nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case runStatus == "cancelled":
		return threadIdle, nil
	case runStatus == "running" && (status == threadIdle || status == threadWaiting):
		_, err := database.Pool().ExecContext(ctx, "UPDATE agent_task_runs SET status = 'done', finished_at = $1 "+
			"WHERE id = $2 AND status = 'running'", timestamp.Now(), runID)
		return status, err
	}
	return status, nil
}

// TaskRunStop is a run the sidecar must stop: cancelled after it started.
type TaskRunStop struct {
	RunID     string `json:"run_id"`
	ThreadKey string `json:"thread_key"`
	Reason    string `json:"reason"`
}

func stoppingRuns(ctx context.Context, database *db.Database) ([]TaskRunStop, error) {
	rows, err := database.Pool().QueryContext(ctx, "SELECT id, thread_key, reason FROM agent_task_runs "+
		"WHERE status = 'cancelled' AND stopped_at IS NULL AND thread_key IS NOT NULL ORDER BY id LIMIT 50")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stops := []TaskRunStop{}
	for rows.Next() {
		var (
			stop   TaskRunStop
			reason sql.NullString
		)
		if err := rows.Scan(&stop.RunID, &stop.ThreadKey, &reason); err != nil {
			return nil, err
		}
		stop.Reason = "the run was cancelled"
		if reason.Valid {
			stop.Reason = reason.String
		}
		stops = append(stops, stop)
	}
	return stops, rows.Err()
}

func runStopped(ctx context.Context, database *db.Database, runID id.ID) error {
	_, err := database.Pool().ExecContext(ctx, "UPDATE agent_task_runs SET stopped_at = $1 WHERE id = $2 "+
		"AND stopped_at IS NULL", timestamp.Now(), runID)
	return err
}

// TaskInput is the task of a run, as the sidecar needs it.
type TaskInput struct {
	RunID      string  `json:"run_id"`
	TaskID     string  `json:"task_id"`
	Identifier string  `json:"identifier"`
	Title      string  `json:"title"`
	Cause      string  `json:"cause"`
	CommentID  *string `json:"comment_id"`
}

// startQueuedRuns starts the queued runs whose task has nothing running, oldest first, and posts again a claimed run
// whose posting a crash cut off. agent nil: every agent's runs.
func (s *Service) startQueuedRuns(ctx context.Context, agent *id.ID) (int, error) {
	now := timestamp.Now()
	query := "SELECT q.id FROM agent_task_runs q WHERE ((q.status = 'queued' AND NOT EXISTS " +
		"(SELECT 1 FROM agent_task_runs o WHERE o.task_id = q.task_id AND o.status = 'running')) " +
		"OR (q.status = 'running' AND q.thread_key IS NULL AND q.started_at < $1))"
	args := []any{now.Int64() - postRetryMs}
	if agent != nil {
		query += " AND q.agent_user_id = $2"
		args = append(args, *agent)
	}
	ids, err := scanIDs(ctx, s.db.Pool(), query+" ORDER BY q.created_at, q.id LIMIT 20", args...)
	if err != nil {
		return 0, err
	}
	started := 0
	for _, runID := range ids {
		ok, err := s.startRun(ctx, runID, now)
		if err != nil {
			return started, err
		}
		if ok {
			started++
		}
	}
	return started, nil
}

type runRow struct {
	workspaceID, taskID, agent, driver, cause, status string
	threadKey                                         sql.NullString
	title, projectKey                                 string
	number                                            int64
	taskDeleted, projectDeleted                       sql.NullInt64
}

// runProblem is why a queued run cannot start any more; "" when it can.
func runProblem(ctx context.Context, q db.Querier, row runRow) (string, error) {
	workspaceID, err1 := id.Parse(row.workspaceID)
	taskID, err2 := id.Parse(row.taskID)
	agent, err3 := id.Parse(row.agent)
	driver, err4 := id.Parse(row.driver)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return "the run is not valid", nil
	}
	if row.taskDeleted.Valid || row.projectDeleted.Valid {
		return "the task was deleted", nil
	}
	if live, err := isLiveAgent(ctx, q, workspaceID, agent); err != nil || !live {
		return "the agent was deleted", err
	}
	if sees, err := access.UserSeesTask(ctx, q, taskID, agent); err != nil || !sees {
		return "the agent cannot see the task", err
	}
	// An external agent works only in the projects on its card.
	var outside db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles p JOIN tasks t ON t.id = $2 "+
		"WHERE p.user_id = $1 AND p.kind = 'external' AND NOT EXISTS (SELECT 1 FROM agent_profile_projects a "+
		"WHERE a.agent_id = p.id AND a.project_id = t.project_id))", agent, taskID).Scan(&outside); err != nil {
		return "", err
	}
	if outside {
		return "the task's project is not on the agent's card", nil
	}
	if row.cause != causeMentioned {
		var assigned db.Flag
		if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM task_assignees WHERE task_id = $1 AND user_id = $2)",
			taskID, agent).Scan(&assigned); err != nil {
			return "", err
		}
		if !assigned {
			return "I was unassigned from this task", nil
		}
	}
	if sees, err := access.UserSeesTask(ctx, q, taskID, driver); err != nil || !sees {
		return "the person who started it cannot see the task any more", err
	}
	if may, err := MayUse(ctx, q, agent, driver); err != nil || !may {
		return "the person who started it may no longer use this agent", err
	}
	return "", nil
}

// startRun claims one run and posts it; false when it did not start (taken, cancelled, or a refusal).
func (s *Service) startRun(ctx context.Context, runID id.ID, now timestamp.Millis) (bool, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var row runRow
	err = tx.QueryRowContext(ctx, "SELECT r.workspace_id, r.task_id, r.agent_user_id, r.driver_user_id, r.cause, r.status, "+
		"r.thread_key, t.title, t.number, t.deleted_at AS task_deleted_at, p.project_key AS project_key, "+
		"p.deleted_at AS project_deleted_at FROM agent_task_runs r JOIN tasks t ON t.id = r.task_id "+
		"JOIN projects p ON p.id = t.project_id WHERE r.id = $1", runID).Scan(&row.workspaceID, &row.taskID, &row.agent,
		&row.driver, &row.cause, &row.status, &row.threadKey, &row.title, &row.number, &row.taskDeleted,
		&row.projectKey, &row.projectDeleted)
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch {
	case row.status == "queued":
		reason, err := runProblem(ctx, tx, row)
		if err != nil {
			return false, err
		}
		if reason != "" {
			if _, err := tx.ExecContext(ctx, "UPDATE agent_task_runs SET status = 'cancelled', reason = $1, "+
				"finished_at = $2 WHERE id = $3", reason, now, runID); err != nil {
				return false, err
			}
			return false, tx.Commit()
		}
		claimed, err := tx.ExecContext(ctx, "UPDATE agent_task_runs SET status = 'running', started_at = $1 "+
			"WHERE id = $2 AND status = 'queued' AND NOT EXISTS (SELECT 1 FROM agent_task_runs o "+
			"WHERE o.task_id = $3 AND o.status = 'running')", now, runID, row.taskID)
		if err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		if n, _ := claimed.RowsAffected(); n == 0 {
			return false, nil
		}
	case row.status == "running" && !row.threadKey.Valid:
		// Claimed earlier, but its posting did not finish.
		if err := tx.Commit(); err != nil {
			return false, err
		}
	default:
		return false, nil
	}
	workspaceID, err1 := id.Parse(row.workspaceID)
	agent, err2 := id.Parse(row.agent)
	driver, err3 := id.Parse(row.driver)
	if errors.Join(err1, err2, err3) != nil {
		return false, nil
	}
	identifier := fmt.Sprintf("%s-%d", row.projectKey, row.number)
	title := strings.TrimSpace(strings.NewReplacer("[", " ", "]", " ", "\n", " ").Replace(row.title))
	taskLink := fmt.Sprintf("[%s %s](%s/tasks/%s)", identifier, title, s.publicOrigin, row.taskID)
	var header string
	switch row.cause {
	case causeAssigned:
		header = "📋 You assigned me " + taskLink + "."
	case causeMentioned:
		header = "📋 You mentioned me on " + taskLink + "."
	default:
		header = "📋 You commented on " + taskLink + ", which is assigned to me."
	}
	header += " I'm on it: my progress and result go to the task's comments. If I need your answer or your yes, I ask here in this thread."
	messageID, conversationID, err := s.postRunHeader(ctx, workspaceID, agent, driver, header, runID)
	if err != nil {
		return false, err
	}
	if messageID == nil {
		_, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_task_runs SET status = 'cancelled', reason = $1, "+
			"finished_at = $2 WHERE id = $3 AND status IN ('queued', 'running')",
			"I could not write to you in our direct message", now, runID)
		return false, err
	}
	// A custom agent's thread has its own key, as in chat.
	live, err := liveAgent(ctx, s.db.Pool(), workspaceID, agent)
	if err != nil {
		return false, err
	}
	var custom *id.ID
	if live != nil {
		custom = &live.UserID
	}
	threadKey := AgentThreadKey(custom, *messageID)
	tx, err = s.db.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE agent_task_runs SET conversation_id = $1, thread_key = $2 WHERE id = $3",
		conversationID, threadKey, runID); err != nil {
		return false, err
	}
	// Only while it still runs: a run cancelled since its claim gets no input.
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
		"root_message_id, author_id, kind, created_at, agent_user_id) SELECT $1, $2, $3, $4, $5, $6, 'instruction', $7, $8 "+
		"WHERE EXISTS (SELECT 1 FROM agent_task_runs WHERE id = $1 AND status = 'running') "+
		"ON CONFLICT (message_id) DO NOTHING", runID, workspaceID, conversationID, threadKey, *messageID, driver, now,
		custom); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// postRunHeader posts the run's header as the agent in the driver's DM with it, with the nonce agent:<run id>.
// Returns (message, conversation); nil message: the DM refuses it.
func (s *Service) postRunHeader(ctx context.Context, workspaceID, agent, driver id.ID, body string, runID id.ID) (*id.ID, id.ID, error) {
	dm, err := s.chat.OpenDm(ctx, workspaceID, driver, []id.ID{agent})
	if err != nil {
		if chat.IsUnavailable(err) {
			return nil, id.ID{}, err
		}
		slog.Warn("agent task run DM", "error", err.Error())
		return nil, id.ID{}, nil
	}
	// Without a push: the run's result edits this header and notifies (taskDoneLine in the sidecar).
	message, err := s.chat.Send(ctx, workspaceID, agent, chat.SendInput{ConversationID: dm, Body: body,
		Nonce: "agent:" + runID.String()}, false)
	if err != nil {
		if chat.IsUnavailable(err) {
			return nil, id.ID{}, err
		}
		slog.Warn("agent task run header", "error", err.Error())
		return nil, id.ID{}, nil
	}
	return &message.ID, dm, nil
}

var (
	errRunNotFound   = errors.New("no such run")
	errRunNotStarted = errors.New("the run has not started")
)

// writeTaskComment writes the run's comment on its task as the agent: the first call creates it, later calls
// replace its text.
func (s *Service) writeTaskComment(ctx context.Context, runID id.ID, body string) (id.ID, error) {
	var (
		workspaceText, taskText, agentText, status string
		resultComment                              sql.NullString
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT workspace_id, task_id, agent_user_id, status, result_comment_id "+
		"FROM agent_task_runs WHERE id = $1", runID).Scan(&workspaceText, &taskText, &agentText, &status, &resultComment)
	if isNoRows(err) {
		return id.ID{}, errRunNotFound
	}
	if err != nil {
		return id.ID{}, err
	}
	if status == "queued" {
		return id.ID{}, errRunNotStarted
	}
	workspaceID, err1 := id.Parse(workspaceText)
	taskID, err2 := id.Parse(taskText)
	agent, err3 := id.Parse(agentText)
	if errors.Join(err1, err2, err3) != nil {
		return id.ID{}, errRunNotFound
	}
	if utf8.RuneCountInString(body) > commentMaxChars {
		body = string([]rune(body)[:commentMaxChars])
	}
	if strings.TrimSpace(body) == "" {
		body = "…"
	}
	requestID := "agent-task-run:" + runID.String()
	now := timestamp.Now()
	if commentID, err := id.Parse(resultComment.String); resultComment.Valid && err == nil {
		var version int64
		err := s.db.Pool().QueryRowContext(ctx, "SELECT version FROM task_comments WHERE id = $1", commentID).Scan(&version)
		switch {
		case err == nil:
			if _, err := s.tasks.UpdateComment(ctx, workspaceID, taskID, commentID, agent,
				tasks.MarkdownContent(body, nil), uint64(max(version, 0)), requestID, now); err != nil {
				return id.ID{}, err
			}
			return commentID, nil
		case !isNoRows(err):
			return id.ID{}, err
		}
		// Deleted by someone: the agent writes a new one.
	}
	comment, err := s.tasks.CreateComment(ctx, workspaceID, taskID, agent, nil, tasks.MarkdownContent(body, nil),
		requestID, now)
	if err != nil {
		return id.ID{}, err
	}
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_task_runs SET result_comment_id = $1 WHERE id = $2",
		comment.ID, runID); err != nil {
		return id.ID{}, err
	}
	return comment.ID, nil
}

// isTaskNotFound: the task is gone (Rust TaskError::NotFound).
func isTaskNotFound(err error) bool { return errors.Is(err, tasks.ErrNotFound) }

// isTaskRefusal: a task rule refused the comment (any task error but not found and unavailable).
func isTaskRefusal(err error) bool {
	var (
		invalid  *tasks.InvalidError
		refused  *tasks.RefusedError
		conflict *tasks.VersionConflictError
		restore  *tasks.RestoreConflictError
	)
	return errors.Is(err, tasks.ErrForbidden) || errors.Is(err, tasks.ErrConflict) ||
		errors.Is(err, tasks.ErrGithubContentReadOnly) || errors.Is(err, tasks.ErrBusy) ||
		errors.As(err, &invalid) || errors.As(err, &refused) || errors.As(err, &conflict) || errors.As(err, &restore)
}

// StartQueuedTaskRuns is task_runs::start_queued_for: the agent's queued task runs become inputs (an external
// agent's own poll, external.Hooks).
func (s *Service) StartQueuedTaskRuns(ctx context.Context, agent id.ID) error {
	_, err := s.startQueuedRuns(ctx, &agent)
	return err
}

// ThreadReportedIdle is task_runs::thread_reported(key, Idle): an acknowledged task input ends its run
// (external.Hooks).
func (s *Service) ThreadReportedIdle(ctx context.Context, threadKey id.ID) error {
	_, err := threadReported(ctx, s.db, threadKey, threadIdle)
	return err
}
