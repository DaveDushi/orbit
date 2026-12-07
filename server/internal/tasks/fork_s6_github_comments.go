package tasks

// Fork (S6): GitHub comment sync (Rust repositories/github_comments.rs). A comment on a synced GitHub issue or pull
// request becomes a note of its task (authored by the GitHub service account, github_author_login set); a member's
// note on a synced task is queued as a github.comment job that posts, edits or deletes its copy on GitHub.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/collab/doc"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jobs"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// GithubCommentJob is the job kind that syncs one note to GitHub.
const GithubCommentJob = "github.comment"

// GithubCommentKind runs one job at a time.
func GithubCommentKind() jobs.JobKind {
	return jobs.NewJobKind(GithubCommentJob).WithConcurrencyLimit(1)
}

// GithubThread is the issue or pull request a comment is on.
type GithubThread struct {
	Repository     string
	Number         int64
	Kind           string
	InstallationID int64
}

// GithubComment is a comment of GitHub.
type GithubComment struct {
	ID        int64
	Body      string
	Login     string
	AvatarURL *string
}

// QueueGithubCommentInTx queues the sync of a member's note on a synced task (create, edit and delete alike: the
// job reads the note's current state). A note that came from GitHub is never sent back.
func QueueGithubCommentInTx(ctx context.Context, tx *sql.Tx, workspaceID, taskID, commentID id.ID, now timestamp.Millis) error {
	var githubID *int64
	var login *string
	err := tx.QueryRowContext(ctx, "SELECT task_comments.github_comment_id, task_comments.github_author_login "+
		"FROM task_comments JOIN github_issue_links ON github_issue_links.task_id = task_comments.task_id "+
		"AND github_issue_links.workspace_id = task_comments.workspace_id WHERE task_comments.id = $1 "+
		"AND task_comments.workspace_id = $2 AND task_comments.task_id = $3 AND github_issue_links.sync_paused = 0",
		commentID, workspaceID, taskID).Scan(&githubID, &login)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if login != nil {
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"workspace_id": workspaceID.String(), "task_id": taskID.String(),
		"comment_id": commentID.String(), "github_comment_id": githubID})
	_, err = jobs.EnqueueIn(ctx, tx, jobs.NewJob(GithubCommentKind(), payload, now).WithWorkspace(workspaceID.String()))
	return err
}

// ApplyGithubComment files a GitHub comment event on its synced task; false when nothing changed (no synced task,
// a known or empty comment). Notifications come from the GitHub login (actor_user_id NULL).
func (s *Store) ApplyGithubComment(ctx context.Context, workspaceID, actorID id.ID, thread GithubThread, action string,
	comment GithubComment, requestID string, now timestamp.Millis) (bool, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var task string
	err = tx.QueryRowContext(ctx, "SELECT github_issue_links.task_id FROM github_issue_links "+
		"JOIN tasks ON tasks.id = github_issue_links.task_id "+
		"JOIN github_project_connections ON github_project_connections.project_id = tasks.project_id "+
		"AND github_project_connections.workspace_id = github_issue_links.workspace_id "+
		"AND github_project_connections.repository = github_issue_links.repository "+
		"WHERE github_issue_links.workspace_id = $1 AND github_issue_links.repository = $2 "+
		"AND github_issue_links.issue_number = $3 AND github_issue_links.kind = $4 "+
		"AND github_issue_links.sync_paused = 0 AND tasks.deleted_at IS NULL "+
		"AND github_project_connections.installation_id = $5",
		workspaceID, thread.Repository, thread.Number, thread.Kind, thread.InstallationID).Scan(&task)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	taskID, err := parseStoredID(task)
	if err != nil {
		return false, err
	}
	if _, err := access.Require(ctx, tx, workspaceID, actorID); err != nil {
		return false, err
	}
	var changed bool
	switch action {
	case "created":
		changed, err = createGithubNote(ctx, tx, workspaceID, taskID, actorID, comment, requestID, now)
	case "edited":
		changed, err = editGithubNote(ctx, tx, workspaceID, taskID, actorID, comment, requestID, now)
	case "deleted":
		changed, err = deleteGithubNote(ctx, tx, workspaceID, taskID, actorID, comment, requestID, now)
	}
	if err != nil || !changed {
		return false, err
	}
	return true, tx.Commit()
}

