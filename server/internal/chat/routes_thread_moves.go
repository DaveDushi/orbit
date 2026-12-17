package chat

// routes_thread_moves.go: Move into thread, its Undo and the related-messages check (thread_moves.go).

import (
	"context"

	"github.com/coollabsio/orbit/server/internal/httpx"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, h *routes) {
		const ws = "/api/v1/workspaces/{workspace_id}"
		r.Handle("POST "+ws+"/chat/conversations/{conversation_id}/thread-moves", h.moveToThread)
		r.Handle("POST "+ws+"/chat/conversations/{conversation_id}/thread-moves/undo", h.undoThreadMove)
		r.Handle("POST "+ws+"/chat/threads/{root_id}/suggestions", h.threadSuggestions)
	})
}

type threadMoveBody struct {
	// The message whose thread gets the messages: a root, or a reply (then its root). It becomes a root.
	RootID string `json:"root_id"`
	// Messages of the main list, 1–50.
	MessageIDs []bodyString `json:"message_ids"`
}

type threadUndoBody struct {
	// Messages that were moved into one thread, 1–50.
	MessageIDs []bodyString `json:"message_ids"`
}

func (h *routes) moveToThread(c *httpx.Ctx) error {
	var body threadMoveBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	input := ThreadMoveInput{RequestID: c.RequestID()}
	if input.ConversationID, err = pathID(c, "conversation_id"); err != nil {
		return err
	}
	if input.RootID, err = bodyID(body.RootID, "root_id"); err != nil {
		return err
	}
	if input.MessageIDs, err = bodyIDs(body.MessageIDs, "message_ids"); err != nil {
		return err
	}
	_, err = write(c, h, k, func(ctx context.Context) (*Written[MessageRecord], error) {
		return h.store.MoveToThread(ctx, k.workspaceID, k.actorID, input)
	})
	return err
}

func (h *routes) undoThreadMove(c *httpx.Ctx) error {
	var body threadUndoBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	input := ThreadUndoInput{RequestID: c.RequestID()}
	if input.ConversationID, err = pathID(c, "conversation_id"); err != nil {
		return err
	}
	if input.MessageIDs, err = bodyIDs(body.MessageIDs, "message_ids"); err != nil {
		return err
	}
	return writeEvents(c, h, k, func(ctx context.Context) (*Written[struct{}], error) {
		return h.store.UndoThreadMove(ctx, k.workspaceID, k.actorID, input)
	})
}

// threadSuggestions asks a cheap model which of the next main-list messages after the root belong to its thread.
// A POST: each call costs a model call. It moves nothing.
func (h *routes) threadSuggestions(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	rootID, err := pathID(c, "root_id")
	if err != nil {
		return err
	}
	suggestions, err := h.store.SuggestForThread(c.Context(), k.workspaceID, k.actorID, rootID)
	return read(c, suggestions, err)
}
