package codevm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/github"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type fixture struct {
	t                              *testing.T
	db                             *db.Database
	s                              *Service
	host                           *fakeHost
	gh                             *fakeGithub
	ws, other                      id.ID
	owner, member, guest, outsider id.ID
	project, private, unconnected  id.ID
	now                            int64
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Pool().ExecContext(context.Background(), query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func newFixture(t *testing.T, database *db.Database) *fixture {
	key := [32]byte{1, 2, 3}
	f := &fixture{t: t, db: database, host: newFakeHost(), gh: newFakeGithub(t), now: int64(timestamp.Now())}
	f.owner = testdb.User(t, database, "owner@example.com")
	f.member = testdb.User(t, database, "member@example.com")
	f.guest = testdb.User(t, database, "guest@example.com")
	f.outsider = testdb.User(t, database, "outsider@example.com")
	f.ws = testdb.Workspace(t, database, f.owner, "Acme")
	f.other = testdb.Workspace(t, database, f.outsider, "Other")
	testdb.Member(t, database, f.ws, f.member, "member")
	testdb.Member(t, database, f.ws, f.guest, "guest")
	f.exec("UPDATE users SET installation_admin = 1 WHERE id = $1", f.owner)
	f.project, f.private, f.unconnected = f.addProject("App", false), f.addProject("Secret", true), f.addProject("Docs", false)
	sealedKey, err := secretbox.EncryptSecret(&key, testAppPrivateKey(t))
	if err != nil {
		t.Fatal(err)
	}
	sealedWebhook, _ := secretbox.EncryptSecret(&key, "hook")
	f.exec("INSERT INTO github_apps (workspace_id, app_id, slug, private_key_encrypted, webhook_secret_encrypted, "+
		"created_at, client_id, client_secret_encrypted) VALUES ($1, 42, 'orbit-acme', $2, $3, $4, 'Iv1.x', $3)",
		f.ws, sealedKey, sealedWebhook, f.now)
	f.exec("INSERT INTO github_installations (installation_id, workspace_id, account_login) VALUES (99, $1, 'acme')", f.ws)
	for _, repo := range []string{"acme/app", "acme/secret"} {
		f.exec("INSERT INTO github_installation_repositories (installation_id, repository) VALUES (99, $1)", repo)
	}
	f.exec("INSERT INTO github_project_connections (project_id, workspace_id, installation_id, repository, label) "+
		"VALUES ($1, $2, 99, 'acme/app', 'orbit')", f.project, f.ws)
	f.exec("INSERT INTO github_project_connections (project_id, workspace_id, installation_id, repository, label) "+
		"VALUES ($1, $2, 99, 'acme/secret', 'orbit')", f.private, f.ws)
	sealedModel, _ := secretbox.EncryptSecret(&key, "sk-ant-test")
	f.exec("INSERT INTO agent_model_keys (workspace_id, provider, sealed, last4, model, updated_at) "+
		"VALUES ($1, 'anthropic', $2, 'test', 'claude-sonnet-5-5', $3)", f.ws, sealedModel, f.now)
	f.s = New(Options{DB: database, AppKey: &key, Github: github.NewClient(github.Local(f.gh.base())),
		Origin: "https://orbit-app.example.com/", NewHost: func(key string) Host {
			if key != "exe1.test-key" {
				t.Fatalf("the host got key %q", key)
			}
			return f.host
		}})
	f.s.now = func() int64 { return f.now }
	settings := DefaultSettings()
	settings.Enabled = true
	apiKey := "exe1.test-key"
	if err := f.s.SaveSettings(context.Background(), f.owner, settings, &apiKey, "req"); err != nil {
		t.Fatal(err)
	}
	for _, project := range []id.ID{f.project, f.private} {
		f.exec("INSERT INTO code_projects (project_id, workspace_id, enabled, vm_name, updated_at) VALUES ($1, $2, 1, $3, $4)",
			project, f.ws, VMName(project), f.now)
	}
	return f
}

func (f *fixture) addProject(name string, private bool) id.ID {
	project := id.New()
	flag := int64(0)
	if private {
		flag = 1
	}
	f.exec("INSERT INTO projects (id, workspace_id, name, project_key, color, private, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, '#112233', $5, $6, $6)", project, f.ws, name, strings.ToUpper(name[:3]), flag, f.now)
	return project
}

// rounds runs loop rounds, each 20 seconds later, until the task is over or n rounds passed.
func (f *fixture) rounds(task string, n int) *taskRow {
	f.t.Helper()
	ctx := context.Background()
	taskID, _ := id.Parse(task)
	var row *taskRow
	for i := 0; i < n; i++ {
		var steps sync.WaitGroup
		f.s.Round(ctx, &steps)
		steps.Wait()
		var err error
		if row, err = f.s.loadTask(ctx, f.db.Pool(), taskID); err != nil {
			f.t.Fatal(err)
		}
		if isOver(row.Status) {
			return row
		}
		f.now += 20_000
	}
	return row
}

func (f *fixture) start(user, project id.ID) (*agent.CodeTask, string) {
	f.t.Helper()
	task, refusal, err := f.s.StartTask(context.Background(), agent.CodeTaskRequest{WorkspaceID: f.ws, UserID: user,
		ProjectID: project, AgentUserID: f.owner, ConversationID: id.New(), Brief: "Fix the greeting\n\nSay hello world."})
	if err != nil {
		f.t.Fatal(err)
	}
	return task, refusal
}

func TestATaskRunsOnTheProjectVMAndOpensAPullRequestOnANewBranch(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		f.host.manifest = "STAT 3 2 1\nM 100644 " + b64("README.md") + " " + b64("hello world\n") + "\n" +
			"A 100755 " + b64("run.sh") + " " + b64("#!/bin/sh\n") + "\nD 000000 " + b64("old.txt") + " -\n"
		task, refusal := f.start(f.member, f.project)
		if refusal != "" {
			t.Fatal(refusal)
		}
		row := f.rounds(task.ID, 20)
		if row.Status != Done || row.PullURL == nil || *row.PullURL != "https://github.com/acme/app/pull/7" {
			t.Fatalf("task %s, error %v", row.Status, row.Error)
		}
		vm := VMName(f.project)
		if f.host.called("new "+vm) != 1 || f.host.sizes[vm] != (Size{CPU: 2, MemoryGB: 4}) ||
			f.host.called("runner provision") != 1 {
			t.Fatalf("calls %v", f.host.calls)
		}
		// Two tokens, each for the one repository: a read token for the VM, a write token that stays in Orbit.
		if len(f.gh.tokens) != 2 {
			t.Fatalf("tokens %v", f.gh.tokens)
		}
		read, write := f.gh.tokens[0], f.gh.tokens[1]
		readPerms, _ := json.Marshal(read["permissions"])
		writePerms, _ := json.Marshal(write["permissions"])
		repos, _ := json.Marshal(read["repositories"])
		if string(readPerms) != `{"contents":"read","metadata":"read"}` || string(repos) != `["app"]` ||
			string(writePerms) != `{"contents":"write","metadata":"read","pull_requests":"write"}` {
			t.Fatalf("token scopes %s %s %s", readPerms, repos, writePerms)
		}
		// The VM got only the read token.
		if !strings.HasPrefix(string(f.host.prepared["token"]), "ghs_") ||
			string(f.host.prepared["token"]) != "ghs_"+b64(string(readPerms)) {
			t.Fatal("the VM did not get the read token")
		}
		for name, content := range f.host.started {
			if strings.Contains(string(content), "ghs_") {
				t.Fatalf("a GitHub token reached the coding agent's files (%s)", name)
			}
		}
		if string(f.host.started["base_url"]) != "https://orbit-app.example.com"+ProxyBase ||
			!strings.HasPrefix(string(f.host.started["model_token"]), ModelTokenPrefix) ||
			string(f.host.started["model"]) != "claude-sonnet-5-5" {
			t.Fatalf("start files %q %q", f.host.started["base_url"], f.host.started["model"])
		}
		// A new ref under orbit/, a pull request into the default branch, never a push to main.
		refBody, _ := f.gh.bodies["POST repos/acme/app/git/refs"].(map[string]any)
		ref, _ := refBody["ref"].(string)
		if !strings.HasPrefix(ref, "refs/heads/orbit/fix-the-greeting-") || f.gh.saw("PATCH repos/acme/app/git/refs/heads/main") {
			t.Fatalf("ref %q", ref)
		}
		pull, _ := f.gh.bodies["POST repos/acme/app/pulls"].(map[string]any)
		if pull["base"] != "main" || pull["head"] != strings.TrimPrefix(ref, "refs/heads/") || pull["title"] != "Fix the greeting" {
			t.Fatalf("pull %v", pull)
		}
		tree, _ := f.gh.bodies["POST repos/acme/app/git/trees"].(map[string]any)
		entries, _ := tree["tree"].([]any)
		if tree["base_tree"] != "basetree" || len(entries) != 3 {
			t.Fatalf("tree %v", tree)
		}
		if row.FilesChanged != 3 || row.Additions != 2 || row.Deletions != 1 || row.Branch == nil {
			t.Fatalf("stats %+v", row)
		}
		// The model token stops working at the end.
		if found, err := f.s.taskOfToken(context.Background(), string(f.host.started["model_token"])); err != nil || found != nil {
			t.Fatalf("the model token still works: %v %v", found, err)
		}
		if !strings.Contains(CardText(row), "[#7](https://github.com/acme/app/pull/7)") {
			t.Fatal(CardText(row))
		}
	})
}

