package push

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// ChatMessage notifies the members a new chat message is for, after the response went out.
func (s *Service) ChatMessage(message *chat.MessageRecord) {
	if message.Deleted {
		return
	}
	copied := *message
	go func() {
		if err := s.ChatMessageNow(context.Background(), &copied); err != nil {
			slog.Warn("chat push", "error", err.Error())
		}
	}()
}

// ChatMessageNow is ChatMessage, done when it returns.
func (s *Service) ChatMessageNow(ctx context.Context, message *chat.MessageRecord) error {
	pool := s.database.Pool()
	var kind, name, workspaceID, authorName string
	var avatarUpdatedAt *int64
	err := pool.QueryRowContext(ctx,
		"SELECT chat_conversations.kind, chat_conversations.name, chat_conversations.workspace_id, "+
			"users.display_name AS author, user_avatars.updated_at AS avatar_updated_at "+
			"FROM chat_conversations JOIN users ON users.id = $1 "+
			"LEFT JOIN user_avatars ON user_avatars.user_id = users.id "+
			"WHERE chat_conversations.id = $2", message.AuthorID, message.ConversationID).
		Scan(&kind, &name, &workspaceID, &authorName, &avatarUpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	dm := kind == "dm"
	// An integration's message names the integration, and its creator gets the push too.
	bot := message.Bot
	author, sender := authorName, message.AuthorID
	if bot != nil {
		author, sender = bot.Name, bot.WebhookID
	}
	threadOnly := message.ThreadRootID != nil && !message.AlsoInChannel
	type member struct {
		userID                      string
		notify                      string
		mentioned, following, guest db.Flag
	}
	rows, err := pool.QueryContext(ctx,
		"SELECT members.user_id, members.notify, "+
			"EXISTS (SELECT 1 FROM chat_message_mentions AS mentions "+
			"WHERE mentions.message_id = $1 AND mentions.user_id = members.user_id) AS mentioned, "+
			"EXISTS (SELECT 1 FROM chat_thread_members AS threads "+
			"WHERE threads.root_id = $2 AND threads.user_id = members.user_id "+
			"AND threads.following = 1) AS following, "+
			"EXISTS (SELECT 1 FROM memberships WHERE memberships.workspace_id = members.workspace_id "+
			"AND memberships.user_id = members.user_id AND memberships.role = 'guest') AS guest "+
			"FROM chat_members AS members WHERE members.conversation_id = $3 AND members.user_id <> $4",
		message.ID, message.ThreadRootID, message.ConversationID, sender)
	if err != nil {
		return err
	}
	var members []member
	for rows.Next() {
		var m member
		if err := rows.Scan(&m.userID, &m.notify, &m.mentioned, &m.following, &m.guest); err != nil {
			rows.Close()
			return err
		}
		members = append(members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(members) == 0 {
		return nil
	}
	var online []id.ID
	if parsed, err := id.Parse(workspaceID); err == nil && message.Mentions.Here {
		online = s.hub.Online(parsed)
	}

	// Fork: the workspace too: a tap opens the conversation in its workspace, also when another one is open (the
	// web and the app switch to it).
	url := "/chat/" + message.ConversationID.String() + "?"
	// A thread's notifications are grouped and replaced apart from the conversation's.
	tag := "chat:" + message.ConversationID.String()
	if threadOnly {
		url += "thread=" + message.ThreadRootID.String() + "&"
		tag += ":" + message.ThreadRootID.String()
	}
	url += "workspace=" + workspaceID
	title := author
	if !dm {
		title = author + " in #" + name
	}
	if threadOnly {
		title += " · thread"
	}
	var icon *string
	if bot == nil {
		icon = avatarURL(message.AuthorID, avatarUpdatedAt)
	}
	chatNotice := &ChatNotice{SenderID: sender.String(), SenderName: author, ConversationID: message.ConversationID.String()}
	if !dm {
		chatNotice.GroupName = name
	}
	body, err := s.readable(ctx, message, workspaceID, true)
	if err != nil {
		return err
	}
	// Fork: a message with nothing to show (an agent's empty answer, only its activity) notifies nobody: an alert
	// without text showed on the iPhone as an empty notification.
	if body == "" {
		slog.Info("push skipped", "tag", "chat:"+message.ConversationID.String(), "reason", "the message has no text")
		return nil
	}
	// A guest does not see public channels, so their names stay out of its notifications.
	guestBody := body
	if strings.Contains(message.Body, "<#") && slices.ContainsFunc(members, func(m member) bool { return bool(m.guest) }) {
		if guestBody, err = s.readable(ctx, message, workspaceID, false); err != nil {
			return err
		}
	}
	type notification struct {
		userID id.ID
		kind   Kind
		notice Notice
	}
	var notices []notification
	var listed []listItem
	for _, m := range members {
		userID, err := id.Parse(m.userID)
		if err != nil {
			continue
		}
		broadcast := message.Mentions.Channel || message.Mentions.Here && slices.Contains(online, userID)
		kind, ok := chatKind(chatAudience{
			dm:         dm,
			notify:     m.notify,
			mentioned:  bool(m.mentioned) || !dm && !threadOnly && broadcast,
			threadOnly: threadOnly,
			following:  bool(m.following),
		})
		if !ok {
			slog.Info("push skipped", "user_id", m.userID, "tag", tag,
				"notify", m.notify, "thread_only", threadOnly,
				"reason", "the member's notify level, or a thread they do not follow")
			continue
		}
		// A guest has no inbox; a plain channel message is in the channel's unread count only.
		if !m.guest && kind != ChannelMessages {
			listed = append(listed, listItem{userID, kind == ChatMentions})
		}
		notice := Notice{Title: title, Body: body, URL: url, Tag: tag, Sound: kind.sound(), Icon: icon, Chat: chatNotice}
		if m.guest {
			notice.Body = guestBody
		}
		notices = append(notices, notification{userID, kind, notice})
	}
	// The inbox first: it shows the message when the push arrives.
	if parsed, err := id.Parse(workspaceID); err == nil && len(listed) > 0 {
		s.listChatMessage(ctx, parsed, message, threadOnly, listed)
	}
	// A few members at a time: one slow push service does not hold up a large channel, and a failure for one
	// member does not stop the others.
	slots := make(chan struct{}, concurrentMembers)
	var wg sync.WaitGroup
	for _, n := range notices {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := s.Notify(ctx, n.userID, n.kind, n.notice); err != nil {
				slog.Warn("chat push", "error", err.Error())
			}
		})
	}
	wg.Wait()
	return nil
}

// listItem is a member who gets an inbox item for a chat message; mention: as a mention, else as a message.
type listItem struct {
	userID  id.ID
	mention bool
}

// listChatMessage writes the inbox items of a message that notifies, as its push goes (so an agent's answer is listed
// when the run is done, not with its "Working on it" message). A mention gets its own item (the send wrote it already
// for one in a channel's main list); a direct message or a reply in a followed thread moves the one item of its DM or
// thread up and makes it unread again. The items are pushed already. A failure costs the item only.
func (s *Service) listChatMessage(ctx context.Context, workspaceID id.ID, message *chat.MessageRecord, threadOnly bool,
	items []listItem) {
	var root *id.ID
	scope := message.ConversationID.String()
	if threadOnly {
		root = message.ThreadRootID
		scope += ":" + root.String()
	}
	now := timestamp.Now()
	var changed []id.ID
	for _, item := range items {
		key := workspaceID.String() + ":" + item.userID.String()
		insert := "INSERT INTO notifications (id, workspace_id, recipient_user_id, actor_user_id, kind, " +
			"chat_conversation_id, chat_message_id, chat_thread_root_id, dedupe_key, created_at, pushed_at) " +
			"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) "
		kind := "chat_message"
		if item.mention {
			kind, key = "chat_mentioned", key+":chat_mentioned:"+message.ID.String()
			insert += "ON CONFLICT (dedupe_key) DO NOTHING"
		} else {
			key += ":chat_message:" + scope
			insert += "ON CONFLICT (dedupe_key) DO UPDATE SET actor_user_id = excluded.actor_user_id, " +
				"chat_message_id = excluded.chat_message_id, created_at = excluded.created_at, read_at = NULL"
		}
		if _, err := s.database.Pool().ExecContext(ctx, insert, id.New(), workspaceID, item.userID, message.AuthorID,
			kind, message.ConversationID, message.ID, root, key, now, now); err != nil {
			slog.Warn("chat inbox item", "error", err.Error())
			continue
		}
		changed = append(changed, item.userID)
	}
	if len(changed) > 0 {
		s.hub.Signal(workspaceID, live.Users(changed...), "inbox", map[string]any{"type": "changed"})
	}
}

// Readable is readable for other packages (Fork): Siri reads a message out as its notification shows it.
func (s *Service) Readable(ctx context.Context, message *chat.MessageRecord, workspaceID string, publicNames bool) (string, error) {
	return s.readable(ctx, message, workspaceID, publicNames)
}

// readable is the body of a message as a notification shows it: names for the mention tokens, one line, short. A
// user token gets the name of a member the message mentions, and a channel token the name of a public channel of
// the message's workspace when publicNames is set (not for a guest). Nothing else is looked up, so the text
// cannot name what its author may not see.
func (s *Service) readable(ctx context.Context, message *chat.MessageRecord, workspaceID string, publicNames bool) (string, error) {
	pool := s.database.Pool()
	mentioned := map[string]string{}
	if strings.Contains(message.Body, "<@") {
		rows, err := pool.QueryContext(ctx,
			"SELECT users.id, users.display_name FROM chat_message_mentions AS mentions "+
				"JOIN users ON users.id = mentions.user_id WHERE mentions.message_id = $1", message.ID)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var userID, displayName string
			if err := rows.Scan(&userID, &displayName); err != nil {
				rows.Close()
				return "", err
			}
			mentioned[userID] = displayName
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return "", err
		}
	}
	// Each channel is looked up once: the name, or nil for one that is not shown.
	channels := map[string]*string{}
	var text strings.Builder
	rest := message.Body
	for {
		start := strings.IndexByte(rest, '<')
		if start < 0 {
			break
		}
		text.WriteString(rest[:start])
		token := rest[start:]
		end := strings.IndexByte(token, '>')
		if end < 0 {
			rest = token
			break
		}
		inner := token[1:end]
		switch {
		case strings.HasPrefix(inner, "@"):
			text.WriteByte('@')
			if name, ok := mentioned[inner[1:]]; ok {
				text.WriteString(name)
			} else {
				text.WriteString("someone")
			}
		case strings.HasPrefix(inner, "#"):
			channelID := inner[1:]
			if _, looked := channels[channelID]; publicNames && !looked && len(channels) < channelLookups {
				var channelName string
				err := pool.QueryRowContext(ctx, "SELECT name FROM chat_conversations "+
					"WHERE id = $1 AND workspace_id = $2 AND kind = 'public'", channelID, workspaceID).Scan(&channelName)
				switch {
				case errors.Is(err, sql.ErrNoRows):
					channels[channelID] = nil
				case err != nil:
					return "", err
				default:
					channels[channelID] = &channelName
				}
			}
			text.WriteByte('#')
			if channelName := channels[channelID]; channelName != nil {
				text.WriteString(*channelName)
			} else {
				text.WriteString("channel")
			}
		case strings.HasPrefix(inner, "!"):
			text.WriteByte('@')
			text.WriteString(inner[1:])
		default:
			text.WriteString(token[:end+1])
		}
		rest = token[end+1:]
	}
	text.WriteString(rest)
	line := strings.Join(strings.Fields(plainMarkdown(text.String())), " ")
	switch {
	case line == "" && voiceNote(message) != nil: // Fork: voice notes.
		return VoiceNoteLine(voiceNote(message)), nil
	case line == "" && len(message.Attachments) > 0:
		return "Sent a file", nil
	case line == "" && message.StickerID != nil:
		return "Sticker", nil
	case line == "": // Fork: an agent's card without text.
		return blocksLine(message), nil
	}
	return short(line, bodyChars), nil
}

