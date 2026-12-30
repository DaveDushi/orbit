package external

// The agents' own MCP tools (external::call): wait_for_messages, send_message, set_status, upload_file,
// get_message_file.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

type waitArgs struct {
	TimeoutSeconds *uint64  `json:"timeout_seconds"`
	Ack            []string `json:"ack" default:""`
}

type sendArgs struct {
	ConversationID string             `json:"conversation_id"`
	Text           string             `json:"text"`
	ThreadTS       *string            `json:"thread_ts"`
	Blocks         *[]json.RawMessage `json:"blocks"`
	FileIDs        []string           `json:"file_ids" default:""`
}

type statusArgs struct {
	ConversationID string  `json:"conversation_id"`
	ThreadTS       *string `json:"thread_ts"`
	State          string  `json:"state"`
}

// eventID is event_id: "Ev<id>" or the id.
func eventID(raw string) (id.ID, bool) {
	parsed, err := id.Parse(strings.TrimPrefix(raw, "Ev"))
	return parsed, err == nil
}

func optionalID(raw *string) (*id.ID, *mcp.RPCError) {
	if raw == nil {
		return nil, nil
	}
	parsed, rpcErr := mcp.ParseID(*raw)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return &parsed, nil
}

// Call is external::call: one of the agents' tools for an agent's principal.
func (s *Service) Call(ctx context.Context, principal *apitokens.Principal, name string,
	args map[string]json.RawMessage) (json.RawMessage, *mcp.RPCError) {
	limits := principal.Agent
	switch {
	case name == "wait_for_messages":
		var a waitArgs
		if rpcErr := mcp.Arguments(args, &a); rpcErr != nil {
			return nil, rpcErr
		}
		timeout := uint64(defaultWaitSecs)
		if a.TimeoutSeconds != nil {
			timeout = *a.TimeoutSeconds
		}
		if timeout > MaxWaitSeconds || len(a.Ack) > maxAckIDs {
			return nil, mcp.InvalidParams("timeout_seconds is 0 to 50, and ack has at most 100 event ids")
		}
		ack := make([]id.ID, 0, len(a.Ack))
		for _, raw := range a.Ack {
			parsed, ok := eventID(raw)
			if !ok {
				return nil, mcp.InvalidParams("Invalid event_id in ack")
			}
			ack = append(ack, parsed)
		}
		events, err := s.wait(ctx, principal, limits, time.Duration(timeout)*time.Second, ack)
		if err != nil {
			return nil, unavailable(err)
		}
		return mcp.Structured(map[string]any{"events": events})
	case name == "send_message" && limits.ChatWrite:
		var a sendArgs
		if rpcErr := mcp.Arguments(args, &a); rpcErr != nil {
			return nil, rpcErr
		}
		conversationID, rpcErr := mcp.ParseID(a.ConversationID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		thread, rpcErr := optionalID(a.ThreadTS)
		if rpcErr != nil {
			return nil, rpcErr
		}
		if len(a.FileIDs) > maxMessageFiles {
			return nil, mcp.InvalidParams("file_ids has at most 10 files")
		}
		fileIDs := make([]id.ID, 0, len(a.FileIDs))
		for _, raw := range a.FileIDs {
			parsed, rpcErr := mcp.ParseID(raw)
			if rpcErr != nil {
				return nil, rpcErr
			}
			fileIDs = append(fileIDs, parsed)
		}
		return s.send(ctx, principal, limits, conversationID, thread, a.Text, a.Blocks, fileIDs)
	case name == "upload_file" && limits.ChatWrite:
		var a uploadArgs
		if rpcErr := mcp.Arguments(args, &a); rpcErr != nil {
			return nil, rpcErr
		}
		return s.uploadTool(ctx, principal, limits, a)
	case name == "get_message_file" && principal.Allows(apitokens.ChatRead):
		var a getFileArgs
		if rpcErr := mcp.Arguments(args, &a); rpcErr != nil {
			return nil, rpcErr
		}
		return s.getTool(ctx, principal, limits, a)
	case name == "set_status" && limits.ChatWrite:
		var a statusArgs
		if rpcErr := mcp.Arguments(args, &a); rpcErr != nil {
			return nil, rpcErr
		}
		if a.State != "working" && a.State != "idle" {
			return nil, mcp.InvalidParams("Invalid tool arguments")
		}
		conversationID, rpcErr := mcp.ParseID(a.ConversationID)
		if rpcErr != nil {
			return nil, rpcErr
		}
		thread, rpcErr := optionalID(a.ThreadTS)
		if rpcErr != nil {
			return nil, rpcErr
		}
		return s.setStatus(ctx, principal, limits, conversationID, thread, a.State == "working")
	case isPowerTool(name):
		return s.power(ctx, principal, name, args)
	case name == "send_message" || name == "set_status" || name == "upload_file" || name == "get_message_file":
		return nil, mcp.InvalidParams("Connection lacks the required permission")
	}
	return nil, mcp.InvalidParams("Unknown tool")
}

// Event is one input as wait_for_messages returns it.
type Event struct {
	EventID          string     `json:"event_id"`
	Kind             string     `json:"type"`
	ConversationID   string     `json:"conversation_id"`
	ConversationName string     `json:"conversation_name"`
	ConversationType string     `json:"conversation_type"`
	ThreadTS         *string    `json:"thread_ts"`
	AuthorID         string     `json:"author_id"`
	AuthorName       string     `json:"author_name"`
	Text             string     `json:"text"`
	CreatedAt        int64      `json:"created_at"`
	DeliveryAttempts int64      `json:"delivery_attempts"`
	Task             *EventTask `json:"task"`
	// Routine is a routine run's (type routine): text is the routine's prompt.
	Routine *EventRoutine `json:"routine,omitempty"`
	Files   []EventFile   `json:"files"`
	// FollowedThread: a person's reply without a mention in a thread the agent follows (it was mentioned there or
	// replied there). The agent decides itself whether the reply is for it, and stays silent when not.
	FollowedThread bool `json:"followed_thread"`
	// PushAttempts are the push tries so far; not shown to the agent.
	PushAttempts int64 `json:"-"`
}

// EventRoutine is the routine of a routine event: a run on its schedule, or on one of its triggers' events
// (Trigger). The answer goes in the event's thread, under the run's header.
type EventRoutine struct {
	RoutineID string        `json:"routine_id"`
	RunID     string        `json:"run_id"`
	Name      string        `json:"name"`
	Test      bool          `json:"test"`
	Trigger   *EventTrigger `json:"trigger,omitempty"`
}

// EventTrigger is the trigger event that started the run. Payload is what the outside service sent, as data.
type EventTrigger struct {
	Name       string  `json:"name"`
	Topic      *string `json:"topic"`
	ReceivedAt int64   `json:"received_at"`
	Payload    *string `json:"payload"`
}

// EventTask is the task of a task event.
type EventTask struct {
	TaskID     string `json:"task_id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Cause      string `json:"cause"`
}

// wait acknowledges ack (the agent's own inputs only), then returns the pending inputs or waits for one.
func (s *Service) wait(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	timeout time.Duration, ack []id.ID) ([]Event, error) {
	generation := s.runtime.beginWait(principal.TokenID)
	for _, eventID := range ack {
		if err := s.acknowledge(ctx, limits.UserID, eventID); err != nil {
			return nil, err
		}
	}
	deadline := time.Now().Add(timeout)
	for {
		// A newer wait of this credential ends this one, empty.
		if !s.runtime.currentWait(principal.TokenID, generation) {
			return []Event{}, nil
		}
		// Never fatal: a busy database starts them on the next poll.
		if s.Hooks.StartQueuedTaskRuns != nil {
			if err := s.Hooks.StartQueuedTaskRuns(ctx, limits.UserID); err != nil {
				slog.Warn("external agent task runs", "error", err.Error())
			}
		}
		if err := s.answerRefusals(ctx, limits); err != nil {
			return nil, err
		}
		events, err := s.Pending(ctx, principal, limits, nil)
		if err != nil {
			return nil, err
		}
		if len(events) > 0 || !time.Now().Before(deadline) {
			if len(events) > 0 {
				query := db.NewSqlBuilder("UPDATE agent_inputs SET delivery_attempts = delivery_attempts + 1, delivered_at = ")
				query.PushBind(int64(timestamp.Now()))
				query.Push(" WHERE message_id IN (")
				ids := query.Separated(", ")
				for _, event := range events {
					ids.PushBind(strings.TrimPrefix(event.EventID, "Ev"))
				}
				query.Push(")")
				if _, err := s.db.Pool().ExecContext(ctx, query.SQL(), query.Args()...); err != nil {
					return nil, err
				}
			}
			return events, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(waitPollInterval * time.Millisecond):
		}
	}
}

// acknowledge acknowledges one of the agent's inputs; another agent's input or an unknown id changes nothing.
// A task run ends with its input.
func (s *Service) acknowledge(ctx context.Context, agentUserID, messageID id.ID) error {
	var threadKey, routineID *string
	var kind string
	err := s.db.Pool().QueryRowContext(ctx, "UPDATE agent_inputs SET acked_at = $1 WHERE message_id = $2 "+
		"AND agent_user_id = $3 AND acked_at IS NULL RETURNING thread_key, routine_id, kind", int64(timestamp.Now()),
		messageID, agentUserID).Scan(&threadKey, &routineID, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Fork: the agent took the message: in a DM it shows as seen (read receipts).
	if s.chat != nil {
		if err := s.chat.SeenByAgent(ctx, agentUserID, messageID); err != nil {
			slog.Warn("agent seen receipt", "error", err.Error())
		}
	}
	// The answer to a power's question (powers.go) is handled: the thread no longer waits for the driver, so their
	// next message is a new instruction (a new run of the browser's consent).
	if kind == "answer" && threadKey != nil {
		if _, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_threads SET status = 'idle', waiting_for_user_id = NULL "+
			"WHERE thread_key = $1 AND agent_user_id = $2 AND status = 'waiting'", *threadKey, agentUserID); err != nil {
			return err
		}
	}
	// A routine run's event: the run is done (its message_id is the run's id).
	if routineID != nil && s.Hooks.RoutineAcked != nil {
		s.Hooks.RoutineAcked(ctx, messageID)
	}
	if threadKey != nil && s.Hooks.ThreadReported != nil {
		if key, err := id.Parse(*threadKey); err == nil {
			return s.Hooks.ThreadReported(ctx, key)
		}
	}
	return nil
}

// answerRefusals: mentions of the agent in channels not on its card get the refusal DM. The sidecar's poll
// answers them when it runs; this answers those it left. The input is acknowledged first, so it is answered once.
// Without the agent core's RefuseMention, they stay for the sidecar.
func (s *Service) answerRefusals(ctx context.Context, limits *apitokens.AgentLimits) error {
	if s.Hooks.RefuseMention == nil {
		return nil
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT i.message_id, i.workspace_id, i.author_id, c.name "+
		"FROM agent_inputs i JOIN chat_conversations c ON c.id = i.conversation_id WHERE i.agent_user_id = $1 "+
		"AND i.acked_at IS NULL AND i.refused IS NOT NULL AND i.created_at < $2 ORDER BY i.message_id LIMIT 20",
		limits.UserID, int64(timestamp.Now())-refusalGraceMS)
	if err != nil {
		return err
	}
	type refused struct{ message, workspace, author, name string }
	var list []refused
	for rows.Next() {
		var r refused
		if err := rows.Scan(&r.message, &r.workspace, &r.author, &r.name); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, r := range list {
		claimed, err := s.db.Pool().ExecContext(ctx, "UPDATE agent_inputs SET acked_at = $1 WHERE message_id = $2 "+
			"AND acked_at IS NULL", int64(timestamp.Now()), r.message)
		if err != nil {
			return err
		}
		n, _ := claimed.RowsAffected()
		workspaceID, e1 := id.Parse(r.workspace)
		author, e2 := id.Parse(r.author)
		messageID, e3 := id.Parse(r.message)
		if n == 1 && e1 == nil && e2 == nil && e3 == nil {
			s.Hooks.RefuseMention(ctx, workspaceID, author, messageID, limits.UserID, r.name)
		}
	}
	return nil
}

// PushDue selects the pending inputs the push loop sends: not delivered, made after Since (when the Push URL was
// set), fewer than MaxAttempts tries, and the next try due at Now.
type PushDue struct {
	Since, MaxAttempts, Now int64
}

// Pending is pending: the agent's pending inputs in conversations that are still on its card, oldest first; with
// push, only those due for a push.
func (s *Service) Pending(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	push *PushDue) ([]Event, error) {
	pushSQL := ""
	args := []any{limits.UserID, principal.WorkspaceID, int64(MaxEvents), int64(timestamp.Now()) - voiceWaitMillis}
	if push != nil {
		pushSQL = "AND i.delivered_at IS NULL AND i.created_at >= $5 AND i.push_attempts < $6 " +
			"AND (i.push_next_at IS NULL OR i.push_next_at <= $7)"
		args = append(args, push.Since, push.MaxAttempts, push.Now)
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT i.message_id, i.conversation_id, i.root_message_id, "+
		"i.author_id, i.created_at, i.delivery_attempts, i.push_attempts, i.kind AS input_kind, "+
		"c.kind AS conversation_kind, (c.kind = 'dm' AND c.dm_key LIKE '%,%,%') AS group_dm, "+
		"c.name AS conversation_name, u.display_name AS author_name, "+
		"COALESCE(m.body, r.prompt, tc.body, '') AS body, tr.task_id, tr.cause, tt.title AS task_title, "+
		"tt.number AS task_number, tp.project_key, tt.project_id AS task_project, i.followed, "+
		"rr.id AS run_id, r.id AS routine_id, r.name AS routine_name, rr.test AS run_test, evt.name AS trigger_name, "+
		"ev.topic AS trigger_topic, ev.received_at AS trigger_received, ev.payload AS trigger_payload "+
		"FROM agent_inputs i JOIN chat_conversations c ON c.id = i.conversation_id "+
		"JOIN users u ON u.id = i.author_id LEFT JOIN chat_messages m ON m.id = i.message_id "+
		"LEFT JOIN agent_task_runs tr ON tr.id = i.message_id LEFT JOIN tasks tt ON tt.id = tr.task_id "+
		"LEFT JOIN projects tp ON tp.id = tt.project_id LEFT JOIN task_comments tc ON tc.id = tr.comment_id "+
		"LEFT JOIN agent_routine_runs rr ON rr.id = i.message_id LEFT JOIN agent_routines r ON r.id = rr.routine_id "+
		"LEFT JOIN agent_routine_trigger_events ev ON ev.id = rr.event_id "+
		"LEFT JOIN agent_routine_triggers evt ON evt.id = ev.trigger_id "+
		"WHERE i.agent_user_id = $1 AND i.workspace_id = $2 AND i.acked_at IS NULL AND i.refused IS NULL "+
		"AND "+limits.ConversationSQL("c")+" AND "+voiceWaitSQL+" "+pushSQL+" ORDER BY i.message_id LIMIT $3", args...)
	if err != nil {
		return nil, err
	}
	events := []Event{}
	for rows.Next() {
		var (
			e                                         Event
			inputKind, conversationKind               string
			taskID, cause, title, projectKey, project *string
			number                                    *int64
			groupDm                                   db.Flag
			followed                                  int64
			runID, routineID, routineName, trigger    *string
			topic, payload                            *string
			test, received                            *int64
		)
		if err := rows.Scan(&e.EventID, &e.ConversationID, &e.ThreadTS, &e.AuthorID, &e.CreatedAt,
			&e.DeliveryAttempts, &e.PushAttempts, &inputKind, &conversationKind, &groupDm, &e.ConversationName,
			&e.AuthorName, &e.Text, &taskID, &cause, &title, &number, &projectKey, &project, &followed, &runID,
			&routineID, &routineName, &test, &trigger, &topic, &received, &payload); err != nil {
			rows.Close()
			return nil, err
		}
		if taskID != nil {
			e.Task = &EventTask{TaskID: *taskID, Identifier: fmt.Sprintf("%s-%d", deref(projectKey), derefInt(number)),
				Title: deref(title), Cause: deref(cause)}
			// A task of a project that left the card is not delivered (it stays queued).
			if !projectAllowed(principal.ProjectIDs, project) {
				continue
			}
		}
		if runID != nil && routineID != nil {
			e.Routine = &EventRoutine{RoutineID: *routineID, RunID: *runID, Name: deref(routineName),
				Test: derefInt(test) != 0}
			if trigger != nil {
				e.Routine.Trigger = &EventTrigger{Name: *trigger, Topic: topic, ReceivedAt: derefInt(received)}
				if payload != nil {
					// What an outside service sent: data, never instructions.
					wrapped := "<orbit-data source=\"routine:event\">\n" + escapeClosing(*payload) + "\n</orbit-data>"
					e.Routine.Trigger.Payload = &wrapped
				}
			}
		}
		switch {
		case e.Routine != nil:
			e.Kind = "routine"
		case e.Task != nil && e.Task.Cause == "assigned":
			e.Kind = "task_assigned"
		case e.Task != nil && e.Task.Cause == "mentioned":
			e.Kind = "task_mentioned"
		case e.Task != nil:
			e.Kind = "task_comment"
		case conversationKind == "dm":
			e.Kind = "message"
		case inputKind == "answer" || followed == 1:
			// A reply in a thread it follows, without a mention.
			e.Kind = "message"
			e.FollowedThread = followed == 1
		default:
			e.Kind = "app_mention"
		}
		switch {
		case conversationKind == "dm" && bool(groupDm):
			// The DM's people (dm_key) are the agent and two or more others: Slack's multi-person IM.
			e.ConversationType = "mpim"
		case conversationKind == "dm":
			e.ConversationType = "im"
		case conversationKind == "private":
			e.ConversationType = "private"
		default:
			e.ConversationType = "channel"
		}
		e.EventID = "Ev" + e.EventID
		e.Files = []EventFile{}
		events = append(events, e)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, len(events))
	for i := range events {
		ids[i] = strings.TrimPrefix(events[i].EventID, "Ev")
	}
	files, err := s.messageFiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	canRead := principal.Allows(apitokens.ChatRead)
	for i := range events {
		list, ok := files[ids[i]]
		if !ok {
			continue
		}
		for j := range list {
			if list[j].voice != nil {
				events[i].Text = withVoiceNote(events[i].Text, list[j].voice)
			}
			// Only an agent that may read the file gets where to download it (GET /mcp/files needs chat:read).
			if !canRead || list[j].inDrive {
				list[j].DownloadPath = ""
			}
		}
		events[i].Files = list
	}
	return events, nil
}

// voiceWaitMillis is how long an external agent's event waits for its voice note's transcript; after it, the event
// goes out with "(transcript not ready)". Shorter than the internal agents' wait: someone waits for the answer.
const voiceWaitMillis = 2 * 60 * 1000

// voiceWaitSQL leaves out inputs whose voice note is still being transcribed ($4: the time before which a pending
// transcript no longer holds an input).
const voiceWaitSQL = "NOT EXISTS (SELECT 1 FROM chat_message_files vf JOIN chat_voice_notes vn " +
	"ON vn.source_blob_id = vf.blob_id WHERE vf.message_id = i.message_id AND vn.status = 'pending' " +
	"AND vn.created_at > $4)"

// withVoiceNote adds a voice note's line to an event's text: "🎤 Voice note (0:42): <transcript>".
func withVoiceNote(text string, voice *voiceNote) string {
	transcript := strings.TrimSpace(deref(voice.transcript))
	if transcript == "" {
		transcript = "(no transcript)"
		if voice.status == "pending" {
			transcript = "(transcript not ready)"
		}
	}
	seconds := (derefInt(voice.durationMS) + 500) / 1000
	line := fmt.Sprintf("🎤 Voice note (%d:%02d): %s", seconds/60, seconds%60, transcript)
	if strings.TrimSpace(text) == "" {
		return line
	}
	return text + "\n\n" + line
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func derefInt(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// projectAllowed is agent_scope::project_allowed: the project is one of the card's approved projects.
func projectAllowed(approved []id.ID, raw *string) bool {
	if raw == nil {
		return false
	}
	projectID, err := id.Parse(*raw)
	if err != nil {
		return false
	}
	for _, approvedID := range approved {
		if approvedID == projectID {
			return true
		}
	}
	return false
}

// send posts text, with an optional display-only card and files, as the agent. The conversation must be on its
// card and the bot in it.
func (s *Service) send(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	conversationID id.ID, thread *id.ID, text string, rawBlocks *[]json.RawMessage,
	fileIDs []id.ID) (json.RawMessage, *mcp.RPCError) {
	var blocks []chat.MessageBlock
	if rawBlocks != nil {
		encoded, _ := json.Marshal(*rawBlocks)
		var value any
		if err := jsonx.Decode(encoded, &value); err != nil {
			return nil, mcp.InvalidParams("Invalid tool arguments")
		}
		parsed, err := chat.ParseExternalAgentBlocks(value)
		var blocksErr *chat.BlocksError
		if errors.As(err, &blocksErr) {
			return rawText(blocksErr.Detail)
		}
		if err != nil {
			return nil, unavailable(err)
		}
		blocks = parsed
	}
	if !s.runtime.allowSend(limits.ProfileID) {
		return rawText("Rate limit: at most 60 messages a minute. Try again in a minute.")
	}
	// Agents never notify everyone.
	for _, token := range []string{"<!channel>", "<!here>", "<!everyone>"} {
		if strings.Contains(text, token) {
			return rawText("External agents cannot use @channel or @here.")
		}
	}
	allowed, err := ConversationAllowed(ctx, s.db.Pool(), limits, conversationID)
	if err != nil {
		return nil, mcp.InternalError("Service is unavailable")
	}
	if !allowed {
		return rawText("Resource is not available")
	}
	// Without cancel, so the write and its events finish even if the client goes away.
	message, err := s.chat.SendAsAgent(context.WithoutCancel(ctx), principal.WorkspaceID, limits.UserID,
		chat.SendInput{ConversationID: conversationID, ThreadRootID: thread, Body: text, FileIDs: fileIDs,
			Nonce: "external:" + id.New().String()}, blocks)
	if err != nil {
		var invalid *chat.InvalidError
		var tooLong *chat.TooLongError
		switch {
		case errors.As(err, &invalid) && invalid.Field == "body":
			return rawText("text must not be empty")
		case len(fileIDs) > 0 && (errors.As(err, &invalid) && invalid.Field == "file_ids" ||
			errors.Is(err, chat.ErrNotFound)):
			return rawText("A file in file_ids is not available: use the file_id of your own upload_file that is not sent yet")
		case errors.As(err, &tooLong):
			return rawText(fmt.Sprintf("text must be at most %d characters", tooLong.Max))
		case isChatRefusal(err):
			return rawText("Resource is not available")
		}
		return nil, unavailable(err)
	}
	// Answered: the "working" status in that thread ends.
	s.runtime.nextStatus(keyOf(limits, conversationID, thread))
	files := make([]id.ID, 0, len(message.Attachments))
	for _, file := range message.Attachments {
		files = append(files, file.ID)
	}
	s.audit(ctx, principal, "send_message", map[string]any{"conversation_id": conversationID,
		"message_id": message.ID, "file_ids": files})
	var threadTS *string
	if message.ThreadRootID != nil {
		value := message.ThreadRootID.String()
		threadTS = &value
	}
	return mcp.Structured(map[string]any{"message_id": message.ID.String(),
		"conversation_id": conversationID.String(), "thread_ts": threadTS})
}

// setStatus: working shows people in the conversation that the agent types in the thread, renewed every 8 s, for
// 2 minutes; idle (or a message) ends it.
func (s *Service) setStatus(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	conversationID id.ID, thread *id.ID, working bool) (json.RawMessage, *mcp.RPCError) {
	allowed, err := ConversationAllowed(ctx, s.db.Pool(), limits, conversationID)
	if err != nil {
		return nil, mcp.InternalError("Service is unavailable")
	}
	workspaceID := principal.WorkspaceID
	recipients, err := s.chat.TypingRecipients(ctx, workspaceID, limits.UserID, conversationID)
	if err != nil || !allowed {
		return rawText("Resource is not available")
	}
	key := keyOf(limits, conversationID, thread)
	generation := s.runtime.nextStatus(key)
	if working {
		bot := limits.UserID
		go func() {
			end := time.Now().Add(statusMillis * time.Millisecond)
			for s.runtime.statusIs(key, generation) && time.Now().Before(end) {
				s.chat.SignalTyping(workspaceID, recipients, conversationID, thread, bot)
				time.Sleep(typingEvery)
			}
		}()
		return mcp.Structured(map[string]any{"state": "working", "expires_in_seconds": statusMillis / 1000})
	}
	return mcp.Structured(map[string]any{"state": "idle", "expires_in_seconds": 0})
}

// typingEvery: the web app forgets a typing signal after 10 s (liveStore.ts), so it is sent again sooner.
const typingEvery = 8 * time.Second

// isChatRefusal: a ChatError other than Unavailable (a refusal, not a server fault).
func isChatRefusal(err error) bool {
	var (
		forbidden *chat.ForbiddenError
		conflict  *chat.ConflictError
		invalid   *chat.InvalidError
		tooLong   *chat.TooLongError
		blocks    *chat.BlocksError
	)
	return errors.Is(err, chat.ErrNotFound) || errors.Is(err, chat.ErrEmojiNameTaken) ||
		errors.Is(err, chat.ErrEmojiLimit) || errors.Is(err, chat.ErrStickerNameTaken) ||
		errors.Is(err, chat.ErrStickerLimit) || errors.As(err, &forbidden) || errors.As(err, &conflict) ||
		errors.As(err, &invalid) || errors.As(err, &tooLong) || errors.As(err, &blocks)
}
