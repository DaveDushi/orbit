package scheduled

// Routines and scheduled messages in the database, with who may see and change them.
// Every write checks the caller in its own transaction. Guests may use none of this: they cannot use the agent, and
// send later goes with it.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	MaxRoutinesPerUser  = 25
	MaxScheduledPerUser = 100
	// MaxAheadMs is the latest time a message or reminder can be scheduled for: one year ahead.
	MaxAheadMs     = 366 * 24 * 60 * 60 * 1000
	nameMaxChars   = 80
	promptMaxChars = 4000
	guestsText     = "Guests cannot use routines, reminders or send later."
)

// Error kinds.
var (
	ErrNotFound = errors.New("not found")
	ErrAgentOff = errors.New("the agent is off")
)

// Refusal is a refused change: Forbidden, Invalid or Limit with its text.
type Refusal struct {
	Kind string // forbidden, invalid, limit
	Text string
}

func (r *Refusal) Error() string { return r.Text }

func forbidden(text string) error { return &Refusal{"forbidden", text} }
func invalid(text string) error   { return &Refusal{"invalid", text} }
func limit(text string) error     { return &Refusal{"limit", text} }

// member is the caller as a full member (not a guest) of the workspace.
func member(ctx context.Context, q db.Querier, workspaceID, userID id.ID) (*policy.Actor, error) {
	actor, err := access.Actor(ctx, q, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	if actor != nil {
		return actor, nil
	}
	chatActor, err := access.ChatActor(ctx, q, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	if chatActor != nil {
		return nil, forbidden(guestsText)
	}
	return nil, ErrNotFound
}

func canEditRoutine(actor *policy.Actor, creator string) bool {
	return actor.UserID.String() == creator
}
func canStopRoutine(actor *policy.Actor, creator string) bool {
	return actor.UserID.String() == creator || actor.Can(policy.RoutinesManage)
}

// targetProblem is why userID cannot post in conversationID (with agent, when given) now: "" when they can.
func targetProblem(ctx context.Context, q db.Querier, workspaceID, userID, conversationID id.ID, agentID *id.ID) (string, error) {
	agentText := ""
	if agentID != nil {
		agentText = agentID.String()
	}
	var kind string
	var archived sql.NullInt64
	var isMember, agentMember db.Flag
	err := q.QueryRowContext(ctx, "SELECT c.kind, c.archived_at, EXISTS (SELECT 1 FROM chat_members m "+
		"WHERE m.conversation_id = c.id AND m.user_id = $3) AS member, EXISTS (SELECT 1 FROM chat_members m "+
		"WHERE m.conversation_id = c.id AND m.user_id = $4) AS agent_member FROM chat_conversations c "+
		"WHERE c.id = $1 AND c.workspace_id = $2", conversationID, workspaceID, userID, agentText).
		Scan(&kind, &archived, &isMember, &agentMember)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "gone", nil
	case err != nil:
		return "", err
	case archived.Valid:
		return "archived", nil
	case !bool(isMember):
		return "not_member", nil
	case agentID != nil && kind == "dm" && !bool(agentMember):
		// A DM keeps the people it was opened with: the agent posts only in a DM it is in.
		return "agent_cannot_post", nil
	}
	return "", nil
}

func problemDetail(problem string) string {
	switch problem {
	case "gone":
		return "The conversation no longer exists."
	case "archived":
		return "The channel is archived."
	case "not_member":
		return "You are not a member of this conversation."
	}
	return "The agent cannot post in this direct message: pick a channel or your DM with it."
}

func routineReason(problem string) string {
	switch problem {
	case "gone":
		return "Paused: the conversation it posts to was deleted."
	case "archived":
		return "Paused: the channel it posts to is archived."
	case "not_member":
		return "Paused: its creator is no longer in the conversation it posts to."
	}
	return "Paused: the agent cannot post in the conversation it posts to."
}

func messageReason(problem string) string {
	switch problem {
	case "gone":
		return "Not sent: the conversation was deleted."
	case "archived":
		return "Not sent: the channel is archived."
	}
	return "Not sent: you are no longer a member of this conversation."
}

func cleanText(text string, maxChars int, empty, long string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", invalid(empty)
	}
	if utf8.RuneCountInString(text) > maxChars {
		return "", invalid(long)
	}
	return text, nil
}

func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func cleanName(name string) (string, error) {
	return cleanText(oneLine(name), nameMaxChars, "Give the routine a name.", "The name can have at most 80 characters.")
}

func cleanPrompt(prompt string) (string, error) {
	return cleanText(prompt, promptMaxChars, "Say what the agent should do.",
		"The instruction can have at most 4,000 characters.")
}

func profileZone(ctx context.Context, q db.Querier, userID id.ID) (string, error) {
	var zone sql.NullString
	err := q.QueryRowContext(ctx, "SELECT timezone FROM users WHERE id = $1", userID).Scan(&zone)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if zone.Valid {
		if _, err := TimeZone(zone.String); err == nil {
			return zone.String, nil
		}
	}
	return "UTC", nil
}

func checkedSchedule(expression, zone string, now int64) (string, *RoutineSchedule, error) {
	expression = strings.Join(strings.Fields(expression), " ")
	schedule, err := CheckSchedule(expression, zone, now)
	if err != nil {
		return "", nil, invalid(err.Error())
	}
	return expression, schedule, nil
}

// ---------------------------------------------------------------------------------------------
// Routines

