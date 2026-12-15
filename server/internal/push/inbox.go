package push

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Fork: the inbox push of the Rust fork (PushService::push_inbox): notices without an Orbit actor (a GitHub login
// or a customer's address in actor_github_login, actor_user_id NULL), the followed-task kinds, the GitHub notice
// visibility, and links to the Activity inbox of the notice's workspace.
type inboxRow struct {
	id, workspace, recipient, kind string
	actorID                        *string
	avatarUpdatedAt                *int64
	actor                          *string
	taskTitle, pageTitle           *string
	githubRepository               *string
	githubPullNumber               *int64
	githubActorLogin, githubReview *string
	visible                        int64
	// Fork: the status and note of an improvement_status item's request.
	improvementStatus, improvementNote *string
	// Fork: the request's author and the start of its text (an admin's item about a request to approve).
	improvementAuthor, improvementText *string
	improvementID                      *string
}

// PushInbox notifies the recipients of the inbox notifications that were not pushed yet; it returns how many
// there were. Chat mentions are marked only: ChatMessage did them.
func (s *Service) PushInbox(ctx context.Context) (int, error) {
	pool := s.database.Pool()
	// A task notification whose recipient no longer sees the project is claimed and dropped.
	rows, err := pool.QueryContext(ctx, "SELECT notifications.id, notifications.workspace_id, "+
		"notifications.recipient_user_id, notifications.kind, "+
		"notifications.actor_user_id, user_avatars.updated_at AS avatar_updated_at, "+
		"users.display_name AS actor, tasks.title AS task_title, pages.title AS page_title, "+
		"notifications.github_repository, notifications.github_pull_number, notifications.actor_github_login, "+
		"notifications.github_review_state, improvement_requests.status AS improvement_status, "+
		"improvement_requests.status_note AS improvement_note, improvement_requests.author_id AS improvement_author, "+
		"substr(improvement_requests.body, 1, 300) AS improvement_text, improvement_requests.id AS improvement_id, "+
		"CASE WHEN (notifications.task_id IS NULL OR "+
		access.UserSeesProjectSQL("tasks.project_id", "notifications.recipient_user_id")+") AND "+
		githubNoticeVisibleSQL("notifications")+" THEN 1 ELSE 0 END AS visible "+
		"FROM notifications LEFT JOIN users ON users.id = notifications.actor_user_id "+
		"LEFT JOIN user_avatars ON user_avatars.user_id = users.id "+
		"LEFT JOIN tasks ON tasks.id = notifications.task_id "+
		"LEFT JOIN pages ON pages.id = notifications.page_id "+
		"LEFT JOIN improvement_requests ON improvement_requests.id = notifications.improvement_request_id "+
		"WHERE notifications.pushed_at IS NULL ORDER BY notifications.id LIMIT 100")
	if err != nil {
		return 0, err
	}
	var batch []inboxRow
	for rows.Next() {
		var r inboxRow
		if err := rows.Scan(&r.id, &r.workspace, &r.recipient, &r.kind, &r.actorID, &r.avatarUpdatedAt, &r.actor,
			&r.taskTitle, &r.pageTitle, &r.githubRepository, &r.githubPullNumber, &r.githubActorLogin,
			&r.githubReview, &r.improvementStatus, &r.improvementNote, &r.improvementAuthor,
			&r.improvementText, &r.improvementID, &r.visible); err != nil {
			rows.Close()
			return 0, err
		}
		batch = append(batch, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range batch {
		// Claimed first: a notification is pushed at most once, also when the push fails or another server's
		// inbox pass selected it too.
		result, err := pool.ExecContext(ctx, "UPDATE notifications SET pushed_at = $1 WHERE id = $2 AND pushed_at IS NULL",
			timestamp.Now(), r.id)
		if err != nil {
			return 0, err
		}
		claimed, err := result.RowsAffected()
		if err != nil {
			return 0, err
		}
		if claimed == 0 || r.visible == 0 {
			continue
		}
		kind, notice, ok := inboxNotice(r)
		if !ok {
			continue
		}
		userID, err := id.Parse(r.recipient)
		if err != nil {
			continue
		}
		// Unset for a note from GitHub or a customer (actor_github_login).
		var actorID *id.ID
		if r.actorID != nil {
			if parsed, err := id.Parse(*r.actorID); err == nil {
				actorID = &parsed
			}
		}
		// Nobody is notified of what they did themselves.
		if actorID != nil && *actorID == userID {
			continue
		}
		if actorID != nil {
			notice.Icon = avatarURL(*actorID, r.avatarUpdatedAt)
		}
		if err := s.Notify(ctx, userID, kind, notice); err != nil {
			return 0, err
		}
	}
	return len(batch), nil
}

// inboxNotice is what an inbox notification shows (without its icon); ok is false for a kind that is not pushed
// (chat mentions).
func inboxNotice(r inboxRow) (Kind, Notice, bool) {
	subject := func(title *string) string {
		if title == nil || *title == "" {
			return "Untitled"
		}
		return *title
	}
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}
	// An external author: a GitHub login, or a customer's address (support email).
	email := r.githubActorLogin != nil && strings.Contains(*r.githubActorLogin, "@")
	actor := text(r.actor)
	switch {
	case email:
		actor = *r.githubActorLogin
	case r.githubActorLogin != nil:
		actor = *r.githubActorLogin + " (GitHub)"
	}
	var kind Kind
	var title, body string
	switch r.kind {
	case "task_assigned":
		kind, title, body = TaskAssigned, actor+" assigned you a task", subject(r.taskTitle)
	case "comment_mentioned":
		kind, title, body = Mentions, actor+" mentioned you in a comment", subject(r.taskTitle)
	case "description_mentioned":
		kind, title, body = Mentions, actor+" mentioned you in a task", subject(r.taskTitle)
	case "task_commented":
		if email {
			kind, title, body = FollowedTasks, "New email from "+actor, subject(r.taskTitle)
		} else {
			kind, title, body = FollowedTasks, actor+" commented on a task you follow", subject(r.taskTitle)
		}
	case "task_status_changed":
		kind, title, body = FollowedTasks, actor+" changed the status of a task you follow", subject(r.taskTitle)
	case "page_comment_mentioned":
		kind, title, body = Mentions, actor+" mentioned you in a comment", subject(r.pageTitle)
	case "page_mentioned":
		kind, title, body = Mentions, actor+" mentioned you in a page", subject(r.pageTitle)
	case "github_review_requested", "github_review", "github_merged":
		switch {
		case r.kind == "github_review_requested":
			title = actor + " asked for your review"
		case r.kind == "github_merged":
			title = actor + " merged your pull request"
		case r.githubReview != nil && *r.githubReview == "approved":
			title = actor + " approved your pull request"
		case r.githubReview != nil && *r.githubReview == "changes_requested":
			title = actor + " requested changes"
		default:
			title = actor + " commented on your pull request"
		}
		var number int64
		if r.githubPullNumber != nil {
			number = *r.githubPullNumber
		}
		kind, body = Github, fmt.Sprintf("%s#%d", text(r.githubRepository), number)
	case "improvement_status":
		if r.improvementAuthor != nil && *r.improvementAuthor != r.recipient {
			// An installation admin's item: a member's request waits for approval.
			kind = Improvements
			return kind, Notice{Title: actor + " suggested: " + FirstLine(text(r.improvementText), 80),
				Body: "Open Feedback & fixes to approve or decline it.",
				URL:  "/admin/feedback?request=" + text(r.improvementID), Tag: "inbox:" + r.id, Sound: kind.sound()}, true
		}
		// "Your suggestion is live: Deployed on Monday." The note is the agent's or an admin's text.
		status := improvementStatusWords(text(r.improvementStatus))
		kind, title, body = Improvements, "Your suggestion is "+status, text(r.improvementNote)
		if body == "" {
			body = "Open My suggestions to see it."
		}
		return kind, Notice{Title: title, Body: body, URL: "/profile/suggestions", Tag: "inbox:" + r.id,
			Sound: kind.sound()}, true
	default:
		return "", Notice{}, false
	}
	url := "/activity?workspace=" + r.workspace
	if r.githubRepository != nil && r.githubPullNumber != nil {
		url += fmt.Sprintf("&pr=%s/%d", *r.githubRepository, *r.githubPullNumber)
	}
	return kind, Notice{Title: title, Body: body, URL: url, Tag: "inbox:" + r.id, Sound: kind.sound()}, true
}

// RunInboxService pushes new inbox notifications until ctx ends. Every server runs it: the claim in PushInbox
// makes each notification go once. An error is logged and the next round tries again, so a busy database never
// stops the server.
func (s *Service) RunInboxService(ctx context.Context) error {
	for {
		count, err := s.PushInbox(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.Warn("inbox push", "error", err.Error())
		} else if count == inboxBatch {
			// A full batch: there can be more.
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(inboxInterval):
		}
	}
}

// improvementStatusWords is how a notice names a request's status.
func improvementStatusWords(status string) string {
	switch status {
	case "pending_approval":
		return "waiting for approval"
	case "new":
		return "approved"
	case "building":
		return "being built"
	case "review":
		return "in review"
	case "live":
		return "live"
	case "declined":
		return "declined"
	}
	return "updated"
}

// FirstLine is the first line of text, at most chars characters (with "…" when cut).
func FirstLine(text string, chars int) string {
	line, _, more := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) > chars {
		return string([]rune(line)[:chars-1]) + "…"
	}
	if more {
		return line + " …"
	}
	return line
}
