package tasks

// Fork (S6b): DB-level tests of label rules, ported from apps/server/tests/label_rules_api.rs: rules only add
// assignees, unavailable people are skipped, a GitHub label removal unassigns only the person its rule added, and
// a new or enabled rule (or the owner switch) assigns the open tasks that already have the label.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

type ruleEnv struct {
	writesEnv
	t     *testing.T
	store *Store
}

func newRuleEnv(t *testing.T, database *db.Database) ruleEnv {
	return ruleEnv{writesEnv: writesSetup(t, database), t: t, store: NewStore(database)}
}

func (e ruleEnv) person(name string) id.ID {
	e.t.Helper()
	user := testdb.User(e.t, e.database, strings.ToLower(name)+"@example.com")
	exec(e.t, e.database, "UPDATE users SET display_name = $1 WHERE id = $2", name, user)
	testdb.Member(e.t, e.database, e.f.ws, user, "member")
	return user
}

func (e ruleEnv) label(name string) id.ID {
	e.t.Helper()
	label, err := e.store.CreateLabel(context.Background(), e.f.ws, e.f.project, e.f.owner, name, "#00ff00", "t", timestamp.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return label.ID
}

func (e ruleEnv) rule(label, user id.ID, enabled bool) id.ID {
	e.t.Helper()
	rule, err := e.store.CreateLabelRule(context.Background(), e.f.ws, e.f.project, e.f.owner, label, user, enabled, "t", timestamp.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return rule.ID
}

func idList(ids []id.ID) string {
	parts := make([]string, len(ids))
	for i, value := range ids {
		parts[i] = fmt.Sprintf("%q", value.String())
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func (e ruleEnv) task(labels, people []id.ID) id.ID {
	e.t.Helper()
	task := e.create(e.t, `"label_ids":`+idList(labels)+`,"assignee_ids":`+idList(people))
	parsed, _ := id.Parse(task["id"].(string))
	return parsed
}

func (e ruleEnv) update(task id.ID, fields string) {
	e.t.Helper()
	var version int64
	if err := e.database.Pool().QueryRow("SELECT version FROM tasks WHERE id = $1", task).Scan(&version); err != nil {
		e.t.Fatal(err)
	}
	status, body := e.owner.call("PATCH", e.base+"/"+task.String(), fmt.Sprintf(`{"expected_version":%d,%s}`, version, fields))
	if status != http.StatusOK {
		e.t.Fatalf("update: %d %v", status, body)
	}
}

// assignees are the task's assignees, sorted.
func (e ruleEnv) assignees(task id.ID) []string {
	e.t.Helper()
	rows, err := e.database.Pool().Query("SELECT user_id FROM task_assignees WHERE task_id = $1", task)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	list := []string{}
	for rows.Next() {
		var user string
		rows.Scan(&user)
		list = append(list, user)
	}
	slices.Sort(list)
	return list
}

func sorted(ids ...id.ID) []string {
	list := []string{}
	for _, value := range ids {
		list = append(list, value.String())
	}
	slices.Sort(list)
	return list
}

func (e ruleEnv) want(task id.ID, people ...id.ID) {
	e.t.Helper()
	if got := e.assignees(task); !slices.Equal(got, sorted(people...)) {
		e.t.Fatalf("assignees %v, want %v", got, sorted(people...))
	}
}

func (e ruleEnv) ruleEvents(task id.ID, action string) []map[string]any {
	return e.auditRows(e.t, action, task)
}

// syncIssue syncs GitHub issue 7 with labels and returns its task.
func (e ruleEnv) syncIssue(labels ...string) id.ID {
	e.t.Helper()
	item := GithubWorkItem{Repository: "acme/app", Number: 7, ProjectID: e.f.project, Title: "Issue", Kind: "issue", State: "open"}
	for _, name := range labels {
		item.Labels = append(item.Labels, GithubLabel{Name: name, Color: "ededed"})
	}
	task, err := e.store.SyncGithubWorkItem(context.Background(), e.f.ws, e.f.owner, item, "github-test", timestamp.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return task
}

// rules_only_add_assignees and every_matching_rule_assigns_and_unavailable_people_are_skipped.
func TestRulesOnlyAddAndSkipUnavailablePeople(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_rules_add_", func(t *testing.T, database *db.Database) {
		e := newRuleEnv(t, database)
		raymond, erol := e.person("Raymond"), e.person("Erol")
		bug, other := e.label("needs-fix"), e.label("other")
		e.rule(bug, raymond, true)

		// A hand-set assignee stays; the rule adds its person.
		task := e.task([]id.ID{bug}, []id.ID{erol})
		e.want(task, raymond, erol)
		// Removing the rule's person by hand is final while the label stays on the task.
		e.update(task, `"assignee_ids":`+idList([]id.ID{erol}))
		e.want(task, erol)
		e.update(task, `"label_ids":`+idList([]id.ID{bug, other}))
		e.want(task, erol)
		// Already assigned: no second row, no history line.
		assigned := e.task([]id.ID{bug}, []id.ID{raymond})
		e.want(assigned, raymond)
		if events := e.ruleEvents(assigned, "task.assigned_by_rule"); len(events) != 0 {
			t.Fatalf("history: %v", events)
		}

		// Every enabled rule assigns; suspended, removed and paused people are skipped.
		suspended, gone, paused := e.person("Davids"), e.person("Gone"), e.person("Paused")
		crash := e.label("crash")
		for _, person := range []id.ID{raymond, erol, suspended, gone} {
			e.rule(crash, person, true)
		}
		e.rule(crash, paused, false)
		exec(t, database, "UPDATE users SET suspended_at = 1 WHERE id = $1", suspended)
		exec(t, database, "DELETE FROM memberships WHERE user_id = $1", gone)
		e.want(e.task([]id.ID{crash}, nil), raymond, erol)
	})
}

// a_label_removed_on_github_unassigns_only_the_person_its_rule_added and
// a_hand_set_assignee_stays_when_github_removes_the_label.
func TestGithubLabelRemovalUnassignsOnlyTheRulesPerson(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_rules_github_", func(t *testing.T, database *db.Database) {
		e := newRuleEnv(t, database)
		raymond, erol := e.person("Raymond"), e.person("Erol")
		// The fixture has a label Bug already: the sync matches names case-insensitively.
		bug := e.label("needs-fix")
		e.rule(bug, raymond, true)

		task := e.syncIssue("needs-fix")
		e.want(task, raymond)
		e.update(task, `"assignee_ids":`+idList([]id.ID{raymond, erol}))
		e.want(task, raymond, erol)
		e.syncIssue()
		e.want(task, erol)
		events := e.ruleEvents(task, "task.unassigned_by_rule")
		if len(events) != 1 || events[0]["label_name"] != "needs-fix" || events[0]["assignee_name"] != "Raymond" {
			t.Fatalf("history: %v", events)
		}
		// Back on GitHub, the label assigns Raymond again.
		e.syncIssue("needs-fix")
		e.want(task, raymond, erol)

		// Removed and set again by hand: now the person's, so the label's removal keeps him.
		e.update(task, `"assignee_ids":[]`)
		e.update(task, `"assignee_ids":`+idList([]id.ID{raymond}))
		e.syncIssue()
		e.want(task, raymond)
	})
}

// a_new_or_enabled_rule_assigns_the_open_tasks_that_already_have_the_label.
func TestANewOrEnabledRuleAssignsOpenTasksWithTheLabel(t *testing.T) {
	testdb.EachBackendNamed(t, "go_s6b_rules_backfill_", func(t *testing.T, database *db.Database) {
		e := newRuleEnv(t, database)
		ctx := context.Background()
		david, raymond := e.person("David"), e.person("Raymond")
		ownerDD := e.label("owner:david-dusi")
		open := e.task([]id.ID{ownerDD}, nil)
		done := e.task([]id.ID{ownerDD}, nil)
		e.update(done, `"status_id":"`+e.f.done.String()+`"`)
		deleted := e.task([]id.ID{ownerDD}, nil)
		exec(t, database, "UPDATE tasks SET deleted_at = 1 WHERE id = $1", deleted)

		e.rule(ownerDD, david, true)
		e.want(open, david)
		if events := e.ruleEvents(open, "task.assigned_by_rule"); len(events) != 1 || events[0]["label_name"] != "owner:david-dusi" {
			t.Fatalf("history: %v", events)
		}
		e.want(done)
		e.want(deleted)

		// A rule made off assigns nobody; turning it on assigns the open tasks with its label.
		bug := e.label("needs-fix")
		task := e.task([]id.ID{bug}, nil)
		rule := e.rule(bug, raymond, false)
		e.want(task)
		on := true
		if _, err := e.store.UpdateLabelRule(ctx, e.f.ws, e.f.project, rule, e.f.owner, LabelRulePatch{Enabled: &on}, "t", timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		e.want(task, raymond)

		// The owner switch: owner:raymond labels already on open tasks assign Raymond when it is turned on, once.
		labeled := e.task([]id.ID{e.label("owner:raymond")}, nil)
		e.want(labeled)
		for range 2 {
			if _, err := e.store.SetOwnerLabels(ctx, e.f.ws, e.f.project, e.f.owner, true, "t", timestamp.Now()); err != nil {
				t.Fatal(err)
			}
		}
		e.want(labeled, raymond)
		if events := e.ruleEvents(labeled, "task.assigned_by_rule"); len(events) != 1 {
			t.Fatalf("history: %v", events)
		}
	})
}
