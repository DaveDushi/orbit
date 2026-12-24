package cloudbrowser_test

// Orbit's side of the cloud browser against a fake browser host: who may use it, which browser an agent step goes
// to, the driver's questions (approval cards that only the owner can answer), Take over and Stop, the "Always allow" rules and
// the audit row, and the owner-only routes (agent sessions refused; the user id always comes from the session).

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/cloudbrowser"
	"github.com/coollabsio/orbit/server/internal/cloudbrowser/host"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/session"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

const secret = "0123456789abcdef0123456789abcdef-test"

var appKey = [32]byte{9}

// fakeHost is the browser host's API: it records the starts and steps, and answers steps with result.
type fakeHost struct {
	mu      sync.Mutex
	starts  []string
	steps   []host.Step
	running map[string]bool
	result  func(host.Step) host.StepResult
	// live: the text messages that reached the host's live socket
	live []string
	// url: the active tab's address; uploads: the files that reached it, per batch (in order)
	url     string
	uploads map[string][]fakeUpload
}

type fakeUpload struct {
	index int
	name  string
	data  []byte
}

func newFakeHost(t *testing.T) (*fakeHost, string) {
	t.Helper()
	fake := &fakeHost{running: map[string]bool{}, url: "about:blank", uploads: map[string][]fakeUpload{}, result: func(step host.Step) host.StepResult {
		return host.StepResult{Status: "ok", URL: "https://example.com/", Title: "Example", Text: "- heading \"Example\""}
	}}
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("POST /v1/browsers/{user}/start", func(w http.ResponseWriter, r *http.Request) {
		var request host.StartRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		fake.mu.Lock()
		fake.starts = append(fake.starts, r.PathValue("user"))
		fake.running[r.PathValue("user")] = true
		fake.mu.Unlock()
		if len(request.Key) != 44 || request.MaxConcurrent < 1 || request.MemoryMB < 512 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fake.mu.Lock()
		address := fake.url
		fake.mu.Unlock()
		reply(w, host.Info{User: r.PathValue("user"), Running: true, State: &host.State{URL: address}})
	})
	mux.HandleFunc("PUT /v1/browsers/{user}/uploads/{batch}/{index}", func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		index, _ := strconv.Atoi(r.PathValue("index"))
		fake.mu.Lock()
		fake.uploads[r.PathValue("batch")] = append(fake.uploads[r.PathValue("batch")],
			fakeUpload{index, r.URL.Query().Get("name"), data})
		fake.mu.Unlock()
		reply(w, map[string]any{})
	})
	mux.HandleFunc("GET /v1/browsers/{user}", func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		running := fake.running[r.PathValue("user")]
		fake.mu.Unlock()
		reply(w, host.Info{User: r.PathValue("user"), Running: running})
	})
	mux.HandleFunc("GET /v1/browsers", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"browsers": []host.Info{}})
	})
	mux.HandleFunc("POST /v1/browsers/{user}/step", func(w http.ResponseWriter, r *http.Request) {
		var step host.Step
		_ = json.NewDecoder(r.Body).Decode(&step)
		fake.mu.Lock()
		fake.steps = append(fake.steps, step)
		answer := fake.result
		fake.mu.Unlock()
		reply(w, answer(step))
	})
	mux.HandleFunc("GET /v1/browsers/{user}/live", func(w http.ResponseWriter, r *http.Request) {
		socket, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer socket.Close()
		_ = socket.WriteMessage(websocket.BinaryMessage, []byte{0xff, 0xd8, 0xff})
		for {
			_, data, err := socket.ReadMessage()
			if err != nil {
				return
			}
			fake.mu.Lock()
			fake.live = append(fake.live, string(data))
			fake.mu.Unlock()
		}
	})
	mux.HandleFunc("GET /v1/browsers/{user}/human-check", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"check": ""})
	})
	socket := filepath.Join(t.TempDir(), "host.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return fake, socket
}

func (f *fakeHost) lastStep() host.Step {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.steps[len(f.steps)-1]
}

type client struct {
	t      *testing.T
	server *httptest.Server
}

func (c client) call(method, path, token string, body any) (int, map[string]any) {
	c.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	} else {
		reader = bytes.NewReader(nil)
	}
	request, _ := http.NewRequest(method, c.server.URL+path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(response.Body).Decode(&out)
	return response.StatusCode, out
}

