package agent

// The agent's routes: the person's ChatGPT connection and the sidecar's internal API.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// Register adds the agent's routes. All are outside the OpenAPI contract.
func Register(r *httpx.Router, s *Service) {
	r.HandleUndocumented("GET /api/v1/agent", s.agentStatus)
	r.HandleUndocumented("DELETE /api/v1/agent/chatgpt", s.disconnectChatGPT)
	r.HandleUndocumented("POST /api/v1/agent/chatgpt/login", s.startChatGPTLogin)
	r.HandleUndocumented("GET /api/internal/agent/inputs", s.listInputs)
	r.HandleUndocumented("POST /api/internal/agent/inputs/{message_id}/ack", s.acknowledgeInput)
	r.HandleUndocumented("PUT /api/internal/agent/threads/{thread_key}", s.updateThread)
	r.HandleUndocumented("PUT /api/internal/agent/inputs/{message_id}/reply-check", s.recordReplyCheck)
	r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agent-thread-follows/{root_message_id}", s.threadFollowers)
	r.HandleUndocumented("DELETE /api/v1/workspaces/{workspace_id}/agent-thread-follows/{root_message_id}", s.stopThreadFollows)
	r.HandleUndocumented("POST /api/internal/agent/messages", s.postMessage)
	r.HandleUndocumented("POST /api/internal/agent/files", s.uploadFile)
	r.HandleUndocumented("PATCH /api/internal/agent/messages/{message_id}", s.editMessage)
	r.HandleUndocumented("POST /api/internal/agent/sessions", s.issueSession)
	r.HandleUndocumented("PUT /api/internal/agent/task-runs/{run_id}/comment", s.writeTaskCommentRoute)
	r.HandleUndocumented("POST /api/internal/agent/task-runs/{run_id}/stopped", s.taskRunStopped)
	r.HandleUndocumented("GET /api/internal/agent/workspaces/{workspace_id}/people", s.listPeople)
	r.HandleUndocumented("GET /api/internal/agent/credentials/{user_id}", s.readCredentialRoute)
	r.HandleUndocumented("PUT /api/internal/agent/credentials/{user_id}", s.writeCredentialRoute)
	r.HandleUndocumented("DELETE /api/internal/agent/credentials/{user_id}", s.deleteCredentialRoute)
	r.HandleUndocumented("POST /api/internal/agent/credentials/{user_id}/invalid", s.invalidateCredential)
	r.HandleUndocumented("POST /api/internal/agent/sandbox/stops/{stop_id}/done", s.stopDone)
	r.HandleUndocumented("GET /api/v1/admin/agent/model", s.readModel)
	r.HandleUndocumented("PUT /api/v1/admin/agent/model", s.saveModel)
	r.HandleUndocumented("PUT /api/v1/admin/agent/heartbeat-model", s.saveHeartbeatModel)
	r.HandleUndocumented("GET /api/v1/workspaces/{workspace_id}/agent", s.readTeam)
	r.HandleUndocumented("PUT /api/v1/workspaces/{workspace_id}/agent", s.saveTeam)
	for _, extra := range extraRoutes {
		extra(r, s)
	}
}

// extraRoutes is the routes of the other files of the package (each appends its registration in an init()).
var extraRoutes []func(r *httpx.Router, s *Service)

// ---------------------------------------------------------------------------------------------
// The person's routes.

func (s *Service) agentStatus(c *httpx.Ctx) error {
	session, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	if s.config == nil {
		return c.OK(map[string]any{"enabled": false})
	}
	ctx := c.Context()
	botUserID, err := BotUserID(ctx, s.db.Pool())
	if err != nil {
		return unavailable(err)
	}
	name, err := botName(ctx, s.db.Pool())
	if err != nil {
		return unavailable(err)
	}
	chatgpt, err := credentialStatus(ctx, s.db.Pool(), session.User.ID)
	if err != nil {
		return unavailable(err)
	}
	login := s.callSidecar(ctx, http.MethodGet, "/login/"+session.User.ID.String(), 10*time.Second)
	var loginValue any
	if login != nil {
		loginValue = login["login"]
	}
	return c.OK(struct {
		Enabled    bool             `json:"enabled"`
		Online     bool             `json:"online"`
		CanConnect bool             `json:"can_connect"`
		BotUserID  *id.ID           `json:"bot_user_id"`
		Name       string           `json:"name"`
		ChatGPT    ConnectionStatus `json:"chatgpt"`
		Login      any              `json:"login"`
	}{true, login != nil, s.appKey != nil, botUserID, name, chatgpt, loginValue})
}

