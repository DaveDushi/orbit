package tasks

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Fork (S4b): task writes call S7's agent hooks in their transactions (Rust repositories/tasks.rs: assigned on
// create and assignee change, commented, cancel on delete, cancel_project), and an agent the actor may not use is
// refused like an unknown assignee (validate_agents_usable).
func TestTaskWritesCallTheAgentHooks(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := setup(t, database)
		ctx, store, now := context.Background(), NewStore(database), timestamp.Now()
		type assigned struct{ added, removed []id.ID }
		var (
			assigns         []assigned
			commented       []id.ID
			deleted         []id.ID
			projectsDeleted []id.ID
			refuse          *id.ID
		)
		saved := []any{hooks.AgentTaskAssigned, hooks.AgentTaskCommented, hooks.AgentTaskDeleted,
			hooks.AgentProjectDeleted, hooks.AgentMayUse}
		t.Cleanup(func() {
			hooks.AgentTaskAssigned = saved[0].(func(context.Context, *sql.Tx, id.ID, id.ID, id.ID, []id.ID, []id.ID, bool, timestamp.Millis) error)
			hooks.AgentTaskCommented = saved[1].(func(context.Context, *sql.Tx, id.ID, id.ID, id.ID, id.ID, []id.ID, bool, timestamp.Millis) error)
			hooks.AgentTaskDeleted = saved[2].(func(context.Context, *sql.Tx, id.ID, timestamp.Millis) error)
			hooks.AgentProjectDeleted = saved[3].(func(context.Context, *sql.Tx, id.ID, timestamp.Millis) error)
			hooks.AgentMayUse = saved[4].(func(context.Context, db.Querier, id.ID, id.ID) (bool, error))
		})
		hooks.AgentTaskAssigned = func(_ context.Context, _ *sql.Tx, _, _, actorID id.ID, added, removed []id.ID,
			automated bool, _ timestamp.Millis) error {
			if actorID != f.owner || automated {
				t.Errorf("assigned: actor %v automated %v", actorID, automated)
			}
			assigns = append(assigns, assigned{added, removed})
			return nil
		}
		hooks.AgentTaskCommented = func(_ context.Context, _ *sql.Tx, _, taskID, _, _ id.ID, _ []id.ID, _ bool,
			_ timestamp.Millis) error {
			commented = append(commented, taskID)
			return nil
		}
		hooks.AgentTaskDeleted = func(_ context.Context, _ *sql.Tx, taskID id.ID, _ timestamp.Millis) error {
			deleted = append(deleted, taskID)
			return nil
		}
		hooks.AgentProjectDeleted = func(_ context.Context, _ *sql.Tx, projectID id.ID, _ timestamp.Millis) error {
			projectsDeleted = append(projectsDeleted, projectID)
			return nil
		}
		hooks.AgentMayUse = func(_ context.Context, _ db.Querier, agentID, _ id.ID) (bool, error) {
			return refuse == nil || agentID != *refuse, nil
		}

		created, err := store.CreateTask(ctx, f.ws, f.owner, CreateTask{ProjectID: f.project, StatusID: f.open,
			Title: "New", Priority: "none", AssigneeIDs: []id.ID{f.member}}, "r", now)
		if err != nil {
			t.Fatal(err)
		}
		if len(assigns) != 1 || !slices.Equal(assigns[0].added, []id.ID{f.member}) || len(assigns[0].removed) != 0 {
			t.Fatalf("create: %+v", assigns)
		}
		none := []id.ID{}
		if _, err := store.UpdateTask(ctx, f.ws, f.owner, TaskUpdate{ID: created.Task.ID,
			ExpectedVersion: created.Task.Version, Changes: TaskChanges{AssigneeIDs: &none}}, "r", now+1); err != nil {
			t.Fatal(err)
		}
		if len(assigns) != 2 || len(assigns[1].added) != 0 || !slices.Equal(assigns[1].removed, []id.ID{f.member}) {
			t.Fatalf("update: %+v", assigns)
		}
		// An agent the owner may not use answers like an unknown assignee.
		refuse = &f.member
		if _, err := store.CreateTask(ctx, f.ws, f.owner, CreateTask{ProjectID: f.project, StatusID: f.open,
			Title: "No", Priority: "none", AssigneeIDs: []id.ID{f.member}}, "r", now); !isInvalid(err, "assignee_ids") {
			t.Fatalf("refused create: %v", err)
		}
		refuse = nil

		if _, err := store.CreateComment(ctx, f.ws, f.a, f.owner, nil, MarkdownContent("hi", nil), "r", now); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(commented, []id.ID{f.a}) {
			t.Fatalf("commented: %v", commented)
		}
		if err := store.DeleteTask(ctx, f.ws, f.a, f.owner, 3, "r", now+2); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(deleted, f.a) || !slices.Contains(deleted, f.b) {
			t.Fatalf("deleted (with the sub-issue): %v", deleted)
		}
		var version uint64
		if err := database.Pool().QueryRowContext(ctx, "SELECT version FROM projects WHERE id = $1", f.project).
			Scan(&version); err != nil {
			t.Fatal(err)
		}
		if err := store.DeleteProject(ctx, f.ws, f.project, f.owner, version, "r", now+3); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(projectsDeleted, []id.ID{f.project}) {
			t.Fatalf("project deleted: %v", projectsDeleted)
		}
	})
}

func isInvalid(err error, field string) bool {
	var invalid *InvalidError
	return errors.As(err, &invalid) && invalid.Field == field
}
