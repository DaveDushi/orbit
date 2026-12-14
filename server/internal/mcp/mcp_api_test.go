package mcp_test

// Behavior of /mcp on SQLite and Postgres (the API tests of the 0.5.1 server): credentials,
// scopes, the project grant, versions, docs scopes and the token rules.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/databases"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/oauth"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/search"
	"github.com/coollabsio/orbit/server/internal/teamspaces"
	"github.com/coollabsio/orbit/server/internal/testdb"
	"github.com/coollabsio/orbit/server/internal/tokenapi"
)

const origin = "http://orbit.test"

type fixture struct {
	t           *testing.T
	database    *db.Database
	router      *httpx.Router
	tokens      *apitokens.Store
	ownerID     id.ID
	workspaceID id.ID
}

func eachBackend(t *testing.T, test func(t *testing.T, f *fixture)) {
	testdb.EachBackendNamed(t, "go_d8b_mcp_", func(t *testing.T, database *db.Database) {
		router := httpx.NewRouter()
		tokens := apitokens.NewStore(database)
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		server := mcp.NewServer(tokens, oauth.New(database, origin),
			mcp.NewTools(mcp.NewCalls(tokenapi.New(database, origin).WithUploads(uploads).
				WithSearch(search.NewService(database, chat.NewStore(database), nil)))), origin, "test")
		mcp.Register(router, server)
		ownerID := testdb.User(t, database, "owner@example.com")
		workspaceID := testdb.Workspace(t, database, ownerID, "Orbit")
		tx, err := database.Pool().BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := teamspaces.InsertDefault(context.Background(), tx, workspaceID, ownerID, timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		test(t, &fixture{t: t, database: database, router: router, tokens: tokens, ownerID: ownerID,
			workspaceID: workspaceID})
	})
}

// token issues an API token of the owner.
func (f *fixture) token(projects apitokens.Projects, serviceAccount bool, scopes ...apitokens.Scope) (apitokens.Issued, error) {
	return f.tokens.Create(context.Background(), f.workspaceID, f.ownerID, "test", projects, scopes, serviceAccount,
		nil, "test", timestamp.Now())
}

func (f *fixture) mustToken(projects apitokens.Projects, scopes ...apitokens.Scope) apitokens.Issued {
	f.t.Helper()
	issued, err := f.token(projects, false, scopes...)
	if err != nil {
		f.t.Fatal(err)
	}
	return issued
}

// post sends one JSON-RPC request and returns the status and the decoded body.
func (f *fixture) post(token string, body string) (int, map[string]any) {
	f.t.Helper()
	request := httptest.NewRequest(http.MethodPost, origin+"/mcp", strings.NewReader(body))
	request.Header.Set("content-type", "application/json")
	request.Header.Set("accept", "application/json, text/event-stream")
	if token != "" {
		request.Header.Set("authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	f.router.ServeHTTP(recorder, request)
	raw, _ := io.ReadAll(recorder.Body)
	var out map[string]any
	_ = json.Unmarshal(bytes.TrimSpace(raw), &out)
	return recorder.Code, out
}

// call runs a tool: the structured result, the refusal text, or the protocol error message.
type outcome struct {
	result  map[string]any
	refusal string
	error   string
}

func (f *fixture) call(token, tool string, args any) outcome {
	f.t.Helper()
	encoded, _ := json.Marshal(args)
	status, body := f.post(token, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`,
		tool, encoded))
	if status != http.StatusOK {
		f.t.Fatalf("%s: status %d, body %v", tool, status, body)
	}
	if rpcErr, ok := body["error"].(map[string]any); ok {
		return outcome{error: rpcErr["message"].(string)}
	}
	result := body["result"].(map[string]any)
	if result["isError"] == true {
		content := result["content"].([]any)[0].(map[string]any)
		return outcome{refusal: content["text"].(string)}
	}
	structured, _ := result["structuredContent"].(map[string]any)
	return outcome{result: structured}
}

func (f *fixture) ok(token, tool string, args any) map[string]any {
	f.t.Helper()
	got := f.call(token, tool, args)
	if got.result == nil {
		f.t.Fatalf("%s: refusal %q, error %q", tool, got.refusal, got.error)
	}
	return got.result
}

// project creates a project with an all-projects writer and returns its id and first status.
func (f *fixture) project(writer, key string) (projectID, statusID string) {
	f.t.Helper()
	created := f.ok(writer, "create_project", map[string]any{"name": "Project " + key, "key": key})
	projectID = created["id"].(string)
	statuses := f.ok(writer, "list_task_statuses", map[string]any{"project_id": projectID})
	return projectID, statuses["items"].([]any)[0].(map[string]any)["id"].(string)
}

func TestCredentialsAreCheckedOnEveryRequest(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		list := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects","arguments":{}}}`
		if status, _ := f.post("", list); status != http.StatusUnauthorized {
			t.Errorf("no token: status %d", status)
		}
		if status, _ := f.post("orb_not_a_token", list); status != http.StatusUnauthorized {
			t.Errorf("unknown token: status %d", status)
		}
		issued := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead)
		if status, _ := f.post(issued.Token, list); status != http.StatusOK {
			t.Errorf("valid token: status %d", status)
		}
		if err := f.tokens.Revoke(context.Background(), f.workspaceID, issued.ID, f.ownerID, "test",
			timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if status, _ := f.post(issued.Token, list); status != http.StatusUnauthorized {
			t.Errorf("revoked token: status %d", status)
		}
		expired := timestamp.Now() - 1
		old, err := f.tokens.Create(context.Background(), f.workspaceID, f.ownerID, "old", apitokens.Projects{All: true},
			[]apitokens.Scope{apitokens.TasksRead}, false, &expired, "test", timestamp.Now())
		if err != nil {
			t.Fatal(err)
		}
		if status, _ := f.post(old.Token, list); status != http.StatusUnauthorized {
			t.Errorf("expired token: status %d", status)
		}
	})
}

func TestWritesNeedScopesAndStayInTheGrant(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		writer := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead, apitokens.TasksWrite).Token
		mine, mineStatus := f.project(writer, "MINE")
		other, otherStatus := f.project(writer, "OTHER")
		mineID, _ := id.Parse(mine)
		limited := f.mustToken(apitokens.Projects{Only: []id.ID{mineID}}, apitokens.TasksRead, apitokens.TasksWrite).Token
		reader := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead).Token

		if got := f.call(reader, "create_task", map[string]any{"project_id": mine, "status_id": mineStatus, "title": "x"}); got.error != "Connection lacks the required permission" {
			t.Errorf("read token writes: %+v", got)
		}
		if got := f.call(limited, "create_project", map[string]any{"name": "New", "key": "NEW"}); !strings.HasPrefix(got.refusal, "Creating a project needs a connection approved for all projects") {
			t.Errorf("limited token creates a project: %+v", got)
		}
		hidden := f.ok(writer, "create_task", map[string]any{"project_id": other, "status_id": otherStatus, "title": "Hidden"})
		if got := f.call(limited, "get_task", map[string]any{"task_id": hidden["id"]}); got.refusal != "Task resource is not available" {
			t.Errorf("limited token reads another project's task: %+v", got)
		}
		if got := f.call(limited, "create_task", map[string]any{"project_id": other, "status_id": otherStatus, "title": "x"}); got.refusal != "Resource is not available" {
			t.Errorf("limited token writes in another project: %+v", got)
		}
		projects := f.ok(limited, "list_projects", map[string]any{})["items"].([]any)
		if len(projects) != 1 || projects[0].(map[string]any)["id"] != mine {
			t.Errorf("limited token lists %v", projects)
		}

		task := f.ok(limited, "create_task", map[string]any{"project_id": mine, "status_id": mineStatus, "title": "Mine"})
		if got := f.call(limited, "update_task", map[string]any{"task_id": task["id"], "expected_version": 1, "title": "Stale"}); got.refusal != "Task version changed; read the task again before retrying" {
			t.Errorf("stale update: %+v", got)
		}
		updated := f.ok(limited, "update_task", map[string]any{"task_id": task["id"], "expected_version": task["version"], "title": "Renamed"})
		if updated["title"] != "Renamed" {
			t.Errorf("update: %v", updated)
		}
		if got := f.call(limited, "update_task", map[string]any{"task_id": task["id"], "expected_version": task["version"], "bogus": 1}); got.error != "Invalid tool arguments" {
			t.Errorf("unknown argument: %+v", got)
		}
		if got := f.call(limited, "no_such_tool", map[string]any{}); got.error != "Unknown tool" {
			t.Errorf("unknown tool: %+v", got)
		}
		read := f.ok(reader, "get_task", map[string]any{"task_id": task["id"]})
		if read["title"] != "Renamed" {
			t.Errorf("unknown argument changed the task: %v", read)
		}
	})
}

