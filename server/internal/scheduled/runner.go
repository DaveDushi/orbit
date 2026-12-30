package scheduled

// The loop that runs due routines, follow-ups and heartbeats (proactive.go), and sends due messages and reminders
// Every server runs it; the database decides who does what, so nothing runs twice: a routine run is claimed with a
// compare-and-set on next_run_at (pending_run_id is the nonce of the agent's first message and the id of the agent
// input), and a message or reminder is posted with the nonce scheduled:<id>.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// Tick is how often the loop looks for due work.
	Tick = 10 * time.Second
	// batch is the rows of each kind one round takes.
	batch = 50
	// pendingRetryMs: a claimed run whose posting did not finish is taken up again after this long.
	pendingRetryMs = 30_000
	notConnected   = "Skipped: connect your ChatGPT account in Settings → Agents → Models."
	// BudgetSkipped: the workspace's monthly model budget is used; the run is skipped without a message.
	BudgetSkipped = "Skipped: model budget used"
	tokensSkipped = "Skipped: the agent used its model tokens for this month"
)

// Round is what one round did, for tests.
type Round struct {
	MessagesSent, MessagesFailed int
	// Runs of trigger events (triggers.go): started, or not run (routine paused, no ChatGPT, …).
	EventsStarted, EventsSkipped int
	// New mails of mail triggers (mail_triggers.go) queued as events.
	MailEventsQueued                                 int
	RoutinesStarted, RoutinesSkipped, RoutinesPaused int
	RunsFailedStale, SandboxLost, SandboxInterrupted int64
	// Follow-ups and heartbeats (proactive.go).
	WakesStarted, WakesSkipped int
	WakesFailedStale           int64
}

// Runner runs what is due.
type Runner struct {
	store *Store
	agent *agent.Service
	// syncedAt is when this server last applied the heartbeat's default rule (SyncDefaultHeartbeats).
	syncedAt int64
	// wake starts a round now: a trigger event came (Wake).
	wake chan struct{}
}

// NewRunner is the runner of store's routines and messages; agentService runs the sandbox sweep and tells whether
// the agent is on.
func NewRunner(store *Store, agentService *agent.Service) *Runner {
	return &Runner{store: store, agent: agentService, wake: make(chan struct{}, 1)}
}

// Wake asks the loop for a round now (a trigger event waits); a round already asked for is enough.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run is the service loop: never fatal, a locked or busy database is tried again on the next round.
func (r *Runner) Run(ctx context.Context) error {
	ticker := time.NewTicker(Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case <-r.wake:
		}
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					slog.Error("routines and scheduled messages panicked", "panic", recovered)
				}
			}()
			if _, err := r.RunDue(ctx, time.Now().UnixMilli()); err != nil && ctx.Err() == nil {
				slog.Warn("scheduled routines and messages", "error", err.Error())
			}
		}()
	}
}

// RunDue runs everything due at now.
func (r *Runner) RunDue(ctx context.Context, now int64) (Round, error) {
	var round Round
	var err error
	if round.RunsFailedStale, err = FailStaleRuns(ctx, r.store.db, now); err != nil {
		return round, err
	}
	if round.WakesFailedStale, err = FailStaleWakes(ctx, r.store.db, now); err != nil {
		return round, err
	}
	if err := r.sendDueMessages(ctx, now, &round); err != nil {
		return round, err
	}
	if err := PruneTriggerEvents(ctx, r.store.db, now); err != nil {
		return round, err
	}
	// Without the agent, routines wait; each runs once when it is back.
	if r.agent.Enabled() {
		if round.MailEventsQueued, err = QueueMailEvents(ctx, r.store.db, now); err != nil {
			return round, err
		}
		if err := r.runDueEvents(ctx, now, &round); err != nil {
			return round, err
		}
		if err := r.runDueRoutines(ctx, now, &round); err != nil {
			return round, err
		}
		if err := r.runDueFollowups(ctx, now, &round); err != nil {
			return round, err
		}
		if now-r.syncedAt >= defaultSyncMs {
			if _, err := r.SyncDefaultHeartbeats(ctx, now); err != nil {
				return round, err
			}
			r.syncedAt = now
		}
		if err := r.runDueHeartbeats(ctx, now, &round); err != nil {
			return round, err
		}
		if err := r.runDueTeamBeats(ctx, now, &round); err != nil {
			return round, err
		}
	}
	round.SandboxLost, round.SandboxInterrupted, err = r.agent.SandboxSweep(ctx, now)
	return round, err
}

