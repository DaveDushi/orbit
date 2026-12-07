package integrations_test

// Fork (S6b): member token revocation, the GitHub-person check before a stored token, pull audits, the branch
// name check and the fields of a task's GitHub links.

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/github"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// revocations are the token revocations the fake saw: the access token of each, with the app's Basic credentials.
func (f *fixture) revocations() []string {
	var tokens []string
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("Iv1.abc:s3cret"))
	for _, request := range f.github.requests() {
		if request.method == "DELETE" && request.path == "applications/Iv1.abc/token" && request.auth == basic {
			tokens = append(tokens, str(at(request.body, "access_token")))
		}
	}
	return tokens
}

// A disconnect revokes the member's token on GitHub after the delete.
func TestDisconnectRevokesTheMemberToken(t *testing.T) {
	each(t, func(t *testing.T, f *fixture) {
		f.seedApp(true)
		f.connect(f.user, githubUser{1, "octo"}, "ghu_a", nil, nil)
		if r := f.send("DELETE", f.me(), f.cookie, nil); r.status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", r.status, r.raw)
		}
		if got := f.revocations(); len(got) != 1 || got[0] != "ghu_a" {
			t.Fatalf("revoked: %v", got)
		}
		// Not connected: nothing to revoke.
		if r := f.send("DELETE", f.me(), f.cookie, nil); r.status != http.StatusNoContent || len(f.revocations()) != 1 {
			t.Fatalf("again: %d %v", r.status, f.revocations())
		}
	})
}

// Replacing the OAuth client revokes every member's token with the old client.
func TestClientReplaceRevokesMemberTokens(t *testing.T) {
	each(t, func(t *testing.T, f *fixture) {
		f.seedApp(true)
		member, _ := f.addMember("member@example.com")
		f.connect(f.user, githubUser{1, "octo"}, "ghu_a", nil, nil)
		f.connect(member, githubUser{2, "mona"}, "ghu_b", nil, nil)
		path := "/api/v1/workspaces/" + f.ws() + "/github/client"
		if r := f.send("PUT", path, f.cookie, obj{"client_id": "Iv1.new", "client_secret": "f00d", "replace": true}); r.status != http.StatusNoContent {
			t.Fatalf("replace: %d %s", r.status, r.raw)
		}
		// Revoked in the background, after the commit.
		deadline := time.Now().Add(5 * time.Second)
		for len(f.revocations()) < 2 && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		got := f.revocations()
		if len(got) != 2 || !(got[0] == "ghu_a" && got[1] == "ghu_b" || got[0] == "ghu_b" && got[1] == "ghu_a") {
			t.Fatalf("revoked: %v", got)
		}
		if n := f.count("SELECT COUNT(*) FROM github_user_connections WHERE workspace_id = $1", f.ws()); n != 0 {
			t.Fatalf("connections left: %d", n)
		}
	})
}

// A suspended member, a guest or a bot never uses a stored GitHub token.
func TestStoredTokenNeedsAGithubPerson(t *testing.T) {
	each(t, func(t *testing.T, f *fixture) {
		f.seedApp(true)
		member, _ := f.addMember("member@example.com")
		f.connect(member, githubUser{2, "mona"}, "ghu_b", nil, nil)
		ctx := context.Background()
		if token, err := f.service.UserToken(ctx, f.workspace, member); err != nil || token.Token != "ghu_b" {
			t.Fatalf("member: %v %v", token, err)
		}
		f.exec("UPDATE users SET suspended_at = 1 WHERE id = $1", member.String())
		if _, err := f.service.UserToken(ctx, f.workspace, member); !errors.Is(err, github.ErrNotConnected) {
			t.Fatalf("suspended: %v", err)
		}
		f.exec("UPDATE users SET suspended_at = NULL WHERE id = $1", member.String())
		f.exec("UPDATE memberships SET role = 'guest' WHERE user_id = $1", member.String())
		if _, err := f.service.UserToken(ctx, f.workspace, member); !errors.Is(err, github.ErrNotConnected) {
			t.Fatalf("guest: %v", err)
		}
		f.exec("UPDATE memberships SET role = 'member' WHERE user_id = $1", member.String())
		f.exec("INSERT INTO agent_profiles (id, workspace_id, user_id, created_at, updated_at, kind, scopes, allow_dms) "+
			"VALUES ($1, $2, $3, 0, 0, 'external', '', 0)", id.New().String(), f.ws(), member.String())
		if _, err := f.service.UserToken(ctx, f.workspace, member); !errors.Is(err, github.ErrNotConnected) {
			t.Fatalf("bot: %v", err)
		}
	})
}

