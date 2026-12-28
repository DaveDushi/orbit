package scheduled

// Runs of trigger events (triggers.go): the runner claims a queued event, makes the routine's run with the event on it
// (event_id: the agent reads the event from there, as data) and posts the run's first message where the routine
// posts, as a scheduled run does, driven by the routine's creator. Each event is its own run and thread. A claimed
// event whose message was not posted is taken up again after pendingRetryMs.

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// PruneTriggerEvents deletes events older than TriggerEventsKeptMs, a batch per round.
func PruneTriggerEvents(ctx context.Context, database *db.Database, now int64) error {
	_, err := database.Pool().ExecContext(ctx, "DELETE FROM agent_routine_trigger_events WHERE id IN (SELECT id FROM "+
		"agent_routine_trigger_events WHERE received_at < $1 LIMIT $2)", now-TriggerEventsKeptMs, batch*4)
	return err
}

func (r *Runner) runDueEvents(ctx context.Context, now int64, round *Round) error {
	rows, err := r.store.db.Pool().QueryContext(ctx, "SELECT id, workspace_id FROM agent_routine_trigger_events "+
		"WHERE status = 'queued' OR (status = 'claimed' AND claimed_at <= $1) ORDER BY received_at, id LIMIT $2",
		now-pendingRetryMs, batch)
	if err != nil {
		return err
	}
	type due struct{ id, workspace string }
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.workspace); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	for _, d := range list {
		eventID, err := id.Parse(d.id)
		if err != nil {
			continue
		}
		if err := r.startEvent(ctx, eventID, d.workspace, now, round); err != nil {
			return err
		}
	}
	return nil
}

// eventSkip marks a queued event as not run, with why.
func eventSkip(ctx context.Context, tx *sql.Tx, eventID id.ID, detail string) error {
	_, err := tx.ExecContext(ctx, "UPDATE agent_routine_trigger_events SET status = 'skipped', detail = $1, payload = NULL "+
		"WHERE id = $2", detail, eventID)
	return err
}

// claimEvent takes the event for a run: the run id when this caller should post it.
func (r *Runner) claimEvent(ctx context.Context, eventID id.ID, workspace string, now int64, round *Round) (*id.ID, error) {
	tx, err := r.store.db.WorkspaceTransaction(ctx, workspace)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var status, routineText, routineStatus, agentText, creatorText string
	var runText, conversationText sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT e.status, e.run_id, r.id, r.status, r.agent_user_id, r.creator_id, "+
		"r.conversation_id FROM agent_routine_trigger_events e JOIN agent_routines r ON r.id = e.routine_id "+
		"WHERE e.id = $1 AND (e.status = 'queued' OR (e.status = 'claimed' AND e.claimed_at <= $2))", eventID,
		now-pendingRetryMs).Scan(&status, &runText, &routineText, &routineStatus, &agentText, &creatorText,
		&conversationText)
	if errors.Is(err, sql.ErrNoRows) {
		// Another server took it, or it is gone.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if status == "claimed" {
		// A claimed event whose message did not get posted: post it again (the post is idempotent).
		runID, err := id.Parse(runText.String)
		if err != nil {
			return nil, nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_trigger_events SET claimed_at = $1 WHERE id = $2", now,
			eventID); err != nil {
			return nil, err
		}
		return &runID, tx.Commit()
	}
	workspaceID, errW := id.Parse(workspace)
	routineID, errR := id.Parse(routineText)
	agentID, errA := id.Parse(agentText)
	creator, errC := id.Parse(creatorText)
	if errW != nil || errR != nil || errA != nil || errC != nil {
		return nil, nil
	}
	skip := func(detail string) (*id.ID, error) {
		if err := eventSkip(ctx, tx, eventID, detail); err != nil {
			return nil, err
		}
		round.EventsSkipped++
		return nil, tx.Commit()
	}
	if routineStatus != "active" {
		return skip("Not run: the routine is paused.")
	}
	var conversation *id.ID
	if conversationText.Valid {
		if parsed, err := id.Parse(conversationText.String); err == nil {
			conversation = &parsed
		}
	}
	reason, err := routineProblem(ctx, tx, workspaceID, creator, agentID, conversation)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return skip("Not run: " + strings.TrimPrefix(reason, "Paused: "))
	}
	skipped, err := blocked(ctx, tx, workspaceID, agentID, creator)
	if err != nil {
		return nil, err
	}
	if skipped != "" {
		runID, err := skip("Not run: " + strings.TrimPrefix(skipped, "Skipped: "))
		if err == nil {
			r.budgetNotice(ctx, workspaceID, skipped)
		}
		return runID, err
	}
	script, err := routineScript(ctx, tx, routineID)
	if err != nil {
		return nil, err
	}
	runID := id.New()
	if err := insertRun(ctx, tx, newRun{id: runID, routineID: routineID, workspaceID: workspaceID, status: "started",
		writes: writesOf(script), script: script, now: now, event: &eventID}); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_trigger_events SET status = 'claimed', run_id = $1, "+
		"claimed_at = $2 WHERE id = $3", runID, now, eventID); err != nil {
		return nil, err
	}
	return &runID, tx.Commit()
}