func (r *Runner) sendDueMessages(ctx context.Context, now int64, round *Round) error {
	pool := r.store.db.Pool()
	rows, err := pool.QueryContext(ctx, "SELECT id, workspace_id, author_id, kind, conversation_id, body FROM "+
		"scheduled_messages WHERE status = 'scheduled' AND send_at <= $1 ORDER BY send_at, id LIMIT $2", now, batch)
	if err != nil {
		return err
	}
	type due struct {
		id, workspace, author, kind, body string
		conversation                      sql.NullString
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.workspace, &d.author, &d.kind, &d.conversation, &d.body); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	for _, d := range list {
		messageID, errM := id.Parse(d.id)
		workspaceID, errW := id.Parse(d.workspace)
		author, errA := id.Parse(d.author)
		if errM != nil || errW != nil || errA != nil {
			continue
		}
		var conversation *id.ID
		if d.conversation.Valid {
			if parsed, err := id.Parse(d.conversation.String); err == nil {
				conversation = &parsed
			}
		}
		problem, err := messageProblem(ctx, pool, workspaceID, author, conversation)
		if err != nil {
			var refusal *Refusal
			if !errors.As(err, &refusal) && !errors.Is(err, ErrNotFound) {
				return err
			}
			problem = "Not sent."
		}
		refused := problem
		if refused == "" {
			switch {
			case d.kind == "reminder":
				refused, err = r.sendReminder(ctx, workspaceID, author, messageID, d.body)
			case conversation != nil:
				_, refused, err = r.post(ctx, workspaceID, author, *conversation, d.body, "scheduled:"+d.id, true)
			default:
				refused = "Not sent."
			}
			if err != nil {
				return err
			}
		}
		if refused == "" {
			if _, err := pool.ExecContext(ctx, "DELETE FROM scheduled_messages WHERE id = $1", d.id); err != nil {
				return err
			}
			round.MessagesSent++
			continue
		}
		if _, err := pool.ExecContext(ctx, "UPDATE scheduled_messages SET status = 'failed', error = $1, updated_at = $2 "+
			"WHERE id = $3 AND status = 'scheduled'", refused, now, d.id); err != nil {
			return err
		}
		round.MessagesFailed++
	}
	return nil
}

// sendReminder is the reminder as a message of the agent in the author's DM with it, which notifies them.
func (r *Runner) sendReminder(ctx context.Context, workspaceID, author, reminderID id.ID, body string) (string, error) {
	bot, err := agent.BotUserID(ctx, r.store.db.Pool())
	if err != nil {
		return "", err
	}
	if bot == nil {
		return "Not sent: the agent is off.", nil
	}
	dm, err := r.store.chat.OpenDm(ctx, workspaceID, *bot, []id.ID{author})
	if err != nil {
		if chat.IsUnavailable(err) {
			return "", err
		}
		return "Not sent: the agent could not open your DM with it.", nil
	}
	_, refused, err := r.post(ctx, workspaceID, *bot, dm, "⏰ Reminder: "+body, "scheduled:"+reminderID.String(), true)
	return refused, err
}

// post posts through the normal chat send (live events, unread counts, mentions, the agent's queue) and, with
// notify, push. A refused text is a refusal that will not change by trying again.
func (r *Runner) post(ctx context.Context, workspaceID, author, conversationID id.ID, body, nonce string, notify bool) (
	*chat.MessageRecord, string, error) {
	message, err := r.store.chat.Send(ctx, workspaceID, author, chat.SendInput{ConversationID: conversationID, Body: body,
		Nonce: nonce}, notify)
	if err == nil {
		return message, "", nil
	}
	var tooLong *chat.TooLongError
	var forbidden *chat.ForbiddenError
	switch {
	case chat.IsUnavailable(err):
		return nil, "", err
	case errors.As(err, &tooLong):
		return nil, "Not sent: the message is too long.", nil
	case errors.As(err, &forbidden):
		return nil, forbidden.Detail, nil
	}
	slog.Warn("scheduled message", "error", err.Error())
	return nil, "Not sent: the conversation does not take it.", nil
}

