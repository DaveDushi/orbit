package scheduled

// /api/v1/workspaces/{workspace_id}/routines, /scheduled-messages and /scripts for the web app and the agent
// The agent creates through /agent-tools/scheduled, in a run of its driver: a reminder at
// once, a routine or a message posted as the driver only after the driver's "yes" in the thread to exactly that
// action. The sidecar reports the end of a routine run on /api/internal/agent/routine-runs/{run_id}. Like the
// agent's other routes, they are not in the OpenAPI contract.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/session"
)

// Routes are the routes of routines, scheduled messages and scripts.
type Routes struct {
	store  *Store
	runner *Runner
	agent  *agent.Service
	auth   *session.Authenticator
}

// Register adds the routes.
func Register(r *httpx.Router, auth *session.Authenticator, store *Store, runner *Runner, agentService *agent.Service) {
	h := &Routes{store: store, runner: runner, agent: agentService, auth: auth}
	// An agent's message to another Orbit agent is a handover (agent/direct_messages.go).
	agentService.SetHandOver(store.HandOverMessage)
	base := "/api/v1/workspaces/{workspace_id}"
	r.HandleUndocumented("GET "+base+"/routines", h.listRoutines)
	r.HandleUndocumented("POST "+base+"/routines", h.createRoutine)
	r.HandleUndocumented("PATCH "+base+"/routines/{routine_id}", h.updateRoutine)
	r.HandleUndocumented("DELETE "+base+"/routines/{routine_id}", h.deleteRoutine)
	r.HandleUndocumented("GET "+base+"/scheduled-messages", h.listScheduled)
	r.HandleUndocumented("POST "+base+"/scheduled-messages", h.createScheduled)
	r.HandleUndocumented("PATCH "+base+"/scheduled-messages/{scheduled_id}", h.updateScheduled)
	r.HandleUndocumented("DELETE "+base+"/scheduled-messages/{scheduled_id}", h.deleteScheduled)
	r.HandleUndocumented("POST "+base+"/routines/{routine_id}/test", h.testRoutine)
	r.HandleUndocumented("GET "+base+"/routines/{routine_id}/runs", h.listRuns)
	r.HandleUndocumented("GET "+base+"/scripts", h.listScripts)
	r.HandleUndocumented("PATCH "+base+"/scripts/{script_id}", h.updateScript)
	r.HandleUndocumented("DELETE "+base+"/scripts/{script_id}", h.deleteScript)
	r.HandleUndocumented("POST "+base+"/agent-tools/scheduled", h.agentCall)
	r.HandleUndocumented("PUT /api/internal/agent/routine-runs/{run_id}", h.finishRun)
	registerProactive(r, h)
	registerTriggers(r, h)
}

func problem(status int, code, detail string) error {
	return httpx.NewError(status, code, http.StatusText(status), detail)
}

func notFound() error { return problem(http.StatusNotFound, "not_found", "Not found.") }

// failure is a store error as an HTTP problem.
func failure(err error) error {
	var refusal *Refusal
	switch {
	case errors.Is(err, ErrNotFound):
		return notFound()
	case errors.Is(err, ErrAgentOff):
		return problem(http.StatusConflict, "agent_disabled", "The agent is not set up on this server.")
	case errors.As(err, &refusal):
		switch refusal.Kind {
		case "forbidden":
			return problem(http.StatusForbidden, "forbidden", refusal.Text)
		case "limit":
			return problem(http.StatusConflict, "limit_reached", refusal.Text)
		}
		return problem(http.StatusUnprocessableEntity, "validation_failed", refusal.Text)
	}
	var httpErr *httpx.Error
	if errors.As(err, &httpErr) {
		return err
	}
	slog.Warn("routines and scheduled messages", "error", err.Error())
	return problem(http.StatusServiceUnavailable, "unavailable", "Try again in a moment.")
}

// caller is the signed-in person and the workspace.
func (h *Routes) caller(c *httpx.Ctx) (id.ID, id.ID, error) {
	current, err := h.auth.Require(c)
	if err != nil {
		return id.ID{}, id.ID{}, err
	}
	workspaceID, err := id.Parse(c.Path("workspace_id"))
	if err != nil {
		return id.ID{}, id.ID{}, notFound()
	}
	return current.User.ID, workspaceID, nil
}