// blocksLine is how a notification shows a message that has only blocks (Fork): a card; empty for the agent's
// activity alone, which is no content.
func blocksLine(message *chat.MessageRecord) string {
	if message.Blocks != nil && slices.ContainsFunc(*message.Blocks, func(block chat.MessageBlock) bool {
		_, activity := block.Value.(chat.ActivityBlock)
		return !activity
	}) {
		return "Sent a card"
	}
	return ""
}

// markdownMarks are the Markdown emphasis and code marks a notification leaves out (Fork): "**Done**" shows as "Done".
var markdownMarks = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "")

// plainMarkdown is text without its Markdown marks (Fork): emphasis, code, heading, quote and list marks, and a link
// as its text.
func plainMarkdown(text string) string {
	lines := strings.Split(markdownMarks.Replace(text), "\n")
	for i, line := range lines {
		line = markdownLineMark.ReplaceAllString(strings.TrimSpace(line), "")
		lines[i] = markdownLinks.ReplaceAllString(line, "$1")
	}
	return strings.Join(lines, "\n")
}

var (
	// markdownLineMark is a heading, quote or list mark at the start of a line (not a #channel name).
	markdownLineMark = regexp.MustCompile(`^(#{1,6}\s+|>\s?|[-*+]\s+)`)
	// markdownLinks is a Markdown link: [text](url).
	markdownLinks = regexp.MustCompile(`\[([^\]]*)\]\([^)\s]*\)`)
)

