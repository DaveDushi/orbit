package tasks

// Fork (S6): label rules, "if a task has label X, assign person Y", per project (Rust
// repositories/label_rules.rs). A rule adds assignees; a person already assigned gets nothing. The only removal:
// when GitHub takes a label off a synced task, the people that label's rule added (task_rule_assignees) leave too,
// unless a label still on the task assigns them as well. With the project's owner switch on, a label
// `owner:<name>` also assigns the member whose handle (email before @) or name is <name>, without regard to case;
// a rule of an `owner:` label is that name's map entry and wins over the match. Every label a task gets goes
// through insertTaskLabel. Only owners, admins and custom roles with label_rules.manage manage the rules.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const ownerLabelPrefix = "owner:"

// LabelRuleRecord is one rule.
type LabelRuleRecord struct {
	ID         id.ID            `json:"id"`
	ProjectID  id.ID            `json:"project_id"`
	LabelID    id.ID            `json:"label_id"`
	LabelName  string           `json:"label_name"`
	LabelColor string           `json:"label_color"`
	UserID     id.ID            `json:"user_id"`
	UserName   string           `json:"user_name"`
	Enabled    bool             `json:"enabled"`
	CreatedAt  timestamp.Millis `json:"created_at"`
	UpdatedAt  timestamp.Millis `json:"updated_at"`
}

// LabelRuleSettings is a project's rules and its owner switch.
type LabelRuleSettings struct {
	Rules []LabelRuleRecord `json:"rules"`
	// `owner:<name>` labels assign the member <name>.
	OwnerLabels bool `json:"owner_labels"`
	// The <name> of each `owner:` label of the project that has no rule and names no member (or several).
	UnmatchedOwnerNames []string `json:"unmatched_owner_names"`
}

// LabelRulePatch changes a rule; nil keeps the field.
type LabelRulePatch struct {
	LabelID *id.ID
	UserID  *id.ID
	Enabled *bool
}

// labelWrite is who adds a label, for the rule's notification and history.
type labelWrite struct {
	workspaceID id.ID
	actorID     id.ID
	requestID   string
	now         timestamp.Millis
}

// insertTaskLabel gives the task the label, then assigns the people that the project's rules name for it.
func insertTaskLabel(ctx context.Context, tx *sql.Tx, w labelWrite, taskID id.ID, labelID string) error {
	if _, err := tx.ExecContext(ctx, "INSERT INTO task_labels (task_id, label_id) VALUES ($1, $2)", taskID, labelID); err != nil {
		return err
	}
	return applyLabelRules(ctx, tx, w, taskID, labelID)
}