func exec(t *testing.T, database *db.Database, query string, args ...any) {
	t.Helper()
	if _, err := database.Pool().ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func TestAccessAndBackendChoice(t *testing.T) {
	testdb.EachBackendNamed(t, "go_cloud_browser_access_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		_, socket := newFakeHost(t)
		service := cloudbrowser.New(database, session.NewAuthenticator(database, session.SecureCookies()),
			cloudbrowser.NewClient(socket), &appKey)
		owner := testdb.User(t, database, "owner@example.com")
		workspace := testdb.Workspace(t, database, owner, "Acme")
		member := testdb.User(t, database, "member@example.com")
		testdb.Member(t, database, workspace, member, "member")
		guest := testdb.User(t, database, "guest@example.com")
		testdb.Member(t, database, workspace, guest, "guest")
		bot := testdb.User(t, database, "bot@example.com")
		exec(t, database, "INSERT INTO agent_bot (id, user_id) VALUES (1, $1)", bot)
		testdb.Member(t, database, workspace, bot, "member")
		may := func(user id.ID) bool {
			t.Helper()
			allowed, _, err := service.Access(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			return allowed
		}
		if may(owner) {
			t.Fatal("allowed while off")
		}
		settings := cloudbrowser.DefaultSettings()
		settings.Enabled = true
		if err := service.SaveSettings(ctx, owner, settings, "r1"); err != nil {
			t.Fatal(err)
		}
		if !may(owner) || !may(member) || may(guest) || may(bot) {
			t.Fatalf("everyone: owner %v member %v guest %v bot %v", may(owner), may(member), may(guest), may(bot))
		}
		settings.Access = cloudbrowser.AccessAdmins
		if err := service.SaveSettings(ctx, owner, settings, "r2"); err != nil {
			t.Fatal(err)
		}
		exec(t, database, "UPDATE users SET installation_admin = 1 WHERE id = $1", owner)
		if !may(owner) || may(member) {
			t.Fatal("admins only")
		}
		settings.Access, settings.AllowedUserIDs = cloudbrowser.AccessList, []string{member.String()}
		if err := service.SaveSettings(ctx, owner, settings, "r3"); err != nil {
			t.Fatal(err)
		}
		if may(owner) || !may(member) {
			t.Fatal("chosen people")
		}
		for _, bad := range []cloudbrowser.Settings{{Access: "all", MaxConcurrent: 3, IdleMinutes: 10, MemoryMB: 1024},
			{Access: "everyone", MaxConcurrent: 11, IdleMinutes: 10, MemoryMB: 1024},
			{Access: "everyone", MaxConcurrent: 3, IdleMinutes: 1, MemoryMB: 1024},
			{Access: "everyone", MaxConcurrent: 3, IdleMinutes: 10, MemoryMB: 100},
			{Access: "list", AllowedUserIDs: []string{"../x"}, MaxConcurrent: 3, IdleMinutes: 10, MemoryMB: 1024}} {
			if err := service.SaveSettings(ctx, owner, bad, "r"); err == nil {
				t.Errorf("saved %+v", bad)
			}
		}
		// which browser: the member may use the cloud browser
		choose := func(preference string, desktop bool) (bool, string) {
			t.Helper()
			if err := service.SetPreference(ctx, member, preference); err != nil {
				t.Fatal(err)
			}
			cloud, refusal, err := service.Choose(ctx, member, desktop)
			if err != nil {
				t.Fatal(err)
			}
			return cloud, refusal
		}
		for _, c := range []struct {
			preference string
			desktop    bool
			cloud      bool
		}{{cloudbrowser.DesktopFirst, true, false}, {cloudbrowser.DesktopFirst, false, true},
			{cloudbrowser.CloudOnly, true, true}, {cloudbrowser.CloudOnly, false, true},
			{cloudbrowser.DesktopOnly, true, false}, {cloudbrowser.DesktopOnly, false, false}} {
			if cloud, refusal := choose(c.preference, c.desktop); cloud != c.cloud || refusal != "" {
				t.Errorf("%s, desktop %v: cloud %v %q", c.preference, c.desktop, cloud, refusal)
			}
		}
		// the owner may not: desktop first falls back to the desktop path, cloud only says why
		if cloud, refusal, _ := service.Choose(ctx, owner, false); cloud || refusal != "" {
			t.Fatalf("not allowed, desktop first: %v %q", cloud, refusal)
		}
		if err := service.SetPreference(ctx, owner, cloudbrowser.CloudOnly); err != nil {
			t.Fatal(err)
		}
		if cloud, refusal, _ := service.Choose(ctx, owner, true); cloud || !strings.Contains(refusal, "not available") {
			t.Fatalf("not allowed, cloud only: %v %q", cloud, refusal)
		}
		if err := service.SetPreference(ctx, owner, "firefox"); err == nil {
			t.Fatal("a bad preference was saved")
		}
	})
}

// An agent's step with the desktop closed goes to the driver's cloud browser; a new site asks one approval card in the
// chat for the run and the site (also in risky_only mode; another member cannot answer it); "Always allow" lands in
// the driver's site list and the same call after the yes runs; Never ask skips the card; Take over and Stop refuse
// later steps; a password refusal of the host reaches the agent.
func TestAgentStepsOnTheCloudBrowser(t *testing.T) {
	testdb.EachBackendNamed(t, "go_cloud_browser_steps_", func(t *testing.T, database *db.Database) {
		ctx := context.Background()
		fake, socket := newFakeHost(t)
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		uploads := files.NewUploadService(database, files.NewLocalBlobStore(t.TempDir()),
			files.NewAttachmentMutationCoordinator(), files.DefaultUploadLimits())
		store := chat.NewStore(database).WithUploads(uploads)
		chat.Register(router, auth, store, chat.Services{PublicOrigin: "https://orbit.test", Development: true})
		agents := agent.New(database, agent.Options{Config: &agent.Config{URL: "http://127.0.0.1:1", Secret: secret},
			Auth: auth, Chat: store, AppKey: &appKey, PublicOrigin: "https://orbit.test"})
		agent.Register(router, agents)
		cloud := cloudbrowser.New(database, auth, cloudbrowser.NewClient(socket), &appKey)
		cloudbrowser.Register(router, cloud)
		agents.SetCloudBrowser(cloud)
		// the app's wiring: a button's answer goes on the question and saves its Always allow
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
		testdb.Member(t, database, workspace, bob, "member")
		ownerToken, bobToken := testdb.Session(t, database, owner), testdb.Session(t, database, bob)
		settings := cloudbrowser.DefaultSettings()
		settings.Enabled = true
		if err := cloud.SaveSettings(ctx, owner, settings, "r"); err != nil {
			t.Fatal(err)
		}
		ws := "/api/v1/workspaces/" + workspace.String()
		must(c.call("GET", "/api/internal/agent/inputs?wait=0", secret, nil))(200, "inputs")
		ops := must(c.call("POST", ws+"/chat/conversations", ownerToken, map[string]any{"name": "ops", "kind": "public"}))(200,
			"channel")["result"].(map[string]any)["id"].(string)
		root := must(c.call("POST", ws+"/chat/conversations/"+ops+"/messages", ownerToken,
			map[string]any{"body": "find the price", "nonce": id.New().String()}))(200, "root")["result"].(map[string]any)["id"].(string)
		key := agent.AgentThreadKey(nil, id.MustParse(root))
		must(c.call("PUT", "/api/internal/agent/threads/"+key.String(), secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "status": "running", "driver_user_id": owner,
			"waiting_for_user_id": nil}))(204, "thread")
		token := must(c.call("POST", "/api/internal/agent/sessions", secret, map[string]any{"user_id": owner,
			"workspace_id": workspace, "thread_key": key}))(200, "session")["token"].(string)
		type answer struct {
			status int
			body   map[string]any
		}
		runID := "run-1"
		tool := func(name string, arguments map[string]any) chan answer {
			done := make(chan answer, 1)
			run := runID
			go func() {
				status, body := c.call("POST", ws+"/agent-tools/browser", token, map[string]any{"tool": name,
					"arguments": arguments, "conversation_id": ops, "root_message_id": root, "label": "Opening the shop",
					"run_id": run})
				done <- answer{status, body}
			}()
			return done
		}
		result := func(done chan answer) map[string]any {
			t.Helper()
			select {
			case got := <-done:
				if got.status != 200 {
					t.Fatalf("tool: %d %v", got.status, got.body)
				}
				return got.body
			case <-time.After(20 * time.Second):
				t.Fatal("the tool did not answer")
			}
			return nil
		}
		// the agent session cannot use the owner's routes
		must(c.call("GET", "/api/v1/cloud-browser", token, nil))(403, "agent session")
		must(c.call("POST", "/api/v1/cloud-browser/start", token, nil))(403, "agent session start")

		// risky_only does not skip a browser question
		exec(t, database, "INSERT INTO agent_approval_modes (workspace_id, user_id, mode, updated_at) VALUES "+
			"($1, $2, 'risky_only', 1)", workspace, owner)
		asked := result(tool("browser_open", map[string]any{"url": "https://example.com/"}))
		if asked["status"] != "approval_required" || asked["action"] != "Open example.com" ||
			!strings.Contains(asked["always_allow"].(string), "opens example.com") {
			t.Fatalf("question: %v", asked)
		}
		approval := asked["approval_id"].(string)
		if again := result(tool("browser_open", map[string]any{"url": "https://example.com/"})); again["approval_id"] != approval {
			t.Fatalf("the same call asks the same question: %v", again)
		}
		fake.mu.Lock()
		ran := len(fake.steps)
		fake.mu.Unlock()
		if ran != 0 {
			t.Fatalf("%d steps ran before the yes", ran)
		}
		// the agent posts the card (the sidecar's askForApproval); the owner answers it, another member cannot
		must(c.call("POST", "/api/internal/agent/messages", secret, map[string]any{"workspace_id": workspace,
			"conversation_id": ops, "root_message_id": root, "nonce": "approve:" + approval + ":always",
			"body": "<@" + owner.String() + "> I need your approval to use your cloud browser:\n```\nopen example.com\n```\n" +
				"Reply **yes** in this thread within 30 minutes to allow it once."}))(200, "question")
		must(c.call("POST", ws+"/agent/approvals/"+approval+"/answer", bobToken, map[string]any{"answer": "always"}))(404,
			"bob answers")
		must(c.call("POST", ws+"/agent/approvals/"+approval+"/answer", ownerToken, map[string]any{"answer": "always"}))(200,
			"owner always allows the site")
		// the driver's yes starts a new run, which calls again
		runID = "run-2"
		opened := result(tool("browser_open", map[string]any{"url": "https://example.com/"}))
		if opened["status"] != "ok" || opened["result"].(map[string]any)["title"] != "Example" {
			t.Fatalf("open: %v", opened)
		}
		fake.mu.Lock()
		starts := strings.Join(fake.starts, ",")
		fake.mu.Unlock()
		if !strings.Contains(starts, owner.String()) || strings.Contains(starts, bob.String()) {
			t.Fatalf("started browsers: %s", starts)
		}
		if step := fake.lastStep(); step.Tool != "browser_open" || !strings.Contains(strings.Join(step.Allowed, ","),
			"example.com") || step.Orbit != "orbit.test" {
			t.Fatalf("step to the host: %+v", step)
		}
		var rule string
		if err := database.Pool().QueryRowContext(ctx, "SELECT rule FROM agent_browser_sites WHERE user_id = $1 AND "+
			"host = 'example.com'", owner).Scan(&rule); err != nil || rule != "allow" {
			t.Fatalf("Always allow: %q %v", rule, err)
		}
		// Always allow on a site also lets the agent use the browser: the next run on the site asks nothing
		var runRules int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT CAST(COUNT(*) AS BIGINT) FROM agent_approval_rules "+
			"WHERE user_id = $1 AND rule_key = 'browser:run:default'", owner).Scan(&runRules); err != nil || runRules != 1 {
			t.Fatalf("run rule: %d %v", runRules, err)
		}
		runID = "run-3"
		if got := result(tool("browser_open", map[string]any{"url": "https://example.com/"})); got["status"] != "ok" {
			t.Fatalf("a new run on the always allowed site: %v", got)
		}
		runID = "run-2"
		var audits int
		_ = database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_events WHERE action = 'agent_browser.open'").
			Scan(&audits)
		if audits != 2 {
			t.Fatalf("audit rows: %d", audits)
		}
		// the run's consent stays: no question for the next step
		snapshot := result(tool("browser_snapshot", map[string]any{}))
		if snapshot["status"] != "ok" || snapshot["result"].(map[string]any)["browser"] != "cloud" {
			t.Fatalf("snapshot (the agent learns it is the cloud browser): %v", snapshot)
		}
		var used string
		if err := database.Pool().QueryRowContext(ctx, "SELECT metadata_json FROM audit_events WHERE action = "+
			"'agent_browser.snapshot'").Scan(&used); err != nil || !strings.Contains(used, `"browser":"cloud"`) {
			t.Fatalf("the audit row names the browser: %s %v", used, err)
		}
		// Desktop first: the desktop app is open (its page beats) but does not answer (asleep, its socket gone): the
		// step fails with where the next one goes, and the next steps go to the cloud browser, beats or not
		must(c.call("POST", "/api/v1/agent-browser/presence", ownerToken, nil))(204, "desktop beat")
		restore := agent.SetBrowserWait(300 * time.Millisecond)
		silent := result(tool("browser_snapshot", map[string]any{}))
		restore()
		if silent["status"] != "failed" || !strings.Contains(silent["detail"].(string), "uses the driver's cloud browser") {
			t.Fatalf("a desktop that does not answer: %v", silent)
		}
		must(c.call("POST", "/api/v1/agent-browser/presence", ownerToken, nil))(204, "desktop beats again")
		fake.mu.Lock()
		before := len(fake.steps)
		fake.mu.Unlock()
		if got := result(tool("browser_snapshot", map[string]any{})); got["status"] != "ok" ||
			got["result"].(map[string]any)["browser"] != "cloud" {
			t.Fatalf("after the silent desktop: %v", got)
		}
		fake.mu.Lock()
		after := len(fake.steps)
		fake.mu.Unlock()
		if after != before+1 {
			t.Fatalf("the step after the silent desktop did not go to the cloud browser: %d → %d", before, after)
		}
		// Never ask (per agent): a new site opens without a card
		exec(t, database, "INSERT INTO agent_approval_never_ask (workspace_id, user_id, agent, created_at) VALUES "+
			"($1, $2, 'default', 1)", workspace, owner)
		if got := result(tool("browser_navigate", map[string]any{"url": "https://shop.example/"})); got["status"] != "ok" {
			t.Fatalf("never ask: %v", got)
		}
		exec(t, database, "DELETE FROM agent_approval_never_ask WHERE user_id = $1", owner)
		// Orbit itself and a never-allowed site are refused without a question
		exec(t, database, "INSERT INTO agent_browser_sites (user_id, host, rule, created_at, read_data) VALUES "+
			"($1, 'bank.example', 'deny', 1, 0)", owner)
		for address, why := range map[string]string{"https://orbit.test/": "Orbit itself",
			"https://bank.example/": "never allows"} {
			got := result(tool("browser_navigate", map[string]any{"url": address}))
			if got["status"] != "refused" || !strings.Contains(got["detail"].(string), why) {
				t.Fatalf("%s: %v", address, got)
			}
		}
		// the host's password refusal reaches the agent
		fake.mu.Lock()
		fake.result = func(host.Step) host.StepResult {
			return host.StepResult{Status: "refused", Detail: "That is a password field: agents never type there."}
		}
		fake.mu.Unlock()
		got := result(tool("browser_type", map[string]any{"ref": "e3", "text": "hunter2"}))
		if got["status"] != "refused" || !strings.Contains(got["detail"].(string), "password field") {
			t.Fatalf("password: %v", got)
		}
		// Take over: refused until Give back; Stop: the run's steps end
		must(c.call("POST", "/api/v1/cloud-browser/control", ownerToken, map[string]any{"action": "take"}))(204, "take")
		got = result(tool("browser_snapshot", map[string]any{}))
		if got["status"] != "refused" || !strings.Contains(got["detail"].(string), "taken over") {
			t.Fatalf("taken over: %v", got)
		}
		must(c.call("POST", "/api/v1/cloud-browser/control", ownerToken, map[string]any{"action": "give"}))(204, "give")
		fake.mu.Lock()
		fake.result = func(host.Step) host.StepResult { return host.StepResult{Status: "ok"} }
		fake.mu.Unlock()
		if got := result(tool("browser_snapshot", map[string]any{})); got["status"] != "ok" {
			t.Fatalf("given back: %v", got)
		}
		// Stop ends the whole agent run, not only its browser steps: the thread is idle, the sidecar gets the stop, and
		// the run's session is gone.
		must(c.call("POST", "/api/v1/cloud-browser/control", ownerToken, map[string]any{"action": "stop"}))(204, "stop")
		var threadStatus string
		var stops int
		if err := database.Pool().QueryRow("SELECT status FROM agent_threads WHERE thread_key = $1", key).
			Scan(&threadStatus); err != nil || threadStatus != "idle" {
			t.Fatalf("the run's thread after Stop: %q %v", threadStatus, err)
		}
		if err := database.Pool().QueryRow("SELECT COUNT(*) FROM agent_run_stops WHERE thread_key = $1 AND "+
			"requested_by = $2", key, owner).Scan(&stops); err != nil || stops != 1 {
			t.Fatalf("the run's stop: %d %v", stops, err)
		}
		if answer := <-tool("browser_snapshot", map[string]any{}); answer.status != 401 {
			t.Fatalf("a step after Stop: %d %v", answer.status, answer.body)
		}
		// the owner's own routes act on the owner's browser
		must(c.call("POST", "/api/v1/cloud-browser/start", bobToken, nil))(200, "bob starts his own")
		fake.mu.Lock()
		last := fake.starts[len(fake.starts)-1]
		fake.mu.Unlock()
		if last != bob.String() {
			t.Fatalf("bob's start went to %s", last)
		}
		must(c.call("GET", "/api/v1/admin/settings/cloud-browser", bobToken, nil))(403, "bob is no admin")
	})
}