func pathID(c *httpx.Ctx, name string) (id.ID, error) {
	parsed, err := id.Parse(c.Path(name))
	if err != nil {
		return id.ID{}, notFound()
	}
	return parsed, nil
}

func now() int64 { return time.Now().UnixMilli() }

func (h *Routes) listRoutines(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	routines, err := h.store.ListRoutines(c.Context(), workspaceID, userID)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"routines": routines})
}

// sessionAgent is the agent of an agent session (nil inside: the default agent); nil for a person's session.
func sessionAgent(ctx context.Context) **id.ID {
	scope := agentctx.Of(ctx)
	if scope == nil {
		return nil
	}
	var own *id.ID
	if scope.AgentUserID != "" {
		if parsed, err := id.Parse(scope.AgentUserID); err == nil {
			own = &parsed
		}
	}
	return &own
}

func (h *Routes) createRoutine(c *httpx.Ctx) error {
	var body NewRoutine
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	if !h.agent.Enabled() {
		return failure(ErrAgentOff)
	}
	// An agent makes routines for itself: its session decides the agent, not the body.
	routine, err := h.store.CreateRoutine(c.Context(), workspaceID, userID, body, sessionAgent(c.Context()), now())
	if err != nil {
		return failure(err)
	}
	return c.OK(routine)
}

func (h *Routes) updateRoutine(c *httpx.Ctx) error {
	var body RoutineChange
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	routineID, err := pathID(c, "routine_id")
	if err != nil {
		return err
	}
	routine, err := h.store.UpdateRoutine(c.Context(), workspaceID, userID, routineID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(routine)
}

func (h *Routes) deleteRoutine(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	routineID, err := pathID(c, "routine_id")
	if err != nil {
		return err
	}
	if err := h.store.DeleteRoutine(c.Context(), workspaceID, userID, routineID); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

func (h *Routes) testRoutine(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	routineID, err := pathID(c, "routine_id")
	if err != nil {
		return err
	}
	run, err := h.runner.TestRun(c.Context(), workspaceID, userID, routineID, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(run)
}

func (h *Routes) listRuns(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	routineID, err := pathID(c, "routine_id")
	if err != nil {
		return err
	}
	runs, err := h.store.ListRuns(c.Context(), workspaceID, userID, routineID)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"runs": runs})
}

func (h *Routes) listScripts(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	scripts, err := h.store.ListScripts(c.Context(), workspaceID, userID)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"scripts": scripts})
}

func (h *Routes) updateScript(c *httpx.Ctx) error {
	var body ScriptChange
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	scriptID, err := pathID(c, "script_id")
	if err != nil {
		return err
	}
	script, err := h.store.UpdateScript(c.Context(), workspaceID, userID, scriptID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(script)
}

func (h *Routes) deleteScript(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	scriptID, err := pathID(c, "script_id")
	if err != nil {
		return err
	}
	if err := h.store.DeleteScript(c.Context(), workspaceID, userID, scriptID); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

// finishRun: the sidecar reports the end of a routine run.
func (h *Routes) finishRun(c *httpx.Ctx) error {
	var body RunReport
	if !agent.DecodeAxumLoose(c, &body) {
		return nil
	}
	if err := h.agent.SidecarOnly(c); err != nil {
		return err
	}
	runID, err := pathID(c, "run_id")
	if err != nil {
		return err
	}
	finished, err := FinishRun(c.Context(), h.store.db, runID, body, now())
	if err != nil {
		return failure(err)
	}
	if finished && body.Quiet && body.Status == "done" {
		h.runner.QuietRun(c.Context(), runID)
	}
	return c.NoContent()
}

func (h *Routes) listScheduled(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	scheduled, err := h.store.ListScheduled(c.Context(), workspaceID, userID)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"scheduled": scheduled})
}

