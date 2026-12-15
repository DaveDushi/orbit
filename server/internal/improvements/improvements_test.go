package improvements

// "Suggest a change" for members: approval, My suggestions, screenshots, the author's inbox item, and the CLI next
// to a serving Orbit.

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// pngBytes is the start of a PNG: enough for the type check, which reads the magic bytes only.
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 64)...)

type fixture struct {
	t        *testing.T
	database *db.Database
	router   *httpx.Router
	uploads  *files.UploadService
	ws       id.ID
	// admin is an installation admin; ada and bob are members of ws; gus is only a guest.
	admin, ada, bob, gus                     id.ID
	adminToken, adaToken, bobToken, gusToken string
}

func newFixture(t *testing.T, database *db.Database) *fixture {
	t.Helper()
	f := &fixture{t: t, database: database, router: httpx.NewRouter()}
	mutations := files.NewAttachmentMutationCoordinator()
	blobs := files.NewTieredBlobStore(files.NewLocalBlobStore(t.TempDir()), files.NewObjectStorage(), mutations)
	f.uploads = files.NewUploadService(database, blobs, mutations, files.DefaultUploadLimits())
	Register(f.router, database, session.NewAuthenticator(database, session.SecureCookies()), f.uploads)
	f.admin = testdb.User(t, database, "admin@example.com")
	f.exec("UPDATE users SET installation_admin = 1 WHERE id = $1", f.admin)
	f.ws = testdb.Workspace(t, database, f.admin, "Orbit")
	f.ada = testdb.User(t, database, "ada@example.com")
	testdb.Member(t, database, f.ws, f.ada, "member")
	f.bob = testdb.User(t, database, "bob@example.com")
	testdb.Member(t, database, f.ws, f.bob, "member")
	f.gus = testdb.User(t, database, "gus@example.com")
	testdb.Member(t, database, f.ws, f.gus, "guest")
	f.adminToken, f.adaToken = testdb.Session(t, database, f.admin), testdb.Session(t, database, f.ada)
	f.bobToken, f.gusToken = testdb.Session(t, database, f.bob), testdb.Session(t, database, f.gus)
	f.exec("UPDATE instance_settings SET improvement_requests_enabled = 1 WHERE id = 1")
	return f
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.database.Pool().Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) serve(request *http.Request, token string) *httptest.ResponseRecorder {
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, request)
	return response
}

// call sends JSON as the session of token; it returns the status and the decoded body.
func (f *fixture) call(method, path, token string, body any) (int, map[string]any) {
	f.t.Helper()
	text := ""
	if body != nil {
		encoded, _ := json.Marshal(body)
		text = string(encoded)
	}
	request := httptest.NewRequest(method, path, strings.NewReader(text))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response := f.serve(request, token)
	decoded := map[string]any{}
	if response.Body.Len() > 0 && strings.Contains(response.Header().Get("Content-Type"), "json") {
		if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
			f.t.Fatalf("%s %s: %v: %s", method, path, err, response.Body)
		}
	}
	return response.Code, decoded
}

func requestBody(text, category string) map[string]any {
	return map[string]any{"text": text, "category": category,
		"context": map[string]any{"path": "/tasks", "viewport": "1440x900", "revision": "test"}}
}

