package scheduled

// Routes of routine triggers (triggers.go): management under /api/v1/workspaces/{workspace_id}/routines/{routine_id}/
// triggers for the apps, the agent's trigger tools through /agent-tools/scheduled, and the public hook
// POST /api/v1/hooks/routines/{trigger_id}/{token}. The token is in the hook's path, so its answers are written here
// and never name the path.

import (
	"io"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func registerTriggers(r *httpx.Router, h *Routes) {
	base := "/api/v1/workspaces/{workspace_id}/routines/{routine_id}/triggers"
	r.HandleUndocumented("GET "+base, h.listTriggers)
	r.HandleUndocumented("POST "+base, h.createTrigger)
	r.HandleUndocumented("PATCH "+base+"/{trigger_id}", h.updateTrigger)
	r.HandleUndocumented("POST "+base+"/{trigger_id}/rotate", h.rotateTrigger)
	r.HandleUndocumented("DELETE "+base+"/{trigger_id}", h.deleteTrigger)
	r.HandleUndocumented("POST "+hookPrefix+"{trigger_id}/{token}", h.receiveEvent)
}

// triggerCaller is the caller, the workspace, and the trigger of the path when it belongs to the path's routine.
func (h *Routes) triggerCaller(c *httpx.Ctx) (id.ID, id.ID, id.ID, error) {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, err
	}
	routineID, err := pathID(c, "routine_id")
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, err
	}
	triggerID, err := pathID(c, "trigger_id")
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, err
	}
	var routine string
	if err := h.store.db.Pool().QueryRowContext(c.Context(), "SELECT routine_id FROM agent_routine_triggers WHERE id = $1 "+
		"AND workspace_id = $2", triggerID, workspaceID).Scan(&routine); err != nil || routine != routineID.String() {
		return id.ID{}, id.ID{}, id.ID{}, notFound()
	}
	return userID, workspaceID, triggerID, nil
}

func (h *Routes) listTriggers(c *httpx.Ctx) error {
	userID, workspaceID, err := h.caller(c)
	if err != nil {
		return err
	}
	routineID, err := pathID(c, "routine_id")
	if err != nil {
		return err
	}
	triggers, err := h.store.ListTriggers(c.Context(), workspaceID, userID, routineID)
	if err != nil {
		return failure(err)
	}
	return c.OK(map[string]any{"triggers": triggers, "signature_headers": SignatureHeaders})
}