func TestDocsNeedExplicitScopes(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		tasksOnly := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead).Token
		docsRead := f.mustToken(apitokens.Projects{}, apitokens.DocsRead).Token
		docsWrite := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite).Token
		if got := f.call(tasksOnly, "list_docs", map[string]any{}); got.error != "Connection lacks the required permission" {
			t.Errorf("tasks token lists docs: %+v", got)
		}
		if got := f.call(docsRead, "create_doc", map[string]any{"title": "x"}); got.error != "Connection lacks the required permission" {
			t.Errorf("docs:read token writes: %+v", got)
		}
		created := f.ok(docsWrite, "create_doc", map[string]any{"title": "Plan", "markdown": "Some **bold** text"})
		read := f.ok(docsRead, "get_doc", map[string]any{"page_id": created["id"]})
		if read["title"] != "Plan" || !strings.Contains(read["markdown"].(string), "**bold**") {
			t.Errorf("get_doc: %v", read)
		}
		if _, err := f.token(apitokens.Projects{}, true, apitokens.DocsRead); err == nil {
			t.Error("a service account got a docs scope")
		}
	})
}

// Fork (S8c): the docs:manage tools run the token API's docs:write calls (doc locks, moves, deletes); a token with
// docs:write and docs:manage may use them, a token with docs:write only may not.
func TestDocsManageTools(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		manager := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite, apitokens.DocsManage).Token
		writer := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite).Token
		doc := f.ok(manager, "create_doc", map[string]any{"title": "Locked soon"})
		if got := f.call(writer, "set_doc_lock", map[string]any{"page_id": doc["id"], "locked": true}); got.error != "Connection lacks the required permission" {
			t.Errorf("docs:write locks: %+v", got)
		}
		locked := f.ok(manager, "set_doc_lock", map[string]any{"page_id": doc["id"], "locked": true})
		if locked["locked_at"] == nil {
			t.Errorf("set_doc_lock: %v", locked)
		}
		if got := f.call(writer, "update_doc", map[string]any{"page_id": doc["id"], "expected_version": locked["version"], "title": "x"}); got.refusal != "Document is locked" {
			t.Errorf("update of a locked doc: %+v", got)
		}
		unlocked := f.ok(manager, "set_doc_lock", map[string]any{"page_id": doc["id"], "locked": false})
		if got := f.ok(manager, "delete_doc", map[string]any{"page_id": doc["id"], "expected_version": unlocked["version"]}); got["deleted"] != true {
			t.Errorf("delete_doc: %v", got)
		}
	})
}