// send creates a request with a screenshot (multipart) when image is set.
func (f *fixture) send(token, text string, image []byte) (int, map[string]any) {
	f.t.Helper()
	if image == nil {
		return f.call(http.MethodPost, "/api/v1/improvements", token, requestBody(text, "bug"))
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	payload := requestBody(text, "bug")
	payload["workspace_id"] = f.ws.String()
	encoded, _ := json.Marshal(payload)
	_ = writer.WriteField("request", string(encoded))
	part, _ := writer.CreateFormFile("screenshot", "shot.png")
	_, _ = part.Write(image)
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/improvements", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := f.serve(request, token)
	decoded := map[string]any{}
	_ = json.Unmarshal(response.Body.Bytes(), &decoded)
	return response.Code, decoded
}

func (f *fixture) ids(path, token string) []string {
	f.t.Helper()
	status, body := f.call(http.MethodGet, path, token, nil)
	if status != http.StatusOK {
		f.t.Fatalf("GET %s: %d %v", path, status, body)
	}
	ids := []string{}
	for _, item := range body["items"].([]any) {
		ids = append(ids, item.(map[string]any)["id"].(string))
	}
	return ids
}

// cli runs `orbit improvements …` and returns its output.
func (f *fixture) cli(args ...string) (string, error) {
	return RunCommand(context.Background(), f.database, args, func(context.Context) (BlobOpener, error) {
		return f.uploads, nil
	})
}

func (f *fixture) agentIDs() []string {
	f.t.Helper()
	output, err := f.cli("list", "--json")
	if err != nil {
		f.t.Fatal(err)
	}
	var items []Request
	if err := json.Unmarshal([]byte(output), &items); err != nil {
		f.t.Fatal(err)
	}
	ids := []string{}
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

type inboxItem struct {
	workspace string
	read      bool
	pushed    bool
	actor     *string
}

// inbox is the author's improvement_status item of the request; nil when there is none.
func (f *fixture) inbox(requestID string) *inboxItem {
	f.t.Helper()
	var author string
	if err := f.database.Pool().QueryRow("SELECT author_id FROM improvement_requests WHERE id = $1", requestID).
		Scan(&author); err != nil {
		return nil
	}
	return f.inboxOf(requestID, author)
}

// inboxOf is recipient's improvement_status item of the request; nil when there is none.
func (f *fixture) inboxOf(requestID, recipient string) *inboxItem {
	f.t.Helper()
	var item inboxItem
	var readAt, pushedAt *int64
	err := f.database.Pool().QueryRow("SELECT workspace_id, read_at, pushed_at, actor_user_id FROM notifications "+
		"WHERE kind = 'improvement_status' AND improvement_request_id = $1 AND recipient_user_id = $2",
		requestID, recipient).Scan(&item.workspace, &readAt, &pushedAt, &item.actor)
	if err != nil {
		return nil
	}
	item.read, item.pushed = readAt != nil, pushedAt != nil
	return &item
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func TestMemberRequestsWaitForApproval(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		status, settings := f.call(http.MethodGet, "/api/v1/improvements/settings", f.adaToken, nil)
		if status != http.StatusOK || settings["enabled"] != true || settings["needs_approval"] != true {
			t.Fatalf("member settings: %d %v", status, settings)
		}
		if _, settings := f.call(http.MethodGet, "/api/v1/improvements/settings", f.gusToken, nil); settings["enabled"] != false {
			t.Fatalf("a guest may send: %v", settings)
		}
		if status, _ := f.send(f.gusToken, "From a guest", nil); status != http.StatusForbidden {
			t.Fatalf("guest send: %d", status)
		}

		status, kept := f.send(f.adaToken, "Make the board faster", nil)
		if status != http.StatusCreated || kept["status"] != "pending_approval" || kept["category"] != "bug" {
			t.Fatalf("member send: %d %v", status, kept)
		}
		keptID := kept["id"].(string)
		_, declined := f.send(f.adaToken, "Pink buttons", nil)
		declinedID := declined["id"].(string)
		_, adminOwn := f.send(f.adminToken, "An admin's own idea", nil)
		if adminOwn["status"] != "new" {
			t.Fatalf("an admin's request: %v", adminOwn)
		}

		// Only approved requests and the admins' own reach the agent.
		if agent := f.agentIDs(); contains(agent, keptID) || contains(agent, declinedID) || !contains(agent, adminOwn["id"].(string)) {
			t.Fatalf("the agent sees %v", agent)
		}
		if _, err := f.cli("update", keptID, "--status", "building"); err != ErrNotFound {
			t.Fatalf("CLI update of a pending request: %v", err)
		}
		// A member is no admin: no list, no approval.
		if status, _ := f.call(http.MethodGet, "/api/v1/admin/improvements", f.adaToken, nil); status != http.StatusForbidden {
			t.Fatalf("member admin list: %d", status)
		}
		if status, _ := f.call(http.MethodPost, "/api/v1/admin/improvements/"+keptID+"/approve", f.adaToken, nil); status != http.StatusForbidden {
			t.Fatalf("member approve: %d", status)
		}
		if admin := f.ids("/api/v1/admin/improvements", f.adminToken); !contains(admin, keptID) || !contains(admin, declinedID) {
			t.Fatalf("the admin sees %v", admin)
		}

		status, approved := f.call(http.MethodPost, "/api/v1/admin/improvements/"+keptID+"/approve", f.adminToken, nil)
		if status != http.StatusOK || approved["status"] != "new" {
			t.Fatalf("approve: %d %v", status, approved)
		}
		if status, _ := f.call(http.MethodPost, "/api/v1/admin/improvements/"+keptID+"/approve", f.adminToken, nil); status != http.StatusConflict {
			t.Fatalf("approve twice: %d", status)
		}
		status, refused := f.call(http.MethodPost, "/api/v1/admin/improvements/"+declinedID+"/decline", f.adminToken,
			map[string]any{"note": "Not for now."})
		if status != http.StatusOK || refused["status"] != "declined" || refused["note"] != "Not for now." {
			t.Fatalf("decline: %d %v", status, refused)
		}
		if agent := f.agentIDs(); !contains(agent, keptID) || contains(agent, declinedID) {
			t.Fatalf("after approval the agent sees %v", agent)
		}
		// Both changes told ada, in the workspace she is a member of, as the admin.
		for _, requestID := range []string{keptID, declinedID} {
			item := f.inbox(requestID)
			if item == nil || item.workspace != f.ws.String() || item.read || item.pushed || item.actor == nil ||
				*item.actor != f.admin.String() {
				t.Fatalf("inbox item of %s: %+v", requestID, item)
			}
		}
		if output, err := f.cli("update", keptID, "--status", "building", "--note", "On it"); err != nil ||
			!strings.Contains(output, "building") {
			t.Fatalf("CLI update after approval: %q %v", output, err)
		}
	})
}

func TestMySuggestionsShowOnlyTheirOwn(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		_, own := f.send(f.adaToken, "Ada's idea", pngBytes)
		_, other := f.send(f.bobToken, "Bob's idea", pngBytes)
		ownID, otherID := own["id"].(string), other["id"].(string)
		if mine := f.ids("/api/v1/improvements/mine", f.adaToken); len(mine) != 1 || mine[0] != ownID {
			t.Fatalf("ada's suggestions: %v", mine)
		}
		// Bob's screenshot and request stay hidden from ada, as if they did not exist.
		if status, _ := f.call(http.MethodGet, "/api/v1/improvements/"+otherID+"/screenshot", f.adaToken, nil); status != http.StatusNotFound {
			t.Fatalf("someone else's screenshot: %d", status)
		}
		if status, _ := f.call(http.MethodPost, "/api/v1/improvements/"+otherID+"/withdraw", f.adaToken, nil); status != http.StatusNotFound {
			t.Fatalf("withdraw someone else's: %d", status)
		}
		// Her own pending request she may take back; no inbox item for what she did herself.
		status, withdrawn := f.call(http.MethodPost, "/api/v1/improvements/"+ownID+"/withdraw", f.adaToken, nil)
		if status != http.StatusOK || withdrawn["status"] != "declined" || withdrawn["note"] != WithdrawnNote {
			t.Fatalf("withdraw own: %d %v", status, withdrawn)
		}
		if item := f.inbox(ownID); item != nil {
			t.Fatalf("an inbox item for her own withdrawal: %+v", item)
		}
		// An admin may not approve a withdrawn request.
		if status, _ := f.call(http.MethodPost, "/api/v1/admin/improvements/"+ownID+"/approve", f.adminToken, nil); status != http.StatusConflict {
			t.Fatalf("approve a withdrawn request: %d", status)
		}
		// A member sends at most 20 in 24 hours, withdrawn ones too; an admin has no limit.
		for i := 1; i < MaxMemberRequestsPerDay; i++ {
			if status, body := f.send(f.adaToken, "Another idea", nil); status != http.StatusCreated {
				t.Fatalf("request %d: %d %v", i+1, status, body)
			}
		}
		if status, body := f.send(f.adaToken, "One too many", nil); status != http.StatusTooManyRequests || body["code"] != "too_many_requests" {
			t.Fatalf("request 21: %d %v", status, body)
		}
		if status, _ := f.send(f.bobToken, "Bob is not limited by Ada", nil); status != http.StatusCreated {
			t.Fatalf("bob: %d", status)
		}
	})
}