// replaceLabelsForkS6 sets the task's labels; only a label the task did not have is added (and runs the label
// rules). A GitHub label removed by hand is no longer the sync's (Rust replace_labels).
func replaceLabelsForkS6(ctx context.Context, tx *sql.Tx, w labelWrite, taskID id.ID, ids []id.ID) error {
	current, err := stringColumn(ctx, tx, "SELECT label_id FROM task_labels WHERE task_id = $1", taskID)
	if err != nil {
		return err
	}
	wanted := make([]string, len(ids))
	for i, labelID := range ids {
		wanted[i] = labelID.String()
	}
	for _, labelID := range current {
		if !containsString(wanted, labelID) {
			if _, err := tx.ExecContext(ctx, "DELETE FROM task_labels WHERE task_id = $1 AND label_id = $2",
				taskID, labelID); err != nil {
				return err
			}
		}
	}
	for _, labelID := range wanted {
		if !containsString(current, labelID) {
			if err := insertTaskLabel(ctx, tx, w, taskID, labelID); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM github_task_labels WHERE task_id = $1 "+
		"AND label_id NOT IN (SELECT label_id FROM task_labels WHERE task_id = $1)", taskID)
	return err
}

func applyLabelRules(ctx context.Context, tx *sql.Tx, w labelWrite, taskID id.ID, labelID string) error {
	labelName, people, found, err := rulePeople(ctx, tx, w.workspaceID, labelID)
	if err != nil || !found {
		return err
	}
	for _, userID := range people {
		if err := assignByRule(ctx, tx, w, taskID, labelID, labelName, userID); err != nil {
			return err
		}
	}
	return nil
}

// rulePeople is the label's name and the people its rules assign; found is false for a missing label.
func rulePeople(ctx context.Context, tx *sql.Tx, workspaceID id.ID, labelID string) (string, []string, bool, error) {
	var labelName, projectID string
	err := tx.QueryRowContext(ctx, "SELECT name, project_id FROM labels WHERE id = $1", labelID).Scan(&labelName, &projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT user_id, enabled FROM label_rules WHERE label_id = $1 ORDER BY created_at, id", labelID)
	if err != nil {
		return "", nil, false, err
	}
	people := []string{}
	count := 0
	for rows.Next() {
		var userID string
		var enabled int64
		if err := rows.Scan(&userID, &enabled); err != nil {
			rows.Close()
			return "", nil, false, err
		}
		count++
		if enabled != 0 {
			people = append(people, userID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", nil, false, err
	}
	// A rule of an `owner:` label is its name map entry: it wins over the handle match, even when it is off.
	if name, ok := ownerName(labelName); count == 0 && ok {
		on, err := ownerLabelsOn(ctx, tx, projectID)
		if err != nil {
			return "", nil, false, err
		}
		if on {
			userID, err := ownerMember(ctx, tx, workspaceID, name)
			if err != nil {
				return "", nil, false, err
			}
			if userID != "" {
				people = append(people, userID)
			}
		}
	}
	return labelName, people, true, nil
}

// unassignRemovedLabel runs after GitHub took labelID off the task: removes the people that the label's rules
// assigned. A person that a label still on the task assigns too stays, now on that label's account.
func unassignRemovedLabel(ctx context.Context, tx *sql.Tx, w labelWrite, taskID id.ID, labelID string) error {
	people, err := stringColumn(ctx, tx, "SELECT user_id FROM task_rule_assignees WHERE task_id = $1 AND label_id = $2 "+
		"ORDER BY user_id", taskID, labelID)
	if err != nil || len(people) == 0 {
		return err
	}
	labels, err := stringColumn(ctx, tx, "SELECT label_id FROM task_labels WHERE task_id = $1 AND label_id <> $2 "+
		"ORDER BY label_id", taskID, labelID)
	if err != nil {
		return err
	}
	type assigning struct {
		label  string
		people []string
	}
	var still []assigning
	for _, other := range labels {
		_, assigned, found, err := rulePeople(ctx, tx, w.workspaceID, other)
		if err != nil {
			return err
		}
		if found {
			still = append(still, assigning{other, assigned})
		}
	}
	var labelName string
	if err := tx.QueryRowContext(ctx, "SELECT name FROM labels WHERE id = $1", labelID).Scan(&labelName); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for _, userID := range people {
		moved := false
		for _, other := range still {
			if containsString(other.people, userID) {
				if _, err := tx.ExecContext(ctx, "UPDATE task_rule_assignees SET label_id = $1 WHERE task_id = $2 "+
					"AND user_id = $3", other.label, taskID, userID); err != nil {
					return err
				}
				moved = true
				break
			}
		}
		if moved {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM task_rule_assignees WHERE task_id = $1 AND user_id = $2",
			taskID, userID); err != nil {
			return err
		}
		removed, err := tx.ExecContext(ctx, "DELETE FROM task_assignees WHERE task_id = $1 AND user_id = $2", taskID, userID)
		if err != nil {
			return err
		}
		if n, _ := removed.RowsAffected(); n == 0 {
			continue
		}
		var assigneeName string
		if err := tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", userID).Scan(&assigneeName); err != nil {
			return err
		}
		// As for the assignment, the rule is the actor: "Unassigned by rule: label → person".
		if err := audit.Record(ctx, tx, w.workspaceID, audit.Entry{Action: "task.unassigned_by_rule",
			Outcome: audit.Success, ResourceType: "task", ResourceID: &taskID, RequestID: w.requestID,
			Metadata: map[string]any{"label_name": labelName, "assignee_id": userID, "assignee_name": assigneeName},
			Now:      w.now}); err != nil {
			return err
		}
	}
	return nil
}

// applyToLabeledTasks runs the rules of labelID for the open tasks that already have the label.
func applyToLabeledTasks(ctx context.Context, tx *sql.Tx, w labelWrite, labelID string) error {
	taskIDs, err := stringColumn(ctx, tx, "SELECT tasks.id FROM task_labels JOIN tasks ON tasks.id = task_labels.task_id "+
		"JOIN task_statuses ON task_statuses.id = tasks.status_id "+
		"WHERE task_labels.label_id = $1 AND tasks.workspace_id = $2 AND tasks.deleted_at IS NULL "+
		"AND task_statuses.category IN ('unstarted', 'started') ORDER BY tasks.id", labelID, w.workspaceID)
	if err != nil {
		return err
	}
	for _, raw := range taskIDs {
		taskID, err := id.Parse(raw)
		if err != nil {
			return Invalid("task_id")
		}
		if err := applyLabelRules(ctx, tx, w, taskID, labelID); err != nil {
			return err
		}
	}
	return nil
}

// assignByRule assigns one person by a rule, unless they are assigned already or may not be assigned.
func assignByRule(ctx context.Context, tx *sql.Tx, w labelWrite, taskID id.ID, labelID, labelName, userID string) error {
	var membershipID, displayName string
	err := tx.QueryRowContext(ctx, "SELECT memberships.id, users.display_name FROM memberships "+
		"JOIN users ON users.id = memberships.user_id "+
		"WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 AND memberships.role <> 'guest' "+
		"AND users.suspended_at IS NULL AND users.deleted_at IS NULL AND "+access.UserSeesTaskSQL("$3", "users.id"),
		w.workspaceID, userID, taskID).Scan(&membershipID, &displayName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	added, err := tx.ExecContext(ctx, "INSERT INTO task_assignees (task_id, membership_id, user_id) VALUES ($1, $2, $3) "+
		"ON CONFLICT DO NOTHING", taskID, membershipID, userID)
	if err != nil {
		return err
	}
	if n, _ := added.RowsAffected(); n == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO task_rule_assignees (task_id, user_id, label_id) VALUES ($1, $2, $3) "+
		"ON CONFLICT DO NOTHING", taskID, userID, labelID); err != nil {
		return err
	}
	user, err := id.Parse(userID)
	if err != nil {
		return Invalid("user_id")
	}
	// The assignee follows the task (Rust task_followers::follow_in_tx).
	if _, err := tx.ExecContext(ctx, "INSERT INTO task_followers (task_id, user_id, created_at) VALUES ($1, $2, $3) "+
		"ON CONFLICT DO NOTHING", taskID, user, w.now); err != nil {
		return err
	}
	if err := notifyUsers(ctx, tx, w.workspaceID, w.actorID, NotificationRequest{Kind: "task_assigned", TaskID: taskID,
		Recipients: []id.ID{user}}, w.now); err != nil {
		return err
	}
	// The rule is the actor (no person): the history reads "Assigned by rule: label → person".
	return audit.Record(ctx, tx, w.workspaceID, audit.Entry{Action: "task.assigned_by_rule", Outcome: audit.Success,
		ResourceType: "task", ResourceID: &taskID, RequestID: w.requestID,
		Metadata: map[string]any{"label_name": labelName, "assignee_id": userID, "assignee_name": displayName},
		Now:      w.now})
}

// ownerName is <name> of a label `owner:<name>` (any case), trimmed.
func ownerName(label string) (string, bool) {
	if len(label) < len(ownerLabelPrefix) || !strings.EqualFold(label[:len(ownerLabelPrefix)], ownerLabelPrefix) {
		return "", false
	}
	name := strings.TrimSpace(label[len(ownerLabelPrefix):])
	return name, name != ""
}

// namesMember: name is the member's handle (email before @), name, or name with dashes for spaces, any case.
func namesMember(name, email, displayName string) bool {
	name = strings.ToLower(name)
	handle, _, _ := strings.Cut(email, "@")
	handle = strings.ToLower(handle)
	display := strings.ToLower(strings.TrimSpace(displayName))
	dashed := strings.Join(strings.Fields(display), "-")
	return name == handle || name == display || name == dashed
}

// ownerMember is the one member that name names, or "" when none or several do.
func ownerMember(ctx context.Context, tx *sql.Tx, workspaceID id.ID, name string) (string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT users.id, users.email, users.display_name FROM memberships "+
		"JOIN users ON users.id = memberships.user_id WHERE memberships.workspace_id = $1 AND memberships.role <> 'guest' "+
		"AND users.suspended_at IS NULL AND users.deleted_at IS NULL", workspaceID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	found := ""
	count := 0
	for rows.Next() {
		var userID, email, displayName string
		if err := rows.Scan(&userID, &email, &displayName); err != nil {
			return "", err
		}
		if namesMember(name, email, displayName) {
			count++
			found = userID
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if count != 1 {
		return "", nil
	}
	return found, nil
}

func ownerLabelsOn(ctx context.Context, tx *sql.Tx, projectID string) (bool, error) {
	var on db.Flag
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM project_label_rule_settings WHERE project_id = $1 "+
		"AND owner_labels = 1)", projectID).Scan(&on)
	return bool(on), err
}

// LabelRuleSettings is the project's rules for a manager.
func (s *Store) LabelRuleSettings(ctx context.Context, workspaceID, projectID, actorID id.ID) (LabelRuleSettings, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return LabelRuleSettings{}, err
	}
	defer tx.Rollback()
	if err := requireLabelRuleManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return LabelRuleSettings{}, err
	}
	settings, err := labelRuleSettingsInTx(ctx, tx, workspaceID, projectID)
	if err != nil {
		return LabelRuleSettings{}, err
	}
	return settings, tx.Commit()
}

// CreateLabelRule adds a rule; an enabled one runs at once for the open tasks with its label.
func (s *Store) CreateLabelRule(ctx context.Context, workspaceID, projectID, actorID, labelID, userID id.ID, enabled bool,
	requestID string, now timestamp.Millis) (LabelRuleRecord, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return LabelRuleRecord{}, err
	}
	defer tx.Rollback()
	if err := requireLabelRuleManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return LabelRuleRecord{}, err
	}
	if err := checkLabelRule(ctx, tx, workspaceID, projectID, labelID, userID, nil); err != nil {
		return LabelRuleRecord{}, err
	}
	ruleID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO label_rules (id, workspace_id, project_id, label_id, user_id, enabled, "+
		"created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", ruleID, workspaceID, projectID, labelID, userID,
		flag(enabled), now, now); err != nil {
		return LabelRuleRecord{}, err
	}
	if err := recordLabelRule(ctx, tx, workspaceID, actorID, "label_rule.created", projectID, ruleID, requestID, now); err != nil {
		return LabelRuleRecord{}, err
	}
	if enabled {
		w := labelWrite{workspaceID: workspaceID, actorID: actorID, requestID: requestID, now: now}
		if err := applyToLabeledTasks(ctx, tx, w, labelID.String()); err != nil {
			return LabelRuleRecord{}, err
		}
	}
	rule, err := labelRuleInTx(ctx, tx, projectID, ruleID)
	if err != nil {
		return LabelRuleRecord{}, err
	}
	return rule, tx.Commit()
}

