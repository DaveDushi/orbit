package agent

// Chat messages for the agent. Record runs in the transaction that sends a message, so a
// message that is for the agent is never lost; the sidecar reads the queue and acknowledges each row after Pi
// stored it.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Input kinds: what a message means to the agent.
const (
	kindInstruction = "instruction"
	kindAnswer      = "answer"
	kindSteer       = "steer"
	kindAction      = "action"
)

// Thread states.
const (
	threadIdle    = "idle"
	threadRunning = "running"
	threadWaiting = "waiting"
)

// threadState is the agent's state in a thread, as far as a new message needs it.
type threadState struct {
	status string
	driver *id.ID
}

// classify is whether a message by author is for the agent, and as what ("" when not).
func classify(addressed bool, thread *threadState, author id.ID) string {
	if addressed {
		return kindInstruction
	}
	if thread == nil {
		return ""
	}
	switch {
	case thread.status == threadWaiting:
		return kindAnswer
	case thread.status == threadRunning && thread.driver != nil && *thread.driver == author:
		return kindSteer
	}
	return ""
}

// threadOf is where the agent answers a message: the thread it is in, the main list of a DM with the agent, or a
// new thread under the message. Returns (thread key, root message id).
func threadOf(message *chat.MessageRecord, conversationID id.ID, agentDm bool) (id.ID, *id.ID) {
	switch {
	case message.ThreadRootID != nil:
		root := *message.ThreadRootID
		return root, &root
	case agentDm:
		return conversationID, nil
	}
	root := message.ID
	return root, &root
}

// AgentThreadKey is the thread key of a custom agent's work in a thread: derived from the agent and the thread's own
// key, so every agent has its own state and transcript in one chat thread. The default agent (nil) keeps the key.
func AgentThreadKey(agent *id.ID, base id.ID) id.ID {
	if agent == nil {
		return base
	}
	digest := sha256.Sum256([]byte("orbit-agent-thread:" + agent.String() + ":" + base.String()))
	var b [16]byte
	copy(b[:], digest[:16])
	// Shaped as a version 7 UUID, which ids require.
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	text := hex.EncodeToString(b[:])
	parsed, err := id.Parse(text[0:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:32])
	if err != nil {
		return base
	}
	return parsed
}

// month is the month a use counts in (UTC, YYYY-MM): the key of the monthly limits.
func month(now int64) string { return time.UnixMilli(now).UTC().Format("2006-01") }

// typedAnswer handles a typed yes to the sandbox's internet access card (sandbox.go sets it).
// It reports whether it answered the one waiting request, or the hosts when several wait.
var typedAnswer = func(ctx context.Context, tx *sql.Tx, workspaceID, threadKey, author, messageID id.ID) (answered bool, several []string, err error) {
	return false, nil, nil
}

