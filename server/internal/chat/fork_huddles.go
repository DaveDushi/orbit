package chat

// Fork: what the huddles package (server/internal/huddles) needs from chat's access rules.

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// HuddleAccess is the caller in a conversation that it can read.
type HuddleAccess struct {
	Kind ConversationKind
	Name string
	// Member: the caller is in the conversation. A public channel can be read without.
	Member   bool
	Archived bool
	// Readers is who sees the conversation's huddle: everyone for a public channel, else its members.
	Readers live.Recipients
}

// HuddleAccess is loadAccess for a huddle: ErrNotFound for a conversation the caller cannot read (another
// workspace, a private channel or DM the caller is not in, any channel the guest is not in).
func (s *Store) HuddleAccess(ctx context.Context, q db.Querier, workspaceID, actorID, conversationID id.ID) (*HuddleAccess, error) {
	a, err := loadAccess(ctx, q, workspaceID, actorID, conversationID)
	if err != nil {
		return nil, err
	}
	access := &HuddleAccess{Kind: a.conversation.Kind, Name: a.conversation.Name, Member: a.member != nil,
		Archived: a.conversation.ArchivedAt != nil, Readers: live.Workspace()}
	if a.conversation.Kind != KindPublic {
		members, err := memberIDs(ctx, q, conversationID)
		if err != nil {
			return nil, err
		}
		access.Readers = live.Users(members...)
	}
	return access, nil
}

// ConversationReaders is HuddleAccess.Readers without a caller: for the server's own huddle events (the sweeper).
func (s *Store) ConversationReaders(ctx context.Context, q db.Querier, conversationID id.ID) (live.Recipients, error) {
	emitted, err := resolve(ctx, q, []pendingEvent{{audience: audience{audienceConversation, conversationID}}})
	if err != nil {
		return live.Recipients{}, err
	}
	return emitted[0].Recipients, nil
}

// SendHuddleNote posts a one-line message about a huddle as its caller ("Missed huddle" in a DM), with its live
// events and its push. nonce makes a second post of the same note a repeat.
func (s *Store) SendHuddleNote(ctx context.Context, workspaceID, callerID, conversationID id.ID, nonce, body string) error {
	h := &routes{store: s, hub: live.Of(s.db)}
	written, _, err := publish(ctx, h, workspaceID, callerID, func(ctx context.Context) (*Written[MessageRecord], error) {
		return s.SendMessage(ctx, workspaceID, callerID, SendInput{ConversationID: conversationID, Body: body, Nonce: nonce})
	})
	if err != nil {
		return err
	}
	if !written.Repeat {
		PushChatMessage(s.db, &written.Value)
	}
	return nil
}

// SendHuddleNotes posts the "Huddle notes" message of a huddle (.ai/huddle-notes.md) as authorID, with its live
// events and without a push: the push comes with the agent's notes (EditHuddleNotes). nonce makes a second post a
// repeat; the answer is the message's id.
func (s *Store) SendHuddleNotes(ctx context.Context, workspaceID, authorID, conversationID id.ID, nonce, body string) (id.ID, error) {
	h := &routes{store: s, hub: live.Of(s.db)}
	written, _, err := publish(ctx, h, workspaceID, authorID, func(ctx context.Context) (*Written[MessageRecord], error) {
		return s.SendMessage(ctx, workspaceID, authorID, SendInput{ConversationID: conversationID, Body: body, Nonce: nonce})
	})
	if err != nil {
		return id.ID{}, err
	}
	return written.Value.ID, nil
}

// EditHuddleNotes replaces the text of a "Huddle notes" message as the server (its author need not be a member any
// more), with its live events; notify sends the push of a new message (the notes are ready). A message that is gone
// is left alone. The body is cut to the chat message limit.
func (s *Store) EditHuddleNotes(ctx context.Context, workspaceID, messageID id.ID, body string, notify bool) error {
	h := &routes{store: s, hub: live.Of(s.db)}
	var author id.ID
	written, _, err := publish(ctx, h, workspaceID, author, func(ctx context.Context) (*Written[MessageRecord], error) {
		maxChars, err := s.MessageMaxChars(ctx)
		if err != nil {
			return nil, err
		}
		body = cutBody(body, maxChars)
		now := timestamp.Now()
		tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		message, err := s.loadMessage(ctx, tx, messageID)
		if err != nil {
			return nil, err
		}
		if message == nil || message.Deleted || message.Kind != KindMessage {
			return nil, ErrNotFound
		}
		var inWorkspace db.Flag
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_conversations WHERE id = $1 "+
			"AND workspace_id = $2)", message.ConversationID, workspaceID).Scan(&inWorkspace); err != nil {
			return nil, err
		}
		if !inWorkspace {
			return nil, ErrNotFound
		}
		if message.Body == body {
			return nil, errUnchanged
		}
		e, next, err := s.rewriteMessage(ctx, tx, message, body, nil, &now)
		if err != nil {
			return nil, err
		}
		return finish(ctx, tx, e, *next)
	})
	if errors.Is(err, ErrNotFound) || errors.Is(err, errUnchanged) {
		return nil
	}
	if err != nil {
		return err
	}
	if notify {
		PushChatMessage(s.db, &written.Value)
	}
	return nil
}

var errUnchanged = errors.New("unchanged")

// cutBody is body in at most maxChars characters, cut at a line end where it can, with a mark that it goes on.
func cutBody(body string, maxChars int) string {
	body = strings.TrimSpace(body)
	if maxChars <= 0 || utf8.RuneCountInString(body) <= maxChars {
		return body
	}
	const more = "\n\n… (more in the full notes)"
	runes := []rune(body)[:max(maxChars-utf8.RuneCountInString(more), 0)]
	cut := string(runes)
	if at := strings.LastIndex(cut, "\n"); at > len(cut)/2 {
		cut = cut[:at]
	}
	return cut + more
}

// OnAgentAnswer is told about each answer an agent edits into its message with a push (the end of a run): huddle
// notes take their text from it. Set once at start.
var OnAgentAnswer func(ctx context.Context, workspaceID, messageID id.ID, body string)
