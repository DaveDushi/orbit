package push

// fork_badge.go (Fork, F8): the number on the iPhone app's icon (apps/server/src/push/badge.rs): what the user has
// not read yet, in every workspace.
//
//   - Chat: what the Chat tab's badge counts, conversation by conversation: every unread message when the user's
//     level is all, else the mentions (with @channel and @here unless muted).
//   - Inbox: the unread notifications the Activity inbox lists (not for a guest, who has no inbox), but not its
//     chat mentions: they are mentions in a channel's main list, which chat counts already.

import (
	"context"
	"log/slog"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// reachableDMSQL is the condition that a DM conversation c stays readable while no guest in it lost every shared
// non-DM conversation with the other member (repositories::chat::reachable_dm).
const reachableDMSQL = "(c.kind <> 'dm' OR NOT EXISTS (SELECT 1 FROM chat_members dm_guest " +
	"JOIN memberships dm_role ON dm_role.workspace_id = c.workspace_id " +
	"AND dm_role.user_id = dm_guest.user_id AND dm_role.role = 'guest' " +
	"JOIN chat_members dm_other ON dm_other.conversation_id = dm_guest.conversation_id " +
	"AND dm_other.user_id <> dm_guest.user_id " +
	"WHERE dm_guest.conversation_id = c.id AND NOT EXISTS (SELECT 1 FROM chat_members dm_own " +
	"JOIN chat_members dm_theirs ON dm_theirs.conversation_id = dm_own.conversation_id " +
	"JOIN chat_conversations dm_shared ON dm_shared.id = dm_own.conversation_id " +
	"WHERE dm_own.workspace_id = c.workspace_id AND dm_own.user_id = dm_guest.user_id " +
	"AND dm_theirs.user_id = dm_other.user_id AND dm_shared.kind <> 'dm' " +
	"AND dm_shared.archived_at IS NULL)))"

// notificationReachableSQL is repositories::tasks::notification_reachable_sql: a page notice while the page is
// not trashed and in the recipient's reach, a chat notice while the recipient can read the conversation.
const notificationReachableSQL = "(notifications.page_id IS NULL OR EXISTS (SELECT 1 FROM pages " +
	"WHERE pages.id = notifications.page_id AND pages.deleted_at IS NULL " +
	"AND (pages.teamspace_id IS NOT NULL OR pages.owner_id = notifications.recipient_user_id))) " +
	"AND (notifications.chat_conversation_id IS NULL OR EXISTS (SELECT 1 FROM chat_conversations c " +
	"WHERE c.id = notifications.chat_conversation_id AND (c.kind = 'public' " +
	"OR EXISTS (SELECT 1 FROM chat_members WHERE chat_members.conversation_id = c.id " +
	"AND chat_members.user_id = notifications.recipient_user_id)) AND " + reachableDMSQL + "))"

// githubPersonSQL is github::user_tokens::github_person_sql: a member (not a guest, not suspended or deleted, no
// agent) who may use GitHub in the workspace.
func githubPersonSQL(workspace, user string) string {
	return "EXISTS (SELECT 1 FROM memberships gm JOIN users gu ON gu.id = gm.user_id " +
		"WHERE gm.workspace_id = " + workspace + " AND gm.user_id = " + user + " AND gm.role <> 'guest' " +
		"AND gu.suspended_at IS NULL AND gu.deleted_at IS NULL " +
		"AND NOT EXISTS (SELECT 1 FROM agent_bot WHERE agent_bot.user_id = gm.user_id) " +
		"AND NOT EXISTS (SELECT 1 FROM agent_profiles WHERE agent_profiles.user_id = gm.user_id))"
}

// githubNoticeVisibleSQL is github::notify::github_notice_visible_sql: a pull request notice shows while its
// recipient may use GitHub and sees a live project connected to the repository.
func githubNoticeVisibleSQL(notification string) string {
	return "(" + notification + ".github_repository IS NULL OR (" +
		githubPersonSQL(notification+".workspace_id", notification+".recipient_user_id") +
		" AND EXISTS (SELECT 1 FROM github_project_connections gc " +
		"JOIN projects gp ON gp.id = gc.project_id WHERE gc.workspace_id = " + notification + ".workspace_id " +
		"AND lower(gc.repository) = " + notification + ".github_repository AND gp.deleted_at IS NULL AND " +
		access.UserSeesProjectSQL("gp.id", notification+".recipient_user_id") + ")))"
}

var (
	badgeChatSQL = "SELECT CAST(COALESCE(SUM(CASE m.notify " +
		"WHEN 'all' THEN CASE WHEN c.message_count > m.read_count THEN c.message_count - m.read_count ELSE 0 END " +
		"WHEN 'muted' THEN m.mention_count " +
		"ELSE m.mention_count + m.broadcast_count END), 0) AS BIGINT) " +
		"FROM chat_members m JOIN chat_conversations c ON c.id = m.conversation_id " +
		"JOIN memberships ON memberships.workspace_id = m.workspace_id AND memberships.user_id = m.user_id " +
		"WHERE m.user_id = $1 AND c.archived_at IS NULL AND " + reachableDMSQL
	badgeInboxSQL = "SELECT COUNT(*) FROM notifications " +
		"JOIN memberships ON memberships.workspace_id = notifications.workspace_id " +
		"AND memberships.user_id = notifications.recipient_user_id AND memberships.role <> 'guest' " +
		"WHERE notifications.recipient_user_id = $1 AND notifications.read_at IS NULL " +
		// Fork: chat_message; mail_received while the iPhone app has no mail screens.
		"AND notifications.kind NOT IN ('chat_mentioned', 'chat_message', 'mail_received') " +
		"AND " + notificationReachableSQL + " AND (notifications.task_id IS NULL OR " +
		access.UserSeesTaskSQL("notifications.task_id", "notifications.recipient_user_id") + ") AND " +
		githubNoticeVisibleSQL("notifications")
)

// BadgeCount is the badge of the user: unread chat plus unread inbox.
func (s *Service) BadgeCount(ctx context.Context, userID id.ID) (int64, error) {
	pool := s.database.Pool()
	var chat, inbox int64
	if err := pool.QueryRowContext(ctx, badgeChatSQL, userID).Scan(&chat); err != nil {
		return 0, err
	}
	if err := pool.QueryRowContext(ctx, badgeInboxSQL, userID).Scan(&inbox); err != nil {
		return 0, err
	}
	return chat + inbox, nil
}

// sentBadge records badge as the one the user's iPhones got last and returns the one before (known is false for
// a user who got none since the start).
func (s *Service) sentBadge(userID id.ID, badge int64) (last int64, known bool) {
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	if s.badges == nil {
		s.badges = map[id.ID]int64{}
	}
	last, known = s.badges[userID]
	s.badges[userID] = badge
	return last, known
}

// UpdateBadge sends the user's iPhones the app icon's badge when it is not the one they got last; it returns how
// many iPhones took it.
func (s *Service) UpdateBadge(ctx context.Context, userID id.ID) (int, error) {
	return s.deliverDevices(ctx, userID, nil, nil)
}

// BadgeChanged is UpdateBadge after something changed the badge without a push (the user read something), after
// the response went out; the iPhones also remove the notifications of what is now read (fork_cleared.go).
func (s *Service) BadgeChanged(userID id.ID) {
	if s.deviceSender() == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), badgeCheckTimeout)
		defer cancel()
		if _, err := s.UpdateBadge(ctx, userID); err != nil {
			slog.Warn("iPhone badge push", "error", err.Error())
		}
		if err := s.clearRead(ctx, userID); err != nil {
			slog.Warn("iPhone background push", "error", err.Error())
		}
	}()
}