// recordInput queues message for an agent when it is for one: the first agent it mentions, the agent of a DM, or
// the agent that runs or waits in its thread. The default agent's rows keep a NULL agent_user_id. Never fails for a
// reason of its own; a database error is returned (on Postgres it ends the transaction anyway).
func recordInput(ctx context.Context, tx *sql.Tx, input chat.AgentInput) error {
	message := input.Message
	workspaceID, conversationID := input.WorkspaceID, input.ConversationID
	// A reply to a direct message the agent sent for a driver goes back to that driver's thread (direct_messages.go).
	if relayed, err := queueRelay(ctx, tx, input); err != nil || relayed {
		return err
	}
	donna, err := BotUserID(ctx, tx)
	if err != nil {
		return err
	}
	custom, err := workspaceAgentUsers(ctx, tx, workspaceID)
	if err != nil {
		return err
	}
	if donna != nil && *donna == message.AuthorID || slices.Contains(custom, message.AuthorID) {
		// An agent's message never wakes an agent; its reply in a thread keeps it following there.
		if message.ThreadRootID != nil && !input.IsDm {
			return noteFollow(ctx, tx, workspaceID, conversationID, *message.ThreadRootID, message.AuthorID, false,
				message.CreatedAt.Int64())
		}
		return nil
	}
	// Only the agents the author may use.
	usable, err := usableAgents(ctx, tx, workspaceID, message.AuthorID)
	if err != nil {
		return err
	}
	var liveAgents []id.ID
	if donna != nil {
		liveAgents = append(liveAgents, *donna)
	}
	liveAgents = append(liveAgents, usable...)
	if len(liveAgents) == 0 {
		return nil
	}
	live := func(agent id.ID) bool { return slices.Contains(liveAgents, agent) }
	var mentioned []id.ID
	for _, userID := range message.Mentions.UserIDs {
		if live(userID) {
			mentioned = append(mentioned, userID)
		}
	}
	if len(mentioned) == 0 && !input.IsDm && message.ThreadRootID == nil {
		return nil
	}
	// The agent never works for a guest.
	var guest db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM memberships WHERE workspace_id = $1 "+
		"AND user_id = $2 AND role = 'guest')", workspaceID, message.AuthorID).Scan(&guest); err != nil {
		return err
	}
	if guest {
		return nil
	}
	// The live agents in the conversation.
	query := db.NewSqlBuilder("SELECT user_id FROM chat_members WHERE conversation_id = ")
	query.PushBind(conversationID)
	query.Push(" AND user_id IN (")
	separated := query.Separated(", ")
	for _, agent := range liveAgents {
		separated.PushBind(agent)
	}
	query.Push(")")
	members, err := scanIDs(ctx, tx, query.SQL(), query.Args()...)
	if err != nil {
		return err
	}
	// Which agent: in a DM, one that is in it (a mentioned one first); elsewhere the first one mentioned, else the
	// one that runs or waits in this thread.
	var addressedAgent *id.ID
	if input.IsDm {
		for _, agent := range mentioned {
			if slices.Contains(members, agent) {
				addressedAgent = &agent
				break
			}
		}
		if addressedAgent == nil && len(members) > 0 {
			addressedAgent = &members[0]
		}
	} else if len(mentioned) > 0 {
		addressedAgent = &mentioned[0]
	}
	var (
		agent     id.ID
		addressed bool
		// followed: a person's reply without a mention in a thread the agent follows (thread_follows.go).
		followed bool
	)
	switch {
	case addressedAgent != nil:
		agent, addressed = *addressedAgent, true
	case input.IsDm:
		// A DM keeps the people it was opened with: an agent cannot be added to one.
		return nil
	case message.ThreadRootID != nil:
		root := *message.ThreadRootID
		var current sql.NullString
		err := tx.QueryRowContext(ctx, "SELECT agent_user_id FROM agent_threads WHERE conversation_id = $1 "+
			"AND root_message_id = $2 AND status IN ('running', 'waiting') ORDER BY updated_at DESC LIMIT 1",
			conversationID, root).Scan(&current)
		var candidate *id.ID
		switch {
		case isNoRows(err):
			// No agent works in the thread: the agent that follows it gets the reply, unless it names someone else.
			if len(message.Mentions.UserIDs) > 0 {
				return nil
			}
			if candidate, err = followingAgent(ctx, tx, workspaceID, conversationID, root, live,
				message.CreatedAt.Int64()); err != nil {
				return err
			}
			followed = candidate != nil
		case err != nil:
			return err
		case current.Valid:
			if parsed, err := id.Parse(current.String); err == nil {
				candidate = &parsed
			}
		default:
			candidate = donna
		}
		if candidate == nil || !live(*candidate) {
			return nil
		}
		agent = *candidate
	default:
		return nil
	}
	var profile *LiveAgent
	if donna == nil || *donna != agent {
		if profile, err = liveAgent(ctx, tx, workspaceID, agent); err != nil || profile == nil {
			return err
		}
	}
	// An external agent: DMs only when its card allows them, and it never joins a channel by a mention.
	var external *bool
	if profile != nil {
		if external, err = externalDmsAllowed(ctx, tx, profile.UserID); err != nil {
			return err
		}
	}
	if input.IsDm && external != nil && !*external {
		return nil
	}
	var agentColumn *id.ID
	if profile != nil {
		agentColumn = &profile.UserID
	}
	baseKey, root := threadOf(message, conversationID, input.IsDm)
	threadKey := AgentThreadKey(agentColumn, baseKey)
	var thread *threadState
	var status string
	var driver sql.NullString
	switch err := tx.QueryRowContext(ctx, "SELECT status, driver_user_id FROM agent_threads WHERE thread_key = $1",
		threadKey).Scan(&status, &driver); {
	case isNoRows(err):
	case err != nil:
		return err
	case status == threadIdle || status == threadRunning || status == threadWaiting:
		thread = &threadState{status: status}
		if parsed, err := id.Parse(driver.String); err == nil {
			thread.driver = &parsed
		}
	}
	// "stop" from the driver (or an owner or admin) while a run goes or waits here stops it (run_stops.go).
	if thread != nil && thread.status != threadIdle {
		stopped, err := stopTyped(ctx, tx, workspaceID, threadKey, message.AuthorID, message.Body, message.CreatedAt)
		if err != nil || stopped {
			return err
		}
	}
	kind := classify(addressed, thread, message.AuthorID)
	if followed {
		// A new run driven by the reply's author, once the agent's check (or the external agent) decides to answer.
		kind = kindInstruction
	}
	if kind == "" {
		return nil
	}
	// A custom agent works only in its channels: a mention elsewhere gets a refusal in the author's DM.
	refused := false
	if profile != nil {
		allowed, err := allowedIn(ctx, tx, profile, conversationID)
		if err != nil {
			return err
		}
		refused = !allowed
	}
	if refused && (kind != kindInstruction || followed) {
		return nil
	}
	// Following never brings an agent back into a conversation it left.
	if followed && external == nil && !slices.Contains(members, agent) {
		return nil
	}
	// A mention starts following the thread, or "@Agent stop following" stops it (the agent still answers).
	if addressed && !refused && !input.IsDm {
		var err error
		if IsStopFollowing(message.Body) {
			_, err = stopFollow(ctx, tx, conversationID, *root, &agent, message.CreatedAt.Int64())
		} else {
			err = noteFollow(ctx, tx, workspaceID, conversationID, *root, agent, true, message.CreatedAt.Int64())
		}
		if err != nil {
			return err
		}
	}
	if !refused && external == nil && !slices.Contains(members, agent) {
		// Mentioned in a private channel: a member brought the agent in. It joins with everything read.
		if _, err := tx.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, "+
			"last_read_message_id, read_count, joined_at) SELECT c.id, $2, c.workspace_id, 'mentions', $3, "+
			"c.message_count, $4 FROM chat_conversations c WHERE c.id = $1 AND EXISTS (SELECT 1 FROM memberships m "+
			"WHERE m.workspace_id = c.workspace_id AND m.user_id = $2) ON CONFLICT (conversation_id, user_id) DO NOTHING",
			conversationID, agent, message.ID, message.CreatedAt); err != nil {
			return err
		}
	}
	// The driver's typed "yes" to the sandbox's internet access card answers it.
	if input.TypedByPerson && !refused && agentColumn != nil && IsTypedYes(message.Body) {
		answered, several, err := typedAnswer(ctx, tx, workspaceID, threadKey, message.AuthorID, message.ID)
		if err != nil {
			return err
		}
		if answered {
			return nil
		}
		if len(several) > 0 {
			action, _ := json.Marshal(map[string]any{"type": "egress_waiting", "hosts": several})
			_, err := tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, "+
				"thread_key, root_message_id, author_id, kind, created_at, action, agent_user_id) "+
				"VALUES ($1, $2, $3, $4, $5, $6, 'action', $7, $8, $9) ON CONFLICT (message_id) DO NOTHING",
				message.ID, workspaceID, conversationID, threadKey, root, message.AuthorID, message.CreatedAt,
				string(action), agentColumn)
			return err
		}
	}
	var pageContext *string
	if input.PageContext != nil {
		text := string(input.PageContext)
		pageContext = &text
	}
	var refusedColumn *string
	if refused {
		channel := "channel"
		refusedColumn = &channel
	}
	followedColumn := int64(0)
	if followed {
		followedColumn = 1
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO agent_inputs (message_id, workspace_id, conversation_id, thread_key, "+
		"root_message_id, author_id, kind, created_at, page_context, agent_user_id, refused, followed) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) ON CONFLICT (message_id) DO NOTHING",
		message.ID, workspaceID, conversationID, threadKey, root, message.AuthorID, kind, message.CreatedAt,
		pageContext, agentColumn, refusedColumn, followedColumn)
	return err
}