// UpdateLabelRule changes a rule's label, person or switch.
func (s *Store) UpdateLabelRule(ctx context.Context, workspaceID, projectID, ruleID, actorID id.ID, patch LabelRulePatch,
	requestID string, now timestamp.Millis) (LabelRuleRecord, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return LabelRuleRecord{}, err
	}
	defer tx.Rollback()
	if err := requireLabelRuleManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return LabelRuleRecord{}, err
	}
	current, err := labelRuleInTx(ctx, tx, projectID, ruleID)
	if err != nil {
		return LabelRuleRecord{}, err
	}
	labelID, userID, enabled := current.LabelID, current.UserID, current.Enabled
	if patch.LabelID != nil {
		labelID = *patch.LabelID
	}
	if patch.UserID != nil {
		userID = *patch.UserID
	}
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}
	if labelID != current.LabelID || userID != current.UserID {
		if err := checkLabelRule(ctx, tx, workspaceID, projectID, labelID, userID, &ruleID); err != nil {
			return LabelRuleRecord{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE label_rules SET label_id = $1, user_id = $2, enabled = $3, updated_at = $4 "+
		"WHERE id = $5", labelID, userID, flag(enabled), now, ruleID); err != nil {
		return LabelRuleRecord{}, err
	}
	if err := recordLabelRule(ctx, tx, workspaceID, actorID, "label_rule.updated", projectID, ruleID, requestID, now); err != nil {
		return LabelRuleRecord{}, err
	}
	w := labelWrite{workspaceID: workspaceID, actorID: actorID, requestID: requestID, now: now}
	if enabled {
		if err := applyToLabeledTasks(ctx, tx, w, labelID.String()); err != nil {
			return LabelRuleRecord{}, err
		}
	}
	// The old label of a moved name map entry may go back to the owner switch's name match.
	if _, isOwner := ownerName(current.LabelName); labelID != current.LabelID && isOwner {
		if err := applyToLabeledTasks(ctx, tx, w, current.LabelID.String()); err != nil {
			return LabelRuleRecord{}, err
		}
	}
	rule, err := labelRuleInTx(ctx, tx, projectID, ruleID)
	if err != nil {
		return LabelRuleRecord{}, err
	}
	return rule, tx.Commit()
}

// DeleteLabelRule removes a rule; its assignees stay.
func (s *Store) DeleteLabelRule(ctx context.Context, workspaceID, projectID, ruleID, actorID id.ID, requestID string,
	now timestamp.Millis) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireLabelRuleManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return err
	}
	rule, err := labelRuleInTx(ctx, tx, projectID, ruleID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM label_rules WHERE id = $1", ruleID); err != nil {
		return err
	}
	if err := recordLabelRule(ctx, tx, workspaceID, actorID, "label_rule.deleted", projectID, ruleID, requestID, now); err != nil {
		return err
	}
	// Without its name map entry, an `owner:` label goes back to the owner switch's name match.
	if _, isOwner := ownerName(rule.LabelName); isOwner {
		w := labelWrite{workspaceID: workspaceID, actorID: actorID, requestID: requestID, now: now}
		if err := applyToLabeledTasks(ctx, tx, w, rule.LabelID.String()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetOwnerLabels turns the owner switch on or off.
func (s *Store) SetOwnerLabels(ctx context.Context, workspaceID, projectID, actorID id.ID, enabled bool, requestID string,
	now timestamp.Millis) (LabelRuleSettings, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return LabelRuleSettings{}, err
	}
	defer tx.Rollback()
	if err := requireLabelRuleManager(ctx, tx, workspaceID, projectID, actorID); err != nil {
		return LabelRuleSettings{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO project_label_rule_settings (project_id, owner_labels, updated_at) "+
		"VALUES ($1, $2, $3) ON CONFLICT (project_id) DO UPDATE SET owner_labels = excluded.owner_labels, "+
		"updated_at = excluded.updated_at", projectID, flag(enabled), now); err != nil {
		return LabelRuleSettings{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "label_rules.owner_labels.updated",
		Outcome: audit.Success, ResourceType: "project", ResourceID: &projectID, RequestID: requestID,
		Metadata: map[string]any{"enabled": enabled}, Now: now}); err != nil {
		return LabelRuleSettings{}, err
	}
	if enabled {
		labels, err := stringColumn(ctx, tx, "SELECT id FROM labels WHERE project_id = $1 AND lower(name) LIKE 'owner:%' "+
			"ORDER BY id", projectID)
		if err != nil {
			return LabelRuleSettings{}, err
		}
		w := labelWrite{workspaceID: workspaceID, actorID: actorID, requestID: requestID, now: now}
		for _, labelID := range labels {
			if err := applyToLabeledTasks(ctx, tx, w, labelID); err != nil {
				return LabelRuleSettings{}, err
			}
		}
	}
	settings, err := labelRuleSettingsInTx(ctx, tx, workspaceID, projectID)
	if err != nil {
		return LabelRuleSettings{}, err
	}
	return settings, tx.Commit()
}

// requireLabelRuleManager: a live project the actor sees (else ErrNotFound) and label_rules.manage (else
// ErrForbidden).
func requireLabelRuleManager(ctx context.Context, tx *sql.Tx, workspaceID, projectID, actorID id.ID) error {
	actor, err := access.Actor(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	if actor == nil {
		return ErrNotFound
	}
	var live db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id = $1 AND workspace_id = $2 "+
		"AND deleted_at IS NULL AND "+access.ScopeOf(actor).Project("projects.id")+")", projectID, workspaceID).Scan(&live); err != nil {
		return err
	}
	if !live {
		return ErrNotFound
	}
	if !actor.Can(policy.LabelRulesManage) {
		return ErrForbidden
	}
	return nil
}

// checkLabelRule: the label is the project's, the person can be assigned, and no other rule has both.
func checkLabelRule(ctx context.Context, tx *sql.Tx, workspaceID, projectID, labelID, userID id.ID, ruleID *id.ID) error {
	var label db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM labels WHERE id = $1 AND workspace_id = $2 "+
		"AND project_id = $3)", labelID, workspaceID, projectID).Scan(&label); err != nil {
		return err
	}
	if !label {
		return Invalid("label_id")
	}
	var member db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM memberships JOIN users ON users.id = memberships.user_id "+
		"WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 AND memberships.role <> 'guest' "+
		"AND users.suspended_at IS NULL AND users.deleted_at IS NULL AND "+access.UserSeesProjectSQL("$3", "users.id")+")",
		workspaceID, userID, projectID).Scan(&member); err != nil {
		return err
	}
	if !member {
		return Invalid("user_id")
	}
	var taken db.Flag
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM label_rules WHERE label_id = $1 AND user_id = $2 "+
		"AND id IS DISTINCT FROM $3)", labelID, userID, ruleID).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return ErrConflict
	}
	return nil
}

