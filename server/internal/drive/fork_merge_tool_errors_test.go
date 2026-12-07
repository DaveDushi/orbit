package drive

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Merge round 3 (S8c's sweep): a repository error of a Drive tool is the tool's failure text, not a lost error
// that answered `null` (each case shadowed the outer err).
func TestDriveToolsReportRepositoryErrors(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		f := setup(t, database)
		docs := f.folder(t, nil, "Docs")
		service := NewService(database, nil)
		run := func(name string, args map[string]any) ToolOutcome {
			t.Helper()
			raw := map[string]json.RawMessage{}
			for key, value := range args {
				raw[key], _ = json.Marshal(value)
			}
			outcome, err := service.RunTool(ctx, f.workspace, f.owner, name, raw)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return outcome
		}
		if got := run("drive_create_folder", map[string]any{"name": "Docs"}); got.Failed != "The name is already used in this folder" {
			t.Errorf("same name: %+v", got)
		}
		if got := run("drive_move", map[string]any{"node_id": docs.ID.String(), "parent_id": docs.ID.String()}); got.Failed == "" {
			t.Errorf("move into itself: %+v", got)
		}
	})
}