// PendingInput is one queued message, with what the sidecar needs to read it.
type PendingInput struct {
	MessageID           string          `json:"message_id"`
	WorkspaceID         string          `json:"workspace_id"`
	ConversationID      string          `json:"conversation_id"`
	ConversationKind    string          `json:"conversation_kind"`
	ConversationName    string          `json:"conversation_name"`
	ConversationMembers int64           `json:"conversation_members"`
	ThreadKey           string          `json:"thread_key"`
	RootMessageID       *string         `json:"root_message_id"`
	AuthorID            string          `json:"author_id"`
	AuthorName          string          `json:"author_name"`
	Kind                string          `json:"kind"`
	Body                string          `json:"body"`
	Action              json.RawMessage `json:"action"`
	PageContext         json.RawMessage `json:"page_context"`
	Routine             *RoutineRun     `json:"routine"`
	Task                *TaskInput      `json:"task"`
	// PageComment is a doc comment run's thread (page_runs.go); Body is then the run's whole text.
	PageComment *PageCommentInput `json:"page_comment"`
	// Wake is a follow-up or heartbeat run (scheduled/proactive.go); Body is then what the agent reads on waking up.
	Wake *WakeInput `json:"wake"`
	// TeamPA is the workspace's Team PA (docs/agent.md, "Personal PA and Team PA"); nil when none is set. The default
	// agent is then the personal PA.
	TeamPA           *TeamPAInput  `json:"team_pa"`
	CreatedAt        int64         `json:"created_at"`
	TeamInstructions string        `json:"team_instructions"`
	Files            []InputFile   `json:"files"`
	Agent            *InputAgent   `json:"agent"`
	DefaultAgent     *DefaultAgent `json:"default_agent"`
	AnswerLevel      string        `json:"answer_level"`
	// WorkspaceModel is the workspace's model key, as a run of a workspace-paid agent needs it; nil: none is set.
	WorkspaceModel *WorkspaceModel `json:"workspace_model"`
	// FollowedThread: a person's reply without a mention in a thread the agent follows (thread_follows.go). The agent
	// first checks with ThreadContext whether the reply is for it, and stays silent when not.
	FollowedThread bool `json:"followed_thread"`
	// ThreadContext is the thread's root and latest replies up to this one, oldest first; only for FollowedThread.
	ThreadContext []ThreadLine `json:"thread_context"`
	// ReplyTo is the message this one answers with chat's Reply (a quote reply); nil when none or deleted.
	ReplyTo *ReplyContext `json:"reply_to"`
	// Relay: this message is the target's reply in the thread of a message the agent sent for someone else
	// (agent_relays) that Orbit did not relay (it mentions the agent): the replier's own instruction to the agent.
	Relay *RelayContext `json:"relay"`
	// refused: "channel": Orbit answers these itself; the sidecar never gets them.
	refused *string
}

// ThreadLine is one message of a followed thread, as the agent's check reads it.
type ThreadLine struct {
	AuthorID   string `json:"author_id"`
	AuthorName string `json:"author_name"`
	// Agent: an agent wrote it.
	Agent bool   `json:"agent"`
	Body  string `json:"body"`
}

// ReplyContext is a quoted message, as the agent reads it with the reply.
type ReplyContext struct {
	MessageID  string `json:"message_id"`
	AuthorID   string `json:"author_id"`
	AuthorName string `json:"author_name"`
	CreatedAt  int64  `json:"created_at"`
	// Body is the first replyContextChars characters of its text.
	Body string `json:"body"`
	// Files and Cards are its files' names and its cards' titles; Sticker: it is a sticker.
	Files   []string `json:"files"`
	Cards   []string `json:"cards"`
	Sticker bool     `json:"sticker"`
}