func TestTheModelTokenWorksOnlyWhileItsTaskRuns(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		f.host.finishAt = 100
		task, _ := f.start(f.member, f.project)
		row := f.rounds(task.ID, 6)
		if row.Status != Running {
			t.Fatalf("status %s %v", row.Status, row.Error)
		}
		token := string(f.host.started["model_token"])
		ctx := context.Background()
		if found, err := f.s.taskOfToken(ctx, token); err != nil || found == nil || found.id.String() != task.ID ||
			found.user != f.member {
			t.Fatalf("a running task's token: %v %v", found, err)
		}
		for _, other := range []string{"", "orbit-code.wrong", strings.TrimPrefix(token, ModelTokenPrefix)} {
			if found, _ := f.s.taskOfToken(ctx, other); found != nil {
				t.Fatalf("%q passed", other)
			}
		}
		// The person who asked leaves the workspace: the token stops.
		f.exec("UPDATE memberships SET role = 'guest' WHERE user_id = $1 AND workspace_id = $2", f.member, f.ws)
		if found, _ := f.s.taskOfToken(ctx, token); found != nil {
			t.Fatal("a guest's task token passed")
		}
		f.exec("UPDATE memberships SET role = 'member' WHERE user_id = $1 AND workspace_id = $2", f.member, f.ws)
		// Cancel: the agent stops on the VM and the token stops.
		if _, refusal, err := f.s.CancelTask(ctx, f.ws, f.member, mustID(t, task.ID)); err != nil || refusal != "" {
			t.Fatal(refusal, err)
		}
		if found, _ := f.s.taskOfToken(ctx, token); found != nil {
			t.Fatal("a cancelled task's token passed")
		}
		row = f.rounds(task.ID, 2)
		if row.Status != Cancelled || f.host.called("runner cancel") != 1 {
			t.Fatalf("status %s calls %v", row.Status, f.host.calls)
		}
	})
}

