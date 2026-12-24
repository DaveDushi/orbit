package chat

// thread_moves.go: Move into thread (.ai/move-to-thread.md). A member moves messages of the main list into the thread
// of another message of the same conversation; that message becomes the thread's root when it has none. A moved
// message keeps its id, author, time, reactions, files and edits: only its place changes, so a thread lists its
// replies by their original time. The move notifies nobody and leaves every unread count as it was; the moved
// messages' authors follow the thread. Undo moves such messages back to the main list.
//
// Rules: both messages are normal messages of the conversation (people's and finished agent answers; no system rows,
// cards or huddle notes), the moved one is in the main list and has no replies of its own (move those first), and the
// caller is a member who can post in the conversation (David, 2026-12-24: any member may tidy any message into a
// thread; the "Moved here by" mark, Undo and the audit entry show who did it).

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// maxMovedMessages is the most messages one move takes.
	maxMovedMessages = 50
	// suggestionWindow is the most main-list messages after the root that the related-messages check reads.
	suggestionWindow = 50
	// suggestionSpan is how long after the thread's newest message a later message can still be a candidate (24 h).
	suggestionSpan = 24 * 60 * 60 * 1000
	// suggestionContext is how many of the thread's replies the check reads (the newest ones).
	suggestionContext = 30
	// huddleNotesPrefix starts a huddle's "Huddle notes" message, which shows as a card (packages/api huddleNotes.ts).
	huddleNotesPrefix = "📝 **Huddle notes**"
)

// userToken is a member's mention token in a body (<@user_id>).
var userToken = regexp.MustCompile(`<@[0-9a-f-]{36}>`)

type ThreadMoveInput struct {
	ConversationID id.ID
	RootID         id.ID
	MessageIDs     []id.ID
	RequestID      string
}

type ThreadUndoInput struct {
	ConversationID id.ID
	MessageIDs     []id.ID
	RequestID      string
}

// movable is whether a message can be moved, or be a thread root: a normal message that is not deleted, not a card
// (agent questions, handovers, integrations' blocks) and not a huddle's notes. An agent's answer counts as normal
// once its run ended: its only block is the finished run's activity.
func movable(m *MessageRecord) bool {
	if m.Kind != KindMessage || m.Deleted || strings.HasPrefix(m.Body, huddleNotesPrefix) {
		return false
	}
	if m.Blocks == nil {
		return true
	}
	if len(*m.Blocks) == 0 {
		return false
	}
	for _, block := range *m.Blocks {
		if activity, ok := block.Value.(ActivityBlock); !ok || activity.Status == "working" {
			return false
		}
	}
	return true
}

// agentAnswer is whether a message is an agent's answer (it has the run's activity).
func agentAnswer(m *MessageRecord) bool {
	if m.Blocks == nil {
		return false
	}
	return slices.ContainsFunc(*m.Blocks, func(block MessageBlock) bool {
		_, ok := block.Value.(ActivityBlock)
		return ok
	})
}

// requirePoster: a member who can post in the conversation (open, and in a DM not blocked) may move its messages.
func requirePoster(ctx context.Context, q db.Querier, a *accessInfo, actorID id.ID) error {
	if _, err := a.requireMember(); err != nil {
		return err
	}
	if err := a.requireOpen(); err != nil {
		return err
	}
	if a.conversation.Kind == KindDm {
		return requireDmNotBlocked(ctx, q, a.conversation.ID, actorID)
	}
	return nil
}

// checkIDs: 1 to maxMovedMessages ids, each once.
func checkIDs(ids []id.ID) error {
	if len(ids) == 0 || len(ids) > maxMovedMessages {
		return invalid("message_ids")
	}
	for i, value := range ids {
		if slices.Contains(ids[:i], value) {
			return invalid("message_ids")
		}
	}
	return nil
}