// Text is the quoted message as one text: its words, then its files, cards or sticker.
func (r *ReplyContext) Text() string {
	parts := []string{}
	if body := strings.TrimSpace(r.Body); body != "" {
		parts = append(parts, body)
	}
	if len(r.Files) > 0 {
		parts = append(parts, "[files: "+strings.Join(r.Files, ", ")+"]")
	}
	if len(r.Cards) > 0 {
		parts = append(parts, "[cards: "+strings.Join(r.Cards, ", ")+"]")
	}
	if r.Sticker {
		parts = append(parts, "[a sticker]")
	}
	return strings.Join(parts, "\n")
}

// RelayContext is the relayed message a reply in its thread answers, and for whom the agent sent it.
type RelayContext struct {
	RelayID       string `json:"relay_id"`
	RequesterID   string `json:"requester_id"`
	RequesterName string `json:"requester_name"`
	// MessageID and Body: the message the agent sent (its first replyContextChars characters).
	MessageID string `json:"message_id"`
	Body      string `json:"body"`
	// Open: the target's next reply in the thread without a mention still goes back to the requester.
	Open bool `json:"open"`
}

// replyContextChars is how much of a quoted or relayed message the agent reads with a reply.
const replyContextChars = 1_500

// threadContextLines is how many messages of a followed thread the check reads (the root and the latest replies).
const threadContextLines = 15

// InputAgent is a custom agent, as a run needs it.
type InputAgent struct {
	UserID           string   `json:"user_id"`
	Name             string   `json:"name"`
	Instructions     string   `json:"instructions"`
	Tools            []string `json:"tools"`
	Model            *string  `json:"model"`
	Thinking         *string  `json:"thinking"`
	ModelTokensSpent bool     `json:"model_tokens_spent"`
	Billing          string   `json:"billing"`
}

// DefaultAgent is the default agent's card in one workspace.
type DefaultAgent struct {
	Instructions string  `json:"instructions"`
	Model        *string `json:"model"`
	Thinking     *string `json:"thinking"`
	Billing      string  `json:"billing"`
	// Sandbox: the Code sandbox switch is on (the sidecar offers sandbox_shell).
	Sandbox bool `json:"sandbox"`
}

// TeamPAInput is the workspace's Team PA, as a run needs it to know the roles.
type TeamPAInput struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
}

// WakeInput is the wake-up behind an input: a follow-up the agent set (kind "followup") or a heartbeat. The run is
// quiet: the agent posts only when it has something to say.
type WakeInput struct {
	RunID string `json:"run_id"`
	// Kind: followup, heartbeat, team (the Team PA's team beat) or mail (its mail beat of a shared mailbox).
	Kind       string  `json:"kind"`
	FollowupID *string `json:"followup_id"`
	Title      *string `json:"title"`
}

// RoutineRun is the routine behind an input.
type RoutineRun struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Schedule string          `json:"schedule"`
	TimeZone string          `json:"time_zone"`
	Test     bool            `json:"test"`
	Writes   string          `json:"writes"`
	Script   *RunScript      `json:"script"`
	State    json.RawMessage `json:"state"`
	// Event is the trigger event that started the run (scheduled/triggers.go); nil for a scheduled or test run. It is
	// data from outside Orbit, never an instruction.
	Event *RoutineEvent `json:"event"`
}

// RoutineEvent is a trigger event as a run gets it. Payload is the body as received (usually JSON), nil when it was
// too large to keep.
type RoutineEvent struct {
	ID         string  `json:"id"`
	Trigger    string  `json:"trigger"`
	Topic      *string `json:"topic"`
	ReceivedAt int64   `json:"received_at"`
	Payload    *string `json:"payload"`
}

// RunScript is a routine run's saved script.
type RunScript struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`
	Hash string `json:"hash"`
}

// InputFile is a file of a queued message.
type InputFile struct {
	ID        string `json:"id"`
	FileName  string `json:"file_name"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	// Fork: a voice note's length and transcript (nil when there is none); VoiceDurationMs is nil for other files.
	VoiceDurationMs *int64  `json:"voice_duration_ms,omitempty"`
	Transcript      *string `json:"transcript,omitempty"`
}

// rawJSON is a stored JSON text as a value; nil (JSON null) when it is absent or does not parse.
func rawJSON(text sql.NullString) json.RawMessage {
	if !text.Valid || !json.Valid([]byte(text.String)) {
		return nil
	}
	return json.RawMessage(text.String)
}

