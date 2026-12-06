package tokenapi

// Fork (merge round 1, from S8's needs): an external agent's credential reads and writes only the docs and
// databases of the teamspaces on its card (Rust token_api.rs agent_teamspaces / teamspace_allowed / doc_allowed,
// crate::agent_scope). A person's or a service account's credential is not limited here.

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/databases"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// agentTeamspaces is the teamspaces an external agent may use; nil for a credential without a card.
func (a *Authorized) agentTeamspaces(ctx context.Context) (map[id.ID]bool, error) {
	if a.principal.Agent == nil {
		return nil, nil
	}
	return apitokens.AgentTeamspaces(ctx, a.api.db.Pool(), a.principal)
}

// teamspaceAllowed refuses, as not available, a doc space outside the agent's card.
func (a *Authorized) teamspaceAllowed(ctx context.Context, teamspaceID *id.ID) error {
	ok, err := apitokens.TeamspaceAllowed(ctx, a.api.db.Pool(), a.principal, teamspaceID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotAvailable
	}
	return nil
}

// docAllowed is teamspaceAllowed of an existing doc (or database page).
func (a *Authorized) docAllowed(ctx context.Context, pageID id.ID) error {
	if a.principal.Agent == nil {
		return nil
	}
	p := a.principal
	page, err := a.pagesStore().Get(ctx, p.WorkspaceID, pageID, p.ActorID)
	if err != nil {
		return hiddenPage(err)
	}
	return a.teamspaceAllowed(ctx, page.TeamspaceID)
}

// onCard reports whether a doc in teamspaceID is on the card (allowed nil: no card, every doc).
func onCard(allowed map[id.ID]bool, teamspaceID *id.ID) bool {
	return allowed == nil || (teamspaceID != nil && allowed[*teamspaceID])
}

// defaultTeamspace is the workspace's first teamspace (the one a doc without a space goes to), so the check and the
// write use the same one.
func (a *Authorized) defaultTeamspace(ctx context.Context) (*id.ID, error) {
	var raw string
	err := a.api.db.Pool().QueryRowContext(ctx, "SELECT id FROM teamspaces WHERE workspace_id = $1 "+
		"ORDER BY position, id LIMIT 1", a.principal.WorkspaceID.String()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	parsed, err := id.Parse(raw)
	if err != nil {
		return nil, nil
	}
	return &parsed, nil
}

// databaseFor is the database store when the credential has scope and may see the database: an external agent only
// reads and writes databases in the teamspaces of its card, as its docs (Rust token_api/databases.rs databases()).
func (a *Authorized) databaseFor(ctx context.Context, scope apitokens.Scope, databaseID id.ID) (*databases.Store, error) {
	store, err := a.databaseStore(scope)
	if err != nil {
		return nil, err
	}
	if err := a.docAllowed(ctx, databaseID); err != nil {
		return nil, err
	}
	return store, nil
}
