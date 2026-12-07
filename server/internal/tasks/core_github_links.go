package tasks

// GitHub links of a task and GET /tasks/{task_id}/github-links.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// GithubLinks is the GitHub issues and pull requests of a task (github_links). The caller checks first that the
// actor sees the task.
func (s *Store) GithubLinks(ctx context.Context, workspaceID, taskID id.ID) ([]GithubLink, error) {
	// Fork (S6b): repository, number and project_repositories (Rust github_links.rs).
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT kind, repository || '#' || issue_number AS title, "+
		"'https://github.com/' || repository || CASE kind WHEN 'pull_request' THEN '/pull/' ELSE '/issues/' END "+
		"|| issue_number AS url, CASE WHEN sync_paused = 1 THEN 'paused' WHEN kind = 'pull_request' THEN pull_state "+
		"ELSE 'active' END AS state, 1 AS source, repository, issue_number FROM github_issue_links WHERE workspace_id = $1 AND task_id = $2 "+
		"UNION ALL SELECT 'pull_request' AS kind, title, url, state, 0 AS source, NULL AS repository, NULL AS issue_number FROM github_pull_links "+
		"WHERE workspace_id = $3 AND task_id = $4 ORDER BY kind, title", workspaceID, taskID, workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []GithubLink{}
	sources := false
	for rows.Next() {
		var (
			link   GithubLink
			source db.Flag
		)
		if err := rows.Scan(&link.Kind, &link.Title, &link.URL, &link.State, &source, &link.Repository, &link.Number); err != nil {
			return nil, err
		}
		link.Source = bool(source)
		sources = sources || link.Source
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !sources {
		return links, nil
	}
	var projectRepositories int64
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT repository FROM github_project_connections "+
		"WHERE workspace_id = $1 AND project_id = (SELECT project_id FROM tasks WHERE id = $2) "+
		"UNION SELECT github_issue_links.repository FROM github_issue_links JOIN tasks ON tasks.id = github_issue_links.task_id "+
		"WHERE github_issue_links.workspace_id = $3 AND tasks.project_id = (SELECT project_id FROM tasks WHERE id = $4)) AS repositories",
		workspaceID, taskID, workspaceID, taskID).Scan(&projectRepositories); err != nil {
		return nil, err
	}
	for i := range links {
		if links[i].Source {
			links[i].ProjectRepositories = &projectRepositories
		}
	}
	return links, nil
}

// listGithubLinks is list_github_links: 404 unless the actor sees the task.
func (h *routes) listGithubLinks(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	if _, err := h.store.GetTask(c.Context(), workspaceID, taskID, actorID); err != nil {
		return Problem(err)
	}
	links, err := h.store.GithubLinks(c.Context(), workspaceID, taskID)
	if err != nil {
		return Problem(err)
	}
	return c.OK(links)
}
