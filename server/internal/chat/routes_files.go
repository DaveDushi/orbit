package chat

// routes_files.go: chat files, upload (one multipart `file` field), download, and the
// files of a conversation.

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, h *routes) {
		const ws = "/api/v1/workspaces/{workspace_id}"
		r.Handle("POST "+ws+"/chat/files", h.uploadFile)
		r.Handle("GET "+ws+"/chat/files/{file_id}", h.downloadFile)
		r.Handle("GET "+ws+"/chat/files/{file_id}/preview", h.filePreview)
		r.Handle("POST "+ws+"/chat/files/{file_id}/preview", h.requestFilePreview)
		r.Handle("GET "+ws+"/chat/files/{file_id}/preview/{role}", h.filePreviewOutput)
		r.Handle("POST "+ws+"/chat/files/drive", h.attachDriveFile)
		r.Handle("GET "+ws+"/chat/files/{file_id}/content", h.fileContent)
		r.Handle("GET "+ws+"/chat/files/{file_id}/voice", h.voicePlay) // Fork: voice notes.
		r.Handle("GET "+ws+"/chat/conversations/{conversation_id}/files", h.listFiles)
	})
}

// fileSize is ChatFileSize: the size of an image in pixels, as the uploader measured it. Only a hint for the
// message list to reserve space; values out of range are dropped.
type fileSize struct {
	width, height *uint32
}

// parseFileSize reads the query of the file route: unknown parameters are ignored; a
// repeated or unparsable width or height is an error.
func parseFileSize(raw string) (fileSize, bool) {
	var size fileSize
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		name, value, _ := strings.Cut(pair, "=")
		var target **uint32
		switch formDecode(name) {
		case "width":
			target = &size.width
		case "height":
			target = &size.height
		default:
			continue
		}
		if *target != nil {
			return size, false
		}
		n, problem := parseU64(formDecode(value))
		if problem != "" || n > math.MaxUint32 {
			return size, false
		}
		v := uint32(n)
		*target = &v
	}
	return size, true
}

// uploadFile uploads a file for a message that is about to be sent. Pass its id in file_ids of the send. A file
// that is not sent within a day is removed.
func (h *routes) uploadFile(c *httpx.Ctx) error {
	// Authorize before the body is read.
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	size, ok := parseFileSize(c.R.URL.RawQuery)
	if !ok {
		return problem(invalid("width"))
	}
	voice, err := ParseVoiceUpload(c.R.URL.Query())
	if err != nil {
		return problem(err)
	}
	if err := h.store.AuthorizeUpload(c.Context(), k.workspaceID, k.actorID); err != nil {
		return problem(err)
	}
	if voice != nil {
		return h.uploadVoiceNote(c, k, *voice)
	}
	staged, err := attachments.StageSingleFile(c.Context(), h.store.uploads, c.R, k.workspaceID, k.actorID)
	switch {
	case errors.Is(err, attachments.ErrUploadTooLarge):
		return uploadTooLarge()
	case errors.Is(err, attachments.ErrInvalidMultipart):
		return httpx.NewError(http.StatusBadRequest, "invalid_multipart", "Invalid multipart upload",
			"The request must contain exactly one file field named \"file\".")
	case err != nil:
		return uploadProblem(err)
	}
	defer staged.Discard(c.Context())
	file, err := h.store.FinalizeFile(c.Context(), k.workspaceID, k.actorID, staged.Upload, size.width, size.height)
	if err != nil {
		return problem(err)
	}
	staged.Complete()
	return c.Created(file)
}

// downloadFile is the bytes of a chat file (one Range is answered with 206). A file kept in Drive sends to its bytes
// in the bucket (a 5-minute URL; ?inline=true opens it in the browser). An agent session gets images only, which it
// looks at for the driver.
func (h *routes) downloadFile(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	fileID, err := pathID(c, "file_id")
	if err != nil {
		return err
	}
	inline, err := inlineQuery(c)
	if err != nil {
		return err
	}
	source, err := h.store.FileSource(c.Context(), k.workspaceID, k.actorID, fileID)
	if err != nil {
		return problem(err)
	}
	if agentctx.Of(c.Context()) != nil && !strings.HasPrefix(source.MimeType, "image/") {
		return problem(&ForbiddenError{Detail: "The agent downloads only images from chat; it reads other files " +
			"with their content."})
	}
	if source.Drive {
		if source.ObjectKey == nil {
			return httpx.NewError(http.StatusGone, "file_deleted", "File deleted",
				"The file was moved to the trash or deleted in Drive.")
		}
		name := source.FileName
		if inline {
			name = ""
		}
		return driveRedirect(c, k.workspaceID, *source.ObjectKey, name)
	}
	download, err := h.store.DownloadFile(c.Context(), k.workspaceID, k.actorID, fileID)
	if err != nil {
		return problem(err)
	}
	return attachments.WriteRangedDownload(c, download, uint64(max(source.SizeBytes, 0)))
}

// inlineQuery reads ?inline=true|false (serde bool: anything else is a 400).
func inlineQuery(c *httpx.Ctx) (bool, error) {
	values := c.R.URL.Query()["inline"]
	if len(values) == 0 {
		return false, nil
	}
	switch values[len(values)-1] {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, httpx.NewError(http.StatusBadRequest, "invalid_query", "Invalid query",
		"The query string is invalid.")
}

// filePreview is the preview of a chat file; 404 for a file that gets no preview.
func (h *routes) filePreview(c *httpx.Ctx) error { return h.chatFilePreview(c, false) }

// requestFilePreview queues the preview of a video or office file that has none yet (a file from before
// previews).
func (h *routes) requestFilePreview(c *httpx.Ctx) error { return h.chatFilePreview(c, true) }

func (h *routes) chatFilePreview(c *httpx.Ctx, request bool) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	fileID, err := pathID(c, "file_id")
	if err != nil {
		return err
	}
	preview, err := h.store.FilePreview(c.Context(), k.workspaceID, k.actorID, fileID, request)
	if err != nil {
		return problem(err)
	}
	if preview == nil {
		return problem(ErrNotFound)
	}
	return c.OK(preview)
}