func TestScreenshotsAreImagesWithALimit(t *testing.T) {
	for _, refused := range [][]byte{
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		[]byte("GIF89a......"),
		{},
		append(append([]byte{}, pngBytes...), make([]byte, MaxScreenshotBytes)...),
	} {
		if _, err := CheckedScreenshot(refused); err == nil {
			t.Fatalf("accepted %q…", refused[:min(len(refused), 16)])
		}
	}
	if mimeType, err := CheckedScreenshot(pngBytes); err != nil || mimeType != "image/png" {
		t.Fatalf("PNG: %q %v", mimeType, err)
	}

	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		if status, body := f.send(f.adaToken, "An SVG", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)); status != http.StatusUnprocessableEntity {
			t.Fatalf("SVG: %d %v", status, body)
		}
		if status, _ := f.send(f.adaToken, "Too big", append(append([]byte{}, pngBytes...), make([]byte, MaxScreenshotBytes)...)); status != http.StatusRequestEntityTooLarge {
			t.Fatalf("too big: %d", status)
		}
		status, created := f.send(f.adaToken, "With a picture", pngBytes)
		if status != http.StatusCreated {
			t.Fatalf("PNG: %d %v", status, created)
		}
		requestID := created["id"].(string)
		shot, _ := created["screenshot"].(map[string]any)
		if shot == nil || shot["content_type"] != "image/png" || shot["url"] != "/api/v1/improvements/"+requestID+"/screenshot" {
			t.Fatalf("screenshot: %v", created["screenshot"])
		}
		for _, token := range []string{f.adaToken, f.adminToken} {
			response := f.serve(httptest.NewRequest(http.MethodGet, shot["url"].(string), nil), token)
			if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" ||
				response.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(response.Body.Bytes(), pngBytes) {
				t.Fatalf("screenshot download: %d %v", response.Code, response.Header())
			}
		}
		// Reconcile keeps the referenced blob.
		var blobID string
		var references int64
		if err := database.Pool().QueryRow("SELECT blob_id FROM improvement_screenshots WHERE request_id = $1",
			requestID).Scan(&blobID); err != nil {
			t.Fatal(err)
		}
		if err := database.Pool().QueryRow(files.BlobReferenceCount, blobID, blobID).Scan(&references); err != nil ||
			references != 1 {
			t.Fatalf("%d references (%v)", references, err)
		}
		// The agent saves it with the CLI once an admin approved the request.
		output := filepath.Join(t.TempDir(), "shot.png")
		if _, err := f.cli("screenshot", requestID, "--output", output); err != ErrNotFound {
			t.Fatalf("CLI screenshot before approval: %v", err)
		}
		f.call(http.MethodPost, "/api/v1/admin/improvements/"+requestID+"/approve", f.adminToken, nil)
		if _, err := f.cli("screenshot", requestID, "--output", output); err != nil {
			t.Fatal(err)
		}
		if saved, _ := os.ReadFile(output); !bytes.Equal(saved, pngBytes) {
			t.Fatalf("saved screenshot: %q", saved)
		}
		if _, err := f.cli("screenshot", requestID, "--output", output); err == nil {
			t.Fatal("the CLI wrote over an existing file")
		}
	})
}

