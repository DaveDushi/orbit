package tasks

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Fork (S4b): Rust tests/task_followers_api.rs as Go tests (business rules of task followers).

type followEnv struct {
	writesEnv
	t *testing.T
}

func (e followEnv) person(email, role string) (id.ID, writesClient) {
	userID := testdb.User(e.t, e.database, email)
	testdb.Member(e.t, e.database, e.f.ws, userID, role)
	return userID, writesClient{e.t, e.owner.router, testdb.Session(e.t, e.database, userID)}
}

func idsJSON(ids []id.ID) string {
	parts := make([]string, len(ids))
	for i, value := range ids {
		parts[i] = fmt.Sprintf("%q", value.String())
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func (e followEnv) task(assignees ...id.ID) string {
	return e.create(e.t, `"assignee_ids":`+idsJSON(assignees))["id"].(string)
}

func (e followEnv) comment(client writesClient, task string, mentioned ...id.ID) {
	e.t.Helper()
	status, body := client.call("POST", e.base+"/"+task+"/comments",
		`{"body":"a note","mentioned_user_ids":`+idsJSON(mentioned)+`}`)
	if status != http.StatusCreated {
		e.t.Fatalf("comment: %d %v", status, body)
	}
}

func (e followEnv) followers(client writesClient, task, method string) (int, map[string]any) {
	me := "/me"
	if method == "GET" {
		me = ""
	}
	return client.call(method, e.base+"/"+task+"/followers"+me, "")
}

func (e followEnv) followerIDs(task string) []string {
	e.t.Helper()
	status, body := e.followers(e.owner, task, "GET")
	if status != http.StatusOK {
		e.t.Fatalf("followers: %d %v", status, body)
	}
	var out []string
	for _, value := range body["user_ids"].([]any) {
		out = append(out, value.(string))
	}
	slices.Sort(out)
	return out
}

// kinds is the notification kinds of userID, newest first.
func (e followEnv) kinds(userID id.ID) []string {
	e.t.Helper()
	rows, err := e.database.Pool().QueryContext(context.Background(), "SELECT kind FROM notifications "+
		"WHERE recipient_user_id = $1 ORDER BY created_at DESC, id DESC", userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, kind)
	}
	return out
}

func (e followEnv) patch(task, body string) {
	e.t.Helper()
	_, current := e.owner.call("GET", e.base+"/"+task, "")
	status, out := e.owner.call("PATCH", e.base+"/"+task,
		fmt.Sprintf(`{"expected_version":%v,%s}`, current["version"], body))
	if status != http.StatusOK {
		e.t.Fatalf("patch: %d %v", status, out)
	}
}

func followSorted(ids ...id.ID) []string {
	out := make([]string, len(ids))
	for i, value := range ids {
		out[i] = value.String()
	}
	slices.Sort(out)
	return out
}

func eachFollowEnv(t *testing.T, test func(e followEnv)) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		test(followEnv{writesSetup(t, database), t})
	})
}

func TestTheCreatorAssigneesNoteAuthorsAndMentionedMembersFollow(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		assignee, _ := e.person("assignee@example.com", "member")
		author, authorClient := e.person("author@example.com", "member")
		mentioned, _ := e.person("mentioned@example.com", "member")
		later, _ := e.person("later@example.com", "member")
		task := e.task(assignee)
		if got := e.followerIDs(task); !slices.Equal(got, followSorted(e.f.owner, assignee)) {
			t.Fatalf("after create: %v", got)
		}
		e.comment(authorClient, task, mentioned)
		if got := e.followerIDs(task); !slices.Equal(got, followSorted(e.f.owner, assignee, author, mentioned)) {
			t.Fatalf("after the note: %v", got)
		}
		e.patch(task, `"assignee_ids":`+idsJSON([]id.ID{assignee, later}))
		if !slices.Contains(e.followerIDs(task), later.String()) {
			t.Fatal("a member assigned later follows too")
		}
	})
}

func TestANoteNotifiesTheFollowersOnceAndNeverItsAuthor(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		assignee, _ := e.person("assignee@example.com", "member")
		author, authorClient := e.person("author@example.com", "member")
		task := e.task(assignee)
		e.comment(authorClient, task, assignee)
		if got := e.kinds(assignee); !slices.Equal(got, []string{"comment_mentioned", "task_assigned"}) {
			t.Errorf("assignee: %v", got)
		}
		if got := e.kinds(e.f.owner); !slices.Equal(got, []string{"task_commented"}) {
			t.Errorf("owner: %v", got)
		}
		if got := e.kinds(author); len(got) != 0 {
			t.Errorf("author: %v", got)
		}
		e.comment(e.owner, task)
		if got := e.kinds(author); !slices.Equal(got, []string{"task_commented"}) {
			t.Errorf("author after the owner's note: %v", got)
		}
		if got := e.kinds(assignee); !slices.Equal(got, []string{"task_commented", "comment_mentioned", "task_assigned"}) {
			t.Errorf("assignee after the owner's note: %v", got)
		}
		if got := e.kinds(e.f.owner); !slices.Equal(got, []string{"task_commented"}) {
			t.Errorf("owner after own note: %v", got)
		}
	})
}

