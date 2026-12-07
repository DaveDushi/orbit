package chat

// Fork: an MCP App that an integration's tool showed in a team agent's run (agent/mcp_apps.go): the web app loads
// it in a sandboxed frame. Only Orbit posts it; a payload or the sidecar cannot (postableTypes and the agent's card
// check leave it out).

import (
	"context"
	"errors"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

// McpAppBlock names the app's view (GET /api/v1/workspaces/{id}/mcp-apps/{view_id}) and the tool's title or name.
type McpAppBlock struct {
	ViewID string
	Title  string
}

func (McpAppBlock) isMessageBlock() {}

func (block McpAppBlock) marshal() ([]byte, error) {
	return jsonx.Marshal(struct {
		Type   string `json:"type"`
		ViewID string `json:"view_id"`
		Title  string `json:"title"`
	}{"mcp_app", block.ViewID, block.Title})
}

func decodeMcpAppBlock(content any) (MessageBlock, error) {
	var block McpAppBlock
	err := decodeStruct(content, "struct variant MessageBlock::McpApp", []structField{
		{"view_id", false, func(v any) (err error) { block.ViewID, err = decodeString(v); return }},
		{"title", false, func(v any) (err error) { block.Title, err = decodeString(v); return }},
	})
	return MessageBlock{block}, err
}

func checkMcpAppBlock(block McpAppBlock, at string) error {
	if _, err := id.Parse(block.ViewID); err != nil {
		return blockFail(at+".view_id", "must be an id")
	}
	return checkText(block.Title, headerMaxChars, at+".title")
}

// CanReadMessage: userID can read the message now (it is not deleted, and its conversation is one the caller reads:
// the rules of every message route).
func (s *Store) CanReadMessage(ctx context.Context, workspaceID, userID, messageID id.ID) (bool, error) {
	_, message, err := s.loadMessageAccess(ctx, s.db.Pool(), workspaceID, userID, messageID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		var forbidden *ForbiddenError
		if errors.As(err, &forbidden) {
			return false, nil
		}
		return false, err
	}
	return !message.Deleted, nil
}