// MoveToThread moves messages of the main list into the thread of input.RootID (a reply there means its root).
// Answers with the root's new summary.
func (s *Store) MoveToThread(ctx context.Context, workspaceID, actorID id.ID, input ThreadMoveInput) (*Written[MessageRecord], error) {
	if err := checkIDs(input.MessageIDs); err != nil {
		return nil, err
	}
	now := timestamp.Now()
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	a, err := loadAccess(ctx, tx, workspaceID, actorID, input.ConversationID)
	if err != nil {
		return nil, err
	}
	if err := requirePoster(ctx, tx, a, actorID); err != nil {
		return nil, err
	}
	conversationID := a.conversation.ID
	root, err := s.loadMessage(ctx, tx, input.RootID)
	if err != nil {
		return nil, err
	}
	if root != nil && root.ConversationID == conversationID && root.ThreadRootID != nil {
		root, err = s.loadMessage(ctx, tx, *root.ThreadRootID)
		if err != nil {
			return nil, err
		}
	}
	if root == nil || root.ConversationID != conversationID {
		return nil, ErrNotFound
	}
	if !movable(root) {
		return nil, conflict("A message can only move into the thread of a normal message.")
	}
	moved := make([]*MessageRecord, 0, len(input.MessageIDs))
	for _, messageID := range input.MessageIDs {
		message, err := s.loadMessage(ctx, tx, messageID)
		if err != nil {
			return nil, err
		}
		// Another conversation's message does not exist here.
		if message == nil || message.ConversationID != conversationID {
			return nil, ErrNotFound
		}
		switch {
		case message.ID == root.ID:
			return nil, conflict("A message cannot move into its own thread.")
		case !movable(message):
			return nil, conflict("System rows, cards and huddle notes cannot move into a thread.")
		case message.ThreadRootID != nil:
			return nil, conflict("This message is in a thread already.")
		case message.ReplyCount > 0:
			return nil, conflict("This message has its own thread. Move its replies first.")
		}
		moved = append(moved, message)
	}

	e := &events{}
	authors := []id.ID{}
	for _, message := range moved {
		mentioned, err := mentionRowUsers(ctx, tx, message.ID)
		if err != nil {
			return nil, err
		}
		// Out of the main list's counters, as a delete takes it out.
		if err := s.adjustMentions(ctx, tx, message, mentioned, -1); err != nil {
			return nil, err
		}
		if err := uncountMain(ctx, tx, message); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE chat_messages SET thread_root_id = $1, also_in_channel = 0, moved_by = $2, moved_at = $3 "+
				"WHERE id = $4", root.ID, actorID, now, message.ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE chat_message_mentions SET thread_root_id = $1, in_main = 0 WHERE message_id = $2",
			root.ID, message.ID); err != nil {
			return nil, err
		}
		next, err := s.loadMessage(ctx, tx, message.ID)
		if err != nil {
			return nil, err
		}
		if next == nil {
			return nil, ErrNotFound
		}
		// Into the thread's counters as a reply at its original time: read for the members whose cursor is past
		// it (and its author), unread for the others. No push and no inbox item.
		if err := countReply(ctx, tx, next, 1); err != nil {
			return nil, err
		}
		if err := s.adjustMentions(ctx, tx, next, mentioned, 1); err != nil {
			return nil, err
		}
		if message.Bot == nil {
			authors = append(authors, message.AuthorID)
		}
		e.conversation(conversationID, MessageDeleted{ConversationID: conversationID, MessageID: message.ID})
		e.conversation(conversationID, MessageCreated{Message: *next})
		// Puts back the quotes of the message that the delete took away.
		e.conversation(conversationID, MessageUpdated{Message: *next})
	}
	updated, err := s.recountThread(ctx, tx, root.ID)
	if err != nil {
		return nil, err
	}
	// The moved messages' authors and the root's author follow the thread, with every reply read.
	if root.Bot == nil {
		authors = append(authors, root.AuthorID)
	}
	followers, err := s.membersAmong(ctx, tx, conversationID, sortedUnique(authors), id.ID{})
	if err != nil {
		return nil, err
	}
	for _, userID := range followers {
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO chat_thread_members (root_id, user_id, workspace_id, conversation_id, following, "+
				"last_read_reply_id, read_reply_count, mention_count) VALUES ($1, $2, $3, $4, 1, $5, $6, 0) "+
				"ON CONFLICT (root_id, user_id) DO NOTHING",
			root.ID, userID, workspaceID, conversationID, updated.lastReplyID, updated.ReplyCount); err != nil {
			return nil, err
		}
	}
	// The mover saw what they moved: the thread is read for them.
	if _, err := tx.ExecContext(ctx,
		"UPDATE chat_thread_members SET last_read_reply_id = $1, read_reply_count = $2, mention_count = 0 "+
			"WHERE root_id = $3 AND user_id = $4",
		updated.lastReplyID, updated.ReplyCount, root.ID, actorID); err != nil {
		return nil, err
	}
	e.counted = &conversationID
	e.replied = &root.ID
	e.conversation(conversationID, MessageUpdated{Message: *updated})
	if err := s.callerStates(ctx, tx, e, workspaceID, conversationID, actorID, updated); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "chat_message.moved_to_thread",
		Outcome: audit.Success, ResourceType: "chat_message", ResourceID: &root.ID, RequestID: input.RequestID,
		Metadata: map[string]any{"conversation_id": conversationID.String(), "message_ids": idStrings(input.MessageIDs)},
		Now:      now}); err != nil {
		return nil, err
	}
	return finish(ctx, tx, e, *updated)
}

