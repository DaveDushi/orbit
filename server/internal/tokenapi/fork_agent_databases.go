package tokenapi

// Fork (S4b, security): an external agent's database rows stay inside its card (Rust token_api/databases.rs
// relation_targets_allowed, hide_related_for_agent). Writes may link only rows of databases it may see; reads
// show no related pages outside the card.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/coollabsio/orbit/server/internal/databases"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// relationTargetsAllowed: each relation property among propertyIDs must target a database the agent may see, so
// it cannot link rows of (or probe) other teamspaces.
func (a *Authorized) relationTargetsAllowed(ctx context.Context, propertyIDs []id.ID) error {
	if a.principal.Agent == nil {
		return nil
	}
	for _, propertyID := range propertyIDs {
		var config string
		err := a.api.db.Pool().QueryRowContext(ctx, "SELECT config_json FROM database_properties "+
			"WHERE id = $1 AND type = 'relation'", propertyID.String()).Scan(&config)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		target, err := id.Parse(relationTarget(config))
		if err != nil {
			continue
		}
		if err := a.docAllowed(ctx, target); err != nil {
			return err
		}
	}
	return nil
}

func relationTarget(config string) string {
	var parsed struct {
		DatabaseID string `json:"database_id"`
	}
	_ = json.Unmarshal([]byte(config), &parsed)
	return parsed.DatabaseID
}

// hideRelatedForAgent: an external agent sees related pages only in the teamspaces of its card. A relation to a
// database outside them shows no pages (they count in hidden_links), and the rollups of such a relation and the
// database's formulas (which can read through any relation) show null. Other {id, title} pages outside the card
// drop out the same way.
func (a *Authorized) hideRelatedForAgent(ctx context.Context, databaseID id.ID, rows []databases.AgentRow) error {
	if a.principal.Agent == nil || len(rows) == 0 {
		return nil
	}
	allowed, err := a.agentTeamspaces(ctx)
	if err != nil {
		return err
	}
	pool := a.api.db.Pool()
	workspace := a.principal.WorkspaceID.String()
	spaces := map[string]bool{}
	allowedPage := func(pageID string) (bool, error) {
		if ok, seen := spaces[pageID]; seen {
			return ok, nil
		}
		var teamspace sql.NullString
		err := pool.QueryRowContext(ctx, "SELECT teamspace_id FROM pages WHERE id = $1 AND workspace_id = $2",
			pageID, workspace).Scan(&teamspace)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		ok := false
		if teamspace.Valid {
			if space, err := id.Parse(teamspace.String); err == nil {
				ok = allowed[space]
			}
		}
		spaces[pageID] = ok
		return ok, nil
	}
	type property struct{ id, name, kind, config string }
	var properties []property
	rowsSQL, err := pool.QueryContext(ctx, "SELECT id, name, type, config_json FROM database_properties "+
		"WHERE database_id = $1", databaseID.String())
	if err != nil {
		return err
	}
	for rowsSQL.Next() {
		var p property
		if err := rowsSQL.Scan(&p.id, &p.name, &p.kind, &p.config); err != nil {
			rowsSQL.Close()
			return err
		}
		properties = append(properties, p)
	}
	rowsSQL.Close()
	if err := rowsSQL.Err(); err != nil {
		return err
	}
	// The keys of values are property names, or ids where two properties share a name.
	names := map[string]int{}
	for _, p := range properties {
		names[p.name]++
	}
	keyOf := func(p property) string {
		if names[p.name] > 1 {
			return p.id
		}
		return p.name
	}
	foreign := map[string]bool{}
	for _, p := range properties {
		if p.kind != "relation" {
			continue
		}
		ok, err := allowedPage(relationTarget(p.config))
		if err != nil {
			return err
		}
		if !ok {
			foreign[p.id] = true
		}
	}
	blanked, emptied := map[string]bool{}, map[string]bool{}
	for _, p := range properties {
		switch p.kind {
		case "relation":
			if foreign[p.id] {
				emptied[keyOf(p)] = true
			}
		case "rollup":
			var config struct {
				RelationPropertyID string `json:"relation_property_id"`
			}
			_ = json.Unmarshal([]byte(p.config), &config)
			if config.RelationPropertyID != "" && foreign[config.RelationPropertyID] {
				blanked[keyOf(p)] = true
			}
		case "formula":
			if len(foreign) > 0 {
				blanked[keyOf(p)] = true
			}
		}
	}
	for i := range rows {
		row := &rows[i]
		for key, value := range row.Values {
			if blanked[key] {
				row.Values[key] = nil
				continue
			}
			items, ok := value.([]any)
			if !ok {
				continue
			}
			before := len(items)
			kept := make([]any, 0, before)
			if !emptied[key] {
				for _, item := range items {
					if pageID, isPage := databases.RelatedPageID(item); isPage {
						ok, err := allowedPage(pageID)
						if err != nil {
							return err
						}
						if !ok {
							continue
						}
					}
					kept = append(kept, item)
				}
			}
			row.Values[key] = kept
			if hidden := before - len(kept); hidden > 0 {
				if row.HiddenLinks == nil {
					row.HiddenLinks = map[string]uint64{}
				}
				row.HiddenLinks[key] += uint64(hidden)
			}
		}
	}
	return nil
}

// agentRowView is one row as hideRelatedForAgent shows it.
func (a *Authorized) agentRowView(ctx context.Context, databaseID id.ID, row databases.AgentRow) (databases.AgentRow, error) {
	rows := []databases.AgentRow{row}
	if err := a.hideRelatedForAgent(ctx, databaseID, rows); err != nil {
		return databases.AgentRow{}, err
	}
	return rows[0], nil
}