// RoutineRecord is a routine as the web app reads it.
type RoutineRecord struct {
	ID               string  `json:"id"`
	WorkspaceID      string  `json:"workspace_id"`
	AgentUserID      string  `json:"agent_user_id"`
	AgentName        string  `json:"agent_name"`
	CreatorID        string  `json:"creator_id"`
	CreatorName      string  `json:"creator_name"`
	ConversationID   *string `json:"conversation_id"`
	ConversationName *string `json:"conversation_name"`
	ConversationKind *string `json:"conversation_kind"`
	Name             string  `json:"name"`
	Prompt           string  `json:"prompt"`
	Schedule         string  `json:"schedule"`
	TimeZone         string  `json:"time_zone"`
	Status           string  `json:"status"`
	PausedReason     *string `json:"paused_reason"`
	NextRunAt        *int64  `json:"next_run_at"`
	LastRunAt        *int64  `json:"last_run_at"`
	LastRunStatus    *string `json:"last_run_status"`
	LastRunMessageID *string `json:"last_run_message_id"`
	LastError        *string `json:"last_error"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
	ScriptID         *string `json:"script_id"`
	ScriptName       *string `json:"script_name"`
	ScriptHash       *string `json:"script_hash"`
	ScriptApproved   bool    `json:"script_approved"`
	CanEdit          bool    `json:"can_edit"`
	CanStop          bool    `json:"can_stop"`
	// LimitPausedUntil: an active routine whose runs are skipped now because the workspace's model budget (or its
	// agent's monthly tokens) is used, until this time (the 1st of next month, UTC); nil when it runs.
	LimitPausedUntil *int64 `json:"limit_paused_until"`
}

// NewRoutine is a new routine (Settings, or the agent after the driver's yes).
type NewRoutine struct {
	Name           string  `json:"name"`
	Prompt         string  `json:"prompt"`
	Schedule       string  `json:"schedule"`
	TimeZone       *string `json:"time_zone"`
	ConversationID *id.ID  `json:"conversation_id"`
	AgentUserID    *id.ID  `json:"agent_user_id"`
	ScriptID       *id.ID  `json:"script_id"`
	ScriptHash     *string `json:"script_hash"`
}

// RoutineChange is a change of a routine; absent fields stay.
type RoutineChange struct {
	Name              *string `json:"name"`
	Prompt            *string `json:"prompt"`
	Schedule          *string `json:"schedule"`
	TimeZone          *string `json:"time_zone"`
	ConversationID    *id.ID  `json:"conversation_id"`
	AgentUserID       *id.ID  `json:"agent_user_id"`
	Status            *string `json:"status"`
	ScriptID          *string `json:"script_id"`
	ApproveScriptHash *string `json:"approve_script_hash"`
}

const routineSelect = "SELECT r.id, r.workspace_id, r.agent_user_id, ag.display_name AS agent_name, r.creator_id, " +
	"u.display_name AS creator_name, r.conversation_id, c.name AS conversation_name, c.kind AS conversation_kind, r.name, " +
	"r.prompt, r.schedule, r.time_zone, r.status, r.paused_reason, r.next_run_at, r.last_run_at, " +
	"COALESCE((SELECT x.status FROM agent_routine_runs x WHERE x.routine_id = r.id AND x.test = 0 " +
	"ORDER BY x.started_at DESC, x.id DESC LIMIT 1), r.last_run_status) AS last_run_status, r.last_run_message_id, " +
	"COALESCE((SELECT x.error FROM agent_routine_runs x WHERE x.routine_id = r.id AND x.test = 0 " +
	"ORDER BY x.started_at DESC, x.id DESC LIMIT 1), r.last_error) AS last_error, r.created_at, r.updated_at, " +
	"r.script_id, s.name AS script_name, s.code_hash AS script_hash, r.script_approved_hash " +
	"FROM agent_routines r JOIN users u ON u.id = r.creator_id JOIN users ag ON ag.id = r.agent_user_id " +
	"LEFT JOIN chat_conversations c ON c.id = r.conversation_id LEFT JOIN agent_scripts s ON s.id = r.script_id"

func ns(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func ni(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	return &value.Int64
}

func scanRoutine(row interface{ Scan(...any) error }, actor *policy.Actor) (*RoutineRecord, error) {
	var (
		r                                                        RoutineRecord
		conversation, conversationName, conversationKind, paused sql.NullString
		lastStatus, lastMessage, lastError, scriptID, scriptName sql.NullString
		scriptHash, approvedHash                                 sql.NullString
		next, last                                               sql.NullInt64
	)
	if err := row.Scan(&r.ID, &r.WorkspaceID, &r.AgentUserID, &r.AgentName, &r.CreatorID, &r.CreatorName, &conversation,
		&conversationName, &conversationKind, &r.Name, &r.Prompt, &r.Schedule, &r.TimeZone, &r.Status, &paused, &next, &last,
		&lastStatus, &lastMessage, &lastError, &r.CreatedAt, &r.UpdatedAt, &scriptID, &scriptName, &scriptHash,
		&approvedHash); err != nil {
		return nil, err
	}
	r.ConversationID, r.ConversationName, r.ConversationKind = ns(conversation), ns(conversationName), ns(conversationKind)
	r.PausedReason, r.NextRunAt, r.LastRunAt = ns(paused), ni(next), ni(last)
	r.LastRunStatus, r.LastRunMessageID, r.LastError = ns(lastStatus), ns(lastMessage), ns(lastError)
	r.ScriptID, r.ScriptName, r.ScriptHash = ns(scriptID), ns(scriptName), ns(scriptHash)
	r.ScriptApproved = scriptHash.Valid && approvedHash.Valid && approvedHash.String == scriptHash.String
	r.CanEdit, r.CanStop = canEditRoutine(actor, r.CreatorID), canStopRoutine(actor, r.CreatorID)
	return &r, nil
}

func loadRoutine(ctx context.Context, q db.Querier, workspaceID, routineID id.ID, actor *policy.Actor) (*RoutineRecord, error) {
	routine, err := scanRoutine(q.QueryRowContext(ctx, routineSelect+" WHERE r.id = $1 AND r.workspace_id = $2", routineID,
		workspaceID), actor)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// Someone else's routine is not there for a member who cannot manage routines.
	if !routine.CanStop {
		return nil, ErrNotFound
	}
	return routine, nil
}

// place is where a routine or a message posts, as the driver reads it in an approval question.
func place(ctx context.Context, q db.Querier, userID, conversationID id.ID) (string, error) {
	var kind string
	var name sql.NullString
	err := q.QueryRowContext(ctx, "SELECT kind, name FROM chat_conversations WHERE id = $1", conversationID).Scan(&kind, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "conversation " + conversationID.String(), nil
	}
	if err != nil {
		return "", err
	}
	if kind != "dm" {
		return "#" + name.String, nil
	}
	rows, err := q.QueryContext(ctx, "SELECT u.display_name FROM chat_members m JOIN users u ON u.id = m.user_id "+
		"WHERE m.conversation_id = $1 AND m.user_id <> $2 ORDER BY u.display_name", conversationID, userID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var others []string
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return "", err
		}
		others = append(others, other)
	}
	if len(others) == 0 {
		return "your own DM", nil
	}
	return "the DM with " + strings.Join(others, ", "), nil
}

// Preview is what the driver approves before the agent makes a change: the action in words, and the input exactly
// as it will be saved (the approval is bound to its hash).
type Preview[T any] struct {
	Action string
	Input  T
}

// routineAgent is the agent of a routine: the default agent, or a live custom agent of the workspace that userID
// may use (another answers like an unknown agent).
func routineAgent(ctx context.Context, q db.Querier, workspaceID id.ID, wanted *id.ID, userID id.ID) (id.ID, error) {
	donna, err := agent.BotUserID(ctx, q)
	if err != nil {
		return id.ID{}, err
	}
	if wanted == nil {
		if donna == nil {
			return id.ID{}, ErrAgentOff
		}
		return *donna, nil
	}
	if donna != nil && *wanted == *donna {
		return *wanted, nil
	}
	unknown := invalid("Pick an agent of this workspace.")
	profile, err := agent.LiveAgentOf(ctx, q, workspaceID, *wanted)
	if err != nil {
		return id.ID{}, err
	}
	if profile == nil {
		return id.ID{}, unknown
	}
	if external, scopes, err := externalAgent(ctx, q, profile.UserID); err != nil {
		return id.ID{}, err
	} else if external && !externalRoutines(scopes) {
		return id.ID{}, invalid("This external agent's card does not allow routines: an owner or admin ticks " +
			"Routines on its card in Settings → Agents.")
	}
	if may, err := agent.MayUse(ctx, q, profile.UserID, userID); err != nil || !may {
		if err == nil {
			err = unknown
		}
		return id.ID{}, err
	}
	return profile.UserID, nil
}

// agentTarget refuses a custom agent's routine in a channel that is not one of its channels.
func agentTarget(ctx context.Context, q db.Querier, workspaceID, agentID, conversation id.ID) error {
	profile, err := agent.LiveAgentOf(ctx, q, workspaceID, agentID)
	if err != nil || profile == nil {
		return err
	}
	allowed, err := agent.AllowedIn(ctx, q, profile, conversation)
	if err != nil {
		return err
	}
	if !allowed {
		return invalid("This agent may not post there: pick one of its channels or your DM with it.")
	}
	return nil
}

// changeRoutine is a person's change of a routine (Settings, or the agent after the driver's yes), in a transaction.
func changeRoutine(ctx context.Context, tx *sql.Tx, workspaceID, userID, routineID id.ID, change RoutineChange,
	now int64) (*RoutineRecord, error) {
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	current, err := loadRoutine(ctx, tx, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	edits := change.Name != nil || change.Prompt != nil || change.Schedule != nil || change.TimeZone != nil ||
		change.ConversationID != nil || change.AgentUserID != nil || change.ScriptID != nil ||
		change.ApproveScriptHash != nil
	var pause *bool
	if change.Status != nil {
		switch *change.Status {
		case "paused":
			value := true
			pause = &value
		case "active":
			value := false
			pause = &value
		default:
			return nil, invalid("The status must be active or paused.")
		}
	}
	// Only the creator edits or resumes: the routine runs with the creator's permissions.
	if (edits || (pause != nil && !*pause)) && !current.CanEdit {
		return nil, forbidden("Only the person who made this routine can change or resume it.")
	}
	creator, err := id.Parse(current.CreatorID)
	if err != nil {
		return nil, ErrNotFound
	}
	name, prompt, zone := current.Name, current.Prompt, current.TimeZone
	if change.Name != nil {
		if name, err = cleanName(*change.Name); err != nil {
			return nil, err
		}
	}
	if change.Prompt != nil {
		if prompt, err = cleanPrompt(*change.Prompt); err != nil {
			return nil, err
		}
	}
	if change.TimeZone != nil {
		zone = strings.TrimSpace(*change.TimeZone)
	}
	expressionText := current.Schedule
	if change.Schedule != nil {
		expressionText = *change.Schedule
	}
	expression, schedule, err := checkedSchedule(expressionText, zone, now)
	if err != nil {
		return nil, err
	}
	conversation := current.ConversationID
	if change.ConversationID != nil {
		text := change.ConversationID.String()
		conversation = &text
	}
	active := current.Status == "active"
	if pause != nil {
		active = !*pause
	}
	var agentID id.ID
	if change.AgentUserID != nil {
		if agentID, err = routineAgent(ctx, tx, workspaceID, change.AgentUserID, userID); err != nil {
			return nil, err
		}
	} else if agentID, err = id.Parse(current.AgentUserID); err != nil {
		return nil, ErrNotFound
	}
	if active {
		var target id.ID
		if conversation != nil {
			target, err = id.Parse(*conversation)
		}
		if conversation == nil || err != nil {
			return nil, invalid("Pick where the routine posts.")
		}
		problem, err := targetProblem(ctx, tx, workspaceID, creator, target, &agentID)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			return nil, invalid(problemDetail(problem))
		}
		if err := agentTarget(ctx, tx, workspaceID, agentID, target); err != nil {
			return nil, err
		}
	}
	// A new schedule, a resume or an edit of a waiting run starts counting from now.
	var next *int64
	status := "paused"
	if active {
		status = "active"
		if value, ok := schedule.NextAfter(now); ok {
			next = &value
		}
	}
	script, approvedHash, err := routineScriptChange(ctx, tx, workspaceID, creator, routineID, change.ScriptID,
		change.ApproveScriptHash)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE agent_routines SET name = $1, prompt = $2, schedule = $3, time_zone = $4, "+
		"conversation_id = $5, status = $6, paused_reason = NULL, next_run_at = $7, updated_at = $8, agent_user_id = $10, "+
		"script_id = $11, script_approved_hash = $12 WHERE id = $9", name, prompt, expression, zone, conversation, status,
		next, now, routineID, agentID, script, approvedHash); err != nil {
		return nil, err
	}
	return loadRoutine(ctx, tx, workspaceID, routineID, actor)
}

// removeRoutine deletes a routine for a person who may stop it, in a transaction.
func removeRoutine(ctx context.Context, tx *sql.Tx, workspaceID, userID, routineID id.ID) error {
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return err
	}
	if _, err := loadRoutine(ctx, tx, workspaceID, routineID, actor); err != nil {
		return err
	}
	// A run that the agent has not taken yet goes with it.
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_inputs WHERE routine_id = $1 AND acked_at IS NULL", routineID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM agent_routines WHERE id = $1", routineID)
	return err
}

// Store is the routines, scheduled messages, scripts and runs.
type Store struct {
	db   *db.Database
	chat *chat.AgentChat
	// appKey seals the triggers' secrets; hooksOrigin is the origin of their URLs (WithHooks, triggers.go).
	appKey      *[32]byte
	hooksOrigin string
}

// NewStore is the store on database; chatStore opens the creator's DM with the agent.
func NewStore(database *db.Database, chatStore *chat.Store) *Store {
	return &Store{db: database, chat: chat.NewAgentChat(chatStore)}
}

func (s *Store) bodyMaxChars(ctx context.Context) (int, error) {
	return chat.NewStore(s.db).MessageMaxChars(ctx)
}

// ListRoutines is own routines; every routine of the workspace for those who manage routines.
func (s *Store) ListRoutines(ctx context.Context, workspaceID, userID id.ID) ([]*RoutineRecord, error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	all := int64(0)
	if actor.Can(policy.RoutinesManage) {
		all = 1
	}
	rows, err := pool.QueryContext(ctx, routineSelect+" WHERE r.workspace_id = $1 AND ($2 = 1 OR r.creator_id = $3) "+
		"ORDER BY r.created_at, r.id", workspaceID, all, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*RoutineRecord{}
	for rows.Next() {
		routine, err := scanRoutine(rows, actor)
		if err != nil {
			return nil, err
		}
		list = append(list, routine)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return list, markLimitPaused(ctx, pool, workspaceID, list, time.Now().UnixMilli())
}

// markLimitPaused sets LimitPausedUntil on the active routines whose runs are skipped for a monthly limit.
func markLimitPaused(ctx context.Context, q db.Querier, workspaceID id.ID, list []*RoutineRecord, now int64) error {
	known := map[string]string{}
	for _, routine := range list {
		if routine.Status != "active" {
			continue
		}
		key := routine.AgentUserID + " " + routine.CreatorID
		block, seen := known[key]
		if !seen {
			agentID, errA := id.Parse(routine.AgentUserID)
			creator, errC := id.Parse(routine.CreatorID)
			if errA != nil || errC != nil {
				continue
			}
			var err error
			if block, err = agent.ScheduledBlock(ctx, q, workspaceID, agentID, creator); err != nil {
				return err
			}
			known[key] = block
		}
		if block == agent.BlockBudget || block == agent.BlockTokens {
			until := agent.NextMonthStart(now)
			routine.LimitPausedUntil = &until
		}
	}
	return nil
}

// agentDM is the creator's DM with the agent, opened (and announced to both) when it does not exist yet.
func (s *Store) agentDM(ctx context.Context, workspaceID, userID, agentID id.ID) (id.ID, error) {
	dm, err := s.chat.OpenDm(ctx, workspaceID, userID, []id.ID{agentID})
	if err != nil {
		return id.ID{}, invalid("Your DM with the agent could not be opened.")
	}
	return dm, nil
}

// CreateRoutine saves a new routine. sessionAgent is set for an agent session: it always makes routines for its own
// agent (nil inside: the default agent).
func (s *Store) CreateRoutine(ctx context.Context, workspaceID, userID id.ID, input NewRoutine, sessionAgent **id.ID,
	now int64) (*RoutineRecord, error) {
	name, err := cleanName(input.Name)
	if err != nil {
		return nil, err
	}
	prompt, err := cleanPrompt(input.Prompt)
	if err != nil {
		return nil, err
	}
	if _, err := member(ctx, s.db.Pool(), workspaceID, userID); err != nil {
		return nil, err
	}
	wanted := input.AgentUserID
	if sessionAgent != nil {
		wanted = *sessionAgent
	}
	agentID, err := routineAgent(ctx, s.db.Pool(), workspaceID, wanted, userID)
	if err != nil {
		return nil, err
	}
	conversation := id.ID{}
	if input.ConversationID != nil {
		conversation = *input.ConversationID
	} else if conversation, err = s.agentDM(ctx, workspaceID, userID, agentID); err != nil {
		return nil, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	zone := ""
	if input.TimeZone != nil && strings.TrimSpace(*input.TimeZone) != "" {
		zone = strings.TrimSpace(*input.TimeZone)
	} else if zone, err = profileZone(ctx, tx, userID); err != nil {
		return nil, err
	}
	expression, schedule, err := checkedSchedule(input.Schedule, zone, now)
	if err != nil {
		return nil, err
	}
	problem, err := targetProblem(ctx, tx, workspaceID, userID, conversation, &agentID)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return nil, invalid(problemDetail(problem))
	}
	if err := agentTarget(ctx, tx, workspaceID, agentID, conversation); err != nil {
		return nil, err
	}
	// A script's writes are approved only for the exact code the creator saw.
	var approvedHash, scriptText *string
	if input.ScriptID != nil {
		_, _, hash, err := ownScript(ctx, tx, workspaceID, userID, *input.ScriptID)
		if err != nil {
			return nil, err
		}
		if input.ScriptHash != nil {
			if *input.ScriptHash != hash {
				return nil, invalid("The script changed after you approved it. Ask again.")
			}
			approvedHash = &hash
		}
		text := input.ScriptID.String()
		scriptText = &text
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_routines WHERE workspace_id = $1 AND creator_id = $2",
		workspaceID, userID).Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxRoutinesPerUser {
		return nil, limit("You have 25 routines in this workspace. Delete one first.")
	}
	routineID := id.New()
	var next *int64
	if value, ok := schedule.NextAfter(now); ok {
		next = &value
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO agent_routines (id, workspace_id, agent_user_id, creator_id, conversation_id, "+
		"name, prompt, schedule, time_zone, status, next_run_at, created_at, updated_at, script_id, script_approved_hash) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'active', $10, $11, $11, $12, $13)", routineID, workspaceID, agentID,
		userID, conversation, name, prompt, expression, zone, next, now, scriptText, approvedHash); err != nil {
		return nil, err
	}
	routine, err := loadRoutine(ctx, tx, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	return routine, tx.Commit()
}

// PreviewRoutine is the checks of CreateRoutine (but the limit) without saving, for the agent's approval question.
// sessionAgent is the asking session's custom agent (nil: the default agent).
func (s *Store) PreviewRoutine(ctx context.Context, workspaceID, userID id.ID, input NewRoutine, sessionAgent *id.ID,
	now int64) (*Preview[NewRoutine], error) {
	name, err := cleanName(input.Name)
	if err != nil {
		return nil, err
	}
	prompt, err := cleanPrompt(input.Prompt)
	if err != nil {
		return nil, err
	}
	pool := s.db.Pool()
	if _, err := member(ctx, pool, workspaceID, userID); err != nil {
		return nil, err
	}
	agentID, err := routineAgent(ctx, pool, workspaceID, sessionAgent, userID)
	if err != nil {
		return nil, err
	}
	zone := ""
	if input.TimeZone != nil && strings.TrimSpace(*input.TimeZone) != "" {
		zone = strings.TrimSpace(*input.TimeZone)
	} else if zone, err = profileZone(ctx, pool, userID); err != nil {
		return nil, err
	}
	expression, schedule, err := checkedSchedule(input.Schedule, zone, now)
	if err != nil {
		return nil, err
	}
	target := "your DM with the agent"
	if input.ConversationID != nil {
		problem, err := targetProblem(ctx, pool, workspaceID, userID, *input.ConversationID, &agentID)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			return nil, invalid(problemDetail(problem))
		}
		if err := agentTarget(ctx, pool, workspaceID, agentID, *input.ConversationID); err != nil {
			return nil, err
		}
		if target, err = place(ctx, pool, userID, *input.ConversationID); err != nil {
			return nil, err
		}
	}
	next := ""
	if value, ok := schedule.NextAfter(now); ok {
		next = ", first on " + LocalTime(value, zone)
	}
	scriptText, scriptHash := "", (*string)(nil)
	if input.ScriptID != nil {
		scriptName, code, hash, err := ownScript(ctx, pool, workspaceID, userID, *input.ScriptID)
		if err != nil {
			return nil, err
		}
		scriptText, scriptHash = scriptApprovalText(scriptName, code, hash), &hash
	}
	return &Preview[NewRoutine]{Action: fmt.Sprintf("New routine \"%s\": as you, on the schedule `%s` (%s%s), the agent "+
		"does this and posts the result in %s:\n\n%s%s", name, expression, zone, next, target, prompt, scriptText),
		Input: NewRoutine{Name: name, Prompt: prompt, Schedule: expression, TimeZone: &zone,
			ConversationID: input.ConversationID, AgentUserID: sessionAgent, ScriptID: input.ScriptID, ScriptHash: scriptHash}}, nil
}

// UpdateRoutine changes a routine.
func (s *Store) UpdateRoutine(ctx context.Context, workspaceID, userID, routineID id.ID, change RoutineChange,
	now int64) (*RoutineRecord, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	routine, err := changeRoutine(ctx, tx, workspaceID, userID, routineID, change, now)
	if err != nil {
		return nil, err
	}
	return routine, tx.Commit()
}

// PreviewRoutineChange is what the driver approves before the agent changes, pauses, resumes or deletes a routine:
// each changed field as old → new, and the change as it will be saved. The change runs with the checks of
// UpdateRoutine / DeleteRoutine and is rolled back.
func (s *Store) PreviewRoutineChange(ctx context.Context, workspaceID, userID, routineID id.ID, change RoutineChange,
	remove bool, now int64) (*Preview[RoutineChange], error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	actor, err := member(ctx, tx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	before, err := loadRoutine(ctx, tx, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	whereBefore := "nowhere (its conversation was deleted)"
	if before.ConversationID != nil {
		if conversation, err := id.Parse(*before.ConversationID); err == nil {
			if whereBefore, err = place(ctx, tx, userID, conversation); err != nil {
				return nil, err
			}
		}
	}
	runsAs := before.CreatorName
	if before.CreatorID == userID.String() {
		runsAs = "you"
	}
	if remove {
		if err := removeRoutine(ctx, tx, workspaceID, userID, routineID); err != nil {
			return nil, err
		}
		return &Preview[RoutineChange]{Action: fmt.Sprintf("Delete the routine \"%s\" (it runs as %s; `%s`, %s, posts in %s). "+
			"It stops for good; its run history goes with it.", before.Name, runsAs, before.Schedule, before.TimeZone,
			whereBefore)}, nil
	}
	after, err := changeRoutine(ctx, tx, workspaceID, userID, routineID, change, now)
	if err != nil {
		return nil, err
	}
	whereAfter := whereBefore
	if after.ConversationID != nil {
		if conversation, err := id.Parse(*after.ConversationID); err == nil {
			if whereAfter, err = place(ctx, tx, userID, conversation); err != nil {
				return nil, err
			}
		}
	}
	var lines []string
	input := RoutineChange{}
	if after.Name != before.Name {
		lines = append(lines, fmt.Sprintf("Name: \"%s\" → \"%s\"", before.Name, after.Name))
		input.Name = &after.Name
	}
	if after.Prompt != before.Prompt {
		// The old text only for orientation; the new one in full, as it will run.
		old := before.Prompt
		cut := ""
		if runes := []rune(old); len(runes) > 600 {
			old = string(runes[:600])
		}
		if len(old) < len(before.Prompt) {
			cut = "…"
		}
		lines = append(lines, fmt.Sprintf("Instruction, before:\n%s%s\nInstruction, after:\n%s", old, cut, after.Prompt))
		input.Prompt = &after.Prompt
	}
	if after.Schedule != before.Schedule || after.TimeZone != before.TimeZone {
		lines = append(lines, fmt.Sprintf("Schedule: `%s` (%s) → `%s` (%s)", before.Schedule, before.TimeZone, after.Schedule,
			after.TimeZone))
		input.Schedule, input.TimeZone = &after.Schedule, &after.TimeZone
	}
	if !sameText(after.ConversationID, before.ConversationID) {
		lines = append(lines, "Posts in: "+whereBefore+" → "+whereAfter)
		if after.ConversationID != nil {
			if conversation, err := id.Parse(*after.ConversationID); err == nil {
				input.ConversationID = &conversation
			}
		}
	}
	if after.Status != before.Status {
		lines = append(lines, "Status: "+before.Status+" → "+after.Status)
		input.Status = &after.Status
	}
	if len(lines) == 0 {
		return nil, invalid("That is how the routine is already: nothing to change.")
	}
	next := "It does not run while paused."
	if after.NextRunAt != nil {
		next = "Next run: " + LocalTime(*after.NextRunAt, after.TimeZone) + "."
	}
	return &Preview[RoutineChange]{Action: fmt.Sprintf("Change the routine \"%s\" (it runs as %s):\n%s\n%s", before.Name,
		runsAs, strings.Join(lines, "\n"), next), Input: input}, nil
}

func sameText(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// PreviewScriptApproval is what the creator approves when a routine's script changed: the routine and the script's
// exact code. The input is the hash, so the yes is bound to that code.
func (s *Store) PreviewScriptApproval(ctx context.Context, workspaceID, userID, routineID id.ID) (*Preview[string], error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	routine, err := loadRoutine(ctx, pool, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	if !routine.CanEdit {
		return nil, forbidden("Only the person who made this routine can approve its script.")
	}
	var script id.ID
	if routine.ScriptID != nil {
		script, err = id.Parse(*routine.ScriptID)
	}
	if routine.ScriptID == nil || err != nil {
		return nil, invalid("This routine runs no saved script.")
	}
	name, code, hash, err := ownScript(ctx, pool, workspaceID, userID, script)
	if err != nil {
		return nil, err
	}
	return &Preview[string]{Action: fmt.Sprintf("Routine \"%s\": allow its runs to make the writes of your saved script%s",
		routine.Name, scriptApprovalText(name, code, hash)), Input: hash}, nil
}

// PreviewRoutineScript is what the creator approves when the agent attaches a saved script to an existing routine
// (or takes it off: script nil).
func (s *Store) PreviewRoutineScript(ctx context.Context, workspaceID, userID, routineID id.ID, script *id.ID) (
	*Preview[RoutineChange], error) {
	pool := s.db.Pool()
	actor, err := member(ctx, pool, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	routine, err := loadRoutine(ctx, pool, workspaceID, routineID, actor)
	if err != nil {
		return nil, err
	}
	if !routine.CanEdit {
		return nil, forbidden("Only the person who made this routine can change its script.")
	}
	if script == nil {
		if routine.ScriptName == nil {
			return nil, invalid("This routine runs no saved script.")
		}
		empty := ""
		return &Preview[RoutineChange]{Action: fmt.Sprintf("Routine \"%s\": stop running your saved script \"%s\". "+
			"Its runs go back to its instruction only.", routine.Name, *routine.ScriptName),
			Input: RoutineChange{ScriptID: &empty}}, nil
	}
	name, code, hash, err := ownScript(ctx, pool, workspaceID, userID, *script)
	if err != nil {
		return nil, err
	}
	scriptText := script.String()
	return &Preview[RoutineChange]{Action: fmt.Sprintf("Routine \"%s\" (the same routine, same schedule and place): run "+
		"your saved script%s", routine.Name, scriptApprovalText(name, code, hash)),
		Input: RoutineChange{ScriptID: &scriptText, ApproveScriptHash: &hash}}, nil
}

// DeleteRoutine deletes a routine for a person who may stop it.
func (s *Store) DeleteRoutine(ctx context.Context, workspaceID, userID, routineID id.ID) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := removeRoutine(ctx, tx, workspaceID, userID, routineID); err != nil {
		return err
	}
	return tx.Commit()
}

// scriptApprovalText is the script part of an approval question: its name, the start of its hash and its code (the
// start of it).
func scriptApprovalText(name, code, hash string) string {
	shown := code
	if runes := []rune(code); len(runes) > 1500 {
		shown = string(runes[:1500])
	}
	more := ""
	if len(shown) < len(code) {
		more = "\n… (the rest is in Settings → Agents → Routines)"
	}
	return fmt.Sprintf("\n\nEach run runs your saved script \"%s\" (version %s). Its writes then need no new yes; a changed "+
		"script needs a new yes:\n%s%s", name, hash[:min(12, len(hash))], shown, more)
}

// routineScriptChange is the script and the approved hash after a change of a routine: another script ("": none)
// drops the approval; approve approves the script's current code, only when it is the code the creator saw.
func routineScriptChange(ctx context.Context, tx *sql.Tx, workspaceID, creator, routineID id.ID, script, approve *string) (
	*string, *string, error) {
	var current, approved sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT script_id, script_approved_hash FROM agent_routines WHERE id = $1", routineID).
		Scan(&current, &approved); err != nil {
		return nil, nil, err
	}
	next := ns(current)
	approvedHash := ns(approved)
	if script != nil {
		if *script == "" {
			next = nil
		} else {
			parsed, err := id.Parse(*script)
			if err != nil {
				return nil, nil, invalid("Pick one of your saved scripts.")
			}
			if _, _, _, err := ownScript(ctx, tx, workspaceID, creator, parsed); err != nil {
				return nil, nil, err
			}
			text := parsed.String()
			next = &text
		}
	}
	if !sameText(next, ns(current)) {
		approvedHash = nil
	}
	if approve != nil {
		var scriptID id.ID
		var err error
		if next != nil {
			scriptID, err = id.Parse(*next)
		}
		if next == nil || err != nil {
			return nil, nil, invalid("This routine runs no saved script.")
		}
		_, _, hash, err := ownScript(ctx, tx, workspaceID, creator, scriptID)
		if err != nil {
			return nil, nil, err
		}
		if *approve != hash {
			return nil, nil, invalid("The script changed since you looked at it. Look at it again.")
		}
		approvedHash = &hash
	}
	return next, approvedHash, nil
}

func checkedSendAt(text, zone string, now int64) (int64, error) {
	sendAt, err := ParseTime(text, zone)
	if err != nil {
		return 0, invalid(err.Error())
	}
	// A minute of grace for a time picked "now" in a slow browser.
	if sendAt < now-60_000 {
		return 0, invalid("Pick a time in the future.")
	}
	if sendAt > now+MaxAheadMs {
		return 0, invalid("Pick a time within one year.")
	}
	return sendAt, nil
}

// ---------------------------------------------------------------------------------------------
// Scheduled messages and reminders

// ScheduledRecord is a scheduled message or reminder, as its author reads it.
type ScheduledRecord struct {
	ID               string  `json:"id"`
	WorkspaceID      string  `json:"workspace_id"`
	Kind             string  `json:"kind"`
	ConversationID   *string `json:"conversation_id"`
	ConversationName *string `json:"conversation_name"`
	ConversationKind *string `json:"conversation_kind"`
	Body             string  `json:"body"`
	SendAt           int64   `json:"send_at"`
	Status           string  `json:"status"`
	Error            *string `json:"error"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
}