// startEvent runs one trigger event: claims it, then posts the run's first message and queues it for the agent.
func (r *Runner) startEvent(ctx context.Context, eventID id.ID, workspace string, now int64, round *Round) error {
	runID, err := r.claimEvent(ctx, eventID, workspace, now, round)
	if err != nil || runID == nil {
		return err
	}
	pool := r.store.db.Pool()
	var workspaceText, agentText, creatorText, name, triggerName string
	var conversationText, topic sql.NullString
	err = pool.QueryRowContext(ctx, "SELECT r.workspace_id, r.agent_user_id, r.creator_id, r.conversation_id, r.name, "+
		"t.name, e.topic FROM agent_routine_trigger_events e JOIN agent_routines r ON r.id = e.routine_id "+
		"JOIN agent_routine_triggers t ON t.id = e.trigger_id WHERE e.id = $1", eventID).Scan(&workspaceText, &agentText,
		&creatorText, &conversationText, &name, &triggerName, &topic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	workspaceID, errW := id.Parse(workspaceText)
	agentID, errA := id.Parse(agentText)
	creator, errC := id.Parse(creatorText)
	conversation, errV := id.Parse(conversationText.String)
	routineID, errR := r.routineOfRun(ctx, *runID)
	if errW != nil || errA != nil || errC != nil || errV != nil || errR != nil || !conversationText.Valid {
		return r.failEvent(ctx, eventID, *runID, "Not run: the conversation it posts to was deleted.", now)
	}
	what := strings.ReplaceAll(triggerName, "*", "")
	if topic.Valid && topic.String != "" {
		what += " · `" + strings.ReplaceAll(topic.String, "`", "") + "`"
	}
	header := "⚡ Routine **" + strings.ReplaceAll(name, "*", "") + "** is starting on an event (" + what + ")…"
	posted, err := r.postRun(ctx, workspaceID, agentID, creator, routineID, *runID, conversation, header, now)
	if err != nil {
		return err
	}
	if posted == nil {
		return r.failEvent(ctx, eventID, *runID, "Not run: the agent cannot post in the conversation the routine posts to.", now)
	}
	if _, err := pool.ExecContext(ctx, "UPDATE agent_routine_trigger_events SET status = 'started' WHERE id = $1 "+
		"AND status = 'claimed'", eventID); err != nil {
		return err
	}
	// The routine's last run is this one (a scheduled run that waits to be posted keeps its own retry clock).
	if _, err := pool.ExecContext(ctx, "UPDATE agent_routines SET last_run_at = $1, last_run_message_id = $2 "+
		"WHERE id = $3 AND pending_run_id IS NULL", now, *posted, routineID); err != nil {
		return err
	}
	round.EventsStarted++
	return nil
}

func (r *Runner) routineOfRun(ctx context.Context, runID id.ID) (id.ID, error) {
	var text string
	if err := r.store.db.Pool().QueryRowContext(ctx, "SELECT routine_id FROM agent_routine_runs WHERE id = $1", runID).
		Scan(&text); err != nil {
		return id.ID{}, err
	}
	return id.Parse(text)
}

func (r *Runner) failEvent(ctx context.Context, eventID, runID id.ID, reason string, now int64) error {
	pool := r.store.db.Pool()
	if _, err := pool.ExecContext(ctx, "UPDATE agent_routine_trigger_events SET status = 'failed', detail = $1, "+
		"payload = NULL WHERE id = $2", reason, eventID); err != nil {
		return err
	}
	_, err := pool.ExecContext(ctx, "UPDATE agent_routine_runs SET status = 'failed', error = $1, finished_at = $2 "+
		"WHERE id = $3 AND status = 'started'", reason, now, runID)
	return err
}