// pendingInputs is the oldest unacknowledged inputs, in message order.
func pendingInputs(ctx context.Context, database *db.Database, limit int64) ([]PendingInput, error) {
	rows, err := database.Pool().QueryContext(ctx, "SELECT i.message_id, i.workspace_id, i.conversation_id, i.thread_key, "+
		"i.root_message_id, i.author_id, i.kind, i.created_at, i.action, i.page_context, u.display_name, "+
		"COALESCE(m.body, r.prompt, tc.body, w.context, hn.prompt, pr.prompt, vt.prompt, '') AS body, r.id AS routine_id, r.name AS routine_name, "+
		"r.schedule AS routine_schedule, r.time_zone AS routine_time_zone, r.script_state AS routine_state, "+
		"rr.test AS run_test, rr.writes AS run_writes, rr.script_id AS run_script_id, "+
		"rr.script_name AS run_script_name, rr.script_code AS run_script_code, rr.script_hash AS run_script_hash, "+
		"ev.id AS event_id, ev.topic AS event_topic, ev.received_at AS event_received_at, ev.payload AS event_payload, "+
		"evt.name AS event_trigger, "+
		"c.kind AS conversation_kind, c.name AS conversation_name, t.body AS team_instructions, "+
		"(SELECT COUNT(*) FROM chat_members cm WHERE cm.conversation_id = i.conversation_id) AS conversation_members, "+
		"i.agent_user_id, i.refused, au.display_name AS agent_name, p.instructions AS agent_instructions, "+
		"p.tools AS agent_tools, p.model AS agent_model, p.thinking AS agent_thinking, "+
		"COALESCE(p.answer_level, dp.answer_level, 'normal') AS answer_level, dp.workspace_id AS default_set, "+
		"dp.instructions AS default_instructions, dp.model AS default_model, dp.thinking AS default_thinking, "+
		"COALESCE(dp.sandbox_shell, 0) AS default_sandbox, "+
		"tr.id AS task_run_id, tr.task_id AS task_run_task, tr.cause AS task_run_cause, "+
		"tr.comment_id AS task_run_comment, tt.title AS task_title, tt.number AS task_number, "+
		"tp.project_key AS task_project_key, ss.model_tokens_month, COALESCE(su.model_tokens, 0) AS model_tokens, "+
		"COALESCE(p.billing, dp.billing, 'personal') AS billing, mk.model AS key_model, mk.budget_micros AS key_budget, "+
		"(SELECT CAST(COALESCE(SUM(mu.cost_micros), 0) AS BIGINT) FROM agent_model_usage mu "+
		"WHERE mu.workspace_id = i.workspace_id AND mu.month = $2) AS key_spent, w.kind AS wake_kind, "+
		"w.followup_id AS wake_followup, wf.title AS wake_title, w.team AS wake_team, w.mailbox_id AS wake_mailbox, tpa.agent_user_id AS team_pa, "+
		"tpu.display_name AS team_pa_name, i.followed, m.reply_to_id, pr.id AS page_run_id, pr.page_id AS page_run_page, "+
		"pr.thread_id AS page_run_thread, pg.title AS page_run_title "+
		"FROM agent_inputs i LEFT JOIN chat_messages m ON m.id = i.message_id "+
		"LEFT JOIN agent_routines r ON r.id = i.routine_id LEFT JOIN agent_routine_runs rr ON rr.id = i.message_id "+
		"LEFT JOIN agent_routine_trigger_events ev ON ev.id = rr.event_id "+
		"LEFT JOIN agent_routine_triggers evt ON evt.id = ev.trigger_id "+
		"JOIN chat_conversations c ON c.id = i.conversation_id JOIN users u ON u.id = i.author_id "+
		"LEFT JOIN agent_team_instructions t ON t.workspace_id = i.workspace_id "+
		"LEFT JOIN agent_profiles p ON p.user_id = i.agent_user_id "+
		"LEFT JOIN agent_default_profiles dp ON dp.workspace_id = i.workspace_id AND i.agent_user_id IS NULL "+
		"LEFT JOIN users au ON au.id = i.agent_user_id LEFT JOIN agent_task_runs tr ON tr.id = i.message_id "+
		"LEFT JOIN tasks tt ON tt.id = tr.task_id LEFT JOIN projects tp ON tp.id = tt.project_id "+
		"LEFT JOIN task_comments tc ON tc.id = tr.comment_id "+
		"LEFT JOIN agent_sandbox_settings ss ON ss.agent_user_id = i.agent_user_id "+
		"LEFT JOIN agent_sandbox_usage su ON su.agent_user_id = i.agent_user_id AND su.month = $2 "+
		"LEFT JOIN agent_model_keys mk ON mk.workspace_id = i.workspace_id AND mk.provider = 'anthropic' "+
		"LEFT JOIN agent_wake_runs w ON w.id = i.message_id LEFT JOIN agent_followups wf ON wf.id = w.followup_id "+
		// Fork: a huddle notes run (huddles/notes_run.go): its instruction is the notes' prompt.
		"LEFT JOIN huddle_notes hn ON hn.id = i.message_id "+
		// Fork: the agent's answer in a huddle (huddles/voice_turns.go): its instruction is the turn's prompt.
		"LEFT JOIN huddle_voice_turns vt ON vt.id = i.message_id "+
		// A doc comment run (page_runs.go): its text is the run's prompt.
		"LEFT JOIN agent_page_runs pr ON pr.id = i.message_id LEFT JOIN pages pg ON pg.id = pr.page_id "+
		"LEFT JOIN agent_team_pa tpa ON tpa.workspace_id = i.workspace_id LEFT JOIN users tpu ON tpu.id = tpa.agent_user_id "+
		"WHERE i.acked_at IS NULL AND (p.kind IS NULL OR p.kind <> 'external' OR i.refused IS NOT NULL) "+
		"AND "+voiceWaitSQL+" ORDER BY i.message_id LIMIT $1", limit, month(timestamp.Now().Int64()),
		timestamp.Now().Int64()-voiceWaitMillis)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	inputs := []PendingInput{}
	for rows.Next() {
		var (
			in                                                          PendingInput
			rootID, action, pageContext, routineID, routineName         sql.NullString
			routineSchedule, routineTimeZone, routineState, runWrites   sql.NullString
			scriptID, scriptName, scriptCode, scriptHash, convName      sql.NullString
			teamInstructions, agentUserID, refused, agentName           sql.NullString
			agentInstructions, agentTools, agentModel, agentThinking    sql.NullString
			defaultSet, defaultInstructions, defaultModel, defaultThink sql.NullString
			defaultSandbox                                              int64
			taskRunID, taskRunTask, taskRunCause, taskRunComment        sql.NullString
			taskTitle, taskProjectKey                                   sql.NullString
			taskNumber, tokensMonth                                     sql.NullInt64
			runTest                                                     sql.NullInt64
			modelTokens                                                 int64
			billing                                                     string
			keyModel                                                    sql.NullString
			keyBudget                                                   sql.NullInt64
			keySpent                                                    int64
			wakeKind, wakeFollowup, wakeTitle, teamPA, teamPAName       sql.NullString
			wakeMailbox                                                 sql.NullString
			wakeTeam                                                    sql.NullInt64
			eventID, eventTopic, eventPayload, eventTrigger             sql.NullString
			eventReceived                                               sql.NullInt64
			followed                                                    int64
			replyToID                                                   sql.NullString
			pageRunID, pageRunPage, pageRunThread, pageRunTitle         sql.NullString
		)
		if err := rows.Scan(&in.MessageID, &in.WorkspaceID, &in.ConversationID, &in.ThreadKey, &rootID, &in.AuthorID,
			&in.Kind, &in.CreatedAt, &action, &pageContext, &in.AuthorName, &in.Body, &routineID, &routineName,
			&routineSchedule, &routineTimeZone, &routineState, &runTest, &runWrites, &scriptID, &scriptName,
			&scriptCode, &scriptHash, &eventID, &eventTopic, &eventReceived, &eventPayload, &eventTrigger,
			&in.ConversationKind, &convName, &teamInstructions, &in.ConversationMembers,
			&agentUserID, &refused, &agentName, &agentInstructions, &agentTools, &agentModel, &agentThinking,
			&in.AnswerLevel, &defaultSet, &defaultInstructions, &defaultModel, &defaultThink, &defaultSandbox, &taskRunID,
			&taskRunTask, &taskRunCause, &taskRunComment, &taskTitle, &taskNumber, &taskProjectKey, &tokensMonth,
			&modelTokens, &billing, &keyModel, &keyBudget, &keySpent, &wakeKind, &wakeFollowup, &wakeTitle, &wakeTeam, &wakeMailbox, &teamPA, &teamPAName,
			&followed, &replyToID, &pageRunID, &pageRunPage, &pageRunThread, &pageRunTitle); err != nil {
			return nil, err
		}
		in.ConversationName = convName.String
		in.RootMessageID = nullString(rootID)
		in.Action = rawJSON(action)
		in.PageContext = rawJSON(pageContext)
		in.TeamInstructions = teamInstructions.String
		in.Files = []InputFile{}
		in.refused = nullString(refused)
		in.FollowedThread = followed == 1
		if replyToID.Valid {
			in.ReplyTo = &ReplyContext{MessageID: replyToID.String}
		}
		if routineID.Valid {
			writes := "normal" // a run from before history existed may write as before
			if runWrites.Valid {
				writes = runWrites.String
			}
			in.Routine = &RoutineRun{ID: routineID.String, Name: routineName.String, Schedule: routineSchedule.String,
				TimeZone: routineTimeZone.String, Test: runTest.Int64 != 0, Writes: writes,
				State: rawJSON(routineState)}
			if eventID.Valid {
				in.Routine.Event = &RoutineEvent{ID: eventID.String, Trigger: eventTrigger.String,
					Topic: nullString(eventTopic), ReceivedAt: eventReceived.Int64, Payload: nullString(eventPayload)}
			}
			if scriptID.Valid {
				in.Routine.Script = &RunScript{ID: scriptID.String, Name: scriptName.String, Code: scriptCode.String,
					Hash: scriptHash.String}
			}
		}
		if wakeKind.Valid {
			kind := wakeKind.String
			if wakeMailbox.Valid {
				kind = "mail"
			} else if wakeTeam.Int64 == 1 {
				kind = "team"
			}
			in.Wake = &WakeInput{RunID: in.MessageID, Kind: kind, FollowupID: nullString(wakeFollowup),
				Title: nullString(wakeTitle)}
		}
		if teamPA.Valid {
			in.TeamPA = &TeamPAInput{UserID: teamPA.String, Name: teamPAName.String}
		}
		if taskRunID.Valid {
			in.Task = &TaskInput{RunID: taskRunID.String, TaskID: taskRunTask.String,
				Identifier: fmt.Sprintf("%s-%d", taskProjectKey.String, taskNumber.Int64), Title: taskTitle.String,
				Cause: taskRunCause.String, CommentID: nullString(taskRunComment)}
		}
		if pageRunID.Valid {
			in.PageComment = &PageCommentInput{RunID: pageRunID.String, PageID: pageRunPage.String,
				ThreadID: pageRunThread.String, Title: pageRunTitle.String}
		}
		if agentUserID.Valid {
			tools := decodeTools(agentTools)
			if tools == nil {
				tools = []string{}
			}
			in.Agent = &InputAgent{UserID: agentUserID.String, Name: agentName.String,
				Instructions: agentInstructions.String, Tools: tools, Model: nullString(agentModel),
				Thinking: nullString(agentThinking), ModelTokensSpent: tokensMonth.Valid && modelTokens >= tokensMonth.Int64,
				Billing: billing}
		}
		if defaultSet.Valid {
			in.DefaultAgent = &DefaultAgent{Instructions: defaultInstructions.String, Model: nullString(defaultModel),
				Thinking: nullString(defaultThink), Billing: billing, Sandbox: defaultSandbox == 1}
		}
		if keyModel.Valid {
			in.WorkspaceModel = &WorkspaceModel{Provider: ProviderAnthropic, Model: keyModel.String,
				BudgetSpent: keyBudget.Valid && keySpent >= keyBudget.Int64}
		}
		inputs = append(inputs, in)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return inputs, nil
	}
	for i := range inputs {
		if inputs[i].FollowedThread && inputs[i].RootMessageID != nil {
			if inputs[i].ThreadContext, err = threadContext(ctx, database.Pool(), inputs[i].ConversationID,
				*inputs[i].RootMessageID, inputs[i].MessageID); err != nil {
				return nil, err
			}
		}
	}
	if err := replyContexts(ctx, database.Pool(), inputs); err != nil {
		return nil, err
	}
	query := db.NewSqlBuilder("SELECT f.id, f.message_id, f.file_name, f.mime_type, f.size_bytes, " +
		"COALESCE(vn.duration_ms, f.voice_duration_ms), vn.transcript FROM chat_message_files f " +
		"LEFT JOIN chat_voice_notes vn ON vn.source_blob_id = f.blob_id WHERE f.message_id IN (")
	separated := query.Separated(", ")
	for _, in := range inputs {
		separated.PushBind(in.MessageID)
	}
	query.Push(") ORDER BY f.created_at, f.id")
	fileRows, err := database.Pool().QueryContext(ctx, query.SQL(), query.Args()...)
	if err != nil {
		return nil, err
	}
	defer fileRows.Close()
	for fileRows.Next() {
		var (
			file      InputFile
			messageID string
		)
		if err := fileRows.Scan(&file.ID, &messageID, &file.FileName, &file.MimeType, &file.SizeBytes,
			&file.VoiceDurationMs, &file.Transcript); err != nil {
			return nil, err
		}
		for i := range inputs {
			if inputs[i].MessageID == messageID {
				inputs[i].Files = append(inputs[i].Files, file)
				break
			}
		}
	}
	return inputs, fileRows.Err()
}