func (s *Service) startChatGPTLogin(c *httpx.Ctx) error {
	session, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	if s.config == nil {
		return agentOff()
	}
	if s.appKey == nil {
		return apiError(http.StatusConflict, "agent_no_app_key",
			"The server has no app key, so it cannot store a ChatGPT sign-in.")
	}
	started := s.callSidecar(c.Context(), http.MethodPost, "/login/"+session.User.ID.String(), 10*time.Second)
	if started == nil {
		return apiError(http.StatusBadGateway, "agent_offline", "The agent service is offline.")
	}
	return c.OK(map[string]any{"login": started["login"]})
}

func (s *Service) disconnectChatGPT(c *httpx.Ctx) error {
	session, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	if s.config != nil {
		s.callSidecar(c.Context(), http.MethodDelete, "/login/"+session.User.ID.String(), 10*time.Second)
	}
	if err := deleteCredential(c.Context(), s.db.Pool(), session.User.ID); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

// ---------------------------------------------------------------------------------------------
// The sidecar's routes.

type inputsQuery struct {
	// Seconds to wait for an input when none is queued (0–25).
	Wait uint64 `json:"wait" default:""`
}

// listInputs is the queued inputs, oldest first, the bot's current name, the model and thinking level of new runs,
// the task runs to stop, the sandbox stops and the runs people stopped. Waits up to `wait` seconds for an input or a stop. Also puts the bot
// into workspaces made since the last call, and starts queued task runs.
func (s *Service) listInputs(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	// Other parameters are ignored; a wait that is not a number is refused.
	var query inputsQuery
	if raw, ok := httpx.ParseQuery(c.R.URL.RawQuery)["wait"]; ok {
		wait, err := strconv.ParseUint(raw[len(raw)-1], 10, 64)
		if err != nil {
			return httpx.NewError(http.StatusBadRequest, "invalid_query", "Invalid query", "The query is not valid.")
		}
		query.Wait = wait
	}
	ctx := c.Context()
	bot, err := EnsureBot(ctx, s.db)
	if err != nil {
		return unavailable(err)
	}
	if _, err := JoinWorkspaces(ctx, s.db, bot); err != nil {
		slog.Warn("agent bot workspaces", "error", err.Error())
	}
	s.closeExpiredRelays(ctx)
	deadline := time.Now().Add(time.Duration(min(query.Wait, 25)) * time.Second)
	for {
		// Never fatal: a busy database starts them on the next poll.
		if _, err := s.startQueuedRuns(ctx, nil); err != nil {
			slog.Warn("agent task runs", "error", err.Error())
		}
		if _, err := s.startQueuedPageRuns(ctx); err != nil {
			slog.Warn("agent doc comment runs", "error", err.Error())
		}
		stops, err := stoppingRuns(ctx, s.db)
		if err != nil {
			return unavailable(err)
		}
		sandboxStops, err := pendingSandboxStops(ctx, s.db.Pool())
		if err != nil {
			return unavailable(err)
		}
		runStops, err := pendingRunStops(ctx, s.db.Pool())
		if err != nil {
			return unavailable(err)
		}
		all, err := pendingInputs(ctx, s.db, 50)
		if err != nil {
			return unavailable(err)
		}
		pending := []PendingInput{}
		for _, input := range all {
			switch {
			case input.refused != nil && *input.refused == refusedRelay:
				s.relayReply(ctx, input)
			case input.refused != nil:
				s.refuse(ctx, input)
			default:
				pending = append(pending, input)
			}
		}
		if len(pending) > 0 || len(stops) > 0 || len(sandboxStops) > 0 || len(runStops) > 0 ||
			!time.Now().Before(deadline) {
			name, err := botName(ctx, s.db.Pool())
			if err != nil {
				return unavailable(err)
			}
			model, thinking, err := modelChoice(ctx, s.db.Pool())
			if err != nil {
				return unavailable(err)
			}
			checkModel, err := heartbeatModel(ctx, s.db.Pool())
			if err != nil {
				return unavailable(err)
			}
			return c.OK(struct {
				BotUserID id.ID   `json:"bot_user_id"`
				BotName   string  `json:"bot_name"`
				Model     *string `json:"model"`
				Thinking  *string `json:"thinking"`
				// HeartbeatModel is the ChatGPT model of the heartbeat check; nil: the cheapest one.
				HeartbeatModel *string        `json:"heartbeat_model"`
				Inputs         []PendingInput `json:"inputs"`
				Stops          []TaskRunStop  `json:"stops"`
				SandboxStops   []SandboxStop  `json:"sandbox_stops"`
				// RunStops: runs a person stopped (run_stops.go).
				RunStops     []RunStop `json:"run_stops"`
				AgentSandbox bool      `json:"agent_sandbox"`
			}{bot, name, model, thinking, checkModel, pending, stops, sandboxStops, runStops, s.sandbox})
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// refuse answers a mention of a custom agent where it may not be used: in the author's DM with the agent.
func (s *Service) refuse(ctx context.Context, input PendingInput) {
	messageID, errMessage := id.Parse(input.MessageID)
	workspaceID, err1 := id.Parse(input.WorkspaceID)
	author, err2 := id.Parse(input.AuthorID)
	if errMessage != nil {
		return
	}
	if input.Agent == nil || errors.Join(err1, err2) != nil {
		_, _ = acknowledge(ctx, s.db.Pool(), messageID)
		return
	}
	agent, err := id.Parse(input.Agent.UserID)
	if err != nil {
		_, _ = acknowledge(ctx, s.db.Pool(), messageID)
		return
	}
	s.RefuseMention(ctx, workspaceID, author, messageID, agent, input.ConversationName)
}

// RefuseMention answers one mention of an agent where it may not be used (also an external agent's own poll).
func (s *Service) RefuseMention(ctx context.Context, workspaceID, author, messageID, agent id.ID, conversationName string) {
	err := func() error {
		live, err := liveAgent(ctx, s.db.Pool(), workspaceID, agent)
		if err != nil || live == nil {
			return err
		}
		channels, err := channelNames(ctx, s.db.Pool(), live)
		if err != nil {
			return err
		}
		dms := true
		if allowed, err := externalDmsAllowed(ctx, s.db.Pool(), agent); err != nil {
			return err
		} else if allowed != nil {
			dms = *allowed
		}
		dm, err := s.chat.OpenDm(ctx, workspaceID, agent, []id.ID{author})
		if err != nil {
			if chat.IsUnavailable(err) {
				return err
			}
			slog.Warn("agent refusal DM", "error", err.Error())
			return nil
		}
		_, err = s.chat.Send(ctx, workspaceID, agent, chat.SendInput{ConversationID: dm,
			Body: refusalText(conversationName, channels, dms), Nonce: "agent:" + messageID.String()}, true)
		if err != nil {
			if chat.IsUnavailable(err) {
				return err
			}
			slog.Warn("agent refusal", "error", err.Error())
		}
		return nil
	}()
	// A busy database tries again on the next poll; anything else is answered once.
	if err != nil {
		slog.Warn("agent refusal", "error", err.Error())
		return
	}
	_, _ = acknowledge(ctx, s.db.Pool(), messageID)
}

// refusalText is the refusal DM for a mention in conversationName: where the agent works, from its card.
func refusalText(conversationName string, channels []string, dms bool) string {
	names := make([]string, len(channels))
	for i, name := range channels {
		names[i] = "#" + name
	}
	list := strings.Join(names, ", ")
	var works string
	switch {
	case list == "" && dms:
		works = "I work only in direct messages"
	case list == "":
		works = "I do not work in any channel yet"
	case dms:
		works = "I work only in " + list + " and in direct messages"
	default:
		works = "I work only in " + list
	}
	ask := "Ask"
	if dms {
		ask = "Ask me here, or ask"
	}
	return "I can't help in #" + conversationName + ": " + works + ". " + ask +
		" an owner or admin to add that channel in Settings → Agentic → Agents."
}

// poster is the bot user that posts for the sidecar: a live custom agent of the workspace, or the default agent.
func (s *Service) poster(ctx context.Context, workspaceID id.ID, agent *id.ID) (id.ID, error) {
	if agent == nil {
		return EnsureBot(ctx, s.db)
	}
	live, err := liveAgent(ctx, s.db.Pool(), workspaceID, *agent)
	if err != nil {
		return id.ID{}, err
	}
	if live == nil {
		return id.ID{}, errors.New("the agent was deleted")
	}
	return live.UserID, nil
}

func (s *Service) acknowledgeInput(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	messageID, err := pathID(c, "message_id")
	if err != nil {
		return err
	}
	acked, err := acknowledge(c.Context(), s.db.Pool(), messageID)
	if err != nil {
		return unavailable(err)
	}
	if acked {
		s.seenByAgent(c.Context(), messageID)
	}
	return c.NoContent()
}

// seenByAgent (fork): the sidecar took the input for a run or a steer, so in a DM the message shows as seen by the
// agent (read receipts). The default agent's inputs have no agent_user_id: its bot user is the one.
func (s *Service) seenByAgent(ctx context.Context, messageID id.ID) {
	if s.chat == nil {
		return
	}
	var agentUserID *id.ID
	err := s.db.Pool().QueryRowContext(ctx, "SELECT agent_user_id FROM agent_inputs WHERE message_id = $1",
		messageID).Scan(&agentUserID)
	if err == nil && agentUserID == nil {
		agentUserID, err = BotUserID(ctx, s.db.Pool())
	}
	if err == nil && agentUserID != nil {
		err = s.chat.Store().SeenByAgent(ctx, *agentUserID, messageID)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn("agent seen receipt", "error", err.Error())
	}
}

func (s *Service) updateThread(c *httpx.Ctx) error {
	var update ThreadUpdate
	if err := c.DecodeJSON(&update); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	threadKey, err := pathID(c, "thread_key")
	if err != nil {
		return err
	}
	if update.Status != threadIdle && update.Status != threadRunning && update.Status != threadWaiting {
		return httpx.Validation("status")
	}
	if err := updateThread(c.Context(), s.db, threadKey, update); err != nil {
		slog.Warn("agent thread update", "error", err.Error())
		return unavailable(nil)
	}
	return c.NoContent()
}

type taskCommentBody struct {
	Body string `json:"body"`
}

func (s *Service) writeTaskCommentRoute(c *httpx.Ctx) error {
	var body taskCommentBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	runID, err := pathID(c, "run_id")
	if err != nil {
		return err
	}
	commentID, err := s.writeTaskComment(c.Context(), runID, body.Body)
	switch {
	case err == nil:
		return c.OK(map[string]any{"comment_id": commentID})
	case errors.Is(err, errRunNotFound), isTaskNotFound(err):
		return apiError(http.StatusNotFound, "not_found", "The task or the run is gone.")
	case errors.Is(err, errRunNotStarted), isTaskRefusal(err):
		slog.Warn("agent task comment refused", "error", err.Error())
		return apiError(http.StatusUnprocessableEntity, "agent_comment_failed", "The agent's comment could not be written.")
	}
	slog.Warn("agent task comment", "error", err.Error())
	return unavailable(nil)
}

func (s *Service) taskRunStopped(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	runID, err := pathID(c, "run_id")
	if err != nil {
		return err
	}
	if err := runStopped(c.Context(), s.db, runID); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

type postMessageBody struct {
	WorkspaceID    id.ID   `json:"workspace_id"`
	ConversationID id.ID   `json:"conversation_id"`
	RootMessageID  *id.ID  `json:"root_message_id"`
	Body           string  `json:"body"`
	Nonce          string  `json:"nonce"`
	AgentUserID    *id.ID  `json:"agent_user_id"`
	Silent         bool    `json:"silent" default:""`
	FileIDs        []id.ID `json:"file_ids" default:""`
	// Blocks: the run's activity (and card), as an edit's (ParseAgentBlocks); a wake-up posts its answer at once.
	Blocks json.RawMessage `json:"blocks" default:""`
}

// postMessage sends a message as the bot. It runs on a context the client's disconnect does not cancel.
func (s *Service) postMessage(c *httpx.Ctx) error {
	var body postMessageBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	blocks, err := agentBlocks(body.Blocks)
	if err != nil {
		return err
	}
	ctx := context.WithoutCancel(c.Context())
	message, err := func() (*chat.MessageRecord, error) {
		bot, err := s.poster(ctx, body.WorkspaceID, body.AgentUserID)
		if err != nil {
			return nil, err
		}
		input := chat.SendInput{ConversationID: body.ConversationID, ThreadRootID: body.RootMessageID, Body: body.Body,
			FileIDs: body.FileIDs, Nonce: body.Nonce}
		if len(blocks) > 0 {
			input.Blocks = &blocks
		}
		return s.chat.Send(ctx, body.WorkspaceID, bot, input, !body.Silent)
	}()
	if err != nil {
		slog.Warn("agent message", "error", err.Error())
		return apiError(http.StatusUnprocessableEntity, "agent_message_failed", "The agent's message could not be sent.")
	}
	return c.OK(map[string]any{"id": message.ID})
}

type uploadFileQuery struct {
	WorkspaceID id.ID  `json:"workspace_id"`
	AgentUserID *id.ID `json:"agent_user_id"`
}

// uploadFile stages one file (multipart field `file`) as the agent's own chat upload, for file_ids of its next
// message: a result from its sandbox. The same checks and limits as a person's chat upload.
func (s *Service) uploadFile(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	var query uploadFileQuery
	if err := c.DecodeQuery(&query); err != nil {
		return apiError(http.StatusUnprocessableEntity, "validation_failed", "workspace_id is required.")
	}
	refused := apiError(http.StatusUnprocessableEntity, "agent_file_refused",
		"The file could not be staged for the agent's message.")
	bot, err := s.poster(c.Context(), query.WorkspaceID, query.AgentUserID)
	if err != nil {
		return refused
	}
	fileID, err := s.chat.UploadAgentFile(c.Context(), c.R, query.WorkspaceID, bot)
	switch {
	case errors.Is(err, chat.ErrAgentFileTooLarge):
		return apiError(http.StatusRequestEntityTooLarge, "upload_too_large", "The file is larger than chat uploads may be.")
	case err != nil:
		return refused
	}
	return c.Created(map[string]any{"id": fileID})
}

type editMessageBody struct {
	WorkspaceID id.ID           `json:"workspace_id"`
	Body        string          `json:"body"`
	Blocks      json.RawMessage `json:"blocks" default:""`
	AgentUserID *id.ID          `json:"agent_user_id"`
	Notify      bool            `json:"notify" default:""`
}

// agentBlocks are the blocks the sidecar sends with a message: its card and the run's activity (nil: none).
func agentBlocks(raw json.RawMessage) ([]chat.MessageBlock, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value any
	if err := jsonx.Decode(raw, &value); err != nil {
		return nil, httpx.Validation("blocks")
	}
	blocks, err := chat.ParseAgentBlocks(value)
	if err != nil {
		slog.Warn("agent card refused", "detail", err.Error())
		return nil, apiError(http.StatusUnprocessableEntity, "agent_card_invalid", "The agent's card is not valid.")
	}
	return blocks, nil
}

func (s *Service) editMessage(c *httpx.Ctx) error {
	var body editMessageBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	messageID, err := pathID(c, "message_id")
	if err != nil {
		return err
	}
	blocks, err := agentBlocks(body.Blocks)
	if err != nil {
		return err
	}
	ctx := context.WithoutCancel(c.Context())
	err = func() error {
		bot, err := s.poster(ctx, body.WorkspaceID, body.AgentUserID)
		if err != nil {
			return err
		}
		return s.chat.EditAgentMessage(ctx, body.WorkspaceID, bot, messageID, body.Body, blocks, body.Notify)
	}()
	if err != nil {
		slog.Warn("agent message edit", "error", err.Error())
		return apiError(http.StatusUnprocessableEntity, "agent_message_failed", "The agent's message could not be changed.")
	}
	return c.NoContent()
}

// listPeople is the workspace's members (id, name and time zone).
func (s *Service) listPeople(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return err
	}
	rows, err := s.db.Pool().QueryContext(c.Context(), "SELECT users.id, users.display_name, users.timezone FROM memberships "+
		"JOIN users ON users.id = memberships.user_id WHERE memberships.workspace_id = $1 AND users.suspended_at IS NULL "+
		"ORDER BY users.display_name", workspaceID)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	type person struct {
		ID       string  `json:"id"`
		Name     string  `json:"name"`
		Timezone *string `json:"timezone"`
	}
	people := []person{}
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.ID, &p.Name, &p.Timezone); err != nil {
			return unavailable(err)
		}
		people = append(people, p)
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{"people": people})
}

type sessionBody struct {
	UserID      id.ID  `json:"user_id"`
	WorkspaceID id.ID  `json:"workspace_id"`
	AgentUserID *id.ID `json:"agent_user_id"`
	ThreadKey   *id.ID `json:"thread_key"`
}

func (s *Service) issueSession(c *httpx.Ctx) error {
	var body sessionBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	issued, err := issueSession(c.Context(), s.db, body.UserID, body.WorkspaceID, body.AgentUserID, body.ThreadKey)
	switch {
	case err == nil:
		return c.OK(issued)
	case errors.Is(err, errNotMember), errors.Is(err, errNoRun):
		return apiError(http.StatusForbidden, "agent_session_refused", "The person cannot act in this workspace now.")
	}
	slog.Warn("agent session", "error", err.Error())
	return unavailable(nil)
}

func (s *Service) requireAppKey() (*[32]byte, error) {
	if s.appKey == nil {
		return nil, apiError(http.StatusConflict, "agent_no_app_key", "The server has no app key.")
	}
	return s.appKey, nil
}

func (s *Service) readCredentialRoute(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	userID, err := pathID(c, "user_id")
	if err != nil {
		return err
	}
	key, err := s.requireAppKey()
	if err != nil {
		return err
	}
	credential, err := readCredential(c.Context(), s.db.Pool(), key, userID)
	switch {
	case errors.Is(err, errUnreadable):
		// Sealed under another app key: the person connects again.
		_ = markCredentialInvalid(c.Context(), s.db.Pool(), userID)
		return c.OK(map[string]any{"credential": nil})
	case err != nil:
		return unavailable(err)
	}
	if credential == nil {
		return c.OK(map[string]any{"credential": nil})
	}
	return c.OK(map[string]any{"credential": credential})
}

type credentialBody struct {
	Credential json.RawMessage `json:"credential"`
	AccountID  *string         `json:"account_id"`
}

func (s *Service) writeCredentialRoute(c *httpx.Ctx) error {
	var body credentialBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	userID, err := pathID(c, "user_id")
	if err != nil {
		return err
	}
	key, err := s.requireAppKey()
	if err != nil {
		return err
	}
	if err := writeCredential(c.Context(), s.db.Pool(), key, userID, body.Credential, body.AccountID); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

func (s *Service) deleteCredentialRoute(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	userID, err := pathID(c, "user_id")
	if err != nil {
		return err
	}
	if err := deleteCredential(c.Context(), s.db.Pool(), userID); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}

func (s *Service) invalidateCredential(c *httpx.Ctx) error {
	if err := s.sidecarOnly(c); err != nil {
		return err
	}
	userID, err := pathID(c, "user_id")
	if err != nil {
		return err
	}
	if err := markCredentialInvalid(c.Context(), s.db.Pool(), userID); err != nil {
		return unavailable(err)
	}
	return c.NoContent()
}