func (h *Routes) createScheduled(c *httpx.Ctx) error {
	var body NewScheduled
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	// A reminder comes from the agent.
	if body.Kind == "reminder" && !h.agent.Enabled() {
		return failure(ErrAgentOff)
	}
	record, err := h.store.CreateScheduled(c.Context(), workspaceID, userID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

func (h *Routes) updateScheduled(c *httpx.Ctx) error {
	var body ScheduledChange
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	scheduledID, err := pathID(c, "scheduled_id")
	if err != nil {
		return err
	}
	record, err := h.store.UpdateScheduled(c.Context(), workspaceID, userID, scheduledID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

func (h *Routes) deleteScheduled(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	scheduledID, err := pathID(c, "scheduled_id")
	if err != nil {
		return err
	}
	if err := h.store.DeleteScheduled(c.Context(), workspaceID, userID, scheduledID); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

// ---------------------------------------------------------------------------------------------
// The agent

func refused(c *httpx.Ctx, detail string) error {
	return c.OK(map[string]any{"status": "refused", "detail": detail})
}

// refusal is a store error as the agent reads it; only a database error is an HTTP error.
func refusal(c *httpx.Ctx, err error) error {
	var refusal *Refusal
	switch {
	case errors.Is(err, ErrNotFound):
		return refused(c, "Not found.")
	case errors.Is(err, ErrAgentOff):
		return refused(c, "The agent is not set up on this server.")
	case errors.As(err, &refusal):
		return refused(c, refusal.Text)
	}
	return failure(err)
}

func created(c *httpx.Ctx, label string, record any) error {
	return c.OK(map[string]any{"status": "ok", "label": label, "result": record})
}

// args decodes the agent's arguments into dst: no unknown field, and every key of required present.
func args(raw map[string]any, dst any, required ...string) bool {
	for _, key := range required {
		if value, ok := raw[key]; !ok || value == nil {
			return false
		}
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst) == nil
}

// approvalQuestion is nil when the driver approved exactly input for tool in this thread (the approval is now
// used); else the question to ask them.
func (h *Routes) approvalQuestion(c *httpx.Ctx, workspaceID, userID id.ID, conversation string, root *string, tool,
	action string, input any) (map[string]any, error) {
	data, err := jsonx.Marshal(input)
	if err != nil {
		return nil, err
	}
	var value any
	if err := jsonx.Decode(data, &value); err != nil {
		return nil, err
	}
	// A script's approval lets it write later without asking, and deleting a routine deletes: both always ask. The
	// other tools make or change routines and messages inside Orbit.
	label, risky := tool, ""
	deletes := false
	object, _ := value.(map[string]any)
	if object != nil {
		deletes = object["delete"] == true
	}
	switch {
	case strings.HasSuffix(tool, "_routine_trigger"):
		label, risky = triggerRisk(tool, object)
	case tool == "approve_routine_script" || tool == "set_routine_script":
		label, risky = "Routine scripts", agent.RiskScript
	case tool == "update_routine" && deletes:
		label, risky = "Delete routines", agent.RiskDeletes
	case tool == "update_routine":
		label = "Change, pause and resume routines"
	case tool == "send_later":
		label = "Send messages later"
	case tool == "schedule_routine":
		label = "Make routines"
	}
	policy := agent.OrbitPolicy(workspaceID, tool, label, risky)
	approval, err := agent.Approve(c.Context(), h.store.db, agent.ApprovesScheduled(workspaceID.String()), userID,
		conversation, root, tool, agent.Hash(agent.Canonical(value)), policy)
	if err != nil {
		return nil, failure(err)
	}
	if approval.Granted {
		return nil, nil
	}
	return policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID, "action": action,
		"expires_at": approval.ExpiresAt}), nil
}

type agentCallBody struct {
	Tool           string          `json:"tool"`
	Arguments      json.RawMessage `json:"arguments" default:""`
	ConversationID string          `json:"conversation_id"`
	RootMessageID  *string         `json:"root_message_id"`
}

func (h *Routes) agentCall(c *httpx.Ctx) error {
	var body agentCallBody
	if !agent.DecodeAxum(c, &body) {
		return nil
	}
	driver, err := h.agent.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	// A custom agent runs only the scheduling tools it has.
	if scope != nil && scope.Tools != nil && !contains(scope.Tools, body.Tool) {
		return refused(c, "This agent's tools do not include this.")
	}
	if err := agent.RequireRunning(ctx, h.store.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID); err != nil {
		return err
	}
	raw := map[string]any{}
	if len(body.Arguments) > 0 {
		if jsonx.Decode(body.Arguments, &raw) != nil || raw == nil {
			return agent.RejectShape(c, "arguments: invalid type: expected a map")
		}
	}
	workspaceID, userID, at := driver.WorkspaceID, driver.UserID, now()
	// The routine run whose saved script failed: its agent may save a fixed version and run it, also in a dry run.
	if body.Tool == "repair_routine_script" {
		var input struct {
			Code string `json:"code"`
		}
		if !args(raw, &input, "code") {
			return refused(c, "Give code only.")
		}
		repaired, err := h.store.RepairRunScript(ctx, workspaceID, userID, body.ConversationID, body.RootMessageID,
			input.Code, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "script repaired", repaired)
	}
	if body.Tool == "list_routine_triggers" {
		_, err := h.triggerCall(c, workspaceID, userID, body.Tool, raw, nil, at)
		return err
	}
	// A test run makes nothing here: no routine, message, reminder, script, trigger or other test run.
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": body.Tool + " " + agent.Canonical(raw)})
	}
	ask := func(tool, action string, input any) (bool, error) {
		question, err := h.approvalQuestion(c, workspaceID, userID, body.ConversationID, body.RootMessageID, tool, action, input)
		if err != nil {
			return true, err
		}
		if question != nil {
			return true, c.OK(question)
		}
		return false, nil
	}
	if handled, err := h.proactiveCall(c, driver, body.Tool, raw, body, at); handled {
		return err
	}
	if handled, err := h.triggerCall(c, workspaceID, userID, body.Tool, raw, ask, at); handled {
		return err
	}
	switch body.Tool {
	case "save_script":
		var input SaveScript
		if !args(raw, &input, "name", "code") {
			return refused(c, "Give name, code and description only.")
		}
		record, err := h.store.SaveScriptAs(ctx, workspaceID, userID, input, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "script saved", record)
	case "test_routine":
		var input struct {
			RoutineID id.ID `json:"routine_id"`
		}
		if !args(raw, &input, "routine_id") {
			return refused(c, "Give routine_id only.")
		}
		run, err := h.runner.TestRun(ctx, workspaceID, userID, input.RoutineID, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "test run started", run)
	case "approve_routine_script":
		var input struct {
			RoutineID id.ID `json:"routine_id"`
		}
		if !args(raw, &input, "routine_id") {
			return refused(c, "Give routine_id only.")
		}
		preview, err := h.store.PreviewScriptApproval(ctx, workspaceID, userID, input.RoutineID)
		if err != nil {
			return refusal(c, err)
		}
		if asked, err := ask("approve_routine_script", preview.Action, map[string]any{"routine_id": input.RoutineID,
			"script_hash": preview.Input}); asked {
			return err
		}
		record, err := h.store.UpdateRoutine(ctx, workspaceID, userID, input.RoutineID,
			RoutineChange{ApproveScriptHash: &preview.Input}, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "script approved", record)
	case "set_routine_script":
		var input struct {
			RoutineID id.ID  `json:"routine_id"`
			ScriptID  *id.ID `json:"script_id"`
		}
		if !args(raw, &input, "routine_id") {
			return refused(c, "Give routine_id and script_id only.")
		}
		preview, err := h.store.PreviewRoutineScript(ctx, workspaceID, userID, input.RoutineID, input.ScriptID)
		if err != nil {
			return refusal(c, err)
		}
		if asked, err := ask("set_routine_script", preview.Action, map[string]any{"routine_id": input.RoutineID,
			"change": preview.Input}); asked {
			return err
		}
		record, err := h.store.UpdateRoutine(ctx, workspaceID, userID, input.RoutineID, preview.Input, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "routine script changed", record)
	case "update_routine":
		var input struct {
			RoutineID      id.ID   `json:"routine_id"`
			Name           *string `json:"name"`
			Prompt         *string `json:"prompt"`
			Schedule       *string `json:"schedule"`
			TimeZone       *string `json:"time_zone"`
			ConversationID *id.ID  `json:"conversation_id"`
			Status         *string `json:"status"`
			Delete         bool    `json:"delete"`
		}
		if !args(raw, &input, "routine_id") {
			return refused(c, "Give routine_id, and name, prompt, schedule, time_zone, conversation_id, status or delete.")
		}
		edits := input.Name != nil || input.Prompt != nil || input.Schedule != nil || input.TimeZone != nil ||
			input.ConversationID != nil || input.Status != nil
		if input.Delete && edits {
			return refused(c, "Delete the routine, or change it: not both.")
		}
		change := RoutineChange{Name: input.Name, Prompt: input.Prompt, Schedule: input.Schedule, TimeZone: input.TimeZone,
			ConversationID: input.ConversationID, Status: input.Status}
		preview, err := h.store.PreviewRoutineChange(ctx, workspaceID, userID, input.RoutineID, change, input.Delete, at)
		if err != nil {
			return refusal(c, err)
		}
		if asked, err := ask("update_routine", preview.Action, map[string]any{"routine_id": input.RoutineID,
			"change": preview.Input, "delete": input.Delete}); asked {
			return err
		}
		if input.Delete {
			if err := h.store.DeleteRoutine(ctx, workspaceID, userID, input.RoutineID); err != nil {
				return refusal(c, err)
			}
			return created(c, "routine deleted", map[string]any{"id": input.RoutineID, "deleted": true})
		}
		record, err := h.store.UpdateRoutine(ctx, workspaceID, userID, input.RoutineID, preview.Input, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "routine changed", record)
	case "remind_me":
		var input struct {
			Body     string  `json:"body"`
			SendAt   string  `json:"send_at"`
			TimeZone *string `json:"time_zone"`
		}
		if !args(raw, &input, "body", "send_at") {
			return refused(c, "Give body, send_at and time_zone only.")
		}
		record, err := h.store.CreateScheduled(ctx, workspaceID, userID, NewScheduled{Kind: "reminder", Body: input.Body,
			SendAt: input.SendAt, TimeZone: input.TimeZone}, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "reminder scheduled", record)
	case "send_later":
		var input struct {
			ConversationID id.ID   `json:"conversation_id"`
			Body           string  `json:"body"`
			SendAt         string  `json:"send_at"`
			TimeZone       *string `json:"time_zone"`
		}
		if !args(raw, &input, "conversation_id", "body", "send_at") {
			return refused(c, "Give conversation_id, body, send_at and time_zone only.")
		}
		preview, err := h.store.PreviewMessage(ctx, workspaceID, userID, NewScheduled{Kind: "message",
			ConversationID: &input.ConversationID, Body: input.Body, SendAt: input.SendAt, TimeZone: input.TimeZone}, at)
		if err != nil {
			return refusal(c, err)
		}
		if asked, err := ask("send_later", preview.Action, preview.Input); asked {
			return err
		}
		record, err := h.store.CreateScheduled(ctx, workspaceID, userID, preview.Input, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "message scheduled", record)
	case "schedule_routine":
		var input NewRoutine
		if !args(raw, &input, "name", "prompt", "schedule") {
			return refused(c, "Give name, prompt, schedule, time_zone, conversation_id and script_id only.")
		}
		// The routine is the session's agent's: the default agent or this custom agent.
		own := driver.Agent
		preview, err := h.store.PreviewRoutine(ctx, workspaceID, userID, input, own, at)
		if err != nil {
			return refusal(c, err)
		}
		if asked, err := ask("schedule_routine", preview.Action, preview.Input); asked {
			return err
		}
		record, err := h.store.CreateRoutine(ctx, workspaceID, userID, preview.Input, &own, at)
		if err != nil {
			return refusal(c, err)
		}
		return created(c, "routine created", record)
	}
	return refused(c, "Unknown tool.")
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