func TestTokenProjects(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		if _, err := f.token(apitokens.Projects{}, false, apitokens.TasksRead); err == nil {
			t.Error("a task scope without projects was accepted")
		}
		docsOnly := f.mustToken(apitokens.Projects{}, apitokens.DocsRead)
		if len(docsOnly.ProjectIDs) != 0 {
			t.Errorf("a docs token stores projects: %v", docsOnly.ProjectIDs)
		}
		all := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead, apitokens.TasksWrite).Token
		// The owner's list has no creator filter: a NULL parameter that Postgres must be able to type.
		if listed, err := f.tokens.List(context.Background(), f.workspaceID, f.ownerID); err != nil || len(listed) != 2 {
			t.Errorf("list: %d tokens, %v", len(listed), err)
		}
		before := len(f.ok(all, "list_projects", map[string]any{})["items"].([]any))
		f.project(all, "LATER")
		after := f.ok(all, "list_projects", map[string]any{})["items"].([]any)
		if len(after) != before+1 {
			t.Errorf("all-projects token sees %d projects after a create, %d before", len(after), before)
		}
	})
}

// toolNames lists the tools a token sees.
func (f *fixture) toolNames(token string) []string {
	f.t.Helper()
	status, body := f.post(token, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	result, ok := body["result"].(map[string]any)
	if status != http.StatusOK || !ok {
		f.t.Fatalf("tools/list: status %d, body %v", status, body)
	}
	names := []string{}
	for _, tool := range result["tools"].([]any) {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return names
}

func TestSearchIsListedForAReadScopeAndFindsOnlyApprovedProjects(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		writer := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead, apitokens.TasksWrite).Token
		approved, approvedStatus := f.project(writer, "MINE")
		other, otherStatus := f.project(writer, "OTHER")
		task := f.ok(writer, "create_task", map[string]any{"project_id": approved, "status_id": approvedStatus,
			"title": "Approved task"})["id"].(string)
		otherTask := f.ok(writer, "create_task", map[string]any{"project_id": other, "status_id": otherStatus,
			"title": "Secret task"})["id"].(string)
		approvedID, _ := id.Parse(approved)
		issued := f.mustToken(apitokens.Projects{Only: []id.ID{approvedID}}, apitokens.TasksRead)
		token := issued.Token

		if !slices.Contains(f.toolNames(token), "search") {
			t.Fatal("search is not listed for a tasks:read token")
		}
		found, _ := json.Marshal(f.ok(token, "search", map[string]any{"query": "task"}))
		if !strings.Contains(string(found), task) || strings.Contains(string(found), otherTask) {
			t.Errorf("search finds %s", found)
		}
		found, _ = json.Marshal(f.ok(token, "search", map[string]any{"query": "task", "section": "tasks"}))
		if !strings.Contains(string(found), "Approved task") {
			t.Errorf("tasks section finds %s", found)
		}

		if bad := f.call(token, "search", map[string]any{"query": strings.Repeat("a", 201)}); bad.result != nil {
			t.Errorf("a 201-character query: %v", bad.result)
		}

		// Fork: no token holds a mail scope (apitokens.AllScopes), so a Drive-only token has no search
		driveOnly := f.mustToken(apitokens.Projects{All: true}, apitokens.DriveRead).Token
		if slices.Contains(f.toolNames(driveOnly), "search") {
			t.Fatal("search is listed for a drive:read token")
		}

		// a token without a read scope has no search
		if _, err := f.database.Pool().ExecContext(context.Background(),
			"UPDATE api_tokens SET scopes = 'drive:read' WHERE id = $1", issued.ID.String()); err != nil {
			t.Fatal(err)
		}
		if names := f.toolNames(token); slices.Contains(names, "search") {
			t.Errorf("search is listed without a read scope: %v", names)
		}
		if refused := f.call(token, "search", map[string]any{"query": "task"}); refused.result != nil {
			t.Errorf("search without a read scope: %v", refused.result)
		}
	})
}