func mustID(t *testing.T, text string) id.ID {
	value, err := id.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestOnlyMembersWhoSeeTheProjectCanStartOrReadTasks(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		ctx := context.Background()
		// Another workspace's person with this workspace's project id (IDOR), a guest, a member and a private project
		// they are not in, a project with no code workspace.
		cases := []struct {
			name            string
			workspace, user id.ID
			project         id.ID
		}{
			{"other workspace", f.other, f.outsider, f.project},
			{"outsider in this workspace", f.ws, f.outsider, f.project},
			{"guest", f.ws, f.guest, f.project},
			{"private project", f.ws, f.member, f.private},
			{"no code workspace", f.ws, f.member, f.unconnected},
		}
		for _, c := range cases {
			_, refusal, err := f.s.StartTask(ctx, agent.CodeTaskRequest{WorkspaceID: c.workspace, UserID: c.user,
				ProjectID: c.project, AgentUserID: f.owner, ConversationID: id.New(), Brief: "x"})
			if err != nil || refusal == "" {
				t.Fatalf("%s: started (%v)", c.name, err)
			}
			if _, refusal, _ := f.s.ReadFile(ctx, c.workspace, c.user, c.project, "src/main.go", ""); refusal == "" {
				t.Fatalf("%s: read a file", c.name)
			}
		}
		// The owner sees the private project.
		if _, refusal := f.start(f.owner, f.private); refusal != "" {
			t.Fatal(refusal)
		}
		task, refusal := f.start(f.member, f.project)
		if refusal != "" {
			t.Fatal(refusal)
		}
		taskID := mustID(t, task.ID)
		if _, refusal, _ := f.s.Task(ctx, f.other, f.outsider, taskID); refusal == "" {
			t.Fatal("another workspace read the task")
		}
		if _, refusal, _ := f.s.CancelTask(ctx, f.other, f.outsider, taskID); refusal == "" {
			t.Fatal("another workspace cancelled the task")
		}
		// The read tools.
		file, refusal, err := f.s.ReadFile(ctx, f.ws, f.member, f.project, "src/main.go", "")
		if err != nil || refusal != "" || file.Text != "package main" {
			t.Fatalf("read %v %q %v", file, refusal, err)
		}
		if _, refusal, _ := f.s.ReadFile(ctx, f.ws, f.member, f.project, "../etc/passwd", ""); refusal == "" {
			t.Fatal("a path out of the repository passed")
		}
		hits, refusal, err := f.s.Search(ctx, f.ws, f.member, f.project, "greeting repo:other/secret")
		if err != nil || refusal != "" || len(hits) != 1 {
			t.Fatalf("search %v %q %v", hits, refusal, err)
		}
		if !f.gh.saw("GET search/code") {
			t.Fatal("no search")
		}
	})
}