func TestStatusChangesNotifyTheAuthor(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		_, created := f.send(f.adaToken, "Dark mode", nil)
		requestID := created["id"].(string)
		f.call(http.MethodPost, "/api/v1/admin/improvements/"+requestID+"/approve", f.adminToken, nil)
		// The push service claims and reads the item.
		f.exec("UPDATE notifications SET read_at = 1, pushed_at = 1 WHERE improvement_request_id = $1", requestID)

		if _, err := f.cli("update", requestID, "--status", "live", "--note", "Deployed", "--link", "abc123"); err != nil {
			t.Fatal(err)
		}
		item := f.inbox(requestID)
		if item == nil || item.read || item.pushed || item.actor != nil {
			t.Fatalf("after the CLI update: %+v", item)
		}
		var count int
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM notifications WHERE improvement_request_id = $1 "+
			"AND recipient_user_id = $2", requestID, f.ada).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%d items (%v): one item for each request", count, err)
		}
		// The same values again change nothing: no new notice.
		f.exec("UPDATE notifications SET read_at = 1, pushed_at = 1 WHERE improvement_request_id = $1", requestID)
		if _, err := f.cli("update", requestID, "--status", "live"); err != nil {
			t.Fatal(err)
		}
		if item := f.inbox(requestID); item == nil || !item.read || !item.pushed {
			t.Fatalf("a no-op update notified: %+v", item)
		}
		// A note change alone does.
		if _, err := f.cli("update", requestID, "--status", "live", "--note", "Deployed on Monday"); err != nil {
			t.Fatal(err)
		}
		if item := f.inbox(requestID); item == nil || item.read || item.pushed {
			t.Fatalf("a note change did not notify: %+v", item)
		}

		// Without any workspace the author gets no inbox item, and the change still works.
		f.exec("DELETE FROM memberships WHERE user_id = $1", f.bob)
		_, lonely := f.send(f.adminToken, "From the admin", nil)
		f.exec("UPDATE improvement_requests SET author_id = $1 WHERE id = $2", f.bob, lonely["id"])
		if _, err := f.cli("update", lonely["id"].(string), "--status", "building"); err != nil {
			t.Fatal(err)
		}
		if item := f.inbox(lonely["id"].(string)); item != nil {
			t.Fatalf("an item without a workspace: %+v", item)
		}
	})
}