// UndoThreadMove moves messages that a member moved into one thread back to the main list, at their original
// time. Only moved messages go back: a reply written in the thread stays there.
func (s *Store) UndoThreadMove(ctx context.Context, workspaceID, actorID id.ID, input ThreadUndoInput) (*Written[struct{}], error) {
	if err := checkIDs(input.MessageIDs); err != nil {
		return nil, err
	}
	now := timestamp.Now()
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	a, err := loadAccess(ctx, tx, workspaceID, actorID, input.ConversationID)
	if err != nil {
		return nil, err
	}
	if err := requirePoster(ctx, tx, a, actorID); err != nil {
		return nil, err
	}
	conversationID := a.conversation.ID
	var root *MessageRecord
	messages := make([]*MessageRecord, 0, len(input.MessageIDs))
	for _, messageID := range input.MessageIDs {
		message, err := s.loadMessage(ctx, tx, messageID)
		if err != nil {
			return nil, err
		}
		if message == nil || message.ConversationID != conversationID {
			return nil, ErrNotFound
		}
		if message.ThreadRootID == nil || message.Moved == nil || message.Deleted {
			return nil, conflict("Only messages that were moved into a thread can move back.")
		}
		if root == nil {
			if root, err = s.loadMessage(ctx, tx, *message.ThreadRootID); err != nil {
				return nil, err
			}
			if root == nil {
				return nil, ErrNotFound
			}
		} else if *message.ThreadRootID != root.ID {
			return nil, invalid("message_ids")
		}
		messages = append(messages, message)
	}

	e := &events{}
	for _, message := range messages {
		mentioned, err := mentionRowUsers(ctx, tx, message.ID)
		if err != nil {
			return nil, err
		}
		if err := s.adjustMentions(ctx, tx, message, mentioned, -1); err != nil {
			return nil, err
		}
		if err := countReply(ctx, tx, message, -1); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE chat_messages SET thread_root_id = NULL, moved_by = NULL, moved_at = NULL WHERE id = $1",
			message.ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE chat_message_mentions SET thread_root_id = NULL, in_main = 1 WHERE message_id = $1",
			message.ID); err != nil {
			return nil, err
		}
		next, err := s.loadMessage(ctx, tx, message.ID)
		if err != nil {
			return nil, err
		}
		if next == nil {
			return nil, ErrNotFound
		}
		if err := countMain(ctx, tx, next); err != nil {
			return nil, err
		}
		if err := s.adjustMentions(ctx, tx, next, mentioned, 1); err != nil {
			return nil, err
		}
		e.conversation(conversationID, MessageDeleted{ConversationID: conversationID, MessageID: message.ID,
			ThreadRootID: message.ThreadRootID})
		e.conversation(conversationID, MessageCreated{Message: *next})
		e.conversation(conversationID, MessageUpdated{Message: *next})
	}
	e.counted = &conversationID
	updated, err := s.recountThread(ctx, tx, root.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case updated.ReplyCount == 0 && updated.Deleted:
		// A deleted root stayed only for its replies.
		if err := deleteRow(ctx, tx, updated, e); err != nil {
			return nil, err
		}
	case updated.ReplyCount == 0:
		if _, err := tx.ExecContext(ctx, "DELETE FROM chat_thread_members WHERE root_id = $1", root.ID); err != nil {
			return nil, err
		}
		e.conversation(conversationID, MessageUpdated{Message: *updated})
	default:
		e.replied = &root.ID
		e.conversation(conversationID, MessageUpdated{Message: *updated})
	}
	if err := s.callerStates(ctx, tx, e, workspaceID, conversationID, actorID, updated); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "chat_message.moved_out_of_thread",
		Outcome: audit.Success, ResourceType: "chat_message", ResourceID: &root.ID, RequestID: input.RequestID,
		Metadata: map[string]any{"conversation_id": conversationID.String(), "message_ids": idStrings(input.MessageIDs)},
		Now:      now}); err != nil {
		return nil, err
	}
	return finish(ctx, tx, e, struct{}{})
}