func recordLabelRule(ctx context.Context, tx *sql.Tx, workspaceID, actorID id.ID, action string, projectID, ruleID id.ID,
	requestID string, now timestamp.Millis) error {
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: action, Outcome: audit.Success,
		ResourceType: "label_rule", ResourceID: &ruleID, RequestID: requestID,
		Metadata: map[string]any{"project_id": projectID}, Now: now})
}

const labelRuleColumns = "label_rules.id, label_rules.project_id, label_rules.label_id, labels.name, labels.color, " +
	"label_rules.user_id, users.display_name, label_rules.enabled, label_rules.created_at, label_rules.updated_at " +
	"FROM label_rules JOIN labels ON labels.id = label_rules.label_id JOIN users ON users.id = label_rules.user_id"

func scanLabelRule(scan func(dest ...any) error) (LabelRuleRecord, error) {
	var r LabelRuleRecord
	var enabled int64
	err := scan(&r.ID, &r.ProjectID, &r.LabelID, &r.LabelName, &r.LabelColor, &r.UserID, &r.UserName, &enabled,
		&r.CreatedAt, &r.UpdatedAt)
	r.Enabled = enabled != 0
	return r, err
}

func labelRuleInTx(ctx context.Context, tx *sql.Tx, projectID, ruleID id.ID) (LabelRuleRecord, error) {
	rule, err := scanLabelRule(tx.QueryRowContext(ctx, "SELECT "+labelRuleColumns+
		" WHERE label_rules.id = $1 AND label_rules.project_id = $2", ruleID, projectID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return LabelRuleRecord{}, ErrNotFound
	}
	return rule, err
}

func labelRuleSettingsInTx(ctx context.Context, tx *sql.Tx, workspaceID, projectID id.ID) (LabelRuleSettings, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+labelRuleColumns+" WHERE label_rules.project_id = $1 "+
		"ORDER BY lower(labels.name), lower(users.display_name), label_rules.id", projectID)
	if err != nil {
		return LabelRuleSettings{}, err
	}
	settings := LabelRuleSettings{Rules: []LabelRuleRecord{}, UnmatchedOwnerNames: []string{}}
	for rows.Next() {
		rule, err := scanLabelRule(rows.Scan)
		if err != nil {
			rows.Close()
			return LabelRuleSettings{}, err
		}
		settings.Rules = append(settings.Rules, rule)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return LabelRuleSettings{}, err
	}
	if settings.OwnerLabels, err = ownerLabelsOn(ctx, tx, projectID.String()); err != nil {
		return LabelRuleSettings{}, err
	}
	// A name with a map entry (a rule of its label) is not unmatched.
	labels, err := stringColumn(ctx, tx, "SELECT name FROM labels WHERE project_id = $1 AND lower(name) LIKE 'owner:%' "+
		"AND NOT EXISTS (SELECT 1 FROM label_rules WHERE label_rules.label_id = labels.id) ORDER BY lower(name)", projectID)
	if err != nil {
		return LabelRuleSettings{}, err
	}
	for _, label := range labels {
		if name, ok := ownerName(label); ok {
			member, err := ownerMember(ctx, tx, workspaceID, name)
			if err != nil {
				return LabelRuleSettings{}, err
			}
			if member == "" {
				settings.UnmatchedOwnerNames = append(settings.UnmatchedOwnerNames, name)
			}
		}
	}
	return settings, nil
}

func stringColumn(ctx context.Context, q db.Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func containsString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func flag(on bool) int64 {
	if on {
		return 1
	}
	return 0
}

// requestIDOf is the request ID of the HTTP request behind ctx ("unknown" outside one), for writes whose
// signature has no request ID.
func requestIDOf(ctx context.Context) string {
	return httpx.InfoOf((&http.Request{}).WithContext(ctx)).RequestID
}