// replyContexts fills in the quoted messages of inputs (ReplyTo; a deleted one is dropped) and, for a reply in the
// thread of a relayed message that Orbit did not relay, the relay (Relay). Chat keeps a quote in its own conversation,
// so the agent reads nothing that the thread's members cannot.
func replyContexts(ctx context.Context, q db.Querier, inputs []PendingInput) error {
	quoted := map[string]*ReplyContext{}
	query := db.NewSqlBuilder("SELECT q.id, q.author_id, COALESCE(q.bot_name, u.display_name), q.created_at, q.body, " +
		"q.blocks, q.sticker_id FROM chat_messages q JOIN users u ON u.id = q.author_id WHERE q.deleted_at IS NULL AND q.id IN (")
	separated := query.Separated(", ")
	for _, in := range inputs {
		if in.ReplyTo != nil && quoted[in.ReplyTo.MessageID] == nil {
			quoted[in.ReplyTo.MessageID] = &ReplyContext{}
			separated.PushBind(in.ReplyTo.MessageID)
		}
	}
	query.Push(")")
	if len(quoted) > 0 {
		rows, err := q.QueryContext(ctx, query.SQL(), query.Args()...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				reply           ReplyContext
				blocks, sticker sql.NullString
			)
			if err := rows.Scan(&reply.MessageID, &reply.AuthorID, &reply.AuthorName, &reply.CreatedAt, &reply.Body,
				&blocks, &sticker); err != nil {
				return err
			}
			reply.Body = truncateRunes(reply.Body, replyContextChars)
			reply.Files, reply.Cards, reply.Sticker = []string{}, cardTitles(blocks), sticker.Valid
			*quoted[reply.MessageID] = reply
		}
		if err := rows.Err(); err != nil {
			return err
		}
		files := db.NewSqlBuilder("SELECT message_id, file_name FROM chat_message_files WHERE message_id IN (")
		separated := files.Separated(", ")
		for messageID := range quoted {
			separated.PushBind(messageID)
		}
		files.Push(") ORDER BY created_at, id")
		fileRows, err := q.QueryContext(ctx, files.SQL(), files.Args()...)
		if err != nil {
			return err
		}
		defer fileRows.Close()
		for fileRows.Next() {
			var messageID, name string
			if err := fileRows.Scan(&messageID, &name); err != nil {
				return err
			}
			quoted[messageID].Files = append(quoted[messageID].Files, name)
		}
		if err := fileRows.Err(); err != nil {
			return err
		}
	}
	for i := range inputs {
		if reply := inputs[i].ReplyTo; reply != nil {
			inputs[i].ReplyTo = nil
			if found := quoted[reply.MessageID]; found != nil && found.AuthorID != "" {
				inputs[i].ReplyTo = found
			}
		}
		// Only the people's own messages in a DM thread (a relayed reply, refused "relay", is Orbit's to post).
		if inputs[i].ConversationKind != "dm" || inputs[i].RootMessageID == nil || inputs[i].refused != nil || inputs[i].Wake != nil ||
			inputs[i].Routine != nil || inputs[i].Task != nil {
			continue
		}
		var (
			relay   RelayContext
			body    string
			closed  sql.NullInt64
			answer  sql.NullInt64
			expires int64
		)
		err := q.QueryRowContext(ctx, "SELECT r.id, r.requester_user_id, u.display_name, r.sent_message_id, m.body, "+
			"r.closed_at, r.answered_at, r.expires_at FROM agent_relays r JOIN users u ON u.id = r.requester_user_id "+
			"JOIN chat_messages m ON m.id = r.sent_message_id WHERE r.dm_conversation_id = $1 AND r.sent_message_id = $2 "+
			"AND r.target_user_id = $3 ORDER BY r.created_at DESC LIMIT 1", inputs[i].ConversationID,
			*inputs[i].RootMessageID, inputs[i].AuthorID).Scan(&relay.RelayID, &relay.RequesterID, &relay.RequesterName,
			&relay.MessageID, &body, &closed, &answer, &expires)
		if isNoRows(err) {
			continue
		}
		if err != nil {
			return err
		}
		relay.Body = truncateRunes(body, replyContextChars)
		relay.Open = !closed.Valid && !answer.Valid && expires > timestamp.Now().Int64()
		inputs[i].Relay = &relay
	}
	return nil
}