// recountThread writes a root's summary from its replies: their number, the newest one and the first five authors
// (integrations' replies add no author).
func (s *Store) recountThread(ctx context.Context, q db.Querier, rootID id.ID) (*MessageRecord, error) {
	var count int64
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM chat_messages WHERE thread_root_id = $1",
		rootID).Scan(&count); err != nil {
		return nil, err
	}
	var lastReplyID *id.ID
	var last id.ID
	err := q.QueryRowContext(ctx,
		"SELECT id FROM chat_messages WHERE thread_root_id = $1 ORDER BY id DESC LIMIT 1", rootID).Scan(&last)
	switch {
	case err == nil:
		lastReplyID = &last
	case !errors.Is(err, sql.ErrNoRows):
		return nil, err
	}
	authors, err := scanIDs(ctx, q,
		"SELECT author_id FROM chat_messages WHERE thread_root_id = $1 AND webhook_id IS NULL "+
			"GROUP BY author_id ORDER BY MIN(id) LIMIT $2", rootID, int64(replyAuthors))
	if err != nil {
		return nil, err
	}
	if _, err := q.ExecContext(ctx,
		"UPDATE chat_messages SET reply_count = $1, last_reply_id = $2, reply_user_ids = $3 WHERE id = $4",
		count, lastReplyID, idList(authors), rootID); err != nil {
		return nil, err
	}
	updated, err := s.loadMessage(ctx, q, rootID)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, ErrNotFound
	}
	return updated, nil
}

// countMain puts a message back into the main list's counters (uncountMain's reverse): the conversation's total,
// read_count of the members who read past it (and its sender), and @channel/@here of the others.
func countMain(ctx context.Context, q db.Querier, message *MessageRecord) error {
	if _, err := q.ExecContext(ctx,
		"UPDATE chat_conversations SET message_count = message_count + 1 WHERE id = $1",
		message.ConversationID); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx,
		"UPDATE chat_members SET read_count = read_count + 1 "+
			"WHERE conversation_id = $1 AND (user_id = $2 OR last_read_message_id >= $3)",
		message.ConversationID, message.senderID(), message.ID); err != nil {
		return err
	}
	if message.Mentions.Channel || message.Mentions.Here {
		return adjustBroadcast(ctx, q, message, 1)
	}
	return nil
}

// countReply adds delta to read_reply_count of the thread's members for whom the reply is not unread: its author,
// and the members whose cursor is at or past it (as removeMessage takes a removed reply out).
func countReply(ctx context.Context, q db.Querier, reply *MessageRecord, delta int64) error {
	_, err := q.ExecContext(ctx,
		"UPDATE chat_thread_members SET read_reply_count = "+
			"CASE WHEN read_reply_count + $1 > 0 THEN read_reply_count + $1 ELSE 0 END "+
			"WHERE root_id = $2 AND (user_id = $3 OR last_read_reply_id >= $4)",
		delta, *reply.ThreadRootID, reply.AuthorID, reply.ID)
	return err
}

