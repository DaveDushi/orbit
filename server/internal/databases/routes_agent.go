package databases

// Fork: a database by names, for the built-in agent's tools (apps/agent; Rust database_routes/agent.rs): the
// schema, filtered rows, and rows written with property and option names, as the MCP tools and the public API
// take them. The agent acts as its driver (an agent session), so access is the driver's.

import (
	"encoding/json"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

type agentQueryBody struct {
	Filter any     `json:"filter" default:""`
	Sorts  any     `json:"sorts" default:""`
	ViewID *string `json:"view_id"`
	Limit  *uint64 `json:"limit"`
	Cursor *string `json:"cursor"`
	TZ     *string `json:"tz"`
}

type agentRowBody struct {
	Title      string                     `json:"title" default:""`
	Values     map[string]json.RawMessage `json:"values" default:""`
	TemplateID *string                    `json:"template_id"`
}

type agentValuesBody struct {
	Values map[string]json.RawMessage `json:"values"`
}

// Fork: the agent query is POST …/agent-query, as upstream's web app took POST …/query (upstream 227280424).
func registerAgent(r *httpx.Router, h *routes) {
	r.Handle("GET "+base+"/schema", h.agentSchema)
	r.Handle("POST "+base+"/agent-query", h.agentQuery)
	r.Handle("POST "+base+"/agent-rows", h.createAgentRow)
	r.Handle("PATCH "+base+"/agent-rows/{row_id}", h.updateAgentRow)
}

func (h *routes) agentSchema(c *httpx.Ctx) error {
	workspaceID, databaseID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	database, err := h.store.AgentDatabase(c.Context(), workspaceID, databaseID, actorID, "")
	if err != nil {
		return problem(err)
	}
	return c.OK(database)
}

func (h *routes) agentQuery(c *httpx.Ctx) error {
	var body agentQueryBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, databaseID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	if body.Cursor != nil && len(*body.Cursor) > 200 {
		return httpx.Validation("cursor")
	}
	query := AgentQuery{Filter: body.Filter, Sorts: body.Sorts, Cursor: body.Cursor, TZ: body.TZ}
	if body.ViewID != nil {
		viewID, err := id.Parse(*body.ViewID)
		if err != nil {
			return httpx.Validation("view_id")
		}
		query.ViewID = &viewID
	}
	if body.Limit != nil {
		// Above 100 is refused by AgentQuery; keep a huge number huge.
		limit := maxQueryRows + 1
		if *body.Limit <= maxQueryRows {
			limit = int(*body.Limit)
		}
		query.Limit = &limit
	}
	page, err := h.store.AgentQuery(c.Context(), workspaceID, databaseID, actorID, query, "")
	if err != nil {
		return problem(err)
	}
	return c.OK(page)
}

// agentValueIDs is the property ids of AgentValues' result, in order (for AgentValueError).
func agentValueIDs(values []RawValue) []id.ID {
	ids := make([]id.ID, len(values))
	for i, value := range values {
		ids[i] = value.PropertyID
	}
	return ids
}

func (h *routes) createAgentRow(c *httpx.Ctx) error {
	var body agentRowBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	raw, err := rawValues(body.Values)
	if err != nil {
		return err
	}
	workspaceID, databaseID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	if len(raw) > maxAgentValues {
		return httpx.Validation("values")
	}
	title, err := httpx.Bounded(body.Title, 500, 2000, "title")
	if err != nil {
		return err
	}
	var templateID *id.ID
	if body.TemplateID != nil {
		parsed, err := id.Parse(*body.TemplateID)
		if err != nil {
			return httpx.Validation("template_id")
		}
		templateID = &parsed
	}
	ctx := c.Context()
	values, err := h.store.AgentValues(ctx, workspaceID, databaseID, actorID, raw)
	if err != nil {
		return problem(err)
	}
	ids := agentValueIDs(values)
	input := NewRow{Title: title, Values: values}
	var created DatabaseRow
	if templateID != nil {
		created, err = h.store.CreateRowFromTemplate(ctx, workspaceID, databaseID, actorID, input, *templateID, nil,
			c.RequestID(), timestamp.Now())
	} else {
		created, err = h.store.CreateRow(ctx, workspaceID, databaseID, actorID, input, c.RequestID(), timestamp.Now())
	}
	if err != nil {
		return problem(AgentValueError(err, raw, ids))
	}
	row, err := h.store.AgentRow(ctx, workspaceID, databaseID, created.ID, actorID, "")
	if err != nil {
		return problem(err)
	}
	return c.Created(row)
}

func (h *routes) updateAgentRow(c *httpx.Ctx) error {
	var body agentValuesBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	raw, err := rawValues(body.Values)
	if err != nil {
		return err
	}
	workspaceID, databaseID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	rowID, err := id.Parse(c.Path("row_id"))
	if err != nil {
		return httpx.Validation("row_id")
	}
	if len(raw) == 0 || len(raw) > maxAgentValues {
		return httpx.Validation("values")
	}
	ctx := c.Context()
	// A row of this database that the driver can read, before any write.
	if _, err := h.store.AgentRow(ctx, workspaceID, databaseID, rowID, actorID, ""); err != nil {
		return problem(err)
	}
	values, err := h.store.AgentValues(ctx, workspaceID, databaseID, actorID, raw)
	if err != nil {
		return problem(err)
	}
	if _, err := h.store.UpdateValues(ctx, workspaceID, databaseID, rowID, actorID, values, c.RequestID(),
		timestamp.Now()); err != nil {
		return problem(AgentValueError(err, raw, agentValueIDs(values)))
	}
	row, err := h.store.AgentRow(ctx, workspaceID, databaseID, rowID, actorID, "")
	if err != nil {
		return problem(err)
	}
	return c.OK(row)
}
