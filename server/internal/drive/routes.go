package drive

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

type routes struct {
	auth  *session.Authenticator
	drive *Service
}

const base = "/api/v1/workspaces/{workspace_id}/drive"

// Register adds the Drive routes (drive_router). Every route needs a session of a workspace member. In Rust the
// query and body extractors run before the session check, so a bad body is 400 before 401; the handlers keep
// that order.
func Register(r *httpx.Router, auth *session.Authenticator, drive *Service) {
	h := &routes{auth: auth, drive: drive}
	r.Handle("GET "+base+"/nodes", h.list)
	r.Handle("POST "+base+"/folders", h.createFolder)
	r.Handle("GET "+base+"/nodes/{node_id}", h.get)
	r.Handle("DELETE "+base+"/nodes/{node_id}", h.purge)
	r.Handle("POST "+base+"/nodes/{node_id}/rename", h.rename)
	r.Handle("POST "+base+"/nodes/{node_id}/move", h.move)
	r.Handle("POST "+base+"/nodes/{node_id}/trash", h.trash)
	r.Handle("POST "+base+"/nodes/{node_id}/restore", h.restore)
	r.Handle("GET "+base+"/nodes/{node_id}/files", h.folderFiles)
	r.Handle("GET "+base+"/nodes/{node_id}/download", h.download)
	r.Handle("GET "+base+"/nodes/{node_id}/content", h.content)
	r.Handle("POST "+base+"/nodes/{node_id}/preview", h.requestPreview)
	r.Handle("GET "+base+"/nodes/{node_id}/preview/{role}", h.previewFile)
	r.Handle("POST "+base+"/nodes/{node_id}/media", h.beginMedia)
	r.Handle("POST "+base+"/nodes/{node_id}/media/complete", h.completeMedia)
	r.Handle("GET "+base+"/trash", h.listTrash)
	r.Handle("POST "+base+"/trash/empty", h.emptyTrash)
	r.Handle("GET "+base+"/search", h.search)
	r.Handle("POST "+base+"/downloads", h.downloads)
	r.Handle("GET "+base+"/uploads", h.listUploads)
	r.Handle("POST "+base+"/uploads", h.startUpload)
	r.Handle("GET "+base+"/uploads/{upload_id}", h.getUpload)
	r.Handle("DELETE "+base+"/uploads/{upload_id}", h.cancelUpload)
	r.Handle("POST "+base+"/uploads/{upload_id}/parts", h.signParts)
	r.Handle("POST "+base+"/uploads/{upload_id}/complete", h.completeUpload)
}

// Caller is the session's user and the workspace of the path.
type Caller struct {
	UserID      id.ID
	WorkspaceID id.ID
}

// CallerOf authenticates the session and parses the workspace id (404 drive_not_found when it is not one).
func CallerOf(c *httpx.Ctx, auth *session.Authenticator) (Caller, error) {
	s, err := auth.Require(c)
	if err != nil {
		return Caller{}, err
	}
	workspaceID, err := id.Parse(c.Path("workspace_id"))
	if err != nil {
		return Caller{}, Problem(ErrNotFound)
	}
	return Caller{UserID: s.User.ID, WorkspaceID: workspaceID}, nil
}

func pathID(c *httpx.Ctx, name string) (id.ID, error) {
	value, err := id.Parse(c.Path(name))
	if err != nil {
		return id.ID{}, Problem(ErrNotFound)
	}
	return value, nil
}

func optionalID(value *string) (*id.ID, error) {
	if value == nil {
		return nil, nil
	}
	parsed, err := id.Parse(*value)
	if err != nil {
		return nil, Problem(ErrNotFound)
	}
	return &parsed, nil
}

func invalidQuery() *httpx.Error {
	return httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
		"The request query is not valid for this endpoint.")
}

func expiresIn(lifetime interface{ Milliseconds() int64 }) timestamp.Millis {
	return timestamp.Millis(int64(timestamp.Now()) + lifetime.Milliseconds())
}

type listQuery struct {
	ParentID *string `json:"parent_id"`
	Sort     *string `json:"sort"`
	Order    *string `json:"order"`
	Offset   *int64  `json:"offset"`
	Limit    *int64  `json:"limit"`
}

