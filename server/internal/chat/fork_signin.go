package chat

// Fork: the team agent's sign-in card (a message whose nonce is `signin:<integration_id>:…`). The agent package
// starts an MCP sign-in from it and, after the sign-in, queues the driver's run in the card's thread.

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// AgentCard is an agent's message that a member may act on, and the agent thread it belongs to.
type AgentCard struct {
	ConversationID id.ID
	// Root is the thread's root message; nil in the main list of a DM.
	Root      *id.ID
	ThreadKey id.ID
	// Agent is the custom agent that posted it; nil for the default agent.
	Agent *id.ID
	Nonce string
	Body  string
}

// AgentCardOf is the agent's message messageID, as actorID may act on it: a member of its open conversation, not a
// guest, and the message is a live agent's and not deleted. ErrNotFound for every other message, so an outsider
// learns nothing; the thread key as QueueAgentAction makes it.
func (s *Store) AgentCardOf(ctx context.Context, workspaceID, actorID, messageID id.ID) (*AgentCard, error) {
	q := s.db.Pool()
	access, message, err := s.loadMessageAccess(ctx, q, workspaceID, actorID, messageID)
	if err != nil {
		return nil, err
	}
	if _, err := access.requireMember(); err != nil {
		return nil, ErrNotFound
	}
	if access.actor.IsGuest() || access.requireOpen() != nil || message.Deleted || message.Bot != nil ||
		message.Nonce == nil {
		return nil, ErrNotFound
	}
	isAgent, custom, err := AgentCardOwner(ctx, q, workspaceID, message.AuthorID)
	if err != nil {
		return nil, err
	}
	if !isAgent {
		return nil, ErrNotFound
	}
	threadKey, root := message.ID, &message.ID
	switch {
	case message.ThreadRootID != nil:
		threadKey, root = *message.ThreadRootID, message.ThreadRootID
	case access.conversation.Kind == KindDm:
		threadKey, root = message.ConversationID, nil
	}
	return &AgentCard{ConversationID: message.ConversationID, Root: root, ThreadKey: AgentCardThreadKey(custom, threadKey),
		Agent: custom, Nonce: *message.Nonce, Body: message.Body}, nil
}
