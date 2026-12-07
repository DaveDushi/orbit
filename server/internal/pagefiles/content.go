package pagefiles

// Fork (S5b): the content of a page file in parts for the preview panel and the agent, and saving it
// (page_file_routes.rs get_page_file_content, save_page_file; repositories/page_files.rs save). A save is a new
// version: the replaced one stays restorable.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// ErrTooLargeToEdit: 2 MB for text and csv, 25 MB for xlsx.
var ErrTooLargeToEdit = errors.New("page file is too large to edit")

// Save replaces the file's bytes as a new version (expectedVersion must be the current one). It records
// page.file_saved. Bytes equal to the current ones change nothing.
func (s *Store) Save(ctx context.Context, workspaceID, pageID, fileID, actorID id.ID, expectedVersion uint64,
	data []byte, requestID string) (PageFile, error) {
	record, err := s.RecordOf(ctx, workspaceID, pageID, fileID, actorID)
	if err != nil {
		return PageFile{}, err
	}
	if err := checkChange(record, expectedVersion); err != nil {
		return PageFile{}, err
	}
	if uint64(len(data)) > record.File.Kind.MaxEditBytes() {
		return PageFile{}, ErrTooLargeToEdit
	}
	staged, err := s.uploads.Stage(ctx, workspaceID, actorID, record.File.FileName, bytes.NewReader(data))
	if err != nil {
		return PageFile{}, err
	}
	saved, err := s.saveStaged(ctx, workspaceID, pageID, fileID, actorID, expectedVersion, staged, requestID)
	if err != nil {
		_ = s.uploads.Discard(ctx, staged)
	}
	return saved, err
}

func (s *Store) saveStaged(ctx context.Context, workspaceID, pageID, fileID, actorID id.ID, expectedVersion uint64,
	staged *files.StagedUpload, requestID string) (PageFile, error) {
	finalization, err := s.uploads.BeginFinalization(ctx)
	if err != nil {
		return PageFile{}, err
	}
	defer finalization.Close()
	// The bytes go to the store before the write transaction: the store can be slow.
	prepared, err := finalization.Prepare(ctx, staged)
	if err != nil {
		return PageFile{}, err
	}
	now, err := databaseNow(ctx, s.db)
	if err != nil {
		return PageFile{}, err
	}
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return PageFile{}, err
	}
	defer tx.Rollback()
	// Access, the lock and the version again, in the transaction that serializes writers.
	record, err := recordOn(ctx, tx, workspaceID, pageID, fileID, actorID)
	if err != nil {
		return PageFile{}, err
	}
	if err := checkChange(record, expectedVersion); err != nil {
		return PageFile{}, err
	}
	blob, err := finalization.FinalizeBlobInTransaction(ctx, tx, prepared, now)
	if err != nil {
		return PageFile{}, err
	}
	if blob.ID.String() == record.BlobID {
		return record.File, tx.Commit()
	}
	// The file stays what it was, whatever the new text looks like: text that starts like a page or an image is
	// still text to edit, and it still only downloads.
	file, err := replaceCurrent(ctx, tx, record, actorID, blob.ID.String(), record.File.MimeType,
		int64(staged.SizeBytes), now)
	if err != nil {
		return PageFile{}, err
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "page.file_saved",
		Outcome: audit.Success, ResourceType: "page", ResourceID: &pageID, RequestID: requestID,
		Metadata: map[string]any{"file_id": fileID, "version": file.Version}, Now: now}); err != nil {
		return PageFile{}, err
	}
	return file, tx.Commit()
}

// pageFileContent is PageFileContent: a file and one part of its content.
type pageFileContent struct {
	File PageFile `json:"file"`
	fileparse.Content
}

// readError maps a read: the parser's errors, then the upload service's.
func readError(err error) error {
	if fileparse.IsReadError(err) {
		return fileparse.Problem(err)
	}
	return uploadProblem(err)
}

func (h *routes) content(c *httpx.Ctx) error {
	query, err := fileparse.ParseQuery(c.R.URL.RawQuery)
	if err != nil {
		return err
	}
	actorID, ids, err := h.ids(c, "workspace_id", "page_id", "file_id")
	if err != nil {
		return err
	}
	record, err := h.store.RecordOf(c.Context(), ids[0], ids[1], ids[2], actorID)
	if err != nil {
		return problem(err)
	}
	if record.Deleted {
		return problem(ErrDeleted)
	}
	kind := record.File.Kind
	parsed, err := fileparse.Shared().Read(c.Context(), kind, record.File.FileName, record.File.SizeBytes, query,
		func(ctx context.Context) ([]byte, error) { return h.store.uploads.ReadBlob(ctx, record.StorageKey) })
	if err != nil {
		return readError(err)
	}
	file := record.File
	// Bytes that are not UTF-8 would not survive an edit.
	file.CanEdit = file.CanEdit && file.SizeBytes <= kind.MaxEditBytes() && (parsed == nil || parsed.ValidUTF8)
	return c.OK(pageFileContent{File: file, Content: fileparse.ContentOf(parsed)})
}

