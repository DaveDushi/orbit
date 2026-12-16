package chat

// Fork: what the huddles package (server/internal/huddles) needs from chat's access rules.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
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