// Text the owner types in the live view (a password from the phone) goes only to the browser host: never to Orbit's
// log or audit rows. The thumbnail socket takes no input at all.
func TestLiveTypingIsNotLogged(t *testing.T) {
	testdb.EachBackendNamed(t, "go_cloud_browser_typing_", func(t *testing.T, database *db.Database) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		defer slog.SetDefault(previous)
		fake, socket := newFakeHost(t)
		router := httpx.NewRouter()
		auth := session.NewAuthenticator(database, session.SecureCookies())
		cloud := cloudbrowser.New(database, auth, cloudbrowser.NewClient(socket), &appKey)
		cloudbrowser.Register(router, cloud)
		server := httptest.NewServer(router)
		t.Cleanup(server.Close)
		owner := testdb.User(t, database, "david@example.com")
		testdb.Workspace(t, database, owner, "Acme")
		settings := cloudbrowser.DefaultSettings()
		settings.Enabled = true
		if err := cloud.SaveSettings(context.Background(), owner, settings, "r"); err != nil {
			t.Fatal(err)
		}
		token := testdb.Session(t, database, owner)
		dial := func(query string) *websocket.Conn {
			t.Helper()
			header := http.Header{"Authorization": {"Bearer " + token}, "Origin": {server.URL}}
			conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+
				"/api/v1/cloud-browser/live"+query, header)
			if err != nil {
				status := 0
				if response != nil {
					status = response.StatusCode
				}
				t.Fatalf("live socket: %v (%d)", err, status)
			}
			return conn
		}
		const secret = "Zq9-typed-on-the-phone"
		thumb := dial("?thumb=1")
		_ = thumb.WriteMessage(websocket.TextMessage, []byte(`{"t":"text","text":"thumb-`+secret+`"}`))
		live := dial("")
		for _, message := range []string{`{"t":"text","text":"` + secret + `"}`,
			`{"t":"key","type":"down","key":"Enter","code":"Enter","keyCode":13,"text":"\r"}`} {
			if err := live.WriteMessage(websocket.TextMessage, []byte(message)); err != nil {
				t.Fatal(err)
			}
		}
		reached := false
		for range 200 {
			fake.mu.Lock()
			reached = len(fake.live) >= 2
			fake.mu.Unlock()
			if reached {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		live.Close()
		thumb.Close()
		fake.mu.Lock()
		got := strings.Join(fake.live, "\n")
		fake.mu.Unlock()
		if !reached || !strings.Contains(got, `"text":"`+secret+`"`) {
			t.Fatalf("the host got: %s", got)
		}
		if strings.Contains(got, "thumb-") {
			t.Fatal("the thumbnail socket passed input on")
		}
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("the typed text is in the log:\n%s", logs.String())
		}
		var audits int64
		if err := database.Pool().QueryRowContext(context.Background(), "SELECT CAST(COUNT(*) AS BIGINT) FROM "+
			"audit_events WHERE metadata_json LIKE $1", "%"+secret+"%").Scan(&audits); err != nil || audits != 0 {
			t.Fatalf("audit rows with the typed text: %d %v", audits, err)
		}
	})
}