func TestSearchKeepsToTheProjectRepository(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		var query string
		f.gh.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/search/code") {
				query = r.URL.Query().Get("q")
			}
			f.gh.serve(w, r)
		})
		if _, _, err := f.s.Search(context.Background(), f.ws, f.member, f.project, "token repo:other/secret org:x"); err != nil {
			t.Fatal(err)
		}
		if query != "token other/secret x repo:acme/app" {
			t.Fatalf("query %q", query)
		}
	})
}

func TestTurningTheWorkspaceOffDeletesTheVMAndCancelsItsTasks(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		f.host.finishAt = 100
		task, _ := f.start(f.member, f.project)
		f.rounds(task.ID, 6)
		f.exec("UPDATE code_projects SET enabled = 0 WHERE project_id = $1", f.project)
		row := f.rounds(task.ID, 3)
		vm := VMName(f.project)
		if row.Status != Cancelled || f.host.called("rm "+vm) != 1 {
			t.Fatalf("status %s calls %v", row.Status, f.host.calls)
		}
		if state, _ := f.host.State(context.Background(), vm); state != StateMissing {
			t.Fatal("the VM stayed")
		}
		project, _ := f.s.projectRow(context.Background(), f.db.Pool(), f.project)
		if project.VMStatus != "none" || project.RunnerVersion != 0 || project.RunningSince != nil {
			t.Fatalf("project %+v", project)
		}
		// GitHub disconnected: the same.
		second, _ := f.start(f.owner, f.private)
		f.host.finishAt = 100
		f.rounds(second.ID, 6)
		f.exec("DELETE FROM github_project_connections WHERE project_id = $1", f.private)
		if row := f.rounds(second.ID, 3); row.Status != Cancelled || f.host.called("rm "+VMName(f.private)) != 1 {
			t.Fatalf("status %s calls %v", row.Status, f.host.calls)
		}
	})
}

