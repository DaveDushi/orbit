package scheduled

// The runs of routines: each scheduled or test run keeps a row with its result, the tool
// calls the agent made and, for a dry run, what it would have done. The newest RunsKept per routine stay.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

const (
	RunsKept         = 20
	TestRunStaleMs   = 15 * 60 * 1000
	RunStaleMs       = 60 * 60 * 1000
	StaleError       = "No result: the agent did not finish this run within an hour."
	outputMaxChars   = 4000
	errorMaxChars    = 1000
	toolCallsKept    = 100
	scriptStateBytes = 64 * 1024
)

// RunRecord is one run of a routine.
type RunRecord struct {
	ID             string  `json:"id"`
	RoutineID      string  `json:"routine_id"`
	Test           bool    `json:"test"`
	Status         string  `json:"status"`
	Writes         string  `json:"writes"`
	ConversationID *string `json:"conversation_id"`
	MessageID      *string `json:"message_id"`
	ScriptName     *string `json:"script_name"`
	ScriptHash     *string `json:"script_hash"`
	// EventID and EventTopic: the trigger event that started the run (triggers.go); nil for a scheduled or test run.
	EventID    *string `json:"event_id"`
	EventTopic *string `json:"event_topic"`
	StartedAt  int64   `json:"started_at"`
	FinishedAt *int64  `json:"finished_at"`
	Output     *string `json:"output"`
	Error      *string `json:"error"`
	ToolCalls  any     `json:"tool_calls"`
}

// runScript is the saved script a run runs.
type runScript struct {
	id, name, code, hash string
	approved             bool
}

func routineScript(ctx context.Context, q db.Querier, routineID id.ID) (*runScript, error) {
	var s runScript
	var approved sql.NullString
	err := q.QueryRowContext(ctx, "SELECT s.id, s.name, s.code, s.code_hash, r.script_approved_hash FROM agent_routines r "+
		"JOIN agent_scripts s ON s.id = r.script_id WHERE r.id = $1", routineID).Scan(&s.id, &s.name, &s.code, &s.hash, &approved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s.approved = approved.Valid && approved.String == s.hash
	return &s, nil
}

// writesOf is what a run may write: normal (no script), script (an approved script) or dry.
func writesOf(script *runScript) string {
	switch {
	case script == nil:
		return "normal"
	case script.approved:
		return "script"
	}
	return "dry"
}

type newRun struct {
	id, routineID, workspaceID id.ID
	test                       bool
	status, writes             string
	script                     *runScript
	failure                    *string
	now                        int64
	// event: the trigger event that started the run.
	event *id.ID
}

func insertRun(ctx context.Context, q db.Querier, run newRun) error {
	var scriptID, scriptName, scriptHash, scriptCode *string
	if run.script != nil {
		scriptID, scriptName, scriptHash, scriptCode = &run.script.id, &run.script.name, &run.script.hash, &run.script.code
	}
	var finished *int64
	if run.status == "skipped" {
		finished = &run.now
	}
	test := int64(0)
	if run.test {
		test = 1
	}
	if _, err := q.ExecContext(ctx, "INSERT INTO agent_routine_runs (id, routine_id, workspace_id, test, status, writes, "+
		"script_id, script_name, script_hash, script_code, started_at, finished_at, error, event_id) VALUES ($1, $2, $3, $4, "+
		"$5, $6, $7, $8, $9, $10, $11, $12, $13, $14)", run.id, run.routineID, run.workspaceID, test, run.status, run.writes,
		scriptID, scriptName, scriptHash, scriptCode, run.now, finished, run.failure, run.event); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, "DELETE FROM agent_routine_runs WHERE routine_id = $1 AND id NOT IN (SELECT id FROM "+
		"agent_routine_runs WHERE routine_id = $1 ORDER BY started_at DESC, id DESC LIMIT $2)", run.routineID, RunsKept)
	return err
}

