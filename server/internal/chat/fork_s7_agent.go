package chat

// Fork (S7): what the team agent (package agent) needs from chat: posting and editing as its bot user with the
// events published as the chat routes do, the checks of its `ui` card, and the hook that queues a person's
// message for an agent in the send transaction.

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/live"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// AgentInput is a sent message as RecordAgentInput gets it.
type AgentInput struct {
	WorkspaceID    id.ID
	ConversationID id.ID
	IsDm           bool
	Message        *MessageRecord
	// PageContext is the Ask bar's page (JSON, already cleaned); nil when none.
	PageContext []byte
	// TypedByPerson: a person typed it in the app (no agent token).
	TypedByPerson bool
	// Answer: the button the message answers with (fork_approval.go); nil for a typed message.
	Answer *ApprovalAnswer
}

// RecordAgentInput queues a sent message for an agent when it is for one. SendMessage calls it in its
// transaction after the message row is written (messages.go). It never fails
// for a reason of its own. The agent package sets it in its mount.
var RecordAgentInput = func(ctx context.Context, tx *sql.Tx, input AgentInput) error { return nil }

// AgentChat posts and edits as agents' bot users, publishing the events as the chat routes do.
type AgentChat struct{ h *routes }

// NewAgentChat is the agent's view of chat on store's database.
func NewAgentChat(store *Store) *AgentChat {
	return &AgentChat{h: &routes{store: store, hub: live.Of(store.db)}}
}

// Store is the chat store.
func (a *AgentChat) Store() *Store { return a.h.store }

// Online is who is online in the workspace now (for @here).
func (a *AgentChat) Online(workspaceID id.ID) []id.ID { return a.h.hub.Online(workspaceID) }

// IsUnavailable: err is a database or service error, not a refusal of the chat rules.
func IsUnavailable(err error) bool {
	if err == nil {
		return false
	}
	var (
		forbiddenErr *ForbiddenError
		conflictErr  *ConflictError
		invalidErr   *InvalidError
		tooLongErr   *TooLongError
		blocksErr    *BlocksError
	)
	return !(errors.Is(err, ErrNotFound) || errors.As(err, &forbiddenErr) || errors.As(err, &conflictErr) ||
		errors.As(err, &invalidErr) || errors.As(err, &tooLongErr) || errors.As(err, &blocksErr))
}

// Send sends a message as actorID and publishes its events. notify sends the push of a new message.
func (a *AgentChat) Send(ctx context.Context, workspaceID, actorID id.ID, input SendInput, notify bool) (*MessageRecord, error) {
	if input.Online == nil {
		input.Online = a.Online(workspaceID)
	}
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[MessageRecord], error) {
		return a.h.store.SendMessage(ctx, workspaceID, actorID, input)
	})
	if err != nil {
		return nil, err
	}
	if notify && !written.Repeat {
		PushChatMessage(a.h.store.db, &written.Value)
	}
	return &written.Value, nil
}

// OpenDm opens (or finds) actorID's DM with userIDs and returns its id.
func (a *AgentChat) OpenDm(ctx context.Context, workspaceID, actorID id.ID, userIDs []id.ID) (id.ID, error) {
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[ConversationRecord], error) {
		return a.h.store.OpenDm(ctx, workspaceID, actorID, userIDs)
	})
	if err != nil {
		return id.ID{}, err
	}
	return written.Value.ID, nil
}