// chatAudience is what a chat message is to one member of its conversation.
type chatAudience struct {
	dm bool
	// The member's notify level of the conversation: all, mentions or muted.
	notify string
	// The message names the member, or all members (@channel, @here).
	mentioned bool
	// A thread reply that does not show in the main list.
	threadOnly bool
	// The member follows the thread of the reply.
	following bool
}

// chatKind is the kind of event a chat message is for a member; ok is false when it does not notify them.
func chatKind(a chatAudience) (Kind, bool) {
	switch {
	case a.notify == "muted":
		return "", false
	case a.dm:
		return DirectMessages, true
	case a.mentioned:
		return ChatMentions, true
	case a.threadOnly:
		return ThreadReplies, a.following
	case a.notify == "all":
		return ChannelMessages, true
	}
	return "", false
}

// voiceNote is the first voice note of a message; nil when it has none.
func voiceNote(message *chat.MessageRecord) *chat.VoiceNoteRecord {
	for _, file := range message.Attachments {
		if file.Voice != nil {
			return file.Voice
		}
	}
	return nil
}

// VoiceNoteLine is how a notification shows a voice note: "🎤 Voice note (0:42)", and the start of its transcript
// when it has one.
func VoiceNoteLine(voice *chat.VoiceNoteRecord) string {
	seconds := (voice.DurationMs + 500) / 1000
	line := fmt.Sprintf("🎤 Voice note (%d:%02d)", seconds/60, seconds%60)
	if voice.Transcript != nil && strings.TrimSpace(*voice.Transcript) != "" {
		line += ": " + strings.Join(strings.Fields(*voice.Transcript), " ")
	}
	return short(line, bodyChars)
}