// ApprovedScriptRun is a running scheduled run of an approved saved script in this thread for its creator: its
// writes need no new yes (agent.ApprovedScriptRun).
func ApprovedScriptRun(ctx context.Context, q db.Querier, conversationID string, root *string, user id.ID) (*string, error) {
	if root == nil {
		return nil, nil
	}
	var runID string
	err := q.QueryRowContext(ctx, "SELECT r.id FROM agent_routine_runs r JOIN agent_routines a ON a.id = r.routine_id "+
		"WHERE r.conversation_id = $1 AND r.message_id = $2 AND r.writes = 'script' AND r.test = 0 AND r.status = 'started' "+
		"AND a.creator_id = $3", conversationID, *root, user).Scan(&runID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &runID, nil
}

const runSelect = "SELECT id, routine_id, test, status, writes, conversation_id, message_id, script_name, script_hash, " +
	"started_at, finished_at, output, error, tool_calls, event_id, (SELECT e.topic FROM agent_routine_trigger_events e " +
	"WHERE e.id = agent_routine_runs.event_id) AS event_topic FROM agent_routine_runs"

func scanRun(row interface{ Scan(...any) error }) (*RunRecord, error) {
	var r RunRecord
	var test db.Flag
	var conversation, message, scriptName, scriptHash, output, failure, calls, event, topic sql.NullString
	var finished sql.NullInt64
	if err := row.Scan(&r.ID, &r.RoutineID, &test, &r.Status, &r.Writes, &conversation, &message, &scriptName, &scriptHash,
		&r.StartedAt, &finished, &output, &failure, &calls, &event, &topic); err != nil {
		return nil, err
	}
	r.EventID, r.EventTopic = ns(event), ns(topic)
	r.Test = bool(test)
	r.ConversationID, r.MessageID, r.ScriptName, r.ScriptHash = ns(conversation), ns(message), ns(scriptName), ns(scriptHash)
	r.FinishedAt, r.Output, r.Error = ni(finished), ns(output), ns(failure)
	r.ToolCalls = []any{}
	if calls.Valid {
		var value any
		if jsonx.Decode([]byte(calls.String), &value) == nil && value != nil {
			r.ToolCalls = value
		}
	}
	return &r, nil
}

func loadRun(ctx context.Context, q db.Querier, runID id.ID) (*RunRecord, error) {
	run, err := scanRun(q.QueryRowContext(ctx, runSelect+" WHERE id = $1", runID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return run, err
}

// ListRuns is the kept runs of a routine the caller may see.
func (s *Store) ListRuns(ctx context.Context, workspaceID, userID, routineID id.ID) ([]*RunRecord, error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	if _, err := loadRoutine(ctx, pool, workspaceID, routineID, actor); err != nil {
		return nil, err
	}
	rows, err := pool.QueryContext(ctx, runSelect+" WHERE routine_id = $1 ORDER BY started_at DESC, id DESC LIMIT $2",
		routineID, RunsKept)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []*RunRecord{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

// ToolCall is one tool call of a run, as the sidecar reports it.
type ToolCall struct {
	Name    string  `json:"name"`
	Args    string  `json:"args"`
	Status  string  `json:"status"`
	WouldDo *string `json:"would_do,omitempty"`
}

// RunReport is the sidecar's report of a run (PUT /api/internal/agent/routine-runs/{id}).
type RunReport struct {
	Status    string          `json:"status"`
	Output    *string         `json:"output"`
	Error     *string         `json:"error"`
	ToolCalls []ToolCall      `json:"tool_calls" default:""`
	State     json.RawMessage `json:"state" default:""`
	// Quiet: the run had nothing to report (the sidecar's isQuiet): its header goes away (QuietRun).
	Quiet bool `json:"quiet" default:""`
}

func cut(text *string, max int) *string {
	if text == nil {
		return nil
	}
	runes := []rune(*text)
	if len(runes) <= max {
		return text
	}
	short := string(runes[:max-1]) + "…"
	return &short
}

func cutCall(call ToolCall) ToolCall {
	call.Name, call.Args, call.Status = *cut(&call.Name, 120), *cut(&call.Args, 300), *cut(&call.Status, 20)
	call.WouldDo = cut(call.WouldDo, 600)
	return call
}

// FinishRun stores the report of a run once; a stale run that the job failed may still report. False: no such
// running run.
func FinishRun(ctx context.Context, database *db.Database, runID id.ID, report RunReport, now int64) (bool, error) {
	if report.Status != "done" && report.Status != "failed" {
		return false, invalid("The status must be done or failed.")
	}
	calls := []ToolCall{}
	for index, call := range report.ToolCalls {
		if index == toolCallsKept {
			break
		}
		calls = append(calls, cutCall(call))
	}
	callsText := jsonText(calls)
	var state *string
	if len(report.State) > 0 {
		var value any
		if jsonx.Decode(report.State, &value) == nil {
			if _, isObject := value.(map[string]any); isObject {
				if text := jsonText(value); len(text) <= scriptStateBytes {
					state = &text
				}
			}
		}
	}
	tx, err := database.ImmediateTransaction(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var routineID, writes string
	var test db.Flag
	err = tx.QueryRowContext(ctx, "SELECT routine_id, test, writes FROM agent_routine_runs WHERE id = $1 AND (status = "+
		"'started' OR (status = 'failed' AND output IS NULL AND error = $2))", runID, StaleError).Scan(&routineID, &test, &writes)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_runs SET status = $1, finished_at = $2, output = $3, error = $4, "+
		"tool_calls = $5 WHERE id = $6", report.Status, now, cut(report.Output, outputMaxChars), cut(report.Error, errorMaxChars),
		callsText, runID); err != nil {
		return false, err
	}
	if !test && writes == "script" && state != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE agent_routines SET script_state = $1 WHERE id = $2", *state, routineID); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// FailStaleRuns fails the runs that started more than an hour ago and never reported.
func FailStaleRuns(ctx context.Context, database *db.Database, now int64) (int64, error) {
	before := now - RunStaleMs
	var stale string
	err := database.Pool().QueryRowContext(ctx, "SELECT id FROM agent_routine_runs WHERE status = 'started' "+
		"AND started_at < $1 LIMIT 1", before).Scan(&stale)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	result, err := database.Pool().ExecContext(ctx, "UPDATE agent_routine_runs SET status = 'failed', finished_at = $1, "+
		"error = $2 WHERE status = 'started' AND started_at < $3", now, StaleError, before)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// jsonText is value as serde_json writes it (struct fields in order, map keys sorted).
func jsonText(value any) string {
	data, err := jsonx.Marshal(value)
	if err != nil {
		return "null"
	}
	return string(data)
}