// query_database on a database above the memory engine's limit (lowered here) refuses a query that only the
// memory engine runs, and answers "indexing" while keys are missing (spec 9.21).
func TestQueryDatabaseRefusesMemoryOnlyQueriesOfALargeDatabase(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		write := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite).Token
		created := f.ok(write, "create_database", map[string]any{"title": "Tracker",
			"properties": []any{map[string]any{"name": "Points", "type": "number"}}})
		databaseID := created["id"].(string)
		f.ok(write, "create_database_property", map[string]any{"database_id": databaseID, "name": "Today",
			"type": "formula", "config": map[string]any{"expression": "format(today())"}})
		for i := range 3 {
			f.ok(write, "create_database_row", map[string]any{"database_id": databaseID,
				"title": fmt.Sprintf("R%d", i), "values": map[string]any{"Points": i}})
		}
		databases.LowerMemoryEngineRows(id.MustParse(databaseID), 2)
		sorted := f.ok(write, "query_database", map[string]any{"database_id": databaseID,
			"sorts": []any{map[string]any{"property_id": "Points", "direction": "desc"}}, "limit": 1})
		if sorted["total"] != 3.0 {
			t.Errorf("SQL query: %v", sorted)
		}
		refused := f.call(write, "query_database", map[string]any{"database_id": databaseID,
			"sorts": []any{map[string]any{"property_id": "Today"}}})
		if !strings.HasPrefix(refused.refusal, `Sort by "Today" (`) ||
			!strings.HasSuffix(refused.refusal, " is not supported in a database this large. Send the query without that term.") {
			t.Errorf("memory-only query: %+v", refused)
		}
		if _, err := f.database.Pool().ExecContext(context.Background(),
			"UPDATE pages SET title_key = NULL WHERE parent_id = $1", databaseID); err != nil {
			t.Fatal(err)
		}
		indexing := f.call(write, "query_database", map[string]any{"database_id": databaseID})
		if indexing.refusal != databases.IndexingDetail {
			t.Errorf("keys missing: %+v", indexing)
		}
	})
}