// callerStates adds the caller's new conversation and thread states to the write's events.
func (s *Store) callerStates(ctx context.Context, q db.Querier, e *events, workspaceID, conversationID, actorID id.ID, root *MessageRecord) error {
	state, err := currentState(ctx, q, workspaceID, conversationID, actorID)
	if err != nil {
		return err
	}
	if state != nil {
		e.user(actorID, StateChanged{State: *state})
	}
	m, err := loadThreadMember(ctx, q, root.ID, actorID)
	if err != nil {
		return err
	}
	if m != nil {
		e.user(actorID, ThreadChanged{State: m.state(root)})
	}
	return nil
}

func idStrings(ids []id.ID) []string {
	texts := make([]string, len(ids))
	for i, value := range ids {
		texts[i] = value.String()
	}
	return texts
}

// SuggestionLine is one message for the related-messages check: who wrote it and its text, with mentions as names.
// Minutes is its time after the thread's first message; Quotes is the message it answers with a quote ("Ana: …"),
// and InThread whether that message is in the thread.
type SuggestionLine struct {
	ID       id.ID
	Author   string
	Body     string
	Minutes  int64
	Quotes   string
	InThread bool
}

// ThreadSuggestInput is what the related-messages check reads: the thread (root first) and the main-list messages
// after the root that the caller could move into it. It holds only messages of one conversation that the caller
// can read.
type ThreadSuggestInput struct {
	WorkspaceID id.ID
	UserID      id.ID
	Thread      []SuggestionLine
	Candidates  []SuggestionLine
}

// ErrSuggestionsOff: no model can check (the agent is off, or the caller has not signed in to ChatGPT).
var ErrSuggestionsOff = errors.New("thread suggestions are not available")

// SuggestThreadMessages asks a cheap model which candidates belong to the thread; the agent package sets it in its
// mount. It answers the ids of candidates only, or ErrSuggestionsOff.
var SuggestThreadMessages func(ctx context.Context, input ThreadSuggestInput) ([]id.ID, error)

// ThreadSuggestions is the answer of the related-messages check. Available is false when no model could check.
type ThreadSuggestions struct {
	Items     []MessageRecord `json:"items"`
	Available bool            `json:"available"`
}

// SuggestForThread reads the thread of rootID and up to suggestionWindow messages of the main list after the root
// (people's and agents', until suggestionSpan after the thread's newest message), and asks the model which of the ones the caller may move belong to the thread. It moves nothing.
func (s *Store) SuggestForThread(ctx context.Context, workspaceID, actorID, rootID id.ID) (ThreadSuggestions, error) {
	input, candidates, err := s.suggestionInput(ctx, workspaceID, actorID, rootID)
	if err != nil {
		return ThreadSuggestions{}, err
	}
	none := ThreadSuggestions{Items: []MessageRecord{}, Available: SuggestThreadMessages != nil}
	if len(candidates) == 0 || SuggestThreadMessages == nil {
		return none, nil
	}
	ids, err := SuggestThreadMessages(ctx, input)
	if err != nil {
		// A failed check suggests nothing; the move itself is done.
		if !errors.Is(err, ErrSuggestionsOff) {
			slog.Warn("thread suggestions", "error", err.Error())
		}
		none.Available = false
		return none, nil
	}
	for _, candidate := range candidates {
		if slices.Contains(ids, candidate.ID) {
			none.Items = append(none.Items, candidate)
		}
	}
	return none, nil
}