// NewScheduled is a new message (posted as its author) or reminder (a DM from the agent).
type NewScheduled struct {
	Kind           string  `json:"kind"`
	ConversationID *id.ID  `json:"conversation_id"`
	Body           string  `json:"body"`
	SendAt         string  `json:"send_at"`
	TimeZone       *string `json:"time_zone"`
}

// ScheduledChange is a new text or time; absent fields stay.
type ScheduledChange struct {
	Body     *string `json:"body"`
	SendAt   *string `json:"send_at"`
	TimeZone *string `json:"time_zone"`
}

const scheduledSelect = "SELECT s.id, s.workspace_id, s.kind, s.conversation_id, c.name AS conversation_name, " +
	"c.kind AS conversation_kind, s.body, s.send_at, s.status, s.error, s.created_at, s.updated_at " +
	"FROM scheduled_messages s LEFT JOIN chat_conversations c ON c.id = s.conversation_id"

func scanScheduled(row interface{ Scan(...any) error }) (*ScheduledRecord, error) {
	var r ScheduledRecord
	var conversation, name, kind, failure sql.NullString
	if err := row.Scan(&r.ID, &r.WorkspaceID, &r.Kind, &conversation, &name, &kind, &r.Body, &r.SendAt, &r.Status, &failure,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	r.ConversationID, r.ConversationName, r.ConversationKind, r.Error = ns(conversation), ns(name), ns(kind), ns(failure)
	return &r, nil
}

// loadScheduled: only the author sees a scheduled message, so for anyone else it does not exist.
func loadScheduled(ctx context.Context, q db.Querier, workspaceID, userID, scheduledID id.ID) (*ScheduledRecord, error) {
	record, err := scanScheduled(q.QueryRowContext(ctx, scheduledSelect+" WHERE s.id = $1 AND s.workspace_id = $2 "+
		"AND s.author_id = $3", scheduledID, workspaceID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return record, err
}

// ListScheduled is the caller's scheduled messages and reminders.
func (s *Store) ListScheduled(ctx context.Context, workspaceID, userID id.ID) ([]*ScheduledRecord, error) {
	pool := s.db.Pool()
	if _, err := member(ctx, pool, workspaceID, userID); err != nil {
		return nil, err
	}
	rows, err := pool.QueryContext(ctx, scheduledSelect+" WHERE s.workspace_id = $1 AND s.author_id = $2 "+
		"ORDER BY s.send_at, s.id", workspaceID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*ScheduledRecord{}
	for rows.Next() {
		record, err := scanScheduled(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, record)
	}
	return list, rows.Err()
}

func (s *Store) cleanBody(ctx context.Context, body string) (string, error) {
	maxChars, err := s.bodyMaxChars(ctx)
	if err != nil {
		return "", err
	}
	return cleanText(body, maxChars, "Write the message.",
		"The message is longer than the chat message limit (Admin → Limits).")
}

// CreateScheduled saves a new message or reminder.
func (s *Store) CreateScheduled(ctx context.Context, workspaceID, userID id.ID, input NewScheduled, now int64) (
	*ScheduledRecord, error) {
	body, err := s.cleanBody(ctx, input.Body)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := member(ctx, tx, workspaceID, userID); err != nil {
		return nil, err
	}
	zone := ""
	if input.TimeZone != nil && strings.TrimSpace(*input.TimeZone) != "" {
		zone = *input.TimeZone
	} else if zone, err = profileZone(ctx, tx, userID); err != nil {
		return nil, err
	}
	sendAt, err := checkedSendAt(input.SendAt, zone, now)
	if err != nil {
		return nil, err
	}
	var conversation *id.ID
	switch input.Kind {
	case "message":
		if input.ConversationID == nil {
			return nil, invalid("Pick the conversation for the message.")
		}
		problem, err := targetProblem(ctx, tx, workspaceID, userID, *input.ConversationID, nil)
		if err != nil {
			return nil, err
		}
		if problem != "" {
			return nil, invalid(problemDetail(problem))
		}
		conversation = input.ConversationID
	case "reminder":
		if input.ConversationID != nil {
			return nil, invalid("A reminder always comes in your DM with the agent.")
		}
		bot, err := agent.BotUserID(ctx, tx)
		if err != nil {
			return nil, err
		}
		if bot == nil {
			return nil, ErrAgentOff
		}
	default:
		return nil, invalid("The kind must be message or reminder.")
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM scheduled_messages WHERE workspace_id = $1 AND author_id = $2",
		workspaceID, userID).Scan(&count); err != nil {
		return nil, err
	}
	if count >= MaxScheduledPerUser {
		return nil, limit("You have 100 scheduled messages and reminders here. Delete some first.")
	}
	scheduledID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO scheduled_messages (id, workspace_id, author_id, kind, conversation_id, "+
		"body, send_at, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, 'scheduled', $8, $8)",
		scheduledID, workspaceID, userID, input.Kind, conversation, body, sendAt, now); err != nil {
		return nil, err
	}
	record, err := loadScheduled(ctx, tx, workspaceID, userID, scheduledID)
	if err != nil {
		return nil, err
	}
	return record, tx.Commit()
}

// PreviewMessage is the checks of CreateScheduled for a message (but the limit) without saving. The input has the
// time as UTC and the time zone filled in.
func (s *Store) PreviewMessage(ctx context.Context, workspaceID, userID id.ID, input NewScheduled, now int64) (
	*Preview[NewScheduled], error) {
	body, err := s.cleanBody(ctx, input.Body)
	if err != nil {
		return nil, err
	}
	pool := s.db.Pool()
	if _, err := member(ctx, pool, workspaceID, userID); err != nil {
		return nil, err
	}
	zone := ""
	if input.TimeZone != nil && strings.TrimSpace(*input.TimeZone) != "" {
		zone = *input.TimeZone
	} else if zone, err = profileZone(ctx, pool, userID); err != nil {
		return nil, err
	}
	sendAt, err := checkedSendAt(input.SendAt, zone, now)
	if err != nil {
		return nil, err
	}
	if input.ConversationID == nil {
		return nil, invalid("Pick the conversation for the message.")
	}
	problem, err := targetProblem(ctx, pool, workspaceID, userID, *input.ConversationID, nil)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return nil, invalid(problemDetail(problem))
	}
	target, err := place(ctx, pool, userID, *input.ConversationID)
	if err != nil {
		return nil, err
	}
	utc := time.UnixMilli(sendAt).UTC().Format("2006-01-02T15:04:05.000Z")
	return &Preview[NewScheduled]{Action: fmt.Sprintf("Send later: post this message as you in %s on %s:\n\n%s", target,
		LocalTime(sendAt, zone), body), Input: NewScheduled{Kind: "message", ConversationID: input.ConversationID,
		Body: body, SendAt: utc, TimeZone: &zone}}, nil
}

// UpdateScheduled is a new text or time. A failed message is scheduled again with it.
func (s *Store) UpdateScheduled(ctx context.Context, workspaceID, userID, scheduledID id.ID, change ScheduledChange,
	now int64) (*ScheduledRecord, error) {
	// Read before the write transaction: the limit is another table's row.
	maxChars, err := s.bodyMaxChars(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := member(ctx, tx, workspaceID, userID); err != nil {
		return nil, err
	}
	current, err := loadScheduled(ctx, tx, workspaceID, userID, scheduledID)
	if err != nil {
		return nil, err
	}
	body := current.Body
	if change.Body != nil {
		if body, err = cleanText(*change.Body, maxChars, "Write the message.",
			"The message is longer than the chat message limit (Admin → Limits)."); err != nil {
			return nil, err
		}
	}
	sendAt := current.SendAt
	switch {
	case change.SendAt != nil:
		zone := ""
		if change.TimeZone != nil {
			zone = *change.TimeZone
		} else if zone, err = profileZone(ctx, tx, userID); err != nil {
			return nil, err
		}
		if sendAt, err = checkedSendAt(*change.SendAt, zone, now); err != nil {
			return nil, err
		}
	case current.Status == "failed":
		return nil, invalid("Pick a new time for the message.")
	}
	if current.ConversationID != nil {
		if conversation, err := id.Parse(*current.ConversationID); err == nil {
			problem, err := targetProblem(ctx, tx, workspaceID, userID, conversation, nil)
			if err != nil {
				return nil, err
			}
			if problem != "" {
				return nil, invalid(problemDetail(problem))
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE scheduled_messages SET body = $1, send_at = $2, status = 'scheduled', "+
		"error = NULL, updated_at = $3 WHERE id = $4", body, sendAt, now, scheduledID); err != nil {
		return nil, err
	}
	record, err := loadScheduled(ctx, tx, workspaceID, userID, scheduledID)
	if err != nil {
		return nil, err
	}
	return record, tx.Commit()
}

// DeleteScheduled deletes the caller's scheduled message or reminder.
func (s *Store) DeleteScheduled(ctx context.Context, workspaceID, userID, scheduledID id.ID) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := member(ctx, tx, workspaceID, userID); err != nil {
		return err
	}
	if _, err := loadScheduled(ctx, tx, workspaceID, userID, scheduledID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM scheduled_messages WHERE id = $1", scheduledID); err != nil {
		return err
	}
	return tx.Commit()
}

// ---------------------------------------------------------------------------------------------
// For the runner

// routineProblem is why a routine of creator cannot run now; "" when it can.
func routineProblem(ctx context.Context, q db.Querier, workspaceID, creator, agentID id.ID, conversation *id.ID) (string, error) {
	var role string
	err := q.QueryRowContext(ctx, "SELECT m.role FROM memberships m JOIN users u ON u.id = m.user_id "+
		"WHERE m.workspace_id = $1 AND m.user_id = $2 AND u.suspended_at IS NULL", workspaceID, creator).Scan(&role)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "Paused: its creator is no longer an active member of this workspace.", nil
	case err != nil:
		return "", err
	case role == "guest":
		return "Paused: its creator is a guest now, and guests cannot use the agent.", nil
	}
	var agentMember db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM memberships WHERE workspace_id = $1 AND user_id = $2)",
		workspaceID, agentID).Scan(&agentMember); err != nil {
		return "", err
	}
	if !agentMember {
		return "Paused: the agent is no longer in this workspace.", nil
	}
	if conversation == nil {
		return "Paused: the conversation it posts to was deleted.", nil
	}
	var deleted sql.NullInt64
	err = q.QueryRowContext(ctx, "SELECT deleted_at FROM agent_profiles WHERE user_id = $1", agentID).Scan(&deleted)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return "", err
	case deleted.Valid:
		return "Paused: its agent was deleted.", nil
	default:
		profile, err := agent.LiveAgentOf(ctx, q, workspaceID, agentID)
		if err != nil {
			return "", err
		}
		if external, scopes, err := externalAgent(ctx, q, agentID); err != nil {
			return "", err
		} else if external && !externalRoutines(scopes) {
			return "Paused: its external agent's card no longer allows routines.", nil
		}
		if profile != nil {
			allowed, err := agent.AllowedIn(ctx, q, profile, *conversation)
			if err != nil {
				return "", err
			}
			if !allowed {
				return "Paused: its agent may no longer post in the channel it posts to.", nil
			}
		}
		may, err := agent.MayUse(ctx, q, agentID, creator)
		if err != nil {
			return "", err
		}
		if !may {
			return "Paused: its creator is no longer on its agent's list of people.", nil
		}
	}
	problem, err := targetProblem(ctx, q, workspaceID, creator, *conversation, &agentID)
	if err != nil || problem == "" {
		return "", err
	}
	return routineReason(problem), nil
}

// messageProblem is why author cannot post in conversation now (for a scheduled message); "" when they can.
func messageProblem(ctx context.Context, q db.Querier, workspaceID, author id.ID, conversation *id.ID) (string, error) {
	if _, err := member(ctx, q, workspaceID, author); err != nil {
		var refusal *Refusal
		switch {
		case errors.As(err, &refusal):
			return "Not sent: guests cannot schedule messages.", nil
		case errors.Is(err, ErrNotFound):
			return "Not sent: you are no longer a member of this workspace.", nil
		}
		return "", err
	}
	if conversation == nil {
		return "", nil
	}
	problem, err := targetProblem(ctx, q, workspaceID, author, *conversation, nil)
	if err != nil || problem == "" {
		return "", err
	}
	return messageReason(problem), nil
}