func parseSort(sort, order *string) (Sort, bool, error) {
	result := SortName
	if sort != nil {
		switch Sort(*sort) {
		case SortName, SortUpdatedAt, SortSize:
			result = Sort(*sort)
		default:
			return "", false, invalidQuery()
		}
	}
	desc := false
	if order != nil {
		switch *order {
		case "asc":
		case "desc":
			desc = true
		default:
			return "", false, invalidQuery()
		}
	}
	return result, desc, nil
}

func (h *routes) list(c *httpx.Ctx) error {
	var query listQuery
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	sort, desc, err := parseSort(query.Sort, query.Order)
	if err != nil {
		return err
	}
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	parentID, err := optionalID(query.ParentID)
	if err != nil {
		return err
	}
	page, err := h.drive.Repository().Children(c.Context(), caller.WorkspaceID, caller.UserID, parentID, sort, desc,
		NewPaging(query.Offset, query.Limit))
	if err != nil {
		return Problem(err)
	}
	h.drive.SignMedia(caller.WorkspaceID, page.Items)
	return c.OK(page)
}

// decodeConflict checks an on_conflict field (preset to "fail" before the decode, as serde's default).
func decodeConflict(raw string) (OnConflict, error) {
	switch OnConflict(raw) {
	case ConflictFail, ConflictRename, ConflictReplace:
		return OnConflict(raw), nil
	}
	return "", httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
		"The request body is not valid for this endpoint.")
}

func (h *routes) createFolder(c *httpx.Ctx) error {
	var body struct {
		ParentID   *string `json:"parent_id"`
		Name       string  `json:"name"`
		OnConflict string  `json:"on_conflict" default:""`
	}
	body.OnConflict = string(ConflictFail)
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	onConflict, err := decodeConflict(body.OnConflict)
	if err != nil {
		return err
	}
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	parentID, err := optionalID(body.ParentID)
	if err != nil {
		return err
	}
	node, err := h.drive.Repository().CreateFolder(c.Context(), caller.WorkspaceID, caller.UserID, parentID, body.Name,
		onConflict, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.Created(node)
}

func (h *routes) callerAndNode(c *httpx.Ctx) (Caller, id.ID, error) {
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return Caller{}, id.ID{}, err
	}
	nodeID, err := pathID(c, "node_id")
	return caller, nodeID, err
}

func (h *routes) get(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	detail, err := h.drive.Repository().Node(c.Context(), caller.WorkspaceID, caller.UserID, nodeID)
	if err != nil {
		return Problem(err)
	}
	nodes := []Node{detail.Node}
	h.drive.SignMedia(caller.WorkspaceID, nodes)
	detail.Node = nodes[0]
	return c.OK(detail)
}

func (h *routes) purge(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	if err := h.drive.Purge(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, c.RequestID(), timestamp.Now()); err != nil {
		return Problem(err)
	}
	return c.NoContent()
}

func (h *routes) rename(c *httpx.Ctx) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	node, err := h.drive.Repository().Rename(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, body.Name,
		timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(node)
}

