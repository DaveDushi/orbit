package scheduled

// Routes of follow-ups and heartbeats (proactive.go): the person lists and cancels their follow-ups and sets their
// heartbeat per agent (Settings → Agents → Routines); the agent sets, lists, changes and cancels its own follow-ups and the
// driver's heartbeat with it through /agent-tools/scheduled, without an approval (they only wake the agent up; what
// it does then asks as usual). The sidecar reports a wake-up run's end on /api/internal/agent/wake-runs/{run_id}.

import (
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func registerProactive(r *httpx.Router, h *Routes) {
	base := "/api/v1/workspaces/{workspace_id}"
	r.HandleUndocumented("GET "+base+"/agent-followups", h.listFollowups)
	r.HandleUndocumented("DELETE "+base+"/agent-followups/{followup_id}", h.cancelFollowup)
	r.HandleUndocumented("GET "+base+"/agent-heartbeats", h.listHeartbeats)
	r.HandleUndocumented("PUT "+base+"/agent-heartbeats/{agent_user_id}", h.setHeartbeat)
	r.HandleUndocumented("PUT "+base+"/agent-heartbeat-defaults/{agent_user_id}", h.setHeartbeatDefault)
	r.HandleUndocumented("GET "+base+"/agent-work-days", h.getWorkDays)
	r.HandleUndocumented("PUT "+base+"/agent-work-days", h.setWorkDays)
	r.HandleUndocumented("GET "+base+"/agent-team-pa", h.getTeamPA)
	r.HandleUndocumented("PUT "+base+"/agent-team-pa", h.setTeamPA)
	r.HandleUndocumented("PUT /api/internal/agent/wake-runs/{run_id}", h.finishWake)
	r.HandleUndocumented("PUT /api/internal/agent/wake-runs/{run_id}/triage", h.recordTriage)
}

func (h *Routes) listFollowups(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	list, err := h.store.ListFollowups(c.Context(), workspaceID, userID, nil)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"followups": list})
}

func (h *Routes) cancelFollowup(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	followupID, err := pathID(c, "followup_id")
	if err != nil {
		return err
	}
	if _, err := h.store.UpdateFollowup(c.Context(), workspaceID, userID, followupID, nil, FollowupChange{Cancel: true},
		now()); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

func (h *Routes) listHeartbeats(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	list, err := h.store.ListHeartbeats(c.Context(), workspaceID, userID)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"heartbeats": list})
}

func (h *Routes) setHeartbeat(c *httpx.Ctx) error {
	var body HeartbeatChange
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_user_id")
	if err != nil {
		return err
	}
	record, err := h.store.SetHeartbeat(c.Context(), workspaceID, userID, agentID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

// setHeartbeatDefault: owners and admins turn an agent's default heartbeat on or off in the workspace.
func (h *Routes) setHeartbeatDefault(c *httpx.Ctx) error {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_user_id")
	if err != nil {
		return err
	}
	if err := h.store.SetHeartbeatDefault(c.Context(), workspaceID, userID, agentID, body.Enabled, now()); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

// recordTriage: the sidecar logs a beat's check.
func (h *Routes) recordTriage(c *httpx.Ctx) error {
	var body TriageReport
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
	if err := RecordTriage(c.Context(), h.store.db, runID, body); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

func (h *Routes) getWorkDays(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	record, err := h.store.GetWorkDays(c.Context(), workspaceID, userID)
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

// setWorkDays: the person's work days ({"days": [0, 1, 2, 3, 4]}); {"days": null} goes back to their time zone's.
func (h *Routes) setWorkDays(c *httpx.Ctx) error {
	var body struct {
		Days *[]int `json:"days"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	record, err := h.store.SetWorkDays(c.Context(), workspaceID, userID, body.Days, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

func (h *Routes) getTeamPA(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	record, err := h.store.GetTeamPA(c.Context(), workspaceID, userID)
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

func (h *Routes) setTeamPA(c *httpx.Ctx) error {
	var body TeamPAChange
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	record, err := h.store.SetTeamPA(c.Context(), workspaceID, userID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(record)
}

// finishWake: the sidecar reports the end of a wake-up run.
func (h *Routes) finishWake(c *httpx.Ctx) error {
	var body WakeReport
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
	if _, err := FinishWake(c.Context(), h.store.db, runID, body, now()); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

// proactiveCall runs the agent's follow-up and heartbeat tools; false when tool is not one of them.
func (h *Routes) proactiveCall(c *httpx.Ctx, driver *agent.Driver, tool string, raw map[string]any, body agentCallBody,
	at int64) (bool, error) {
	ctx := c.Context()
	workspaceID, userID := driver.WorkspaceID, driver.UserID
	switch tool {
	case "set_followup":
		var input NewFollowup
		if !args(raw, &input, "title", "note") {
			return true, refused(c, "Give title, note, at or schedule, time_zone and in_dm only.")
		}
		record, err := h.store.CreateFollowup(ctx, workspaceID, userID, driver.Agent, body.ConversationID,
			body.RootMessageID, input, at)
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "follow-up set", record)
	case "list_followups":
		own, err := agentOf(ctx, h.store.db.Pool(), driver.Agent)
		if err != nil {
			return true, refusal(c, err)
		}
		list, err := h.store.ListFollowups(ctx, workspaceID, userID, &own)
		if err != nil {
			return true, refusal(c, err)
		}
		heartbeat, err := h.ownHeartbeat(c, driver, own)
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "follow-ups", map[string]any{"followups": list, "heartbeat": heartbeat})
	case "update_followup":
		var input struct {
			FollowupID id.ID `json:"followup_id"`
			FollowupChange
		}
		if !args(raw, &input, "followup_id") {
			return true, refused(c, "Give followup_id, and title, note, at, schedule, time_zone or cancel.")
		}
		own, err := agentOf(ctx, h.store.db.Pool(), driver.Agent)
		if err != nil {
			return true, refusal(c, err)
		}
		record, err := h.store.UpdateFollowup(ctx, workspaceID, userID, input.FollowupID, &own, input.FollowupChange, at)
		if err != nil {
			return true, refusal(c, err)
		}
		label := "follow-up changed"
		if input.Cancel {
			label = "follow-up cancelled"
		}
		return true, created(c, label, record)
	case "handover":
		var input Handover
		if !args(raw, &input, "title", "note") {
			return true, refused(c, "Give to, title, note and item only.")
		}
		record, err := h.store.HandOver(ctx, workspaceID, userID, driver.Agent, body.ConversationID, body.RootMessageID,
			input, at)
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "handed over", record)
	case "set_heartbeat":
		var input HeartbeatChange
		if !args(raw, &input) {
			return true, refused(c, "Give enabled, every_hours, start_hour, end_hour, work_days and time_zone only.")
		}
		own, err := agentOf(ctx, h.store.db.Pool(), driver.Agent)
		if err != nil {
			return true, refusal(c, err)
		}
		record, err := h.store.SetHeartbeat(ctx, workspaceID, userID, own, input, at)
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "heartbeat saved", record)
	}
	return false, nil
}

// ownHeartbeat is the driver's heartbeat with this agent.
func (h *Routes) ownHeartbeat(c *httpx.Ctx, driver *agent.Driver, own id.ID) (*HeartbeatRecord, error) {
	list, err := h.store.ListHeartbeats(c.Context(), driver.WorkspaceID, driver.UserID)
	if err != nil {
		return nil, err
	}
	for _, record := range list {
		if record.AgentUserID == own.String() {
			return record, nil
		}
	}
	return nil, nil
}