// A merge and a branch delete through Orbit leave an audit row after GitHub answered.
func TestPullWritesAreAudited(t *testing.T) {
	connected(t, func(t *testing.T, f *fixture) {
		f.github.respond("PUT", "repos/acme/repo/pulls/12/merge", 200, obj{"sha": "m1", "merged": true, "message": "Merged"})
		if r := f.send("POST", f.pull("/merge"), f.cookie, obj{"method": "squash", "expected_head_sha": "abc"}); r.status != http.StatusOK {
			t.Fatalf("merge: %d %s", r.status, r.raw)
		}
		f.github.respond("GET", "repos/acme/repo/pulls/12", 200, restPull(true, "acme/repo"))
		f.github.respond("DELETE", "repos/acme/repo/git/refs/heads/fix/login", 204, obj{})
		if r := f.send("DELETE", f.pull("/branch"), f.cookie, nil); r.status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", r.status, r.raw)
		}
		rows, err := f.db.Pool().Query("SELECT action, actor_id, resource_type, metadata_json FROM audit_events WHERE workspace_id = $1 "+
			"AND action LIKE 'github.pull.%' ORDER BY action", f.ws())
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var action, actor, kind, metadata string
			if err := rows.Scan(&action, &actor, &kind, &metadata); err != nil {
				t.Fatal(err)
			}
			if actor != f.user.String() || kind != "github_pull_request" {
				t.Fatalf("%s: actor %s kind %s", action, actor, kind)
			}
			got = append(got, action+" "+metadata)
		}
		want := []string{
			`github.pull.branch_deleted {"number":12,"repository":"acme/repo"}`,
			`github.pull.merged {"head_sha":"abc","merge_sha":"m1","method":"squash","number":12,"repository":"acme/repo"}`,
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("audit:\n%s", strings.Join(got, "\n"))
		}
	})
}

// A branch name with a `.` or `..` part (or an empty one) never leaves refs/heads.
func TestOddBranchNamesStay(t *testing.T) {
	for _, branch := range []string{"../../tags/v1", "fix/./x", "a//b", "."} {
		connected(t, func(t *testing.T, f *fixture) {
			f.github.respond("GET", "repos/acme/repo/pulls/12", 200, obj{"merged": true,
				"head": obj{"ref": branch, "repo": obj{"full_name": "acme/repo"}}, "base": obj{"repo": obj{"full_name": "acme/repo"}}})
			if r := f.send("DELETE", f.pull("/branch"), f.cookie, nil); r.status != http.StatusUnprocessableEntity {
				t.Fatalf("%q: %d %s", branch, r.status, r.raw)
			}
			for _, request := range f.github.requests() {
				if request.method == "DELETE" {
					t.Fatalf("%q: deleted %s", branch, request.path)
				}
			}
		})
	}
}

// A synced issue names its repository, number and how many repositories the project syncs from; a pull request
// that only names the task has none of them.
func TestGithubLinksNameTheSource(t *testing.T) {
	each(t, func(t *testing.T, f *fixture) {
		f.seedApp(true)
		var status string
		f.scalar(&status, "SELECT id FROM task_statuses WHERE project_id = $1 ORDER BY position LIMIT 1", f.project.String())
		statusID, _ := id.Parse(status)
		task, err := f.tasks.CreateTask(context.Background(), f.workspace, f.user, tasks.CreateTask{ProjectID: f.project,
			StatusID: statusID, Title: "Linked", Priority: "none"}, "test", timestamp.Now())
		if err != nil {
			t.Fatal(err)
		}
		f.exec("INSERT INTO github_issue_links (workspace_id, repository, issue_number, task_id) VALUES ($1, 'other/app', 7, $2)",
			f.ws(), task.Task.ID.String())
		f.exec("INSERT INTO github_pull_links (workspace_id, task_id, repository, pull_number, title, url, state, updated_at) "+
			"VALUES ($1, $2, 'acme/repo', 3, 'acme/repo#3', 'https://github.com/acme/repo/pull/3', 'open', 0)", f.ws(), task.Task.ID.String())
		links, err := f.tasks.GithubLinks(context.Background(), f.workspace, task.Task.ID)
		if err != nil || len(links) != 2 {
			t.Fatalf("links: %v %v", links, err)
		}
		issue, pull := links[0], links[1]
		if issue.Kind != "issue" || issue.Repository == nil || *issue.Repository != "other/app" || issue.Number == nil ||
			*issue.Number != 7 || issue.ProjectRepositories == nil || *issue.ProjectRepositories != 2 {
			t.Fatalf("issue: %+v", issue)
		}
		if pull.Source || pull.Repository != nil || pull.Number != nil || pull.ProjectRepositories != nil {
			t.Fatalf("pull: %+v", pull)
		}
	})
}
