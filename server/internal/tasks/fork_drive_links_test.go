package tasks

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// driveFile is a new file of the workspace's Drive in folder parent (nil: the top level), made by userID.
func driveFile(t *testing.T, repo *drive.Repository, workspaceID, userID id.ID, parent *id.ID, name string) id.ID {
	t.Helper()
	ctx, now := context.Background(), timestamp.Now()
	blobID := id.New()
	if _, err := repo.BeginUpload(ctx, workspaceID, userID, drive.NewUpload{BlobID: blobID,
		R2Key: "drive/" + blobID.String(), ParentID: parent, Name: name, Size: 3, Mime: "text/plain",
		OnConflict: drive.ConflictFail}, now); err != nil {
		t.Fatal(err)
	}
	node, err := repo.FinishUpload(ctx, workspaceID, userID, blobID, now)
	if err != nil {
		t.Fatal(err)
	}
	return node.ID
}

// Fork: the rules of task Drive links.
func TestDriveLinksFollowTheTaskAndTheDriveRules(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		ctx, now := context.Background(), timestamp.Now()
		repo := drive.NewRepository(e.database)
		sales, err := repo.CreateFolder(ctx, e.f.ws, e.f.owner, nil, "Sales", drive.ConflictFail, now)
		if err != nil {
			t.Fatal(err)
		}
		pricing := driveFile(t, repo, e.f.ws, e.f.owner, &sales.ID, "Pricing.xlsx")
		// A file in the chat folder of a direct message between the owner and pal: the member does not see it.
		pal, _ := e.person("pal@example.com", "member")
		dm := id.New()
		exec(t, e.database, "INSERT INTO chat_conversations (id, workspace_id, kind, dm_key, created_by, created_at, "+
			"updated_at) VALUES ($1, $2, 'dm', $3, $4, $5, $5)", dm, e.f.ws, e.f.owner.String()+":"+pal.String(),
			e.f.owner, now)
		for _, user := range []id.ID{e.f.owner, pal} {
			exec(t, e.database, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, joined_at) "+
				"VALUES ($1, $2, $3, 'mentions', $4)", dm, user, e.f.ws, now)
		}
		chatFolder, err := repo.ChatFolder(ctx, e.f.ws, e.f.owner, dm, now)
		if err != nil {
			t.Fatal(err)
		}
		secret := driveFile(t, repo, e.f.ws, e.f.owner, &chatFolder.ID, "Salaries.pdf")
		// A Drive item of another workspace of the owner.
		otherWS := testdb.Workspace(t, e.database, e.f.owner, "Other")
		foreign := driveFile(t, repo, otherWS, e.f.owner, nil, "Foreign.txt")

		task, other := e.task(), e.task()
		path := func(task string) string { return e.base + "/" + task + "/drive-links" }
		link := func(client writesClient, task, node string) (int, map[string]any) {
			return client.call("POST", path(task), `{"node_id":"`+node+`"}`)
		}
		items := func(client writesClient, task string) []map[string]any {
			t.Helper()
			status, raw := client.raw("GET", path(task), "")
			if status != http.StatusOK {
				t.Fatalf("drive links: %d %s", status, raw)
			}
			return decodeList(t, raw)
		}
		names := func(list []map[string]any) []string {
			var out []string
			for _, item := range list {
				out = append(out, item["name"].(string))
			}
			return out
		}
		if status, item := link(e.owner, task, pricing.String()); status != http.StatusCreated ||
			item["accessible"] != true || item["folder_path"] != "Sales" || item["kind"] != "file" ||
			item["node"].(map[string]any)["size"] != float64(3) {
			t.Fatalf("link: %d %v", status, item)
		}
		if status, _ := link(e.owner, task, pricing.String()); status != http.StatusCreated {
			t.Fatalf("link again: %d", status)
		}
		for _, node := range []id.ID{sales.ID, secret} {
			if status, body := link(e.owner, task, node.String()); status != http.StatusCreated {
				t.Fatalf("link %s: %d %v", node, status, body)
			}
		}
		if n := e.count(t, "SELECT COUNT(*) FROM task_drive_links"); n != 3 {
			t.Fatalf("links: %d", n)
		}
		if got := names(items(e.owner, task)); !slices.Equal(got, []string{"Pricing.xlsx", "Sales", "Salaries.pdf"}) {
			t.Errorf("owner sees %v", got)
		}
		// The member sees every link, but the chat file only by name: no node, no path, no size.
		seen := items(e.member, task)
		if len(seen) != 3 || seen[2]["accessible"] != false || seen[2]["node"] != nil ||
			seen[2]["folder_path"] != nil || seen[2]["name"] != "Salaries.pdf" || seen[0]["accessible"] != true {
			t.Fatalf("member sees %v", seen)
		}
		// Linking needs Drive access: a hidden, foreign, unknown or bad id is the same 422.
		for _, bad := range []string{secret.String(), foreign.String(), id.New().String(), "nope"} {
			if status, body := link(e.member, other, bad); status != http.StatusUnprocessableEntity ||
				body["code"] != "validation_failed" {
				t.Errorf("link %s: %d %v", bad, status, body)
			}
		}
		// The Drive side lists the tasks only to readers of the item.
		drivePath := "/api/v1/workspaces/" + e.f.ws.String() + "/drive/nodes/"
		if status, raw := e.member.raw("GET", drivePath+pricing.String()+"/linked-tasks", ""); status != http.StatusOK ||
			!strings.Contains(string(raw), task) {
			t.Errorf("linked tasks: %d %s", status, raw)
		}
		for _, c := range []struct {
			client writesClient
			node   string
		}{{e.member, secret.String()}, {e.owner, foreign.String()}, {e.guest, pricing.String()},
			{e.outsider, pricing.String()}} {
			if status, _ := c.client.raw("GET", drivePath+c.node+"/linked-tasks", ""); status != http.StatusNotFound {
				t.Errorf("linked tasks of %s: %d", c.node, status)
			}
		}
		// Guests and outsiders reach no link; a task of another workspace is 404.
		for _, client := range []writesClient{e.guest, e.outsider} {
			if status, _ := client.raw("GET", path(task), ""); status != http.StatusNotFound {
				t.Errorf("list: %d", status)
			}
			if status, _ := link(client, task, pricing.String()); status != http.StatusNotFound {
				t.Errorf("link: %d", status)
			}
		}
		otherBase := "/api/v1/workspaces/" + otherWS.String() + "/tasks/" + task + "/drive-links"
		if status, _ := e.owner.raw("GET", otherBase, ""); status != http.StatusNotFound {
			t.Errorf("task under another workspace: %d", status)
		}
		// A member without Drive access may still unlink (and the owner links again).
		if status, _ := e.member.raw("DELETE", path(task)+"/"+secret.String(), ""); status != http.StatusNoContent {
			t.Errorf("unlink without access: %d", status)
		}
		if status, _ := e.member.raw("DELETE", path(task)+"/"+secret.String(), ""); status != http.StatusNotFound {
			t.Errorf("unlink again: %d", status)
		}
		if status, _ := link(e.owner, task, secret.String()); status != http.StatusCreated {
			t.Errorf("link back: %d", status)
		}

		// Rename and move keep the link.
		if _, err := repo.Rename(ctx, e.f.ws, e.f.member, pricing, "Prices.xlsx", now); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.Move(ctx, e.f.ws, e.f.member, pricing, nil, now); err != nil {
			t.Fatal(err)
		}
		if got := items(e.member, task)[0]; got["name"] != "Prices.xlsx" || got["folder_path"] != "" {
			t.Errorf("after rename and move: %v", got)
		}
		// The trash hides the item (also below a trashed folder) until a restore; it cannot be linked meanwhile.
		inner := driveFile(t, repo, e.f.ws, e.f.owner, &sales.ID, "Inner.txt")
		if status, _ := link(e.owner, other, inner.String()); status != http.StatusCreated {
			t.Fatalf("link inner: %d", status)
		}
		if err := repo.Trash(ctx, e.f.ws, e.f.owner, sales.ID, now); err != nil {
			t.Fatal(err)
		}
		if got := names(items(e.owner, task)); !slices.Equal(got, []string{"Prices.xlsx", "Salaries.pdf"}) {
			t.Errorf("after trash: %v", got)
		}
		if got := items(e.owner, other); len(got) != 0 {
			t.Errorf("a file below a trashed folder: %v", got)
		}
		if status, _ := link(e.owner, other, sales.ID.String()); status != http.StatusUnprocessableEntity {
			t.Errorf("link a trashed folder: %d", status)
		}
		if status, _ := e.owner.raw("GET", drivePath+inner.String()+"/linked-tasks", ""); status != http.StatusNotFound {
			t.Errorf("linked tasks of a trashed item: %d", status)
		}
		if _, err := repo.Restore(ctx, e.f.ws, e.f.owner, sales.ID, now); err != nil {
			t.Fatal(err)
		}
		if got := names(items(e.owner, other)); !slices.Equal(got, []string{"Inner.txt"}) {
			t.Errorf("after restore: %v", got)
		}
		// Deleted forever: the link goes with the item.
		if err := repo.Trash(ctx, e.f.ws, e.f.owner, inner, now); err != nil {
			t.Fatal(err)
		}
		if err := repo.Purge(ctx, e.f.ws, e.f.owner, inner, "req", now); err != nil {
			t.Fatal(err)
		}
		if n := e.count(t, "SELECT COUNT(*) FROM task_drive_links WHERE node_id = '"+inner.String()+"'"); n != 0 {
			t.Errorf("links of a purged item: %d", n)
		}

		// The activity names the item only for readers who see it; the audit log stores no name.
		activity := func(client writesClient) []map[string]any {
			t.Helper()
			status, body := client.call("GET", e.base+"/"+task+"/activity?limit=100", "")
			if status != http.StatusOK {
				t.Fatalf("activity: %d %v", status, body)
			}
			var out []map[string]any
			for _, raw := range body["items"].([]any) {
				event := raw.(map[string]any)
				if strings.HasPrefix(event["action"].(string), "task.drive_") {
					out = append(out, event["metadata"].(map[string]any))
				}
			}
			return out
		}
		named := func(events []map[string]any) []string {
			var out []string
			for _, event := range events {
				name, _ := event["drive_name"].(string)
				out = append(out, name)
			}
			slices.Sort(out)
			return out
		}
		if got := named(activity(e.owner)); !slices.Equal(got, []string{"Prices.xlsx", "Salaries.pdf", "Salaries.pdf",
			"Salaries.pdf", "Sales"}) {
			t.Errorf("owner activity: %v", got)
		}
		if got := named(activity(e.member)); !slices.Equal(got, []string{"", "", "", "Prices.xlsx", "Sales"}) {
			t.Errorf("member activity: %v", got)
		}
		if n := e.count(t, "SELECT COUNT(*) FROM audit_events WHERE action LIKE 'task.drive_%' "+
			"AND (metadata_json LIKE '%Pric%' OR metadata_json LIKE '%Salar%')"); n != 0 {
			t.Errorf("names in the audit log: %d", n)
		}

		// A private project hides its task, its links and its place in the item's linked tasks.
		exec(t, e.database, "UPDATE projects SET private = 1 WHERE id = $1", e.f.project)
		if status, _ := e.member.raw("GET", path(task), ""); status != http.StatusNotFound {
			t.Errorf("links of a hidden task: %d", status)
		}
		if status, _ := link(e.member, task, pricing.String()); status != http.StatusNotFound {
			t.Errorf("link to a hidden task: %d", status)
		}
		if status, raw := e.member.raw("GET", drivePath+pricing.String()+"/linked-tasks", ""); status != http.StatusOK ||
			string(raw) != "[]" {
			t.Errorf("linked tasks of a hidden task: %d %s", status, raw)
		}
	})
}

func TestATaskLinksAtMostMaxDriveLinksItems(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		now := timestamp.Now()
		task := e.task()
		for i := range MaxDriveLinks + 1 {
			node := id.New()
			exec(t, e.database, "INSERT INTO drive_nodes (id, workspace_id, kind, name, name_lower, created_at, "+
				"updated_at) VALUES ($1, $2, 'folder', $3, $3, $4, $4)", node, e.f.ws, node.String(), now)
			if i < MaxDriveLinks {
				exec(t, e.database, "INSERT INTO task_drive_links (id, workspace_id, task_id, node_id, created_at) "+
					"VALUES ($1, $2, $3, $4, $5)", id.New(), e.f.ws, task, node, now)
				continue
			}
			status, body := e.owner.call("POST", e.base+"/"+task+"/drive-links", `{"node_id":"`+node.String()+`"}`)
			if status != http.StatusUnprocessableEntity || !strings.Contains(body["detail"].(string), "100") {
				t.Fatalf("link 101: %d %v", status, body)
			}
		}
	})
}