func (r *Runner) runDueRoutines(ctx context.Context, now int64, round *Round) error {
	rows, err := r.store.db.Pool().QueryContext(ctx, "SELECT id, pending_run_id FROM agent_routines WHERE (status = 'active' "+
		"AND next_run_at <= $1) OR (pending_run_id IS NOT NULL AND last_run_at <= $2) ORDER BY next_run_at, id LIMIT $3",
		now, now-pendingRetryMs, batch)
	if err != nil {
		return err
	}
	type due struct {
		id      string
		pending sql.NullString
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.pending); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	for _, d := range list {
		routineID, err := id.Parse(d.id)
		if err != nil {
			continue
		}
		var run *id.ID
		if d.pending.Valid {
			if parsed, err := id.Parse(d.pending.String); err == nil {
				run = &parsed
			}
		}
		if run == nil {
			if run, err = r.claim(ctx, routineID, now, round); err != nil {
				return err
			}
		}
		if run != nil {
			if err := r.start(ctx, routineID, *run, now, round); err != nil {
				return err
			}
		}
	}
	return nil
}

// connected: the routine's agent can run for userID now (agent.ScheduledBlock).
func connected(ctx context.Context, q db.Querier, workspaceID, agentID, userID id.ID) (bool, error) {
	text, err := blocked(ctx, q, workspaceID, agentID, userID)
	return text == "" && err == nil, err
}

// blocked is the skip text of a scheduled run of agentID for userID that cannot start (no ChatGPT sign-in, the
// workspace's budget, the agent's tokens); "" when it can. A skipped run posts nothing and mentions nobody: the
// run history keeps the text, and the next scheduled run starts by itself once the limit is gone (missed runs are not
// replayed).
func blocked(ctx context.Context, q db.Querier, workspaceID, agentID, userID id.ID) (string, error) {
	// An external agent runs on its own model: no ChatGPT sign-in, budget or token limit of Orbit's.
	if external, _, err := externalAgent(ctx, q, agentID); err != nil || external {
		return "", err
	}
	block, err := agent.ScheduledBlock(ctx, q, workspaceID, agentID, userID)
	switch block {
	case agent.BlockNoSignIn:
		return notConnected, err
	case agent.BlockBudget:
		return BudgetSkipped, err
	case agent.BlockTokens:
		return tokensSkipped, err
	}
	return "", err
}

// budgetNotice makes sure the owners and admins got the month's one notice after a run was skipped for the budget
// (after the transaction: it writes and sends).
func (r *Runner) budgetNotice(ctx context.Context, workspaceID id.ID, skipped string) {
	if skipped == BudgetSkipped && r.agent != nil {
		r.agent.EnsureBudgetNotice(ctx, workspaceID)
	}
}

// claim takes one due run of the routine: pauses it when its creator lost access, skips it without a ChatGPT
// connection, or claims it. The run id when this caller won the claim.
func (r *Runner) claim(ctx context.Context, routineID id.ID, now int64, round *Round) (*id.ID, error) {
	tx, err := r.store.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var workspace, agentText, creatorText, schedule, zone string
	var conversationText sql.NullString
	var nextRun sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT workspace_id, agent_user_id, creator_id, conversation_id, schedule, time_zone, "+
		"next_run_at FROM agent_routines WHERE id = $1 AND status = 'active' AND next_run_at <= $2 AND pending_run_id IS NULL",
		routineID, now).Scan(&workspace, &agentText, &creatorText, &conversationText, &schedule, &zone, &nextRun)
	if errors.Is(err, sql.ErrNoRows) {
		// Another server took it, or it changed.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	workspaceID, errW := id.Parse(workspace)
	agentID, errA := id.Parse(agentText)
	creator, errC := id.Parse(creatorText)
	if errW != nil || errA != nil || errC != nil {
		return nil, nil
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
		if _, err := tx.ExecContext(ctx, "UPDATE agent_routines SET status = 'paused', paused_reason = $1, next_run_at = NULL, "+
			"updated_at = $2 WHERE id = $3", reason, now, routineID); err != nil {
			return nil, err
		}
		round.RoutinesPaused++
		return nil, tx.Commit()
	}
	// The next run counts from now: missed runs while the server was down run once.
	var next *int64
	if parsed, err := ParseSchedule(schedule, zone); err == nil {
		if value, ok := parsed.NextAfter(now); ok {
			next = &value
		}
	}
	skipped, err := blocked(ctx, tx, workspaceID, agentID, creator)
	if err != nil {
		return nil, err
	}
	isConnected := skipped == ""
	script, err := routineScript(ctx, tx, routineID)
	if err != nil {
		return nil, err
	}
	runID := id.New()
	status, failure := "started", (*string)(nil)
	if !isConnected {
		status, failure = "skipped", &skipped
	}
	if err := insertRun(ctx, tx, newRun{id: runID, routineID: routineID, workspaceID: workspaceID, status: status,
		writes: writesOf(script), script: script, failure: failure, now: now}); err != nil {
		return nil, err
	}
	var pending *id.ID
	if isConnected {
		pending = &runID
	}
	routineStatus := "paused"
	if next != nil {
		routineStatus = "active"
	}
	// A routine whose schedule no longer runs (or cannot be read) pauses after this run.
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routines SET next_run_at = $1, status = $2, pending_run_id = $3, "+
		"last_run_at = $4, last_run_status = $5, last_error = $6, updated_at = $4 WHERE id = $7", next, routineStatus, pending,
		now, status, failure, routineID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if pending == nil {
		round.RoutinesSkipped++
		r.budgetNotice(ctx, workspaceID, skipped)
	}
	return pending, nil
}