func TestIdleVMsPauseAndRunningTimeIsMetered(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		task, _ := f.start(f.member, f.project)
		if row := f.rounds(task.ID, 20); row.Status != Done {
			t.Fatalf("status %s %v", row.Status, row.Error)
		}
		vm := VMName(f.project)
		// 16 idle minutes later the VM pauses.
		f.now += 16 * 60_000
		var steps sync.WaitGroup
		f.s.Round(context.Background(), &steps)
		steps.Wait()
		if state, _ := f.host.State(context.Background(), vm); state != StatePaused {
			t.Fatalf("state %s", state)
		}
		var seconds, cost int64
		if err := f.db.Pool().QueryRowContext(context.Background(), "SELECT seconds, cost_micros FROM code_vm_usage "+
			"WHERE workspace_id = $1", f.ws).Scan(&seconds, &cost); err != nil {
			t.Fatal(err)
		}
		// From the VM's start to the pause, at $0.105 an hour for 2 vCPU / 4 GiB.
		if seconds < 16*60 || seconds > 30*60 || cost != seconds*105_000/3600 {
			t.Fatalf("metered %d s, %d µ$", seconds, cost)
		}
		// The next task resumes it.
		again, _ := f.start(f.member, f.project)
		if row := f.rounds(again.ID, 20); row.Status != Done || f.host.called("resume "+vm) != 1 {
			t.Fatalf("status %s calls %v", row.Status, f.host.calls)
		}
	})
}

func TestTheMonthlyCapStopsTasksAndPausesTheVM(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		f.host.finishAt = 100
		task, _ := f.start(f.member, f.project)
		f.rounds(task.ID, 6)
		f.exec("INSERT INTO code_vm_usage (workspace_id, month, seconds, cost_micros) VALUES ($1, $2, 0, 20000000) "+
			"ON CONFLICT (workspace_id, month) DO UPDATE SET cost_micros = 20000000", f.ws, monthOf(f.now))
		row := f.rounds(task.ID, 2)
		if row.Status != Cancelled || row.Error == nil || *row.Error != capText {
			t.Fatalf("status %s %v", row.Status, row.Error)
		}
		if state, _ := f.host.State(context.Background(), VMName(f.project)); state != StatePaused {
			t.Fatalf("state %s", state)
		}
		if _, refusal := f.start(f.member, f.project); refusal != capText {
			t.Fatalf("refusal %q", refusal)
		}
	})
}

func TestNoChangesMeansNoPullRequest(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		task, _ := f.start(f.member, f.project)
		row := f.rounds(task.ID, 20)
		if row.Status != Done || row.PullURL != nil || f.gh.saw("POST repos/acme/app/pulls") || len(f.gh.tokens) != 1 {
			t.Fatalf("status %s pull %v tokens %d", row.Status, row.PullURL, len(f.gh.tokens))
		}
	})
}

