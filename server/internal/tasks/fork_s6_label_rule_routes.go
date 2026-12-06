package tasks

// Fork (S6): the label rule routes (Rust label_rule_routes.rs): a project's rules (/projects/{id}/label-rules)
// and its owner switch (/projects/{id}/label-rule-settings). Session-authenticated like the task routes.

import (
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

type labelRuleBody struct {
	LabelID string `json:"label_id"`
	UserID  string `json:"user_id"`
	Enabled *bool  `json:"enabled"`
}

type labelRulePatchBody struct {
	LabelID *string `json:"label_id"`
	UserID  *string `json:"user_id"`
	Enabled *bool   `json:"enabled"`
}

type labelRuleSettingsBody struct {
	OwnerLabels bool `json:"owner_labels"`
}

// RegisterLabelRules mounts the label rule routes.
func RegisterLabelRules(r *httpx.Router, auth *session.Authenticator, store *Store) {
	h := &routes{auth: auth, store: store}
	const project = "/api/v1/workspaces/{workspace_id}/projects/{project_id}"
	r.Handle("GET "+project+"/label-rules", h.listLabelRules)
	r.Handle("POST "+project+"/label-rules", h.createLabelRule)
	r.Handle("PATCH "+project+"/label-rules/{rule_id}", h.updateLabelRule)
	r.Handle("DELETE "+project+"/label-rules/{rule_id}", h.deleteLabelRule)
	r.Handle("PUT "+project+"/label-rule-settings", h.putLabelRuleSettings)
}

func (h *routes) listLabelRules(c *httpx.Ctx) error {
	workspaceID, actorID, ids, err := h.metaIDs(c, "project_id")
	if err != nil {
		return err
	}
	settings, err := h.store.LabelRuleSettings(c.Context(), workspaceID, ids[0], actorID)
	if err != nil {
		return Problem(err)
	}
	return c.OK(settings)
}

func (h *routes) createLabelRule(c *httpx.Ctx) error {
	var body labelRuleBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, ids, err := h.metaIDs(c, "project_id")
	if err != nil {
		return err
	}
	labelID, err := id.Parse(body.LabelID)
	if err != nil {
		return Problem(Invalid("label_id"))
	}
	userID, err := id.Parse(body.UserID)
	if err != nil {
		return Problem(Invalid("user_id"))
	}
	enabled := body.Enabled == nil || *body.Enabled
	rule, err := h.store.CreateLabelRule(c.Context(), workspaceID, ids[0], actorID, labelID, userID, enabled,
		c.RequestID(), timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.Created(rule)
}

func (h *routes) updateLabelRule(c *httpx.Ctx) error {
	var body labelRulePatchBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, ids, err := h.metaIDs(c, "project_id", "rule_id")
	if err != nil {
		return err
	}
	patch := LabelRulePatch{Enabled: body.Enabled}
	if body.LabelID != nil {
		labelID, err := id.Parse(*body.LabelID)
		if err != nil {
			return Problem(Invalid("label_id"))
		}
		patch.LabelID = &labelID
	}
	if body.UserID != nil {
		userID, err := id.Parse(*body.UserID)
		if err != nil {
			return Problem(Invalid("user_id"))
		}
		patch.UserID = &userID
	}
	rule, err := h.store.UpdateLabelRule(c.Context(), workspaceID, ids[0], ids[1], actorID, patch, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(rule)
}

func (h *routes) deleteLabelRule(c *httpx.Ctx) error {
	workspaceID, actorID, ids, err := h.metaIDs(c, "project_id", "rule_id")
	if err != nil {
		return err
	}
	if err := h.store.DeleteLabelRule(c.Context(), workspaceID, ids[0], ids[1], actorID, c.RequestID(),
		timestamp.Now()); err != nil {
		return Problem(err)
	}
	return c.NoContent()
}

func (h *routes) putLabelRuleSettings(c *httpx.Ctx) error {
	var body labelRuleSettingsBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, ids, err := h.metaIDs(c, "project_id")
	if err != nil {
		return err
	}
	settings, err := h.store.SetOwnerLabels(c.Context(), workspaceID, ids[0], actorID, body.OwnerLabels, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(settings)
}