// start posts the run's first message as the agent and queues the run for it, as the creator. Safe to call again
// for the same run.
func (r *Runner) start(ctx context.Context, routineID, runID id.ID, now int64, round *Round) error {
	var workspace, agentText, creatorText, name string
	var conversationText sql.NullString
	err := r.store.db.Pool().QueryRowContext(ctx, "SELECT workspace_id, agent_user_id, creator_id, conversation_id, name "+
		"FROM agent_routines WHERE id = $1 AND pending_run_id = $2", routineID, runID).Scan(&workspace, &agentText,
		&creatorText, &conversationText, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	workspaceID, errW := id.Parse(workspace)
	agentID, errA := id.Parse(agentText)
	creator, errC := id.Parse(creatorText)
	conversation, errV := id.Parse(conversationText.String)
	if errW != nil || errA != nil || errC != nil || !conversationText.Valid || errV != nil {
		return r.giveUp(ctx, routineID, runID, "Paused: the conversation it posts to was deleted.", now)
	}
	header := "⏳ Routine **" + strings.ReplaceAll(name, "*", "") + "** is starting…"
	headerID, err := r.postRun(ctx, workspaceID, agentID, creator, routineID, runID, conversation, header, now)
	if err != nil {
		return err
	}
	if headerID == nil {
		return r.giveUp(ctx, routineID, runID, "Paused: the agent cannot post in the conversation it posts to.", now)
	}
	if _, err := r.store.db.Pool().ExecContext(ctx, "UPDATE agent_routines SET pending_run_id = NULL, last_run_message_id = $1 "+
		"WHERE id = $2 AND pending_run_id = $3", *headerID, routineID, runID); err != nil {
		return err
	}
	round.RoutinesStarted++
	return nil
}

// postRun posts a run's first message as the agent in conversation and queues the run for it, as the creator, with
// the run's thread on its history row. nil: the agent cannot post there.
func (r *Runner) postRun(ctx context.Context, workspaceID, agentID, creator, routineID, runID, conversation id.ID,
	header string, now int64) (*id.ID, error) {
	pool := r.store.db.Pool()
	// The agent joins a channel it is not in yet with everything read, as when a member mentions it there.
	if _, err := pool.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, "+
		"last_read_message_id, read_count, joined_at) SELECT c.id, $2, c.workspace_id, 'mentions', NULL, c.message_count, $3 "+
		"FROM chat_conversations c WHERE c.id = $1 AND c.kind <> 'dm' AND EXISTS (SELECT 1 FROM memberships m "+
		"WHERE m.workspace_id = c.workspace_id AND m.user_id = $2) ON CONFLICT (conversation_id, user_id) DO NOTHING",
		conversation, agentID, now); err != nil {
		return nil, err
	}
	// The sidecar posts its progress with the nonce agent:<input id>: it finds this message and writes the answer
	// into it. Without a push: the answer's edit notifies, with the result (the "is starting" header would be a
	// second notification, and one without content).
	message, refused, err := r.post(ctx, workspaceID, agentID, conversation, header, "agent:"+runID.String(), false)
	if err != nil || refused != "" {
		return nil, err
	}
	// A custom agent's run has its own thread key, as in chat.
	profile, err := agent.LiveAgentOf(ctx, pool, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	var custom *id.ID
	if profile != nil {
		custom = &profile.UserID
	}
	threadKey := agent.AgentThreadKey(custom, message.ID)
	tx, err := r.store.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The thread first: the run's agent sessions read from it whether they may write.
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routine_runs SET conversation_id = $1, message_id = $2, thread_key = $3 "+
		"WHERE id = $4", conversation, message.ID, threadKey, runID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
		"root_message_id, author_id, kind, created_at, routine_id, agent_user_id) VALUES ($1, $2, $3, $4, $5, $6, "+
		"'instruction', $7, $8, $9) ON CONFLICT (message_id) DO NOTHING", runID, workspaceID, conversation, threadKey,
		message.ID, creator, now, routineID, custom); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &message.ID, nil
}