func (h *routes) move(c *httpx.Ctx) error {
	var body struct {
		ParentID *string `json:"parent_id"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	parentID, err := optionalID(body.ParentID)
	if err != nil {
		return err
	}
	node, err := h.drive.Repository().Move(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, parentID, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(node)
}

func (h *routes) trash(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	if err := h.drive.Repository().Trash(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, timestamp.Now()); err != nil {
		return Problem(err)
	}
	return c.NoContent()
}

func (h *routes) restore(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	node, err := h.drive.Repository().Restore(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(node)
}

type pageQuery struct {
	Offset *int64 `json:"offset"`
	Limit  *int64 `json:"limit"`
}

func (h *routes) folderFiles(c *httpx.Ctx) error {
	var query pageQuery
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	page, err := h.drive.Repository().FilesBelow(c.Context(), caller.WorkspaceID, caller.UserID, nodeID,
		NewPaging(query.Offset, query.Limit))
	if err != nil {
		return Problem(err)
	}
	return c.OK(page)
}

func (h *routes) download(c *httpx.Ctx) error {
	var query struct {
		Inline bool `json:"inline" default:""`
	}
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	urls, err := h.drive.DownloadURLs(c.Context(), caller.WorkspaceID, caller.UserID, []id.ID{nodeID}, query.Inline)
	if err != nil {
		return Problem(err)
	}
	if len(urls) == 0 {
		return Problem(ErrNotFound)
	}
	return c.OK(map[string]any{"url": urls[0].URL, "expires_at": expiresIn(DownloadURLLifetime)})
}

func (h *routes) requestPreview(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	node, err := h.drive.Repository().RequestPreview(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(node)
}

func (h *routes) previewFile(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	role := c.Path("role")
	if role != "play" && role != "poster" && role != "pdf" {
		return Problem(ErrNotFound)
	}
	output, err := h.drive.Repository().PreviewOutput(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, role)
	if err != nil {
		return Problem(err)
	}
	if output.ObjectKey == "" {
		return Problem(ErrNotFound)
	}
	url, err := h.drive.ObjectURL(caller.WorkspaceID, output.ObjectKey, "")
	if err != nil {
		return Problem(err)
	}
	c.W.Header().Set("Location", url)
	return c.Status(http.StatusTemporaryRedirect)
}

func (h *routes) beginMedia(c *httpx.Ctx) error {
	var body struct {
		Width      *int64 `json:"width"`
		Height     *int64 `json:"height"`
		DurationMS *int64 `json:"duration_ms"`
		Failed     bool   `json:"failed" default:""`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	thumb, poster, err := h.drive.BeginMedia(c.Context(), caller.WorkspaceID, caller.UserID, nodeID,
		MediaFacts{Width: body.Width, Height: body.Height, DurationMS: body.DurationMS}, body.Failed, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(map[string]any{"thumbnail_put_url": thumb, "poster_put_url": poster,
		"expires_at": expiresIn(UploadURLLifetime)})
}

func (h *routes) completeMedia(c *httpx.Ctx) error {
	caller, nodeID, err := h.callerAndNode(c)
	if err != nil {
		return err
	}
	node, err := h.drive.FinishMedia(c.Context(), caller.WorkspaceID, caller.UserID, nodeID, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(node)
}

func (h *routes) downloads(c *httpx.Ctx) error {
	var body struct {
		NodeIDs []string `json:"node_ids"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if body.NodeIDs == nil {
		return httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
			"The request body is not valid for this endpoint.")
	}
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	if len(body.NodeIDs) > MaxURLs {
		return Problem(ErrTooManyItems)
	}
	// An id that is not one cannot be a live file: it is left out like the others.
	nodeIDs := make([]id.ID, 0, len(body.NodeIDs))
	for _, raw := range body.NodeIDs {
		if parsed, err := id.Parse(raw); err == nil {
			nodeIDs = append(nodeIDs, parsed)
		}
	}
	items, err := h.drive.DownloadURLs(c.Context(), caller.WorkspaceID, caller.UserID, nodeIDs, false)
	if err != nil {
		return Problem(err)
	}
	return c.OK(map[string]any{"items": items, "expires_at": expiresIn(DownloadURLLifetime)})
}

func (h *routes) listTrash(c *httpx.Ctx) error {
	var query pageQuery
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	page, err := h.drive.Repository().Trashed(c.Context(), caller.WorkspaceID, caller.UserID, NewPaging(query.Offset, query.Limit))
	if err != nil {
		return Problem(err)
	}
	return c.OK(page)
}