// The CLI opens the database next to a serving Orbit, which holds the <database>.lock (SQLite).
func TestCLIWorksWhileOrbitRuns(t *testing.T) {
	if testdb.OnPostgres() {
		// Postgres servers share their lock: TestPostgresBesideOpensNextToTheServer covers the open.
		t.Skip("covered by internal/platform/db on Postgres")
	}
	serving := testdb.Sqlite(t)
	f := newFixture(t, serving)
	_, created := f.send(f.adminToken, "Show due dates", nil)
	config := db.NewConfig(serving.Path())
	config.Access = db.Beside
	cli, err := db.Open(context.Background(), config)
	if err != nil {
		t.Fatalf("open next to the server: %v", err)
	}
	defer cli.Close()
	output, err := RunCommand(context.Background(), cli, []string{"update", created["id"].(string), "--status", "review"}, nil)
	if err != nil || !strings.Contains(output, "review") {
		t.Fatalf("update: %q %v", output, err)
	}
	output, err = RunCommand(context.Background(), cli, []string{"list"}, nil)
	if err != nil || !strings.Contains(output, "review") || !strings.Contains(output, "bug") {
		t.Fatalf("list: %q %v", output, err)
	}
	if _, status := f.call(http.MethodGet, "/api/v1/improvements/mine", f.adminToken, nil); status["items"].([]any)[0].(map[string]any)["status"] != "review" {
		t.Fatalf("the server does not see the CLI's change: %v", status)
	}
}

// A member's request that waits for approval tells every installation admin (an inbox item with the author as actor),
// counts as pending, and the admins' items show as read once one of them approved or declined it.
func TestAdminsAreToldWhatWaitsForApproval(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		second := testdb.User(t, database, "admin2@example.com")
		f.exec("UPDATE users SET installation_admin = 1 WHERE id = $1", second)
		// An admin outside every workspace has no inbox: no item, and sending still works.
		lonely := testdb.User(t, database, "admin3@example.com")
		f.exec("UPDATE users SET installation_admin = 1 WHERE id = $1", lonely)
		testdb.Member(t, database, f.ws, second, "member")

		_, created := f.send(f.adaToken, "Show due dates\nOn the board cards", nil)
		requestID := created["id"].(string)
		for _, admin := range []string{f.admin.String(), second.String()} {
			item := f.inboxOf(requestID, admin)
			if item == nil || item.read || item.pushed || item.workspace != f.ws.String() || item.actor == nil || *item.actor != f.ada.String() {
				t.Fatalf("admin %s: %+v", admin, item)
			}
		}
		if item := f.inboxOf(requestID, lonely.String()); item != nil {
			t.Fatalf("an admin without a workspace: %+v", item)
		}
		// The author gets nothing for sending, and an admin's own request waits for nobody.
		if item := f.inbox(requestID); item != nil {
			t.Fatalf("the author was told of their own request: %+v", item)
		}
		_, own := f.send(f.adminToken, "An admin's idea", nil)
		if item := f.inboxOf(own["id"].(string), second.String()); item != nil {
			t.Fatalf("an admin's own request: %+v", item)
		}
		_, settings := f.call(http.MethodGet, "/api/v1/admin/improvements/settings", f.adminToken, nil)
		if settings["pending_count"] != float64(1) {
			t.Fatalf("pending count: %v", settings)
		}

		f.call(http.MethodPost, "/api/v1/admin/improvements/"+requestID+"/approve", f.adminToken, nil)
		for _, admin := range []string{f.admin.String(), second.String()} {
			if item := f.inboxOf(requestID, admin); item == nil || !item.read {
				t.Fatalf("admin %s after approval: %+v", admin, item)
			}
		}
		// The author is told of the approval.
		if item := f.inbox(requestID); item == nil || item.read || item.actor == nil || *item.actor != f.admin.String() {
			t.Fatalf("the author after approval: %+v", item)
		}
		if _, settings := f.call(http.MethodGet, "/api/v1/admin/improvements/settings", f.adminToken, nil); settings["pending_count"] != float64(0) {
			t.Fatalf("pending count after approval: %v", settings)
		}
	})
}