func (h *Routes) createTrigger(c *httpx.Ctx) error {
	var body NewTrigger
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
	created, err := h.store.CreateTrigger(c.Context(), workspaceID, userID, routineID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(created)
}

func (h *Routes) updateTrigger(c *httpx.Ctx) error {
	var body TriggerChange
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, triggerID, err := h.triggerCaller(c)
	if err != nil {
		return err
	}
	trigger, err := h.store.UpdateTrigger(c.Context(), workspaceID, userID, triggerID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(trigger)
}

func (h *Routes) rotateTrigger(c *httpx.Ctx) error {
	var body TriggerRotation
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	userID, workspaceID, triggerID, err := h.triggerCaller(c)
	if err != nil {
		return err
	}
	rotated, err := h.store.RotateTrigger(c.Context(), workspaceID, userID, triggerID, body, now())
	if err != nil {
		return failure(err)
	}
	return c.OK(rotated)
}

func (h *Routes) deleteTrigger(c *httpx.Ctx) error {
	userID, workspaceID, triggerID, err := h.triggerCaller(c)
	if err != nil {
		return err
	}
	if err := h.store.DeleteTrigger(c.Context(), workspaceID, userID, triggerID, now()); err != nil {
		return failure(err)
	}
	return c.NoContent()
}

// receiveEvent is the public hook: no session, the token and the signature are the credential. It answers at once;
// the runner starts the run.
func (h *Routes) receiveEvent(c *httpx.Ctx) error {
	answer := func(status int, outcome string) error {
		if status == http.StatusTooManyRequests {
			c.W.Header().Set("Retry-After", "60")
		}
		return c.JSON(status, map[string]any{"status": outcome})
	}
	body, err := io.ReadAll(io.LimitReader(c.R.Body, MaxHookBodyBytes+1))
	if err != nil {
		return answer(http.StatusBadRequest, "unreadable_body")
	}
	if len(body) > MaxHookBodyBytes {
		return answer(http.StatusRequestEntityTooLarge, "too_large")
	}
	received, err := h.store.Receive(c.Context(), Delivery{TriggerID: c.Path("trigger_id"), Token: c.Path("token"),
		Header: c.R.Header, Body: body}, now())
	if err != nil {
		c.Info.Cause = "routine trigger: " + err.Error()
		return answer(http.StatusServiceUnavailable, "unavailable")
	}
	if received.EventID != nil {
		h.runner.Wake()
	}
	return answer(received.Status, received.Outcome)
}

// triggerCall is the agent's trigger tools; handled false for other tools. Every write asks the driver; the URL and a
// secret Orbit made come back once, in the answer to the approved call.
func (h *Routes) triggerCall(c *httpx.Ctx, workspaceID, userID id.ID, tool string, raw map[string]any,
	ask func(tool, action string, input any) (bool, error), at int64) (bool, error) {
	ctx := c.Context()
	switch tool {
	case "list_routine_triggers":
		var input struct {
			RoutineID *id.ID `json:"routine_id"`
		}
		if !args(raw, &input) {
			return true, refused(c, "Give routine_id only, or nothing.")
		}
		var triggers []*TriggerRecord
		var err error
		if input.RoutineID != nil {
			triggers, err = h.store.ListTriggers(ctx, workspaceID, userID, *input.RoutineID)
		} else {
			triggers, err = h.store.ListOwnTriggers(ctx, workspaceID, userID)
		}
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "routine triggers", map[string]any{"triggers": triggers})
	case "create_routine_trigger":
		var input struct {
			RoutineID       id.ID    `json:"routine_id"`
			Name            string   `json:"name"`
			Verify          string   `json:"verify"`
			SignatureHeader *string  `json:"signature_header"`
			Integration     *string  `json:"integration"`
			Mailbox         *string  `json:"mailbox"`
			Topics          []string `json:"topics"`
			FromAddresses   []string `json:"from_addresses"`
		}
		if !args(raw, &input, "routine_id", "name", "verify") {
			return true, refused(c, "Give routine_id, name, verify, and signature_header, integration, mailbox, "+
				"from_addresses or topics.")
		}
		// The agent never handles a pasted secret: a Shopify trigger uses the integration's, a hmac-sha256 one gets a
		// new one from Orbit.
		trigger := NewTrigger{Name: input.Name, Verify: input.Verify, SignatureHeader: input.SignatureHeader,
			Topics: input.Topics, FromAddresses: input.FromAddresses}
		if input.Integration != nil {
			column := "slug"
			if _, err := id.Parse(*input.Integration); err == nil {
				column = "id"
			}
			integration, err := agent.LoadIntegration(ctx, h.store.db.Pool(), workspaceID, column, *input.Integration)
			if err != nil {
				return true, failure(err)
			}
			if integration == nil {
				return true, refused(c, "No integration of this workspace has the slug "+*input.Integration+".")
			}
			integrationID, err := id.Parse(integration.ID)
			if err != nil {
				return true, refused(c, "Not found.")
			}
			trigger.IntegrationID = &integrationID
		}
		if input.Mailbox != nil {
			mailboxID, err := mailboxByAddress(ctx, h.store.db.Pool(), workspaceID, *input.Mailbox)
			if err != nil {
				return true, refusal(c, err)
			}
			trigger.MailboxID = &mailboxID
		}
		action, err := h.store.PreviewTrigger(ctx, workspaceID, userID, input.RoutineID, trigger)
		if err != nil {
			return true, refusal(c, err)
		}
		if asked, err := ask(tool, action, raw); asked {
			return true, err
		}
		made, err := h.store.CreateTrigger(ctx, workspaceID, userID, input.RoutineID, trigger, at)
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "routine trigger created", made)
	case "update_routine_trigger":
		var input struct {
			TriggerID id.ID     `json:"trigger_id"`
			Name      *string   `json:"name"`
			Enabled   *bool     `json:"enabled"`
			Topics    *[]string `json:"topics"`
			From      *[]string `json:"from_addresses"`
			Rotate    bool      `json:"rotate"`
			NewSecret bool      `json:"new_secret"`
			Delete    bool      `json:"delete"`
		}
		if !args(raw, &input, "trigger_id") {
			return true, refused(c, "Give trigger_id, and name, enabled, topics, from_addresses, rotate (with new_secret) "+
				"or delete.")
		}
		edits := input.Name != nil || input.Enabled != nil || input.Topics != nil || input.From != nil
		if (input.Delete && (edits || input.Rotate)) || (input.Rotate && edits) {
			return true, refused(c, "Change, rotate or delete the trigger: one at a time.")
		}
		actor, err := member(ctx, h.store.db.Pool(), workspaceID, userID)
		if err != nil {
			return true, refusal(c, err)
		}
		current, routine, err := loadTrigger(ctx, h.store.db.Pool(), workspaceID, input.TriggerID, actor)
		if err != nil {
			return true, refusal(c, err)
		}
		action := "Change the trigger “" + current.Name + "” of the routine “" + routine.Name + "”."
		switch {
		case input.Delete:
			action = "Delete the trigger “" + current.Name + "” of the routine “" + routine.Name + "”: its URL stops at once."
		case input.Rotate:
			action = "Give the trigger “" + current.Name + "” of the routine “" + routine.Name + "” a new URL: the old " +
				"one stops at once, so the sending app needs the new one."
		case input.From != nil:
			from, err := cleanFromAddresses(*input.From)
			if err != nil {
				return true, refusal(c, err)
			}
			if len(from) > 0 {
				action += " Only mail from " + strings.Join(from, ", ") + " starts it."
			} else {
				action += " Mail from every sender starts it."
			}
		case input.Enabled != nil && !*input.Enabled && input.Name == nil && input.Topics == nil:
			action = "Turn off the trigger “" + current.Name + "” of the routine “" + routine.Name + "”."
		case input.Enabled != nil && *input.Enabled && input.Name == nil && input.Topics == nil:
			action = "Turn on the trigger “" + current.Name + "” of the routine “" + routine.Name + "”."
		}
		if asked, err := ask(tool, action, raw); asked {
			return true, err
		}
		switch {
		case input.Delete:
			if err := h.store.DeleteTrigger(ctx, workspaceID, userID, input.TriggerID, at); err != nil {
				return true, refusal(c, err)
			}
			return true, created(c, "routine trigger deleted", map[string]any{"id": input.TriggerID, "deleted": true})
		case input.Rotate:
			rotated, err := h.store.RotateTrigger(ctx, workspaceID, userID, input.TriggerID,
				TriggerRotation{NewSecret: input.NewSecret}, at)
			if err != nil {
				return true, refusal(c, err)
			}
			return true, created(c, "routine trigger rotated", rotated)
		}
		changed, err := h.store.UpdateTrigger(ctx, workspaceID, userID, input.TriggerID,
			TriggerChange{Name: input.Name, Enabled: input.Enabled, Topics: input.Topics, FromAddresses: input.From}, at)
		if err != nil {
			return true, refusal(c, err)
		}
		return true, created(c, "routine trigger changed", changed)
	}
	return false, nil
}

// triggerRisk is the approval label and risk of a trigger tool's call: a new URL (made or rotated) is a credential
// that starts runs as the driver.
func triggerRisk(tool string, input map[string]any) (string, string) {
	switch {
	case input["delete"] == true:
		return "Delete routine triggers", agent.RiskDeletes
	case tool == "create_routine_trigger" || input["rotate"] == true:
		return "Routine triggers", agent.RiskAccess
	}
	return "Routine triggers", ""
}