// EditAgentMessage is EditMessage for an agent's own message, with its card: blocks nil keeps none. notify sends
// the push of a new message (the run's answer).
func (a *AgentChat) EditAgentMessage(ctx context.Context, workspaceID, actorID, messageID id.ID, body string,
	blocks []MessageBlock, notify bool) error {
	store := a.h.store
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[MessageRecord], error) {
		maxChars, err := store.MessageMaxChars(ctx)
		if err != nil {
			return nil, err
		}
		body, err := cleanBody(body, false, maxChars)
		if err != nil {
			return nil, err
		}
		now := timestamp.Now()
		tx, err := store.db.WorkspaceTransaction(ctx, workspaceID.String())
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		access, message, err := store.loadMessageAccess(ctx, tx, workspaceID, actorID, messageID)
		if err != nil {
			return nil, err
		}
		if message.Deleted || message.Kind != KindMessage {
			return nil, ErrNotFound
		}
		if message.Bot != nil {
			return nil, forbidden("Messages from integrations cannot be edited.")
		}
		if !access.actor.CanEditChatMessage(message.AuthorID) {
			return nil, forbidden("Only the author can edit a message.")
		}
		if message.Forwarded != nil {
			return nil, forbidden("A forwarded message cannot be edited.")
		}
		if _, err := access.requireMember(); err != nil {
			return nil, err
		}
		if err := access.requireOpen(); err != nil {
			return nil, err
		}
		e, next, err := store.rewriteMessage(ctx, tx, message, body, blocks, &now)
		if err != nil {
			return nil, err
		}
		return finish(ctx, tx, e, *next)
	})
	if err != nil {
		return err
	}
	if notify {
		PushChatMessage(store.db, &written.Value)
		if OnAgentAnswer != nil {
			OnAgentAnswer(ctx, workspaceID, messageID, written.Value.Body)
		}
	}
	return nil
}

// DeleteAgentMessage deletes the agent's own message with the events of a delete: the conversation's unread count
// goes down again (a quiet routine run's header).
func (a *AgentChat) DeleteAgentMessage(ctx context.Context, workspaceID, actorID, messageID id.ID) error {
	_, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[struct{}], error) {
		return a.h.store.DeleteMessage(ctx, workspaceID, actorID, messageID)
	})
	return err
}

// The card checks are in fork_s8_agent.go (CheckUI, ParseAgentBlocks).

// Errors of UploadAgentFile.
var (
	ErrAgentFileTooLarge = errors.New("the file is larger than chat uploads may be")
	ErrAgentFileRefused  = errors.New("the file could not be staged for the agent's message")
)

// UploadAgentFile stages one multipart `file` field of r as actorID's (an agent's) chat upload, for file_ids of its
// next message. Returns the file's id.
func (a *AgentChat) UploadAgentFile(ctx context.Context, r *http.Request, workspaceID, actorID id.ID) (id.ID, error) {
	store := a.h.store
	if err := store.AuthorizeUpload(ctx, workspaceID, actorID); err != nil {
		return id.ID{}, ErrAgentFileRefused
	}
	staged, err := attachments.StageSingleFile(ctx, store.uploads, r, workspaceID, actorID)
	switch {
	case errors.Is(err, attachments.ErrUploadTooLarge):
		return id.ID{}, ErrAgentFileTooLarge
	case err != nil:
		return id.ID{}, ErrAgentFileRefused
	}
	defer staged.Discard(ctx)
	file, err := store.FinalizeFile(ctx, workspaceID, actorID, staged.Upload, nil, nil)
	if err != nil {
		slog.Warn("agent file", "error", err.Error())
		return id.ID{}, ErrAgentFileRefused
	}
	staged.Complete()
	return file.ID, nil
}

// PinTarget is the message that actorID may pin or unpin (SetPinned's rules: a live message, not a system row, in a
// conversation the actor is a member of that is not archived). Errors are the same refusals as SetPinned's.
func (a *AgentChat) PinTarget(ctx context.Context, workspaceID, actorID, messageID id.ID) (*MessageRecord, error) {
	store := a.h.store
	tx, err := store.db.Transaction(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	access, message, err := store.loadMessageAccess(ctx, tx, workspaceID, actorID, messageID)
	if err != nil {
		return nil, err
	}
	if _, err := access.requireMember(); err != nil {
		return nil, err
	}
	if message.Deleted || message.Kind != KindMessage {
		return nil, ErrNotFound
	}
	if err := access.requireOpen(); err != nil {
		return nil, err
	}
	return message, nil
}

// SetPinned pins or unpins a message as actorID (an agent) and publishes its events.
func (a *AgentChat) SetPinned(ctx context.Context, workspaceID, actorID, messageID id.ID, pinned bool) (*MessageRecord, error) {
	written, _, err := publish(ctx, a.h, workspaceID, actorID, func(ctx context.Context) (*Written[MessageRecord], error) {
		return a.h.store.SetPinned(ctx, workspaceID, actorID, messageID, pinned)
	})
	if err != nil {
		return nil, err
	}
	return &written.Value, nil
}
