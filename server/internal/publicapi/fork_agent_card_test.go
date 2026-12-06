package publicapi_test

import (
	"context"
	"errors"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

// Fork (merge round 1): an external agent's credential reads and writes only the docs and databases of the
// teamspaces on its card (global ones and its projects'), as Rust's token_api agent_teamspaces / doc_allowed.
func TestAnAgentCardLimitsDocsAndDatabases(t *testing.T) {
	eachContentBackend(t, func(t *testing.T, database *db.Database) {
		f := contentSetup(t, database)
		ctx := context.Background()
		other := f.createProject("Other", "OTH")
		otherSpace := id.New()
		now := timestamp.Now()
		if _, err := database.Pool().ExecContext(ctx, "INSERT INTO teamspaces (id, workspace_id, name, position, "+
			"created_by, created_at, updated_at, project_id) VALUES ($1, $2, 'Other', 5, $3, $4, $4, $5)",
			otherSpace.String(), f.workspace.String(), f.owner.String(), int64(now), other.ID.String()); err != nil {
			t.Fatal(err)
		}
		api := tokenapi.New(database, "http://orbit.test")
		authorize := func(p *apitokens.Principal, scope apitokens.Scope) *tokenapi.Authorized {
			t.Helper()
			a, err := api.Authorize(ctx, p, scope, "test")
			if err != nil {
				t.Fatal(err)
			}
			return a
		}
		scopes := []apitokens.Scope{apitokens.DocsRead, apitokens.DocsWrite}
		person := &apitokens.Principal{WorkspaceID: f.workspace, ProjectIDs: []id.ID{f.project.ID, other.ID},
			AllProjects: true, CreatorID: f.owner, ActorID: f.owner, Scopes: scopes}
		agent := &apitokens.Principal{WorkspaceID: f.workspace, ProjectIDs: []id.ID{f.project.ID}, CreatorID: f.owner,
			ActorID: f.owner, Scopes: scopes, Agent: &apitokens.AgentLimits{ProfileID: id.New(), UserID: f.owner}}

		writer := authorize(person, apitokens.DocsWrite)
		open, err := writer.CreateDoc(ctx, tokenapi.NewDoc{Title: "Open note", Markdown: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		hidden, err := writer.CreateDoc(ctx, tokenapi.NewDoc{TeamspaceID: &otherSpace, Title: "Hidden note"})
		if err != nil {
			t.Fatal(err)
		}

		reader := authorize(agent, apitokens.DocsRead)
		list, err := reader.ListDocs(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[id.ID]bool{}
		for _, page := range list.Items {
			seen[page.ID] = true
		}
		if !seen[open.ID] || seen[hidden.ID] {
			t.Fatalf("agent list: open %v, hidden %v", seen[open.ID], seen[hidden.ID])
		}
		if _, err := reader.GetDoc(ctx, open.ID); err != nil {
			t.Fatalf("open doc: %v", err)
		}
		if _, err := reader.GetDoc(ctx, hidden.ID); !errors.Is(err, tokenapi.ErrNotAvailable) {
			t.Fatalf("hidden doc: %v", err)
		}
		// The person's own credential still reads it.
		if _, err := authorize(person, apitokens.DocsRead).GetDoc(ctx, hidden.ID); err != nil {
			t.Fatalf("person: %v", err)
		}

		agentWriter := authorize(agent, apitokens.DocsWrite)
		private := true
		for name, input := range map[string]tokenapi.NewDoc{
			"other teamspace": {TeamspaceID: &otherSpace, Title: "x"},
			"private":         {Private: &private, Title: "x"},
			"under a hidden":  {ParentID: &hidden.ID, Title: "x"},
		} {
			if _, err := agentWriter.CreateDoc(ctx, input); !errors.Is(err, tokenapi.ErrNotAvailable) {
				t.Errorf("create %s: %v", name, err)
			}
		}
		if _, err := agentWriter.CreateDoc(ctx, tokenapi.NewDoc{Title: "Agent note"}); err != nil {
			t.Errorf("create at the default teamspace: %v", err)
		}
		title := "renamed"
		if _, err := agentWriter.UpdateDoc(ctx, hidden.ID, hidden.Version, tokenapi.DocPatch{Title: &title}); !errors.Is(err, tokenapi.ErrNotAvailable) {
			t.Errorf("update hidden: %v", err)
		}
		if _, err := agentWriter.CreateDatabase(ctx, tokenapi.NewDatabase{Title: "DB"}); !errors.Is(err, tokenapi.ErrNotAvailable) {
			t.Errorf("create database: %v", err)
		}
		if _, err := reader.GetDatabase(ctx, hidden.ID); !errors.Is(err, tokenapi.ErrNotAvailable) {
			t.Errorf("database outside the card: %v", err)
		}
	})
}
