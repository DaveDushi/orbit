package tasks

// Owner: SOCIAL. The notification inbox (list, mark one read, mark all read).

import (
	"context"
	"fmt"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// notificationColumns are the columns scanNotification reads, with the current status of a task notification's
// task.
const notificationColumns = "id, workspace_id, recipient_user_id, actor_user_id, kind, task_id, comment_id, " +
	"page_id, page_thread_id, page_comment_id, page_block_id, chat_conversation_id, chat_message_id, import_source, " +
	"import_id, import_status, github_repository, github_pull_number, github_actor_login, github_review_state, " +
	"chat_report_id, read_at, created_at, " +
	"(SELECT s.name FROM tasks t JOIN task_statuses s ON s.id = t.status_id WHERE t.id = notifications.task_id) AS task_status_name, " +
	"(SELECT s.color FROM tasks t JOIN task_statuses s ON s.id = t.status_id WHERE t.id = notifications.task_id) AS task_status_color, " +
	"(SELECT s.category FROM tasks t JOIN task_statuses s ON s.id = t.status_id WHERE t.id = notifications.task_id) AS task_status_category, " +
	"actor_github_login, chat_thread_root_id, mail_thread_id, " + // Fork.
	// Fork: the voice note of a chat item's message: its length and the start of its transcript.
	"(SELECT COALESCE(vn.duration_ms, f.voice_duration_ms) FROM chat_message_files f " +
	"LEFT JOIN chat_voice_notes vn ON vn.source_blob_id = f.blob_id WHERE f.message_id = notifications.chat_message_id " +
	"AND f.voice_duration_ms IS NOT NULL ORDER BY f.created_at LIMIT 1) AS chat_voice_duration_ms, " +
	"(SELECT substr(vn.transcript, 1, 160) FROM chat_message_files f JOIN chat_voice_notes vn " +
	"ON vn.source_blob_id = f.blob_id WHERE f.message_id = notifications.chat_message_id " +
	"AND f.voice_duration_ms IS NOT NULL ORDER BY f.created_at LIMIT 1) AS chat_voice_transcript, " +
	// Fork: the request of an improvement_status item, its status and note.
	"improvement_request_id, " +
	"(SELECT r.status FROM improvement_requests r WHERE r.id = notifications.improvement_request_id) " +
	"AS improvement_status, " +
	"(SELECT r.status_note FROM improvement_requests r WHERE r.id = notifications.improvement_request_id) " +
	"AS improvement_note, " +
	"(SELECT r.author_id FROM improvement_requests r WHERE r.id = notifications.improvement_request_id) " +
	"AS improvement_author_id, " +
	"(SELECT substr(r.body, 1, 300) FROM improvement_requests r WHERE r.id = notifications.improvement_request_id) " +
	"AS improvement_text, " +
	"(SELECT u.display_name FROM improvement_requests r JOIN users u ON u.id = r.author_id " +
	"WHERE r.id = notifications.improvement_request_id) AS improvement_author_name, " +
	// Fork: the domain of a mail_rules_failed item.
	"mail_domain_id, (SELECT d.name FROM mail_domains d WHERE d.id = notifications.mail_domain_id) AS mail_domain_name, " +
	// Fork: the preview of a chat item: the start of its message, only while the recipient reads it under the chat
	// rules (chat.loadAccess: a member, or a non-guest in a public channel; a DM that stays reachable), the message is
	// not deleted and its author is not someone the recipient blocked.
	"(SELECT substr(m.body, 1, 300) FROM chat_messages m JOIN chat_conversations c ON c.id = m.conversation_id " +
	"WHERE m.id = notifications.chat_message_id AND m.deleted_at IS NULL AND m.kind = 'message' " +
	"AND c.workspace_id = notifications.workspace_id " +
	"AND (EXISTS (SELECT 1 FROM chat_members pm WHERE pm.conversation_id = c.id " +
	"AND pm.user_id = notifications.recipient_user_id) OR (c.kind = 'public' AND NOT EXISTS (SELECT 1 FROM memberships pg " +
	"WHERE pg.workspace_id = notifications.workspace_id AND pg.user_id = notifications.recipient_user_id " +
	"AND pg.role = 'guest'))) AND NOT EXISTS (SELECT 1 FROM user_blocks pb " +
	"WHERE pb.blocker_id = notifications.recipient_user_id AND pb.blocked_id = m.author_id) AND " + reachableDMSQL + ") AS chat_preview, " +
	// Fork: the preview of a mail item: its thread's subject, only while the recipient reads the thread's mailbox.
	"(SELECT substr(mt.subject, 1, 300) FROM mail_threads mt JOIN mailbox_members mm ON mm.mailbox_id = mt.mailbox_id " +
	"JOIN memberships ms ON ms.id = mm.membership_id WHERE mt.id = notifications.mail_thread_id " +
	"AND ms.user_id = notifications.recipient_user_id LIMIT 1) AS mail_subject"

// reachableDMSQL is the SQL condition that a DM conversation `c` stays readable while no guest in it lost every
// shared non-DM conversation with the other member.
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

// Notifications is a page of the caller's notifications, newest first; unreadOnly leaves out read ones. Without the
// chat_message items (NotificationsWith).
func (s *Store) Notifications(ctx context.Context, workspaceID, actorID id.ID, unreadOnly bool, cursorText *string,
	limit int) (Page[NotificationRecord], error) {
	return s.NotificationsWith(ctx, workspaceID, actorID, unreadOnly, false, false, cursorText, limit)
}

// NotificationsWith is Notifications, with the chat_message items (direct messages, followed threads) when
// chatMessages is set, and the mail_received items (new mail) when mail is set (Fork: only clients that show them
// ask).
func (s *Store) NotificationsWith(ctx context.Context, workspaceID, actorID id.ID, unreadOnly, chatMessages, mail bool,
	cursorText *string, limit int) (Page[NotificationRecord], error) {
	return s.NotificationsOf(ctx, workspaceID, actorID, unreadOnly,
		NotificationKinds{ChatMessages: chatMessages, Mail: mail}, cursorText, limit)
}

// NotificationKinds are the fork's kinds that only clients that show them ask for.
type NotificationKinds struct {
	// chat_message: direct messages and replies in followed threads.
	ChatMessages bool
	// mail_received: new mail.
	Mail bool
	// improvement_status: a status change of the user's own "Suggest a change" request.
	Improvements bool
}

// NotificationsOf is Notifications with the opt-in kinds of include.
func (s *Store) NotificationsOf(ctx context.Context, workspaceID, actorID id.ID, unreadOnly bool,
	include NotificationKinds, cursorText *string, limit int) (Page[NotificationRecord], error) {
	chatMessages, mail := include.ChatMessages, include.Mail
	actor, err := access.Require(ctx, s.db.Pool(), workspaceID, actorID)
	if err != nil {
		return Page[NotificationRecord]{}, err
	}
	scope := access.ScopeOf(actor)
	fingerprint := fmt.Sprintf("notifications:%s:%t", actorID, unreadOnly)
	if chatMessages {
		fingerprint += ":chat"
	}
	if mail {
		fingerprint += ":mail"
	}
	if include.Improvements {
		fingerprint += ":improvements"
	}
	createdAt, lastID, after, err := cursorI64Pair(cursorText, fingerprint)
	if err != nil {
		return Page[NotificationRecord]{}, err
	}
	query := db.NewSqlBuilder("SELECT " + notificationColumns + " FROM notifications WHERE workspace_id = ")
	query.PushBind(workspaceID).Push(" AND recipient_user_id = ").PushBind(actorID).
		// Page-comment mentions stay hidden while the page is trashed or out of the recipient's reach (moved into
		// someone else's private space).
		Push(" AND (page_id IS NULL OR EXISTS (SELECT 1 FROM pages WHERE pages.id = notifications.page_id " +
			"AND pages.deleted_at IS NULL " +
			"AND (pages.teamspace_id IS NOT NULL OR pages.owner_id = notifications.recipient_user_id)))").
		// Chat mentions stay hidden once the recipient cannot read the conversation (it left a private channel).
		Push(" AND (chat_conversation_id IS NULL OR EXISTS (SELECT 1 FROM chat_conversations c " +
			"WHERE c.id = notifications.chat_conversation_id AND (c.kind = 'public' " +
			"OR EXISTS (SELECT 1 FROM chat_members WHERE chat_members.conversation_id = c.id " +
			"AND chat_members.user_id = notifications.recipient_user_id)) AND ").
		Push(reachableDMSQL).Push("))").
		// Task notifications stay hidden once the recipient no longer sees the project.
		Push(" AND (task_id IS NULL OR ").Push(scope.Task("notifications.task_id")).Push(")").
		// Fork: mail items stay hidden once the recipient no longer reads the thread's mailbox.
		Push(" AND (mail_thread_id IS NULL OR EXISTS (SELECT 1 FROM mail_threads mt " +
			"JOIN mailbox_members mm ON mm.mailbox_id = mt.mailbox_id " +
			"JOIN memberships ms ON ms.id = mm.membership_id " +
			"WHERE mt.id = notifications.mail_thread_id AND ms.user_id = notifications.recipient_user_id))")
	if unreadOnly {
		query.Push(" AND read_at IS NULL")
	}
	if !chatMessages {
		query.Push(" AND kind <> 'chat_message'")
	}
	if !mail {
		query.Push(" AND kind NOT IN ('mail_received', 'mail_rules_failed')")
	}
	if !include.Improvements {
		query.Push(" AND kind <> 'improvement_status'")
	}
	if after {
		query.Push(" AND (created_at < ").PushBind(createdAt).
			Push(" OR (created_at = ").PushBind(createdAt).
			Push(" AND id < ").PushBind(lastID).Push("))")
	}
	limit = socialLimit(limit)
	query.Push(" ORDER BY created_at DESC, id DESC LIMIT ").PushBind(int64(limit + 1))
	rows, err := s.db.Pool().QueryContext(ctx, query.SQL(), query.Args()...)
	if err != nil {
		return Page[NotificationRecord]{}, err
	}
	defer rows.Close()
	items := []NotificationRecord{}
	for rows.Next() {
		notification, err := scanNotification(rows.Scan)
		if err != nil {
			return Page[NotificationRecord]{}, err
		}
		items = append(items, notification)
	}
	if err := rows.Err(); err != nil {
		return Page[NotificationRecord]{}, err
	}
	return finishPage(items, limit, fingerprint, func(n NotificationRecord) []string {
		return []string{socialMillisText(n.CreatedAt), n.ID.String()}
	})
}

// MarkNotificationRead marks one of the caller's notifications read (a read one keeps its read_at).
func (s *Store) MarkNotificationRead(ctx context.Context, workspaceID, actorID, notificationID id.ID,
	now timestamp.Millis) (NotificationRecord, error) {
	if _, err := access.Require(ctx, s.db.Pool(), workspaceID, actorID); err != nil {
		return NotificationRecord{}, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return NotificationRecord{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE notifications SET read_at = COALESCE(read_at, $1) "+
		"WHERE id = $2 AND workspace_id = $3 AND recipient_user_id = $4",
		now, notificationID, workspaceID, actorID); err != nil {
		return NotificationRecord{}, err
	}
	notification, err := scanNotification(tx.QueryRowContext(ctx, "SELECT "+notificationColumns+" FROM notifications "+
		"WHERE id = $1 AND workspace_id = $2 AND recipient_user_id = $3", notificationID, workspaceID, actorID).Scan)
	if err != nil {
		return NotificationRecord{}, noRows(err)
	}
	if err := tx.Commit(); err != nil {
		return NotificationRecord{}, err
	}
	s.inboxChanged(workspaceID, actorID)
	return notification, nil
}

// MarkNotificationsRead marks all of the caller's unread notifications read; it returns how many changed.
func (s *Store) MarkNotificationsRead(ctx context.Context, workspaceID, actorID id.ID, now timestamp.Millis) (uint64, error) {
	if _, err := access.Require(ctx, s.db.Pool(), workspaceID, actorID); err != nil {
		return 0, err
	}
	result, err := s.db.Pool().ExecContext(ctx, "UPDATE notifications SET read_at = $1 WHERE workspace_id = $2 "+
		"AND recipient_user_id = $3 AND read_at IS NULL", now, workspaceID, actorID)
	if err != nil {
		return 0, err
	}
	changed, err := result.RowsAffected()
	if err == nil && changed > 0 {
		s.inboxChanged(workspaceID, actorID)
	}
	return uint64(changed), err
}

// inboxChanged tells the user's open tabs and apps to load the inbox again (Home's Inbox card, the bell): a read in
// one of them shows in the others.
func (s *Store) inboxChanged(workspaceID, userID id.ID) {
	live.Of(s.db).Signal(workspaceID, live.Users(userID), "inbox", map[string]any{"type": "changed"})
}

// scanNotification reads a row of notificationColumns (notification_from_row).
func scanNotification(scan func(dest ...any) error) (NotificationRecord, error) {
	var (
		n                                                   NotificationRecord
		idText, workspaceText, recipientText                string
		actorText                                           *string // Fork: NULL without an Orbit actor.
		task, comment, page, thread, pageComment, chat, msg *string
		importID, report, threadRoot, mailThread            *string
		readAt                                              *int64
		createdAt                                           int64
		voiceDuration                                       *int64
		voiceTranscript                                     *string
		improvementRequest, improvementStatus               *string
		improvementAuthor, improvementText                  *string
		mailDomain                                          *string
	)
	if err := scan(&idText, &workspaceText, &recipientText, &actorText, &n.Kind, &task, &comment, &page, &thread,
		&pageComment, &n.PageBlockID, &chat, &msg, &n.ImportSource, &importID, &n.ImportStatus, &n.GithubRepository,
		&n.GithubPullNumber, &n.GithubActorLogin, &n.GithubReviewState, &report, &readAt, &createdAt,
		&n.TaskStatusName, &n.TaskStatusColor, &n.TaskStatusCategory, &n.ActorGithubLogin, &threadRoot, &mailThread, &voiceDuration,
		&voiceTranscript, &improvementRequest, &improvementStatus, &n.ImprovementNote,
		&improvementAuthor, &improvementText, &n.ImprovementAuthorName, &mailDomain, &n.MailDomainName, &n.ChatPreview,
		&n.MailSubject); err != nil {
		return NotificationRecord{}, err
	}
	var err error
	for _, field := range []struct {
		text string
		dst  *id.ID
	}{{idText, &n.ID}, {workspaceText, &n.WorkspaceID}, {recipientText, &n.RecipientUserID}} {
		if *field.dst, err = parseStoredID(field.text); err != nil {
			return NotificationRecord{}, err
		}
	}
	for _, field := range []struct {
		text *string
		dst  **id.ID
	}{{task, &n.TaskID}, {comment, &n.CommentID}, {page, &n.PageID}, {thread, &n.PageThreadID},
		{pageComment, &n.PageCommentID}, {chat, &n.ChatConversationID}, {msg, &n.ChatMessageID},
		{importID, &n.ImportID}, {report, &n.ChatReportID}, {actorText, &n.ActorUserID},
		{threadRoot, &n.ChatThreadRootID}, {mailThread, &n.MailThreadID}, {improvementRequest, &n.ImprovementRequestID},
		{improvementAuthor, &n.ImprovementAuthorID}, {mailDomain, &n.MailDomainID}} {
		if *field.dst, err = socialOptionalID(field.text); err != nil {
			return NotificationRecord{}, err
		}
	}
	n.ReadAt = millis(readAt)
	n.CreatedAt = timestamp.Millis(createdAt)
	if voiceDuration != nil {
		n.ChatVoice = &ChatVoiceSummary{DurationMs: *voiceDuration, Transcript: voiceTranscript}
	}
	n.ImprovementStatus = improvementStatus
	if improvementText != nil {
		// Only the first line: the inbox names the request; the text is untrusted, shown as plain text.
		line, _, _ := strings.Cut(strings.TrimSpace(*improvementText), "\n")
		if runes := []rune(line); len(runes) > 120 {
			line = string(runes[:119]) + "…"
		}
		n.ImprovementText = &line
	}
	return n, nil
}