// read_task_attachment returns an image of an approved task as MCP image content, and nothing for another
// project's task, another task's file, a revoked token, a deleted file, a non-image or a file above the limit.
func TestReadTaskAttachmentReturnsImages(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		// Fork: deleting a file needs tasks:manage.
		writer := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead, apitokens.TasksWrite, apitokens.TasksManage).Token
		mine, mineStatus := f.project(writer, "IMG")
		other, otherStatus := f.project(writer, "HID")
		task := f.ok(writer, "create_task", map[string]any{"project_id": mine, "status_id": mineStatus, "title": "Shot"})
		sibling := f.ok(writer, "create_task", map[string]any{"project_id": mine, "status_id": mineStatus, "title": "Other"})
		hidden := f.ok(writer, "create_task", map[string]any{"project_id": other, "status_id": otherStatus, "title": "Hidden"})
		upload := func(taskID any, name string, data []byte) string {
			file := f.ok(writer, "upload_task_attachment", map[string]any{"task_id": taskID, "filename": name,
				"content_base64": base64.StdEncoding.EncodeToString(data)})
			return file["id"].(string)
		}
		png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89"),
			bytes.Repeat([]byte{0}, 2000)...)
		image := upload(task["id"], "shot.png", png)
		text := upload(task["id"], "notes.txt", []byte("plain notes, not an image"))
		hiddenImage := upload(hidden["id"], "hidden.png", png)

		mineID := id.MustParse(mine)
		reader := f.mustToken(apitokens.Projects{Only: []id.ID{mineID}}, apitokens.TasksRead)
		read := func(taskID any, attachmentID string) map[string]any {
			encoded, _ := json.Marshal(map[string]any{"task_id": taskID, "attachment_id": attachmentID})
			_, body := f.post(reader.Token, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_task_attachment","arguments":%s}}`, encoded))
			return body
		}
		content := read(task["id"], image)["result"].(map[string]any)["content"].([]any)[0].(map[string]any)
		if content["type"] != "image" || content["mimeType"] != "image/png" ||
			content["data"] != base64.StdEncoding.EncodeToString(png) {
			t.Errorf("approved image: %v", content)
		}

		refused := func(name string, taskID any, attachmentID, want string) {
			t.Helper()
			got := f.call(reader.Token, "read_task_attachment", map[string]any{"task_id": taskID, "attachment_id": attachmentID})
			if got.refusal != want {
				t.Errorf("%s: %+v", name, got)
			}
		}
		refused("other project", hidden["id"], hiddenImage, "Task resource is not available")
		refused("file of another task", sibling["id"], image, "Resource is not available")
		refused("not an image", task["id"], text, "The file is not a PNG, JPEG, GIF or WebP image; use download_task_attachment")
		mcp.LowerMaxImageBytes(t.Cleanup, 1024)
		refused("too large", task["id"], image, "The file is larger than 0 MiB; use download_task_attachment for its download_path")
		mcp.LowerMaxImageBytes(t.Cleanup, 3*1024*1024)

		f.ok(writer, "delete_task_attachment", map[string]any{"task_id": task["id"], "attachment_id": image})
		if got := f.call(reader.Token, "read_task_attachment", map[string]any{"task_id": task["id"], "attachment_id": image}); got.refusal != "Resource is not available" {
			t.Errorf("deleted file: %+v", got)
		}
		second := upload(task["id"], "again.png", png)
		if err := f.tokens.Revoke(context.Background(), f.workspaceID, reader.ID, f.ownerID, "test", timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(map[string]any{"task_id": task["id"], "attachment_id": second})
		if status, _ := f.post(reader.Token, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_task_attachment","arguments":%s}}`, encoded)); status != http.StatusUnauthorized {
			t.Errorf("revoked token: status %d", status)
		}
	})
}

