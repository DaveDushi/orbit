package push

// fork_cleared.go (Fork): the iPhone's notifications go when the person reads what they show, as in Slack or
// iMessage. iOS keeps a delivered notification until the app removes it, so:
//
//   - the app, when it opens and after each read, sends the tags of the notifications it still shows, and removes
//     the ones this server says are read (ReadTags, POST /api/v1/push/notifications/read);
//   - a read on another device (web, desktop) sends the user's iPhones a background push with the read tags
//     (clearRead), which the app takes while it is in the background. APNs and iOS may hold such a push back (Apple:
//     not more than two or three an hour), so it goes only for tags this server pushed and that are now read, and the
//     app's own check on open stays the sure way.
//
// A tag is what the notice's Tag is: chat:<conversation>, chat:<conversation>:<thread root>, inbox:<notification>,
// mail:<thread> or huddle:<conversation>.

import (
	"context"
	"database/sql"
	"log/slog"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

const (
	// The most tags a user's iPhones may still show that this server keeps in mind, newest last.
	maxShownTags = 64
	// The most tags one call of the app or one background push names (a tag is at most ~90 bytes; APNs takes 4 kB).
	MaxReadTags = 40
)

// rememberShown keeps in mind that the user's iPhones show a notice with this tag.
func (s *Service) rememberShown(userID id.ID, tag string) {
	if tag == "" {
		return
	}
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	if s.shown == nil {
		s.shown = map[id.ID][]string{}
	}
	tags := slices.DeleteFunc(s.shown[userID], func(t string) bool { return t == tag })
	tags = append(tags, tag)
	if len(tags) > maxShownTags {
		tags = tags[len(tags)-maxShownTags:]
	}
	s.shown[userID] = tags
}

func (s *Service) shownTags(userID id.ID) []string {
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	return slices.Clone(s.shown[userID])
}

func (s *Service) forgetShown(userID id.ID, read []string) {
	s.badgeMu.Lock()
	defer s.badgeMu.Unlock()
	tags := slices.DeleteFunc(s.shown[userID], func(t string) bool { return slices.Contains(read, t) })
	if len(tags) == 0 {
		delete(s.shown, userID)
		return
	}
	s.shown[userID] = tags
}

const (
	// The member read the conversation's main list to its end (or left it, or it is archived).
	chatReadSQL = "SELECT NOT EXISTS (SELECT 1 FROM chat_members m JOIN chat_conversations c ON c.id = m.conversation_id " +
		"WHERE m.conversation_id = $1 AND m.user_id = $2 AND c.archived_at IS NULL AND c.message_count > m.read_count)"
	// The member read the thread's replies (or no longer follows it).
	threadReadSQL = "SELECT NOT EXISTS (SELECT 1 FROM chat_thread_members tm JOIN chat_messages r ON r.id = tm.root_id " +
		"WHERE tm.root_id = $1 AND tm.user_id = $2 AND tm.conversation_id = $3 AND tm.following = 1 " +
		"AND r.reply_count > tm.read_reply_count)"
	inboxReadSQL = "SELECT NOT EXISTS (SELECT 1 FROM notifications WHERE id = $1 AND recipient_user_id = $2 " +
		"AND read_at IS NULL)"
	// The reader read the thread's newest message, or it left the Inbox (archived, spam, trash, gone).
	mailReadSQL = "SELECT NOT EXISTS (SELECT 1 FROM mail_threads t " +
		"JOIN memberships ms ON ms.workspace_id = t.workspace_id AND ms.user_id = $2 " +
		"LEFT JOIN mail_thread_user_state us ON us.thread_id = t.id AND us.membership_id = ms.id " +
		"WHERE t.id = $1 AND t.folder = 'inbox' AND (us.last_read_at IS NULL OR us.last_read_at < t.last_message_at))"
	// The person answered (is in the live huddle, or joined or declined its ring), or the huddle is over and they
	// read the conversation since. A missed huddle stays until it is seen.
	huddleSeenSQL = "SELECT EXISTS (SELECT 1 FROM huddles h WHERE h.conversation_id = $1 AND (" +
		"EXISTS (SELECT 1 FROM huddle_participants p WHERE p.huddle_id = h.id AND p.user_id = $2) OR " +
		"EXISTS (SELECT 1 FROM huddle_invites i WHERE i.huddle_id = h.id AND i.user_id = $2 " +
		"AND i.state IN ('joined', 'declined'))))"
	// Only a member learns whether the conversation's huddle is live; for anyone else the tag reads as read.
	huddleLiveSQL = "SELECT EXISTS (SELECT 1 FROM huddles WHERE conversation_id = $1 AND EXISTS (SELECT 1 " +
		"FROM chat_members WHERE chat_members.conversation_id = $1 AND chat_members.user_id = $2))"
)

// ReadTags is the tags of tags whose notifications the user's iPhones should no longer show: what they show is read,
// answered or gone. An unknown tag is never read.
func (s *Service) ReadTags(ctx context.Context, userID id.ID, tags []string) ([]string, error) {
	pool := s.database.Pool()
	flag := func(query string, args ...any) (bool, error) {
		var value db.Flag
		err := pool.QueryRowContext(ctx, query, args...).Scan(&value)
		return bool(value), err
	}
	var read []string
	for _, tag := range tags {
		done, err := tagRead(tag, userID, flag)
		if err != nil {
			return nil, err
		}
		if done && !slices.Contains(read, tag) {
			read = append(read, tag)
		}
	}
	return read, nil
}

func tagRead(tag string, userID id.ID, flag func(string, ...any) (bool, error)) (bool, error) {
	kind, rest, _ := strings.Cut(tag, ":")
	parts := strings.Split(rest, ":")
	for _, part := range parts {
		if _, err := id.Parse(part); err != nil {
			return false, nil
		}
	}
	switch {
	case kind == "chat" && len(parts) == 1:
		return flag(chatReadSQL, parts[0], userID)
	case kind == "chat" && len(parts) == 2:
		return flag(threadReadSQL, parts[1], userID, parts[0])
	case kind == "inbox" && len(parts) == 1:
		return flag(inboxReadSQL, parts[0], userID)
	case kind == "mail" && len(parts) == 1:
		return flag(mailReadSQL, parts[0], userID)
	case kind == "huddle" && len(parts) == 1:
		if seen, err := flag(huddleSeenSQL, parts[0], userID); err != nil || seen {
			return seen, err
		}
		if live, err := flag(huddleLiveSQL, parts[0], userID); err != nil || live {
			return false, err
		}
		return flag(chatReadSQL, parts[0], userID)
	}
	return false, nil
}

// ClearedPayload is the APNs body of a background push that names the read tags: no alert, no sound, no badge (the
// badge-only push carries that). user_id is the recipient: an app with several accounts removes only its
// notifications.
func ClearedPayload(userID id.ID, tags []string) []byte {
	payload, _ := jsonx.Marshal(map[string]any{
		"aps":     map[string]any{"content-available": 1},
		"cleared": tags,
		"user_id": userID.String(),
	})
	return payload
}

// clearRead sends the user's iPhones the tags of the notices this server pushed them that are now read.
func (s *Service) clearRead(ctx context.Context, userID id.ID) error {
	sender := s.deviceSender()
	shown := s.shownTags(userID)
	if sender == nil || len(shown) == 0 {
		return nil
	}
	read, err := s.ReadTags(ctx, userID, shown)
	if err != nil || len(read) == 0 {
		return err
	}
	s.forgetShown(userID, read)
	if len(read) > MaxReadTags {
		read = read[len(read)-MaxReadTags:]
	}
	devices, err := s.iphones(ctx, userID, nil)
	if err != nil {
		return err
	}
	for i, result := range sendAll(len(devices), func(i int) error {
		return sender.SendCleared(ctx, devices[i].token, userID, read)
	}) {
		if result != nil {
			_, reason := sendKind(result)
			slog.Info("iPhone background push not sent", "device", devices[i].id, "reason", reason)
		}
	}
	return nil
}

// iphone is a device of push_devices whose session is still good.
type iphone struct{ id, token string }

// iphones is the user's devices whose session is still good, but the sessions in called.
func (s *Service) iphones(ctx context.Context, userID id.ID, called []id.ID) ([]iphone, error) {
	var devices []iphone
	err := s.liveDevices(ctx, "SELECT devices.id, devices.token, devices.session_id FROM push_devices AS devices "+
		"JOIN sessions ON sessions.id = devices.session_id "+
		"WHERE devices.user_id = $1 AND sessions.revoked_at IS NULL "+
		"AND sessions.idle_expires_at > $2 AND sessions.absolute_expires_at > $3", userID,
		func(rows *sql.Rows) error {
			var d iphone
			var session id.ID
			if err := rows.Scan(&d.id, &d.token, &session); err != nil {
				return err
			}
			// The phone shows this ring as a call already (a VoIP push of the same session).
			if slices.Contains(called, session) {
				return nil
			}
			devices = append(devices, d)
			return nil
		})
	return devices, err
}