// notifyFromGithub writes notifications whose actor is a GitHub login (Rust notify_users with
// NotificationActor::Github).
func notifyFromGithub(ctx context.Context, tx *sql.Tx, workspaceID id.ID, login, kind string, taskID id.ID,
	commentID *id.ID, recipients []id.ID, now timestamp.Millis) error {
	for _, recipient := range recipients {
		if err := validateMember(ctx, tx, workspaceID, recipient, "mentioned_user_ids"); err != nil {
			return err
		}
		sees, err := access.UserSeesTask(ctx, tx, taskID, recipient)
		if err != nil {
			return err
		}
		if !sees {
			continue
		}
		subject := taskID
		if commentID != nil {
			subject = *commentID
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, "+
			"actor_github_login, kind, task_id, comment_id, dedupe_key, created_at) "+
			"VALUES ($1, $2, $3, NULL, $4, $5, $6, $7, $8, $9) ON CONFLICT DO NOTHING", id.New(), workspaceID, recipient,
			login, kind, taskID, commentID, fmt.Sprintf("%s:%s:%s:%s", workspaceID, recipient, kind, subject), now); err != nil {
			return err
		}
	}
	return nil
}

// githubMentionable is the mentioned users who are active non-guest members.
func githubMentionable(ctx context.Context, tx *sql.Tx, workspaceID id.ID, candidates []id.ID) ([]id.ID, error) {
	recipients := []id.ID{}
	for _, userID := range candidates {
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM memberships JOIN users ON users.id = memberships.user_id "+
			"WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 AND memberships.role <> 'guest' "+
			"AND users.suspended_at IS NULL", workspaceID, userID).Scan(&count); err != nil {
			return nil, err
		}
		if count > 0 {
			recipients = append(recipients, userID)
		}
	}
	return recipients, nil
}

func followTask(ctx context.Context, tx *sql.Tx, taskID id.ID, users []id.ID, now timestamp.Millis) error {
	for _, userID := range users {
		if _, err := tx.ExecContext(ctx, "INSERT INTO task_followers (task_id, user_id, created_at) VALUES ($1, $2, $3) "+
			"ON CONFLICT DO NOTHING", taskID, userID, now); err != nil {
			return err
		}
	}
	return nil
}

func taskFollowers(ctx context.Context, tx *sql.Tx, workspaceID, taskID id.ID) ([]id.ID, error) {
	values, err := stringColumn(ctx, tx, "SELECT task_followers.user_id FROM task_followers "+
		"JOIN memberships ON memberships.user_id = task_followers.user_id AND memberships.workspace_id = $1 "+
		"AND memberships.role <> 'guest' JOIN users ON users.id = task_followers.user_id AND users.suspended_at IS NULL "+
		"WHERE task_followers.task_id = $2 AND "+access.UserSeesTaskSQL("task_followers.task_id", "task_followers.user_id")+
		" ORDER BY task_followers.created_at, task_followers.user_id", workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	ids := make([]id.ID, 0, len(values))
	for _, value := range values {
		parsed, err := parseStoredID(value)
		if err != nil {
			return nil, err
		}
		ids = append(ids, parsed)
	}
	return ids, nil
}

func createGithubNote(ctx context.Context, tx *sql.Tx, workspaceID, taskID, actorID id.ID, comment GithubComment,
	requestID string, now timestamp.Millis) (bool, error) {
	var known int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM task_comments WHERE workspace_id = $1 AND github_comment_id = $2",
		workspaceID, comment.ID).Scan(&known); err != nil {
		return false, err
	}
	if known > 0 || strings.TrimSpace(comment.Body) == "" {
		return false, nil
	}
	account, err := githubServiceAccountInTx(ctx, tx, workspaceID, actorID, now)
	if err != nil {
		return false, err
	}
	body, blocks, err := commentContent(ctx, tx, workspaceID, taskID, MarkdownContent(comment.Body, nil))
	if err != nil {
		return false, err
	}
	mentioned, err := githubMentionable(ctx, tx, workspaceID, mentionedUsers(blocks))
	if err != nil {
		return false, err
	}
	commentID := id.New()
	if _, err := tx.ExecContext(ctx, "INSERT INTO task_comments (id, workspace_id, task_id, author_id, parent_id, body, "+
		"body_json, version, created_at, updated_at, author_service_account_id, github_comment_id, github_author_login, "+
		"github_author_avatar_url) VALUES ($1, $2, $3, $4, NULL, $5, $6, 0, $7, $7, $8, $9, $10, $11)",
		commentID, workspaceID, taskID, actorID, body, string(doc.Marshal(blocks)), now, account.ID, comment.ID,
		comment.Login, comment.AvatarURL); err != nil {
		return false, err
	}
	if err := notifyFromGithub(ctx, tx, workspaceID, comment.Login, "comment_mentioned", taskID, &commentID, mentioned,
		now); err != nil {
		return false, err
	}
	followers, err := taskFollowers(ctx, tx, workspaceID, taskID)
	if err != nil {
		return false, err
	}
	var others []id.ID
	for _, follower := range followers {
		if !containsID(mentioned, follower) {
			others = append(others, follower)
		}
	}
	if err := notifyFromGithub(ctx, tx, workspaceID, comment.Login, "task_commented", taskID, &commentID, others, now); err != nil {
		return false, err
	}
	if err := followTask(ctx, tx, taskID, mentioned, now); err != nil {
		return false, err
	}
	return true, recordPrincipalMutation(ctx, tx, workspaceID, actorID, &account, "comment.created", "comment", commentID,
		requestID, now)
}