// read_doc_file returns an image of a doc as MCP image content, and nothing for another doc's file, a non-image
// or a connection without docs access.
func TestReadDocFileReturnsImages(t *testing.T) {
	eachBackend(t, func(t *testing.T, f *fixture) {
		write := f.mustToken(apitokens.Projects{}, apitokens.DocsRead, apitokens.DocsWrite).Token
		doc := f.ok(write, "create_doc", map[string]any{"title": "Photos"})
		other := f.ok(write, "create_doc", map[string]any{"title": "Other"})
		upload := func(name string, data []byte) string {
			file := f.ok(write, "upload_doc_file", map[string]any{"page_id": doc["id"], "filename": name,
				"content_base64": base64.StdEncoding.EncodeToString(data)})
			return file["id"].(string)
		}
		gif := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
		image := upload("dot.gif", gif)
		text := upload("notes.txt", []byte("plain notes, not an image"))

		reader := f.mustToken(apitokens.Projects{}, apitokens.DocsRead).Token
		encoded, _ := json.Marshal(map[string]any{"page_id": doc["id"], "file_id": image})
		_, body := f.post(reader, fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_doc_file","arguments":%s}}`, encoded))
		content := body["result"].(map[string]any)["content"].([]any)[0].(map[string]any)
		if content["type"] != "image" || content["mimeType"] != "image/gif" ||
			content["data"] != base64.StdEncoding.EncodeToString(gif) {
			t.Errorf("doc image: %v", content)
		}
		if got := f.call(reader, "read_doc_file", map[string]any{"page_id": other["id"], "file_id": image}); got.result != nil || got.refusal == "" {
			t.Errorf("file of another doc: %+v", got)
		}
		if got := f.call(reader, "read_doc_file", map[string]any{"page_id": doc["id"], "file_id": text}); got.refusal != "The file is not a PNG, JPEG, GIF or WebP image; use download_doc_file" {
			t.Errorf("not an image: %+v", got)
		}
		tasksOnly := f.mustToken(apitokens.Projects{All: true}, apitokens.TasksRead).Token
		if got := f.call(tasksOnly, "read_doc_file", map[string]any{"page_id": doc["id"], "file_id": image}); got.error != "Connection lacks the required permission" {
			t.Errorf("tasks-only token: %+v", got)
		}
	})
}