func TestTheSettingsSealTheKey(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		var sealed []byte
		if err := f.db.Pool().QueryRowContext(context.Background(), "SELECT api_key_encrypted FROM code_vm_settings").
			Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(sealed, []byte("exe1.test-key")) {
			t.Fatal("the key is in the database in clear")
		}
		bad := "not-a-key"
		if err := f.s.SaveSettings(context.Background(), f.owner, DefaultSettings(), &bad, "r"); err == nil {
			t.Fatal("an invalid key was saved")
		}
		settings := DefaultSettings()
		settings.MemoryGB = 16
		if err := f.s.SaveSettings(context.Background(), f.owner, settings, nil, "r"); err == nil {
			t.Fatal("8 GiB per vCPU was saved")
		}
	})
}

func TestBranchRule(t *testing.T) {
	task := id.New()
	branch := BranchName(task, "Fix: the *greeting* on the home page, now!")
	if !strings.HasPrefix(branch, "orbit/fix-the-greeting-on-the-home-page-now-") || checkBranch(branch, "main") != nil {
		t.Fatal(branch)
	}
	for _, bad := range []string{"main", "orbit", "feature/x", "orbit/../main", "orbit/x.lock"} {
		if checkBranch(bad, "main") == nil {
			t.Fatalf("%s passed", bad)
		}
	}
	if checkBranch("orbit/x", "orbit/x") == nil {
		t.Fatal("the default branch passed")
	}
}

func TestExeHostSpeaksTheDocumentedAPI(t *testing.T) {
	var bodies []string
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer exe1.k" {
			w.WriteHeader(401)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"no","code":"host_busy"}`))
			return
		}
		switch {
		case strings.HasPrefix(string(body), "ls"):
			_, _ = w.Write([]byte(`{"vms":[{"vm_name":"orbit-abc","status":"paused"}]}`))
		case strings.HasPrefix(string(body), "ssh "):
			if r.Header.Get("Accept") != "application/x-ndjson" {
				t.Error("ssh without NDJSON")
			}
			_, _ = w.Write([]byte("{\"stdout\":\"" + b64("hel") + "\"}\n\n{\"stdout\":\"" + b64("lo\n") + "\"}\n{\"exit_code\":0}\n"))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	host := NewExeHost(server.URL, "exe1.k")
	ctx := context.Background()
	if err := host.Create(ctx, "orbit-abc", Size{CPU: 2, MemoryGB: 4}); err != nil {
		t.Fatal(err)
	}
	if bodies[0] != "new --standalone --name=orbit-abc --tag=orbit-code --cpu=2 --memory=4GB" {
		t.Fatal(bodies[0])
	}
	if state, err := host.State(ctx, "orbit-abc"); err != nil || state != StatePaused {
		t.Fatal(state, err)
	}
	if state, _ := host.State(ctx, "orbit-zzz"); state != StateMissing {
		t.Fatal(state)
	}
	out, err := host.Runner(ctx, "orbit-abc", "status", []string{"t1"}, nil)
	if err != nil || out != "hello\n" {
		t.Fatalf("%q %v", out, err)
	}
	last := bodies[len(bodies)-1]
	if !strings.HasPrefix(last, `ssh orbit-abc "echo `) || !strings.HasSuffix(last, ` | base64 -d | bash"`) {
		t.Fatal(last)
	}
	status = http.StatusUnprocessableEntity
	if err := host.Pause(ctx, "orbit-abc"); err == nil || !IsTransient(err) {
		t.Fatalf("host_busy is transient: %v", err)
	}
	if err := host.Pause(ctx, "orbit-abc; rm x"); err == nil || IsTransient(err) {
		t.Fatal("an unsafe name passed")
	}
	// A failed command: its exit code and stderr.
	if _, err := readNDJSON(strings.NewReader("{\"stderr\":\"" + b64("boom") + "\"}\n{\"exit_code\":3}\n")); err == nil ||
		!strings.Contains(err.Error(), "exit 3") || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
	if _, err := readNDJSON(strings.NewReader("{\"stdout\":\"" + b64("x") + "\"}\n")); err == nil || !IsTransient(err) {
		t.Fatal("a cut answer is not transient")
	}
	_ = time.Second
}
