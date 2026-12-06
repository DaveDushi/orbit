package publicapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/databases"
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

// Fork (S4b, security): an agent's database rows stay inside its card (Rust token_api/databases.rs
// relation_targets_allowed, hide_related_for_agent), and a doc shows Drive names only with drive:read (doc_links).
func TestAnAgentCardHidesRelatedRowsAndDriveNames(t *testing.T) {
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
		agentWith := func(scopes ...apitokens.Scope) *apitokens.Principal {
			return &apitokens.Principal{WorkspaceID: f.workspace, ProjectIDs: []id.ID{f.project.ID},
				CreatorID: f.owner, ActorID: f.owner, Scopes: scopes,
				Agent: &apitokens.AgentLimits{ProfileID: id.New(), UserID: f.owner}}
		}
		agent := agentWith(apitokens.DocsRead, apitokens.DocsWrite)

		writer := authorize(person, apitokens.DocsWrite)
		open, err := writer.CreateDatabase(ctx, tokenapi.NewDatabase{Title: "Open"})
		if err != nil {
			t.Fatal(err)
		}
		hidden, err := writer.CreateDatabase(ctx, tokenapi.NewDatabase{TeamspaceID: &otherSpace, Title: "Hidden"})
		if err != nil {
			t.Fatal(err)
		}
		secret, err := writer.CreateDatabaseRow(ctx, hidden.ID, tokenapi.NewDatabaseRow{Title: "Secret row"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.CreateDatabaseProperty(ctx, open.ID, "Link", "relation",
			map[string]any{"database_id": hidden.ID.String()}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.CreateDatabaseProperty(ctx, open.ID, "Sum", "formula",
			map[string]any{"expression": "1 + 1"}, nil); err != nil {
			t.Fatal(err)
		}
		row, err := writer.CreateDatabaseRow(ctx, open.ID, tokenapi.NewDatabaseRow{Title: "Mine",
			Values: map[string]any{"Link": []any{secret.ID.String()}}})
		if err != nil {
			t.Fatal(err)
		}
		if links, _ := row.Values["Link"].([]any); len(links) != 1 || row.Values["Sum"] == nil {
			t.Fatalf("person row: %#v", row.Values)
		}

		reader := authorize(agent, apitokens.DocsRead)
		page, err := reader.QueryDatabase(ctx, open.ID, databases.AgentQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 {
			t.Fatalf("agent rows: %d", len(page.Items))
		}
		got := page.Items[0]
		if links, _ := got.Values["Link"].([]any); len(links) != 0 || got.HiddenLinks["Link"] != 1 {
			t.Errorf("agent relation: %#v hidden %v", got.Values["Link"], got.HiddenLinks)
		}
		if got.Values["Sum"] != nil {
			t.Errorf("agent formula: %#v", got.Values["Sum"])
		}
		view, err := reader.GetDoc(ctx, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		if links, _ := view.Values["Link"].([]any); len(links) != 0 {
			t.Errorf("agent doc values: %#v", view.Values)
		}
		// Writes may not link a database outside the card.
		agentWriter := authorize(agent, apitokens.DocsWrite)
		if _, err := agentWriter.CreateDatabaseRow(ctx, open.ID, tokenapi.NewDatabaseRow{Title: "x",
			Values: map[string]any{"Link": []any{secret.ID.String()}}}); !errors.Is(err, tokenapi.ErrNotAvailable) {
			t.Errorf("agent create with a foreign relation: %v", err)
		}
		if _, err := agentWriter.UpdateDatabaseRow(ctx, open.ID, row.ID, tokenapi.DatabaseRowPatch{
			Values: map[string]any{"Link": []any{}}}); !errors.Is(err, tokenapi.ErrNotAvailable) {
			t.Errorf("agent update of a foreign relation: %v", err)
		}
		if _, err := agentWriter.CreateDatabaseRow(ctx, open.ID, tokenapi.NewDatabaseRow{Title: "fine"}); err != nil {
			t.Errorf("agent create without relation: %v", err)
		}

		// A Drive file block: no name without drive:read (the node does not exist: "not available" with it).
		doc, err := writer.CreateDoc(ctx, tokenapi.NewDoc{Title: "With file"})
		if err != nil {
			t.Fatal(err)
		}
		block := `[{"id":"b1","type":"driveFile","props":{"workspaceId":"` + f.workspace.String() +
			`","nodeId":"` + id.New().String() + `"},"children":[]}]`
		if _, err := database.Pool().ExecContext(ctx, "UPDATE pages SET content_json = $1 WHERE id = $2", block,
			doc.ID.String()); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			principal *apitokens.Principal
			want      string
		}{
			{agent, "*Locked Drive file*"},
			{agentWith(apitokens.DocsRead, apitokens.DriveRead), "*File not available*"},
			{person, "*File not available*"},
		} {
			view, err := authorize(c.principal, apitokens.DocsRead).GetDoc(ctx, doc.ID)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(view.Markdown) != c.want {
				t.Errorf("drive file markdown (agent %v): %q, want %q", c.principal.Agent != nil, view.Markdown, c.want)
			}
		}
	})
}