// filePreviewOutput is a file of a chat file's preview: play (an MP4 every browser plays; one Range is answered
// with 206), poster (a JPEG) or pdf.
func (h *routes) filePreviewOutput(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	fileID, err := pathID(c, "file_id")
	if err != nil {
		return err
	}
	role := c.Path("role")
	if role != "play" && role != "poster" && role != "pdf" {
		return problem(ErrNotFound)
	}
	output, name, err := h.store.PreviewOutput(c.Context(), k.workspaceID, k.actorID, fileID, role)
	if err != nil {
		return problem(err)
	}
	if output.ObjectKey != "" {
		return driveRedirect(c, k.workspaceID, output.ObjectKey, "")
	}
	stem := name
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		stem = name[:dot]
	}
	extension := map[string]string{"play": "mp4", "poster": "jpg", "pdf": "pdf"}[role]
	download, err := h.store.uploads.Download(c.Context(), func(context.Context) (files.AuthorizedAttachment, error) {
		return files.AuthorizedAttachment{StorageKey: output.StorageKey, MediaType: output.MimeType,
			DisplayName: stem + "." + extension}, nil
	})
	if err != nil {
		return uploadProblem(err)
	}
	return attachments.WriteRangedDownload(c, download, uint64(max(output.SizeBytes, 0)))
}

// attachDriveFile makes a file the caller uploaded to a conversation's Drive folder a chat file for the next
// message: pass its id in file_ids of the send, in that conversation.
func (h *routes) attachDriveFile(c *httpx.Ctx) error {
	var body struct {
		NodeID string `json:"node_id"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	nodeID, err := id.Parse(body.NodeID)
	if err != nil {
		return problem(ErrNotFound)
	}
	file, err := h.store.AttachDriveUpload(c.Context(), k.workspaceID, k.actorID, nodeID)
	if err != nil {
		return problem(err)
	}
	return c.Created(file)
}

// contentFile is ChatContentFile: a chat file as its content shows it. Chat files have no versions and are
// read-only.
type contentFile struct {
	ID             id.ID          `json:"id"`
	FileName       string         `json:"file_name"`
	MimeType       string         `json:"mime_type"`
	Kind           fileparse.Kind `json:"kind"`
	SizeBytes      int64          `json:"size_bytes"`
	MessageID      id.ID          `json:"message_id"`
	ConversationID id.ID          `json:"conversation_id"`
}

type fileContent struct {
	File contentFile `json:"file"`
	fileparse.Content
}

// fileContent is one part of a file of a sent message, as rows or text, with the query of a Docs page file's
// content. Only for a person who can read the message; an upload that waits for its message and a file of a
// deleted message are not found.
func (h *routes) fileContent(c *httpx.Ctx) error {
	query, err := fileparse.ParseQuery(c.R.URL.RawQuery)
	if err != nil {
		return err
	}
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	fileID, err := pathID(c, "file_id")
	if err != nil {
		return err
	}
	sent, err := h.store.SentFile(c.Context(), k.workspaceID, k.actorID, fileID)
	if err != nil {
		return problem(err)
	}
	if sent.File.Deleted {
		return httpx.NewError(http.StatusGone, "file_deleted", "File deleted", "An admin deleted this stored file.")
	}
	kind := fileparse.Classify(sent.File.FileName, sent.File.MimeType)
	parsed, err := fileparse.Shared().Read(c.Context(), kind, sent.File.FileName, uint64(max(sent.File.SizeBytes, 0)),
		query, func(ctx context.Context) ([]byte, error) { return h.store.uploads.ReadBlob(ctx, sent.StorageKey) })
	if err != nil {
		if fileparse.IsReadError(err) {
			return fileparse.Problem(err)
		}
		return uploadProblem(err)
	}
	return c.OK(fileContent{File: contentFile{ID: sent.File.ID, FileName: sent.File.FileName,
		MimeType: sent.File.MimeType, Kind: kind, SizeBytes: sent.File.SizeBytes, MessageID: sent.MessageID,
		ConversationID: sent.ConversationID}, Content: fileparse.ContentOf(parsed)})
}

// listFiles is the messages of a conversation that have files, newest first (at most 100).
func (h *routes) listFiles(c *httpx.Ctx) error {
	k, err := h.enter(c)
	if err != nil {
		return err
	}
	conversationID, err := pathID(c, "conversation_id")
	if err != nil {
		return err
	}
	messages, err := h.store.ListFiles(c.Context(), k.workspaceID, k.actorID, conversationID)
	return read(c, messages, err)
}

func uploadTooLarge() *httpx.Error {
	return httpx.NewError(http.StatusRequestEntityTooLarge, "upload_too_large", "Upload too large",
		"The upload exceeds the configured size limit.")
}

// uploadProblem maps an error of the upload service, and is the generic 500 for any other
// error.
func uploadProblem(err error) *httpx.Error {
	var (
		fileTooLarge    *files.FileTooLargeError
		requestTooLarge *files.RequestTooLargeError
		quota           *files.StorageQuotaExceededError
	)
	switch {
	case errors.As(err, &fileTooLarge), errors.As(err, &requestTooLarge):
		return uploadTooLarge()
	case errors.As(err, &quota):
		return attachments.StorageQuotaExceeded()
	case errors.Is(err, files.ErrInvalidDisplayName):
		return httpx.Validation("file")
	}
	return httpx.Internal(err)
}