func TestUnfollowedMembersAndGuestsGetNoNotifications(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		assignee, assigneeClient := e.person("assignee@example.com", "member")
		task := e.task(assignee)
		if status, body := e.followers(assigneeClient, task, "DELETE"); status != http.StatusOK || body["following"] != false {
			t.Fatalf("unfollow: %d %v", status, body)
		}
		e.comment(e.owner, task)
		if got := e.kinds(assignee); !slices.Equal(got, []string{"task_assigned"}) {
			t.Errorf("unfollowed: %v", got)
		}
		if status, body := e.followers(assigneeClient, task, "PUT"); status != http.StatusOK || body["following"] != true {
			t.Fatalf("follow: %d %v", status, body)
		}
		e.comment(e.owner, task)
		if got := e.kinds(assignee); !slices.Equal(got, []string{"task_commented", "task_assigned"}) {
			t.Errorf("followed again: %v", got)
		}
		// A guest cannot follow, and a follower who became a guest is neither listed nor notified.
		for _, method := range []string{"GET", "PUT", "DELETE"} {
			if status, _ := e.followers(e.guest, task, method); status != http.StatusNotFound {
				t.Errorf("guest %s: %d", method, status)
			}
		}
		exec(t, e.database, "INSERT INTO task_followers (task_id, user_id, created_at) VALUES ($1, $2, 1)", task,
			e.guestID)
		if slices.Contains(e.followerIDs(task), e.guestID.String()) {
			t.Error("a guest is listed")
		}
		e.comment(e.owner, task)
		if got := e.kinds(e.guestID); len(got) != 0 {
			t.Errorf("guest notified: %v", got)
		}
	})
}

func TestAStatusChangeNotifiesTheFollowersButNotANewAssigneeTwice(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		assignee, _ := e.person("assignee@example.com", "member")
		newcomer, _ := e.person("newcomer@example.com", "member")
		task := e.task(assignee)
		e.patch(task, fmt.Sprintf(`"status_id":%q,"assignee_ids":%s`, e.f.done, idsJSON([]id.ID{assignee, newcomer})))
		if got := e.kinds(assignee); !slices.Equal(got, []string{"task_status_changed", "task_assigned"}) {
			t.Errorf("assignee: %v", got)
		}
		if got := e.kinds(newcomer); !slices.Equal(got, []string{"task_assigned"}) {
			t.Errorf("newcomer: %v", got)
		}
		if got := e.kinds(e.f.owner); len(got) != 0 {
			t.Errorf("owner: %v", got)
		}
		// Another change notifies again; a PATCH without a status change does not.
		e.patch(task, fmt.Sprintf(`"status_id":%q,"title":"Renamed"`, e.f.open))
		e.patch(task, `"title":"Renamed again"`)
		if got := e.kinds(newcomer); !slices.Equal(got, []string{"task_status_changed", "task_assigned"}) {
			t.Errorf("newcomer later: %v", got)
		}
	})
}

func TestNobodyFollowsATaskTheyCannotSee(t *testing.T) {
	eachFollowEnv(t, func(e followEnv) {
		task := e.task()
		if status, _ := e.followers(e.member, id.New().String(), "PUT"); status != http.StatusNotFound {
			t.Errorf("unknown task: %d", status)
		}
		exec(t, e.database, "UPDATE tasks SET deleted_at = 1 WHERE id = $1", task)
		if status, _ := e.followers(e.member, task, "PUT"); status != http.StatusNotFound {
			t.Errorf("trashed task: %d", status)
		}
		exec(t, e.database, "UPDATE tasks SET deleted_at = NULL WHERE id = $1", task)
		exec(t, e.database, "DELETE FROM memberships WHERE user_id = $1", e.f.member)
		for _, method := range []string{"GET", "PUT"} {
			if status, _ := e.followers(e.member, task, method); status != http.StatusNotFound {
				t.Errorf("removed member %s: %d", method, status)
			}
		}
		if slices.Contains(e.followerIDs(task), e.f.member.String()) {
			t.Error("a removed member is listed")
		}
	})
}