func (h *routes) emptyTrash(c *httpx.Ctx) error {
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	deleted, err := h.drive.EmptyTrash(c.Context(), caller.WorkspaceID, caller.UserID, c.RequestID(), timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.OK(map[string]uint64{"deleted": deleted})
}

func parseQueryTime(raw *string) (*timestamp.Millis, error) {
	if raw == nil {
		return nil, nil
	}
	quoted, _ := json.Marshal(*raw)
	var value timestamp.Millis
	if err := value.UnmarshalJSON(quoted); err != nil {
		return nil, invalidQuery()
	}
	return &value, nil
}

func (h *routes) search(c *httpx.Ctx) error {
	var query struct {
		Q             *string `json:"q"`
		Kind          *string `json:"kind"`
		Mime          *string `json:"mime"`
		UpdatedAfter  *string `json:"updated_after"`
		UpdatedBefore *string `json:"updated_before"`
		Offset        *int64  `json:"offset"`
		Limit         *int64  `json:"limit"`
	}
	if err := c.DecodeQuery(&query); err != nil {
		return err
	}
	var search Search
	if query.Kind != nil {
		if *query.Kind != string(Folder) && *query.Kind != string(File) {
			return invalidQuery()
		}
		search.Kind = Kind(*query.Kind)
	}
	var err error
	if search.UpdatedAfter, err = parseQueryTime(query.UpdatedAfter); err != nil {
		return err
	}
	if search.UpdatedBefore, err = parseQueryTime(query.UpdatedBefore); err != nil {
		return err
	}
	if query.Q != nil {
		search.Query = *query.Q
	}
	if query.Mime != nil {
		search.MimePrefix = *query.Mime
	}
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	page, err := h.drive.Repository().Search(c.Context(), caller.WorkspaceID, caller.UserID, search,
		NewPaging(query.Offset, query.Limit))
	if err != nil {
		return Problem(err)
	}
	for i := range page.Items {
		nodes := []Node{page.Items[i].Node}
		h.drive.SignMedia(caller.WorkspaceID, nodes)
		page.Items[i].Node = nodes[0]
	}
	return c.OK(page)
}

// uploadView is an upload with its part count (DriveUploadView: the upload flattened).
type uploadView struct {
	Upload
	PartCount int64 `json:"part_count"`
}

func viewOf(upload Upload) uploadView {
	return uploadView{Upload: upload, PartCount: upload.PartCount()}
}

func (h *routes) listUploads(c *httpx.Ctx) error {
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	uploads, err := h.drive.Repository().Uploads(c.Context(), caller.WorkspaceID, caller.UserID)
	if err != nil {
		return Problem(err)
	}
	items := make([]uploadView, 0, len(uploads))
	for _, upload := range uploads {
		items = append(items, viewOf(upload))
	}
	return c.OK(map[string]any{"items": items})
}

// ValidMime: a type/subtype of at most 255 ASCII letters, digits and / . + - _.
func ValidMime(mime string) bool {
	kind, subtype, found := strings.Cut(mime, "/")
	if len(mime) > 255 || !found || kind == "" || subtype == "" {
		return false
	}
	for _, c := range mime {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/.+-_", c)) {
			return false
		}
	}
	return true
}

// CleanMime is the trimmed, lower-case MIME type when it is valid, else application/octet-stream.
func CleanMime(mime *string) string {
	if mime != nil {
		cleaned := strings.ToLower(strings.TrimSpace(*mime))
		if ValidMime(cleaned) {
			return cleaned
		}
	}
	return "application/octet-stream"
}

func (h *routes) startUpload(c *httpx.Ctx) error {
	var body struct {
		ParentID   *string `json:"parent_id"`
		Name       string  `json:"name"`
		Size       int64   `json:"size"`
		Mime       *string `json:"mime"`
		OnConflict string  `json:"on_conflict" default:""`
	}
	body.OnConflict = string(ConflictFail)
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	onConflict, err := decodeConflict(body.OnConflict)
	if err != nil {
		return err
	}
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return err
	}
	parentID, err := optionalID(body.ParentID)
	if err != nil {
		return err
	}
	started, err := h.drive.StartUpload(c.Context(), caller.WorkspaceID, caller.UserID, StartUpload{ParentID: parentID,
		Name: body.Name, Size: body.Size, Mime: CleanMime(body.Mime), OnConflict: onConflict}, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.Created(map[string]any{"upload": viewOf(started.Upload), "url": started.URL,
		"expires_at": expiresIn(UploadURLLifetime)})
}

func (h *routes) callerAndUpload(c *httpx.Ctx) (Caller, id.ID, error) {
	caller, err := CallerOf(c, h.auth)
	if err != nil {
		return Caller{}, id.ID{}, err
	}
	blobID, err := pathID(c, "upload_id")
	return caller, blobID, err
}

func (h *routes) getUpload(c *httpx.Ctx) error {
	caller, blobID, err := h.callerAndUpload(c)
	if err != nil {
		return err
	}
	upload, parts, err := h.drive.UploadStatus(c.Context(), caller.WorkspaceID, caller.UserID, blobID)
	if err != nil {
		return Problem(err)
	}
	type uploadedPart struct {
		PartNumber uint32 `json:"part_number"`
		Size       uint64 `json:"size"`
	}
	uploaded := make([]uploadedPart, 0, len(parts))
	for _, part := range parts {
		uploaded = append(uploaded, uploadedPart{PartNumber: part.PartNumber, Size: part.Size})
	}
	return c.OK(map[string]any{"upload": viewOf(upload), "uploaded_parts": uploaded})
}

