package chat

// Fork (S5 drive): the Drive side of chat (chat_routes/files.rs): the upload limit (with whether large files go to
// the conversation's Drive folder) and the Drive folder of a conversation. Chat does not import drive.

import (
	"context"
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// DriveHooks is the Drive that chat uses (app/mount_s5_drive.go sets Drive).
type DriveHooks interface {
	// Available reports whether the member's large files go to Drive: the workspace has a Drive bucket and the
	// caller is a (non-guest) member.
	Available(ctx context.Context, workspaceID, actorID id.ID) bool
	// ChatFolder is the Drive folder of a conversation (made when first needed), as the JSON to send; its error is
	// already a problem.
	ChatFolder(ctx context.Context, workspaceID, actorID, conversationID id.ID) (any, error)
	// SendObject answers with an object of the workspace's Drive bucket: a 307 to its 5-minute URL, or its bytes
	// for a client that asks for no redirect; a downloadName makes the browser save it. Its error is already a problem.
	SendObject(w http.ResponseWriter, r *http.Request, workspaceID id.ID, key, downloadName string) error
}

// Drive is nil on a server without Drive.
var Drive DriveHooks

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, h *routes) {
		const ws = "/api/v1/workspaces/{workspace_id}"
		r.Handle("GET "+ws+"/chat/upload-limit", h.uploadLimit)
		r.Handle("POST "+ws+"/chat/conversations/{conversation_id}/drive-folder", h.driveFolder)
	})
}

func (h *routes) uploadLimit(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	if err := h.store.AuthorizeUpload(c.Context(), k.workspaceID, k.actorID); err != nil {
		return problem(err)
	}
	// Guests have no Drive: their files stay within the chat limit.
	drive := Drive != nil && Drive.Available(c.Context(), k.workspaceID, k.actorID)
	return c.OK(map[string]any{"max_file_bytes": h.store.uploads.Limits().MaxFileBytes(), "drive": drive})
}

func (h *routes) driveFolder(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	conversationID, err := pathID(c, "conversation_id")
	if err != nil {
		return err
	}
	if Drive == nil {
		return noDriveStorage()
	}
	folder, err := Drive.ChatFolder(c.Context(), k.workspaceID, k.actorID, conversationID)
	if err != nil {
		return err
	}
	return c.OK(folder)
}

func noDriveStorage() *httpx.Error {
	return httpx.NewError(409, "drive_storage_not_configured", "No storage",
		"Drive needs an S3 bucket: connect one in Settings → File storage or Admin → Storage.")
}

// driveRedirect sends to an object of the workspace's Drive bucket (its bytes, for a client that asks for no
// redirect); downloadName makes the browser save it.
func driveRedirect(c *httpx.Ctx, workspaceID id.ID, key, downloadName string) error {
	if Drive == nil {
		return noDriveStorage()
	}
	return Drive.SendObject(c.W, c.R, workspaceID, key, downloadName)
}
