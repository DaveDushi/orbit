package tasks

// Fork: followers of a task (repositories/task_followers.rs). The members who get an Inbox notification for its new
// notes (task_commented) and status changes (task_status_changed). A member follows a task they created, are
// assigned to, wrote a note on or were @mentioned in, and can follow or unfollow it by hand. A follower who is no
// longer an active member (removed, suspended, now a guest) stays in the table but is not listed or notified.

import (
	"context"
	"database/sql"
	"slices"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// TaskFollowers is the active members who follow a task, in the order they started, and whether the caller does.
type TaskFollowers struct {
	UserIDs   []id.ID `json:"user_ids"`
	Following bool    `json:"following"`
}

// followInTx: users follow the task; nothing changes for one who already does.
func followInTx(ctx context.Context, tx *sql.Tx, taskID id.ID, users []id.ID, now timestamp.Millis) error {
	for _, userID := range users {
		if _, err := tx.ExecContext(ctx, "INSERT INTO task_followers (task_id, user_id, created_at) "+
			"VALUES ($1, $2, $3) ON CONFLICT DO NOTHING", taskID, userID, now); err != nil {
			return err
		}
	}
	return nil
}

func unfollowInTx(ctx context.Context, tx *sql.Tx, taskID, userID id.ID) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM task_followers WHERE task_id = $1 AND user_id = $2", taskID, userID)
	return err
}

// followersInTx is the task's followers who are active members of the workspace, not guests, and still see the
// task's project (a member taken off a private project stays in the table).
func followersInTx(ctx context.Context, tx *sql.Tx, workspaceID, taskID id.ID) ([]id.ID, error) {
	return queryIDs(ctx, tx, "SELECT task_followers.user_id FROM task_followers "+
		"JOIN memberships ON memberships.user_id = task_followers.user_id "+
		"AND memberships.workspace_id = $1 AND memberships.role <> 'guest' "+
		"JOIN users ON users.id = task_followers.user_id AND users.suspended_at IS NULL "+
		"WHERE task_followers.task_id = $2 AND "+
		access.UserSeesTaskSQL("task_followers.task_id", "task_followers.user_id")+
		" ORDER BY task_followers.created_at, task_followers.user_id", workspaceID, taskID)
}

// notifyFollowersInTx notifies the task's followers of a change (kind task_commented or task_status_changed) by
// actorID; never the actor, nor the members in skip (they get another notification of the same change).
func notifyFollowersInTx(ctx context.Context, tx *sql.Tx, workspaceID, actorID id.ID, kind string, taskID id.ID,
	commentID *id.ID, skip []id.ID, now timestamp.Millis) error {
	followers, err := followersInTx(ctx, tx, workspaceID, taskID)
	if err != nil {
		return err
	}
	recipients := []id.ID{}
	for _, userID := range followers {
		if userID != actorID && !slices.Contains(skip, userID) {
			recipients = append(recipients, userID)
		}
	}
	return notifyUsers(ctx, tx, workspaceID, actorID, NotificationRequest{Kind: kind, TaskID: taskID,
		CommentID: commentID, Recipients: recipients}, now)
}

// TaskFollowers is the task's followers. With follow, the actor first follows (true) or unfollows (false) it.
// Only a member who can see the task (not a guest) gets here.
func (s *Store) TaskFollowers(ctx context.Context, workspaceID, taskID, actorID id.ID, follow *bool,
	now timestamp.Millis) (TaskFollowers, error) {
	var (
		tx  *sql.Tx
		err error
	)
	if follow != nil {
		tx, err = s.db.ImmediateTransaction(ctx)
	} else {
		tx, err = s.db.Pool().BeginTx(ctx, nil)
	}
	if err != nil {
		return TaskFollowers{}, err
	}
	defer tx.Rollback()
	if _, err := access.RequireTask(ctx, tx, workspaceID, taskID, actorID); err != nil {
		return TaskFollowers{}, err
	}
	if err := s.checkProjectGrant(ctx, tx, workspaceID, taskID); err != nil {
		return TaskFollowers{}, err
	}
	switch {
	case follow != nil && *follow:
		err = followInTx(ctx, tx, taskID, []id.ID{actorID}, now)
	case follow != nil:
		err = unfollowInTx(ctx, tx, taskID, actorID)
	}
	if err != nil {
		return TaskFollowers{}, err
	}
	userIDs, err := followersInTx(ctx, tx, workspaceID, taskID)
	if err != nil {
		return TaskFollowers{}, err
	}
	if err := tx.Commit(); err != nil {
		return TaskFollowers{}, err
	}
	return TaskFollowers{UserIDs: userIDs, Following: slices.Contains(userIDs, actorID)}, nil
}

func (h *routes) registerForkFollowers(r *httpx.Router) {
	r.Handle("GET "+tasksBase+"/{task_id}/followers", func(c *httpx.Ctx) error { return h.setFollowing(c, nil) })
	follow, unfollow := true, false
	r.Handle("PUT "+tasksBase+"/{task_id}/followers/me", func(c *httpx.Ctx) error { return h.setFollowing(c, &follow) })
	r.Handle("DELETE "+tasksBase+"/{task_id}/followers/me", func(c *httpx.Ctx) error {
		return h.setFollowing(c, &unfollow)
	})
}

func (h *routes) setFollowing(c *httpx.Ctx, follow *bool) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	followers, err := h.store.TaskFollowers(c.Context(), workspaceID, taskID, actorID, follow, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(followers)
}