func (s *Store) suggestionInput(ctx context.Context, workspaceID, actorID, rootID id.ID) (ThreadSuggestInput, []MessageRecord, error) {
	input := ThreadSuggestInput{WorkspaceID: workspaceID, UserID: actorID}
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return input, nil, err
	}
	defer tx.Rollback()
	a, root, err := s.loadMessageAccess(ctx, tx, workspaceID, actorID, rootID)
	if err != nil {
		return input, nil, err
	}
	if root.ThreadRootID != nil || !movable(root) {
		return input, nil, ErrNotFound
	}
	// Only a member who could move them gets suggestions.
	if err := requirePoster(ctx, tx, a, actorID); err != nil {
		return input, nil, err
	}
	replies, err := s.queryMessages(ctx, tx, messageSelect+" WHERE m.thread_root_id = $1 ORDER BY m.id DESC LIMIT $2",
		root.ID, int64(suggestionContext))
	if err != nil {
		return input, nil, err
	}
	slices.Reverse(replies)
	// Candidates: the main list after the root, up to a day after the thread's newest message (a moved message can be
	// much later than the root).
	newest := root.CreatedAt
	if len(replies) > 0 {
		newest = max(newest, replies[len(replies)-1].CreatedAt)
	}
	after, err := s.queryMessages(ctx, tx, messageSelect+" WHERE m.conversation_id = $1 AND m.thread_root_id IS NULL "+
		"AND m.id > $2 AND m.created_at <= $3 ORDER BY m.id LIMIT $4", root.ConversationID, root.ID,
		int64(newest)+suggestionSpan, int64(suggestionWindow))
	if err != nil {
		return input, nil, err
	}
	candidates := []MessageRecord{}
	for i := range after {
		if movable(&after[i]) && after[i].ReplyCount == 0 {
			candidates = append(candidates, after[i])
		}
	}
	all := append(append([]MessageRecord{*root}, replies...), candidates...)
	quoted := []MessageRecord{}
	for _, m := range all {
		if m.ReplyTo != nil {
			quoted = append(quoted, MessageRecord{AuthorID: m.ReplyTo.AuthorID})
		}
	}
	names, err := s.suggestionNames(ctx, tx, append(all, quoted...))
	if err != nil {
		return input, nil, err
	}
	inThread := map[id.ID]bool{root.ID: true}
	for _, reply := range replies {
		inThread[reply.ID] = true
	}
	mentionsAsNames := func(body string) string {
		return userToken.ReplaceAllStringFunc(body, func(token string) string {
			if userID, err := id.Parse(token[2 : len(token)-1]); err == nil && names[userID] != "" {
				return "@" + names[userID]
			}
			return token
		})
	}
	line := func(m *MessageRecord) SuggestionLine {
		author := names[m.AuthorID]
		switch {
		case m.Bot != nil:
			author = m.Bot.Name + " (integration)"
		case agentAnswer(m):
			author += " (agent)"
		}
		l := SuggestionLine{ID: m.ID, Author: author, Body: mentionsAsNames(m.Body),
			Minutes: (int64(m.CreatedAt) - int64(root.CreatedAt)) / 60000}
		if m.ReplyTo != nil {
			quotedAuthor := names[m.ReplyTo.AuthorID]
			if m.ReplyTo.BotName != nil {
				quotedAuthor = *m.ReplyTo.BotName
			}
			l.Quotes = quotedAuthor + ": " + mentionsAsNames(m.ReplyTo.Body)
			l.InThread = inThread[m.ReplyTo.ID]
		}
		return l
	}
	input.Thread = append(input.Thread, line(root))
	for i := range replies {
		input.Thread = append(input.Thread, line(&replies[i]))
	}
	for i := range candidates {
		input.Candidates = append(input.Candidates, line(&candidates[i]))
	}
	return input, candidates, nil
}

// suggestionNames is the display name of every author and mentioned member of messages.
func (s *Store) suggestionNames(ctx context.Context, q db.Querier, messages []MessageRecord) (map[id.ID]string, error) {
	ids := []id.ID{}
	for _, m := range messages {
		ids = append(ids, m.AuthorID)
		ids = append(ids, m.Mentions.UserIDs...)
	}
	rows, err := q.QueryContext(ctx, "SELECT id, display_name FROM users WHERE id "+s.inIDs(1), idList(sortedUnique(ids)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[id.ID]string{}
	for rows.Next() {
		var userID id.ID
		var name string
		if err := rows.Scan(&userID, &name); err != nil {
			return nil, err
		}
		names[userID] = name
	}
	return names, rows.Err()
}