func (r *Runner) giveUp(ctx context.Context, routineID, runID id.ID, reason string, now int64) error {
	pool := r.store.db.Pool()
	if _, err := pool.ExecContext(ctx, "UPDATE agent_routines SET status = 'paused', paused_reason = $1, next_run_at = NULL, "+
		"pending_run_id = NULL, last_run_status = 'skipped', last_error = $1, updated_at = $2 WHERE id = $3 "+
		"AND pending_run_id = $4", reason, now, routineID, runID); err != nil {
		return err
	}
	_, err := pool.ExecContext(ctx, "UPDATE agent_routine_runs SET status = 'failed', error = $1, finished_at = $2 "+
		"WHERE id = $3 AND status = 'started'", reason, now, runID)
	return err
}

// TestRun is a test run of a routine, now, by its creator: a normal run as the creator, posted only in their DM with
// the routine's agent, marked "Test run", and a dry run.
func (r *Runner) TestRun(ctx context.Context, workspaceID, userID, routineID id.ID, now int64) (*RunRecord, error) {
	if !r.agent.Enabled() {
		return nil, ErrAgentOff
	}
	pool := r.store.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	routine, err := loadRoutine(ctx, pool, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	if !routine.CanEdit {
		return nil, forbidden("Only the person who made this routine can test it: it runs as them.")
	}
	agentID, err := id.Parse(routine.AgentUserID)
	if err != nil {
		return nil, ErrNotFound
	}
	dm, err := r.store.agentDM(ctx, workspaceID, userID, agentID)
	if err != nil {
		return nil, err
	}
	runID := id.New()
	err = func() error {
		tx, err := r.store.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		reason, err := routineProblem(ctx, tx, workspaceID, userID, agentID, &dm)
		if err != nil {
			return err
		}
		if reason != "" {
			return invalid(reason)
		}
		isConnected, err := connected(ctx, tx, workspaceID, agentID, userID)
		if err != nil {
			return err
		}
		if !isConnected {
			return invalid("Connect your ChatGPT account in Settings → Agents → Models first.")
		}
		var going db.Flag
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_routine_runs WHERE routine_id = $1 AND test = 1 "+
			"AND status = 'started' AND started_at > $2)", routineID, now-TestRunStaleMs).Scan(&going); err != nil {
			return err
		}
		if going {
			return limit("A test run of this routine is still going. Wait for its result.")
		}
		script, err := routineScript(ctx, tx, routineID)
		if err != nil {
			return err
		}
		if err := insertRun(ctx, tx, newRun{id: runID, routineID: routineID, workspaceID: workspaceID, test: true,
			status: "started", writes: "dry", script: script, now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return nil, err
	}
	header := "🧪 Test run of the routine **" + strings.ReplaceAll(routine.Name, "*", "") +
		"**: nothing is written or posted elsewhere…"
	posted, err := r.postRun(ctx, workspaceID, agentID, userID, routineID, runID, dm, header, now)
	if err != nil {
		return nil, err
	}
	if posted == nil {
		if _, err := pool.ExecContext(ctx, "UPDATE agent_routine_runs SET status = 'failed', error = $1, finished_at = $2 "+
			"WHERE id = $3", "The agent could not post in your DM with it.", now, runID); err != nil {
			return nil, err
		}
	}
	return loadRun(ctx, pool, runID)
}