func (h *routes) cancelUpload(c *httpx.Ctx) error {
	caller, blobID, err := h.callerAndUpload(c)
	if err != nil {
		return err
	}
	if err := h.drive.CancelUpload(c.Context(), caller.WorkspaceID, caller.UserID, blobID, timestamp.Now()); err != nil {
		return Problem(err)
	}
	return c.NoContent()
}

func (h *routes) signParts(c *httpx.Ctx) error {
	var body struct {
		PartNumbers []uint32 `json:"part_numbers"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	if body.PartNumbers == nil {
		return httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
			"The request body is not valid for this endpoint.")
	}
	caller, blobID, err := h.callerAndUpload(c)
	if err != nil {
		return err
	}
	items, err := h.drive.PartURLs(c.Context(), caller.WorkspaceID, caller.UserID, blobID, body.PartNumbers)
	if err != nil {
		return Problem(err)
	}
	return c.OK(map[string]any{"items": items, "expires_at": expiresIn(UploadURLLifetime)})
}

func (h *routes) completeUpload(c *httpx.Ctx) error {
	caller, blobID, err := h.callerAndUpload(c)
	if err != nil {
		return err
	}
	node, err := h.drive.CompleteUpload(c.Context(), caller.WorkspaceID, caller.UserID, blobID, timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.Created(node)
}

// Problem maps a Drive error to its problem (drive_routes::problem).
func Problem(err error) error {
	var routeError *httpx.Error
	if errors.As(err, &routeError) {
		return routeError
	}
	problem := func(status int, code, title, detail string) error {
		return httpx.NewError(status, code, title, detail)
	}
	var storage *StorageError
	var s3 *files.S3Error
	switch {
	case errors.Is(err, ErrNotFound):
		return problem(http.StatusNotFound, "drive_not_found", "Not found", "The file or folder was not found.")
	case errors.Is(err, ErrForbidden):
		return problem(http.StatusForbidden, "drive_forbidden", "Not allowed",
			"Only workspace owners and admins may delete files forever.")
	case errors.Is(err, ErrInvalidName):
		return problem(http.StatusUnprocessableEntity, "drive_invalid_name", "Invalid name",
			"A name has 1 to 255 characters and no '/', '\\' or control characters.")
	case errors.Is(err, ErrNameTaken):
		return problem(http.StatusConflict, "drive_name_taken", "Name already used",
			"This folder already has an item with this name.")
	case errors.Is(err, ErrNotAFolder):
		return problem(http.StatusUnprocessableEntity, "drive_not_a_folder", "Not a folder", "The target is not a folder.")
	case errors.Is(err, ErrMoveCycle):
		return problem(http.StatusUnprocessableEntity, "drive_move_cycle", "Invalid move",
			"A folder cannot move into itself or one of its subfolders.")
	case errors.Is(err, ErrNotTrashed):
		return problem(http.StatusConflict, "drive_not_trashed", "Not in the trash",
			"Move the item to the trash before you delete it forever.")
	case errors.Is(err, ErrUploadIncomplete):
		return problem(http.StatusConflict, "drive_upload_incomplete", "Upload not complete",
			"The storage does not have every part of the file yet.")
	case errors.Is(err, ErrTooLarge):
		return problem(http.StatusRequestEntityTooLarge, "drive_file_too_large", "File too large",
			"Drive files can have up to 4 TiB.")
	case errors.Is(err, ErrInvalidPart):
		return problem(http.StatusUnprocessableEntity, "drive_invalid_part", "Invalid part",
			"Ask for 1 to 100 part numbers of a multipart upload, from 1 to its part count.")
	case errors.Is(err, ErrNotMedia):
		return problem(http.StatusUnprocessableEntity, "drive_not_media", "Not an image or video",
			"Only images and videos have a thumbnail.")
	case errors.Is(err, ErrTooManyItems):
		return problem(http.StatusUnprocessableEntity, "drive_too_many_items", "Too many items",
			"Ask for at most 100 items at once.")
	case errors.Is(err, ErrNoStorage):
		return problem(http.StatusConflict, "drive_storage_not_configured", "No storage",
			"Drive needs an S3 bucket: connect one in Settings → File storage or Admin → Storage.")
	case errors.As(err, &storage), errors.As(err, &s3):
		slog.Error("Drive storage request failed", "error", err)
		return problem(http.StatusBadGateway, "drive_storage_failed", "Storage failed",
			"The file storage did not answer as expected. Try again.")
	}
	return httpx.Internal(err)
}