// saveBody is SavePageFileBody: text replaces the file; for csv and tsv, rows writes the rows in the file's
// delimiter, quoting and line ends; for xlsx, edits changes cells of sheet (default: the first) and leaves the rest
// of the workbook as it is. Unknown fields are ignored (serde without deny_unknown_fields).
type saveBody struct {
	ExpectedVersion *uint64               `json:"expected_version"`
	Text            *string               `json:"text"`
	Rows            *[][]string           `json:"rows"`
	Sheet           *string               `json:"sheet"`
	Edits           *[]fileparse.CellEdit `json:"edits"`
}

func invalidContent() *httpx.Error {
	return httpx.NewError(http.StatusUnprocessableEntity, "validation_failed", "Validation failed",
		"Send the file's content as `text`, as `rows` for a csv or tsv file, or as `edits` for an xlsx file.")
}

// decodeSave reads the body as axum's Json does: a JSON content type (415), valid JSON (400), the fields' types
// and expected_version (422).
func decodeSave(c *httpx.Ctx) (saveBody, error) {
	var body saveBody
	mediaType, _, _ := mime.ParseMediaType(c.R.Header.Get("Content-Type"))
	if mediaType != "application/json" && !(strings.HasPrefix(mediaType, "application/") &&
		strings.HasSuffix(mediaType, "+json")) {
		return body, httpx.NewError(http.StatusUnsupportedMediaType, "invalid_request", "Invalid request",
			"Expected request with `Content-Type: application/json`.")
	}
	raw, err := io.ReadAll(c.R.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return body, httpx.TooLarge()
		}
		return body, httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
			"The request body is not valid JSON.")
	}
	if !json.Valid(raw) {
		return body, httpx.NewError(http.StatusBadRequest, "invalid_request", "Invalid request",
			"The request body is not valid JSON.")
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.ExpectedVersion == nil {
		return body, httpx.NewError(http.StatusUnprocessableEntity, "invalid_request", "Invalid request",
			"The request body does not match the expected fields.")
	}
	return body, nil
}

func (h *routes) save(c *httpx.Ctx) error {
	body, err := decodeSave(c)
	if err != nil {
		return err
	}
	actorID, ids, err := h.ids(c, "workspace_id", "page_id", "file_id")
	if err != nil {
		return err
	}
	workspaceID, pageID, fileID := ids[0], ids[1], ids[2]
	ctx := c.Context()
	record, err := h.store.RecordOf(ctx, workspaceID, pageID, fileID, actorID)
	if err != nil {
		return problem(err)
	}
	kind := record.File.Kind
	if !kind.Editable() {
		return problem(ErrNotEditable)
	}
	var data []byte
	switch {
	case body.Text != nil && body.Rows == nil && body.Edits == nil && kind != fileparse.Sheet &&
		!strings.Contains(*body.Text, "\x00"):
		data = []byte(*body.Text)
	case body.Text == nil && body.Rows == nil && body.Edits != nil && kind == fileparse.Sheet:
		// Checked before the work; the save checks them again in its transaction.
		if err := checkChange(record, *body.ExpectedVersion); err != nil {
			return problem(err)
		}
		if record.File.SizeBytes > kind.MaxEditBytes() {
			return problem(ErrTooLargeToEdit)
		}
		reader := fileparse.Shared()
		release, err := reader.Permit(ctx)
		if err != nil {
			return readError(err)
		}
		current, err := h.store.uploads.ReadBlob(ctx, record.StorageKey)
		if err != nil {
			release()
			return uploadProblem(err)
		}
		data, err = reader.Program().Patch(ctx, current, fileparse.PatchRequest{Sheet: body.Sheet, Edits: *body.Edits})
		release()
		var patchErr *fileparse.PatchError
		if errors.As(err, &patchErr) {
			problem := httpx.NewError(http.StatusUnprocessableEntity, patchErr.Code(), "File not changed",
				"The file was not changed.")
			problem.Detail = patchErr.Error()
			return problem
		}
		if err != nil {
			return httpx.Internal(err)
		}
	case body.Text == nil && body.Rows != nil && body.Edits == nil && kind == fileparse.Delimited:
		// The file's own style; a file too large to read here cannot be saved anyway.
		if record.File.SizeBytes > fileparse.MaxEditBytes {
			return problem(ErrTooLargeToEdit)
		}
		current, err := h.store.uploads.ReadBlob(ctx, record.StorageKey)
		if err != nil {
			return uploadProblem(err)
		}
		data = fileparse.WriteDelimited(*body.Rows, fileparse.StyleOf(current, fileparse.IsTSV(record.File.FileName)))
	default:
		return invalidContent()
	}
	saved, err := h.store.Save(ctx, workspaceID, pageID, fileID, actorID, *body.ExpectedVersion, data, c.RequestID())
	if err != nil {
		return problem(err)
	}
	return c.OK(saved)
}
