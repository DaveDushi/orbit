package cloudbrowser_test

// browser_upload on the cloud browser, Orbit's side against the fake host: a batch of Drive files asks one approval
// card (names, size, site) before any file moves; Deny closes it; after the yes all files reach the driver's browser
// in one batch and the step gets only the batch; "Always allow" covers the next batch on that site; a file the driver
// cannot read, a program and a batch over the limits are refused before anything moves; staged /work files go the
// same way and only for their own driver.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/cloudbrowser"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// fakeS3 keeps objects by path (PUT, HEAD, GET); the signature is not checked.
func fakeS3(t *testing.T) *files.S3Bucket {
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = body
		case http.MethodHead, http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
		default:
			w.WriteHeader(http.StatusNotImplemented)
		}
	}))
	t.Cleanup(server.Close)
	bucket, err := files.NewS3Bucket(files.S3Config{Endpoint: server.URL, Bucket: "b", AccessKeyID: "key",
		SecretAccessKey: "s", Region: "auto", PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	return bucket
}

func TestAgentUploadsFilesToTheCloudBrowser(t *testing.T) {
	testdb.EachBackendNamed(t, "go_cloud_browser_upload_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		fake, socket := newFakeHost(t)
		fake.url = "https://www.shop.example/listing/new"
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		chatUploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(chatUploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		storage := files.NewObjectStorage()
		storage.Configure(files.ObjectStorageState{Bucket: fakeS3(t)})
		driveService := drive.NewService(database, storage)
		agents := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test", Drive: driveService})
		agent.Register(router, agents)
		cloud := cloudbrowser.New(database, auth, cloudbrowser.NewClient(socket), &appKey)
		cloudbrowser.Register(router, cloud)
		agents.SetCloudBrowser(cloud)
		defaultAnswer := chat.AnswerApproval
		chat.AnswerApproval = agent.AnswerApproval
		t.Cleanup(func() { chat.AnswerApproval = defaultAnswer })
		server := httptest.NewServer(agent.ScopeLayer(database)(router))
		t.Cleanup(server.Close)
		c := client{t, server}
		must := func(status int, body map[string]any) func(int, string) map[string]any {
			return func(want int, what string) map[string]any {
				t.Helper()
				if status != want {
					t.Fatalf("%s: %d %v", what, status, body)
				}
				return body
			}
		}

		owner := testdb.User(t, database, "david@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		bob := testdb.User(t, database, "bob@example.com")
		bobs := testdb.Workspace(t, database, bob, "Bob's")
		ownerToken := testdb.Session(t, database, owner)
		settings := cloudbrowser.DefaultSettings()
		settings.Enabled = true
		if err := cloud.SaveSettings(ctx, owner, settings, "r"); err != nil {
			t.Fatal(err)
		}
		// the shop is an allowed site; the run has not been allowed yet
		exec(t, database, "INSERT INTO agent_browser_sites (user_id, host, rule, created_at, read_data) VALUES "+
			"($1, 'shop.example', 'allow', 1, 0)", owner)
		put := func(workspaceID, user id.ID, name string, data []byte) string {
			t.Helper()
			node, err := driveService.PutFile(ctx, workspaceID, user, nil, name, "image/jpeg", data, drive.ConflictFail,
				timestamp.Now())
			if err != nil {
				t.Fatal(err)
			}
			return node.ID.String()
		}
		images := []any{}
		for i := range 45 {
			images = append(images, put(workspace, owner, fmt.Sprintf("product-%02d.jpg", i+1),
				[]byte(fmt.Sprintf("jpeg bytes of image %d", i+1))))
		}
		bobsFile := put(bobs, bob, "bobs-private.jpg", []byte("not for David"))
		program := put(workspace, owner, "setup.exe", []byte("MZ"))

		ws := "/api/v1/workspaces/" + workspace.String()
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		ops := must(c.call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": "ops", "kind": "public"}))(200,
			"channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
			map[string]any{"body": "put the photos on the listing", "nonce": id.New().String()}))(200,
			"root")["result"].(map[string]any)["id"].(string)
		key := agent.AgentThreadKey(nil, id.MustParse(root))
		must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
			"workspace_id": workspace, "thread_key": key}))(200, "session")["token"].(string)
		runID := "run-1"
		tool := func(arguments map[string]any) map[string]any {
			t.Helper()
			return must(c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": "browser_upload",
				"arguments": arguments, "conversation_id": ops, "root_message_id": root, "label": "Uploading",
				"run_id": runID}))(200, "browser_upload")
		}
		moved := func() (int, int) {
			fake.mu.Lock()
			defer fake.mu.Unlock()
			count := 0
			for _, batch := range fake.uploads {
				count += len(batch)
			}
			return count, len(fake.steps)
		}
		answer := func(approval, how string) {
			t.Helper()
			must(c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
				"conversation_id": ops, "root_message_id": root, "nonce": "approve:" + approval + ":always",
				"body": "<@" + owner.String() + "> I need your approval to use your cloud browser:\n```\nupload\n```\n" +
					"Reply **yes** in this thread within 30 minutes to allow it once."}))(200, "question")
			must(c.call("POST", ws+"/agent/approvals/"+approval+"/answer", ownerToken, map[string]any{"answer": how}))(200,
				"answer "+how)
		}

		// refused before anything moves: another person's file, a program, too many files, a PC file
		for _, bad := range []struct {
			args map[string]any
			why  string
		}{
			{map[string]any{"ref": "e4", "source": "drive", "file_ids": append([]any{bobsFile}, images[:2]...)}, "not available"},
			{map[string]any{"ref": "e4", "source": "drive", "file_ids": []any{images[0], program}}, "program or script"},
			{map[string]any{"ref": "e4", "source": "drive", "file_ids": make([]any, 101)}, "at most 100"},
			{map[string]any{"ref": "e4", "source": "pc"}, "no PC"},
			{map[string]any{"ref": "e4", "source": "work", "staged": []any{"0123456789abcdef0123456789abcdef"}}, "not staged"},
		} {
			got := tool(bad.args)
			if got["status"] != "refused" || !strings.Contains(strings.ToLower(got["detail"].(string)), strings.ToLower(bad.why)) {
				t.Fatalf("%v: %v", bad.args, got)
			}
		}
		if files, steps := moved(); files != 0 || steps != 0 {
			t.Fatalf("refused uploads moved %d files, %d steps", files, steps)
		}

		// one card for the batch (also the run's question): names, size, the page's site; nothing moves before the yes
		batch := map[string]any{"ref": "e4", "source": "drive", "file_ids": images}
		asked := tool(batch)
		action, _ := asked["action"].(string)
		if asked["status"] != "approval_required" || !strings.HasPrefix(action, "Upload 45 files (product-01.jpg, ") ||
			!strings.Contains(action, "and 40 more;") || !strings.HasSuffix(action, " to shop.example") ||
			!strings.Contains(asked["always_allow"].(string), "uploads files to shop.example") {
			t.Fatalf("question: %v", asked)
		}
		if files, steps := moved(); files != 0 || steps != 0 {
			t.Fatalf("before the yes: %d files, %d steps", files, steps)
		}
		// Deny: the same call asks again (a new card), still nothing moves
		answer(asked["approval_id"].(string), "deny")
		runID = "run-2"
		again := tool(batch)
		if again["status"] != "approval_required" || again["approval_id"] == asked["approval_id"] {
			t.Fatalf("after deny: %v", again)
		}
		if files, steps := moved(); files != 0 || steps != 0 {
			t.Fatalf("after deny: %d files, %d steps", files, steps)
		}
		// Always allow: the new run's call uploads all 45 in one batch
		answer(again["approval_id"].(string), "always")
		runID = "run-3"
		if got := tool(batch); got["status"] != "ok" {
			t.Fatalf("upload: %v", got)
		}
		step := fake.lastStep()
		fake.mu.Lock()
		sent := fake.uploads[fmt.Sprint(step.Args["batch"])]
		fake.mu.Unlock()
		if step.Tool != "browser_upload" || step.Args["ref"] != "e4" || len(step.Args) != 2 || len(sent) != 45 {
			t.Fatalf("step %+v with %d files", step, len(sent))
		}
		for i, file := range sent {
			if file.index != i || file.name != fmt.Sprintf("product-%02d.jpg", i+1) ||
				string(file.data) != fmt.Sprintf("jpeg bytes of image %d", i+1) {
				t.Fatalf("file %d: %d %s %q", i, file.index, file.name, file.data)
			}
		}
		// the audit row names the files and the site
		var metadata string
		if err := database.Pool().QueryRowContext(ctx, "SELECT metadata_json FROM audit_events WHERE action = "+
			"'agent_browser.upload' AND outcome = 'success'").Scan(&metadata); err != nil {
			t.Fatal(err)
		}
		var audit map[string]any
		_ = json.Unmarshal([]byte(metadata), &audit)
		names, _ := audit["file_names"].([]any)
		if !strings.HasPrefix(fmt.Sprint(audit["files"]), "45 files (product-01.jpg") || audit["host"] != "example.com" ||
			len(names) != 45 || names[44] != "product-45.jpg" {
			t.Fatalf("audit: %s", metadata)
		}

		// a /work file: staged by the sidecar for this driver, then uploaded without a card (Always allow on the site)
		stage := func(name, content string) map[string]any {
			t.Helper()
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			part, _ := form.CreateFormFile("file", name)
			_, _ = part.Write([]byte(content))
			_ = form.Close()
			request, _ := http.NewRequest("POST", server.URL+ws+"/agent-tools/browser/files", &body)
			request.Header.Set("Content-Type", form.FormDataContentType())
			request.Header.Set("Authorization", "Bearer "+token)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var out map[string]any
			_ = json.NewDecoder(response.Body).Decode(&out)
			return out
		}
		if got := stage("run.sh", "#!/bin/sh"); got["status"] != "refused" {
			t.Fatalf("a script was staged: %v", got)
		}
		staged := stage("chart.png", "png bytes")
		if staged["status"] != "ok" || staged["size"] != float64(9) {
			t.Fatalf("stage: %v", staged)
		}
		if got := tool(map[string]any{"ref": "e9", "source": "work", "staged": []any{staged["token"]}}); got["status"] != "ok" {
			t.Fatalf("work upload: %v", got)
		}
		step = fake.lastStep()
		fake.mu.Lock()
		sent = fake.uploads[fmt.Sprint(step.Args["batch"])]
		fake.mu.Unlock()
		if len(sent) != 1 || sent[0].name != "chart.png" || string(sent[0].data) != "png bytes" {
			t.Fatalf("work file: %+v", sent)
		}
		// a staged file is used once
		if got := tool(map[string]any{"ref": "e9", "source": "work", "staged": []any{staged["token"]}}); got["status"] != "refused" {
			t.Fatalf("a staged file was used twice: %v", got)
		}
		// a person's session cannot stage (only the agent's)
		request, _ := http.NewRequest("POST", server.URL+ws+"/agent-tools/browser/files", strings.NewReader(""))
		request.Header.Set("Authorization", "Bearer "+ownerToken)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("a person's session staged: %d", response.StatusCode)
		}
		// a site that is not in the driver's list: Allow once on the upload card also lets this run send the form there
		exec(t, database, "DELETE FROM agent_browser_sites WHERE user_id = $1", owner)
		exec(t, database, "DELETE FROM agent_approval_rules WHERE user_id = $1", owner)
		runID = "run-4"
		asked = tool(map[string]any{"ref": "e4", "source": "drive", "file_ids": images[:2]})
		if asked["status"] != "approval_required" {
			t.Fatalf("a new run on a site not in the list: %v", asked)
		}
		answer(asked["approval_id"].(string), "allow")
		runID = "run-5"
		if got := tool(map[string]any{"ref": "e4", "source": "drive", "file_ids": images[:2]}); got["status"] != "ok" {
			t.Fatalf("upload after Allow once: %v", got)
		}
		clicked := must(c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": "browser_click",
			"arguments": map[string]any{"ref": "e5"}, "conversation_id": ops, "root_message_id": root,
			"label": "Sending the form", "run_id": runID}))(200, "click")
		if step := fake.lastStep(); clicked["status"] != "ok" || step.Tool != "browser_click" ||
			!strings.Contains(strings.Join(step.Allowed, ","), "shop.example") {
			t.Fatalf("the form's send after the upload: %v, allowed %v", clicked, step.Allowed)
		}
		// no page open: the question needs the site
		fake.mu.Lock()
		fake.url = "about:blank"
		fake.mu.Unlock()
		if got := tool(map[string]any{"ref": "e4", "source": "drive", "file_ids": images[:1]}); got["status"] != "refused" ||
			!strings.Contains(got["detail"].(string), "Open the page") {
			t.Fatalf("no page: %v", got)
		}
	})
}
