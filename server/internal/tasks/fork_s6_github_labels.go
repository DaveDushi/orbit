package tasks

// Fork (S6): GitHub task labels (Rust sync_github_labels_in_tx): a synced issue's or pull request's GitHub labels
// become task labels, one way (GitHub → Orbit).

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// GithubLabel is a GitHub label: its name and its color as #rrggbb.
type GithubLabel struct {
	Name  string
	Color string
}

// syncGithubLabelsInTx gives the task the GitHub labels. A name matches a project label case-insensitively; a
// missing label is created with the GitHub color. Only labels the sync added (github_task_labels) are removed when
// GitHub drops them, with the assignees their rules added. Returns the label ids added and removed.
func syncGithubLabelsInTx(ctx context.Context, tx *sql.Tx, workspaceID, projectID, taskID id.ID, labels []GithubLabel,
	actorID id.ID, account *ServiceAccount, requestID string, now timestamp.Millis) ([]string, []string, error) {
	current, err := stringColumn(ctx, tx, "SELECT label_id FROM task_labels WHERE task_id = $1", taskID)
	if err != nil {
		return nil, nil, err
	}
	synced, err := stringColumn(ctx, tx, "SELECT label_id FROM github_task_labels WHERE task_id = $1", taskID)
	if err != nil {
		return nil, nil, err
	}
	wanted := []string{}
	for _, label := range labels {
		var labelID string
		err := tx.QueryRowContext(ctx, "SELECT id FROM labels WHERE workspace_id = $1 AND project_id = $2 "+
			"AND lower(name) = lower($3) ORDER BY id LIMIT 1", workspaceID, projectID, label.Name).Scan(&labelID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			newID := id.New()
			if _, err := tx.ExecContext(ctx, "INSERT INTO labels (id, workspace_id, project_id, name, color, version, "+
				"created_at, updated_at) VALUES ($1, $2, $3, $4, $5, 0, $6, $7)", newID, workspaceID, projectID,
				label.Name, label.Color, now, now); err != nil {
				return nil, nil, err
			}
			if err := recordPrincipalMutation(ctx, tx, workspaceID, account.ID, account, "label.created", "label", newID,
				requestID, now); err != nil {
				return nil, nil, err
			}
			labelID = newID.String()
		case err != nil:
			return nil, nil, err
		}
		if !containsString(wanted, labelID) {
			wanted = append(wanted, labelID)
		}
	}
	w := labelWrite{workspaceID: workspaceID, actorID: actorID, requestID: requestID, now: now}
	added := []string{}
	for _, labelID := range wanted {
		if containsString(current, labelID) {
			continue
		}
		if err := insertTaskLabel(ctx, tx, w, taskID, labelID); err != nil {
			return nil, nil, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO github_task_labels (task_id, label_id) VALUES ($1, $2) "+
			"ON CONFLICT DO NOTHING", taskID, labelID); err != nil {
			return nil, nil, err
		}
		added = append(added, labelID)
	}
	removed := []string{}
	for _, labelID := range synced {
		if containsString(wanted, labelID) {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM task_labels WHERE task_id = $1 AND label_id = $2", taskID, labelID); err != nil {
			return nil, nil, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM github_task_labels WHERE task_id = $1 AND label_id = $2",
			taskID, labelID); err != nil {
			return nil, nil, err
		}
		if err := unassignRemovedLabel(ctx, tx, w, taskID, labelID); err != nil {
			return nil, nil, err
		}
		if containsString(current, labelID) {
			removed = append(removed, labelID)
		}
	}
	return added, removed, nil
}

// githubLabelChangeInTx syncs the labels of a linked task and, when they changed, bumps the task and records
// the change.
func githubLabelChangeInTx(ctx context.Context, tx *sql.Tx, workspaceID id.ID, issue GithubWorkItem, taskID, actorID id.ID,
	account *ServiceAccount, requestID string, now timestamp.Millis) error {
	added, removed, err := syncGithubLabelsInTx(ctx, tx, workspaceID, issue.ProjectID, taskID, issue.Labels, actorID,
		account, requestID, now)
	if err != nil || len(added) == 0 && len(removed) == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE tasks SET version = version + 1, updated_at = $1 WHERE id = $2", now, taskID); err != nil {
		return err
	}
	return audit.Record(ctx, tx, workspaceID, audit.Entry{Action: "task.updated", Outcome: audit.Success,
		ResourceType: "task", ResourceID: &taskID, RequestID: requestID, Metadata: map[string]any{
			"changes":                    map[string]any{"labels": map[string]any{"added": added, "removed": removed}},
			"actor_service_account_id":   account.ID,
			"actor_service_account_name": account.Name,
		}, Now: now})
}