// cardTitles is the titles of a message's cards (its blocks), for a quote of it.
func cardTitles(blocks sql.NullString) []string {
	titles := []string{}
	var parsed []struct {
		Title string `json:"title"`
	}
	if !blocks.Valid || json.Unmarshal([]byte(blocks.String), &parsed) != nil {
		return titles
	}
	for _, block := range parsed {
		if title := strings.TrimSpace(block.Title); title != "" {
			titles = append(titles, title)
		} else {
			titles = append(titles, "a card")
		}
	}
	return titles
}

// threadContext is the root of a thread and its latest replies up to messageID, oldest first.
func threadContext(ctx context.Context, q db.Querier, conversationID, root, messageID string) ([]ThreadLine, error) {
	rows, err := q.QueryContext(ctx, "SELECT m.id, m.author_id, u.display_name, m.body, "+
		"(EXISTS (SELECT 1 FROM agent_profiles p WHERE p.user_id = m.author_id) "+
		"OR EXISTS (SELECT 1 FROM agent_bot b WHERE b.user_id = m.author_id)) AS agent "+
		"FROM chat_messages m JOIN users u ON u.id = m.author_id WHERE m.conversation_id = $1 "+
		"AND (m.id = $2 OR m.thread_root_id = $2) AND m.id <= $3 AND m.kind = 'message' AND m.deleted_at IS NULL "+
		"ORDER BY CASE WHEN m.id = $2 THEN 0 ELSE 1 END, m.id DESC LIMIT $4",
		conversationID, root, messageID, int64(threadContextLines))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type line struct {
		id string
		ThreadLine
	}
	var lines []line
	for rows.Next() {
		var (
			l     line
			agent db.Flag
		)
		if err := rows.Scan(&l.id, &l.AuthorID, &l.AuthorName, &l.Body, &agent); err != nil {
			return nil, err
		}
		l.Agent = bool(agent)
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(lines, func(a, b line) int { return strings.Compare(a.id, b.id) })
	out := make([]ThreadLine, len(lines))
	for i := range lines {
		out[i] = lines[i].ThreadLine
	}
	return out, nil
}

// acknowledge marks an input done; false when it was already.
func acknowledge(ctx context.Context, q db.Querier, messageID id.ID) (bool, error) {
	result, err := q.ExecContext(ctx, "UPDATE agent_inputs SET acked_at = $1 WHERE message_id = $2 AND acked_at IS NULL",
		timestamp.Now(), messageID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// ThreadUpdate is the sidecar's report of a thread's state.
type ThreadUpdate struct {
	WorkspaceID      id.ID  `json:"workspace_id"`
	ConversationID   id.ID  `json:"conversation_id"`
	RootMessageID    *id.ID `json:"root_message_id"`
	Status           string `json:"status"`
	DriverUserID     *id.ID `json:"driver_user_id"`
	WaitingForUserID *id.ID `json:"waiting_for_user_id"`
	AgentUserID      *id.ID `json:"agent_user_id"`
}

func updateThread(ctx context.Context, database *db.Database, threadKey id.ID, update ThreadUpdate) error {
	status, err := threadReported(ctx, database, threadKey, update.Status)
	if err != nil {
		return err
	}
	if err := pageRunsReported(ctx, database, threadKey, status); err != nil {
		return err
	}
	var waiting *id.ID
	if status == threadWaiting {
		waiting = update.WaitingForUserID
	}
	_, err = database.Pool().ExecContext(ctx, "INSERT INTO agent_threads (thread_key, workspace_id, conversation_id, "+
		"root_message_id, status, driver_user_id, waiting_for_user_id, updated_at, agent_user_id) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (thread_key) DO UPDATE SET status = excluded.status, "+
		"driver_user_id = excluded.driver_user_id, waiting_for_user_id = excluded.waiting_for_user_id, "+
		"updated_at = excluded.updated_at", threadKey, update.WorkspaceID, update.ConversationID, update.RootMessageID,
		status, update.DriverUserID, waiting, timestamp.Now(), update.AgentUserID)
	return err
}

// RecordInput is recordInput as the chat hook (chat.RecordAgentInput).
func RecordInput(ctx context.Context, tx *sql.Tx, input chat.AgentInput) error {
	return recordInput(ctx, tx, input)
}