func containsID(list []id.ID, value id.ID) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func editGithubNote(ctx context.Context, tx *sql.Tx, workspaceID, taskID, actorID id.ID, comment GithubComment,
	requestID string, now timestamp.Millis) (bool, error) {
	var stored, body string
	var bodyJSON *string
	err := tx.QueryRowContext(ctx, "SELECT id, body, body_json FROM task_comments WHERE workspace_id = $1 AND task_id = $2 "+
		"AND github_comment_id = $3 AND github_author_login IS NOT NULL", workspaceID, taskID, comment.ID).Scan(&stored,
		&body, &bodyJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	commentID, err := parseStoredID(stored)
	if err != nil {
		return false, err
	}
	if body == strings.TrimSpace(comment.Body) || strings.TrimSpace(comment.Body) == "" {
		return false, nil
	}
	var before []any
	if bodyJSON != nil {
		before, _ = doc.ParseBlocks([]byte(*bodyJSON))
	}
	newBody, blocks, err := commentContent(ctx, tx, workspaceID, taskID, MarkdownContent(comment.Body, nil))
	if err != nil {
		return false, err
	}
	known := mentionedUsers(before)
	var added []id.ID
	for _, userID := range mentionedUsers(blocks) {
		if !containsID(known, userID) {
			added = append(added, userID)
		}
	}
	if added, err = githubMentionable(ctx, tx, workspaceID, added); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE task_comments SET body = $1, body_json = $2, version = version + 1, "+
		"updated_at = $3, github_author_login = $4, github_author_avatar_url = $5 WHERE id = $6", newBody,
		string(doc.Marshal(blocks)), now, comment.Login, comment.AvatarURL, commentID); err != nil {
		return false, err
	}
	if err := notifyFromGithub(ctx, tx, workspaceID, comment.Login, "comment_mentioned", taskID, &commentID, added, now); err != nil {
		return false, err
	}
	if err := followTask(ctx, tx, taskID, added, now); err != nil {
		return false, err
	}
	account, err := githubServiceAccountInTx(ctx, tx, workspaceID, actorID, now)
	if err != nil {
		return false, err
	}
	return true, recordPrincipalMutation(ctx, tx, workspaceID, actorID, &account, "comment.updated", "comment", commentID,
		requestID, now)
}

func deleteGithubNote(ctx context.Context, tx *sql.Tx, workspaceID, taskID, actorID id.ID, comment GithubComment,
	requestID string, now timestamp.Millis) (bool, error) {
	var stored string
	err := tx.QueryRowContext(ctx, "SELECT id FROM task_comments WHERE workspace_id = $1 AND task_id = $2 "+
		"AND github_comment_id = $3 AND github_author_login IS NOT NULL", workspaceID, taskID, comment.ID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	commentID, err := parseStoredID(stored)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM task_comments WHERE id = $1", commentID); err != nil {
		return false, err
	}
	account, err := githubServiceAccountInTx(ctx, tx, workspaceID, actorID, now)
	if err != nil {
		return false, err
	}
	return true, recordPrincipalMutation(ctx, tx, workspaceID, actorID, &account, "comment.deleted", "comment", commentID,
		requestID, now)
}

// GithubNoteBody is a note's markdown for GitHub, signed with its Orbit author (Rust github_body). Mentions become
// code spans, so @Name does not notify a GitHub user of that name.
func GithubNoteBody(body string, bodyJSON *string, author string) string {
	text := body
	if bodyJSON != nil {
		if blocks, err := doc.ParseBlocks([]byte(*bodyJSON)); err == nil {
			for i := range blocks {
				blocks[i] = quoteMentions(blocks[i])
			}
			text = doc.BlocksToMarkdown(blocks, doc.KeepLinks{})
		}
	}
	signature := "\n\n— " + author + " via Orbit"
	room := 65_536 - len([]rune(signature))
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > room {
		runes = runes[:room]
	}
	return string(runes) + signature
}

func quoteMentions(value any) any {
	switch v := value.(type) {
	case []any:
		for i := range v {
			v[i] = quoteMentions(v[i])
		}
		return v
	case map[string]any:
		if v["type"] == "mention" {
			name := "member"
			if props, ok := v["props"].(map[string]any); ok {
				if n, ok := props["name"].(string); ok {
					name = n
				}
			}
			return map[string]any{"type": "text", "text": "@" + name, "styles": map[string]any{"code": true}}
		}
		for key := range v {
			v[key] = quoteMentions(v[key])
		}
		return v
	}
	return value
}
