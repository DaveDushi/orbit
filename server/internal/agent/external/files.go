package external

// Files of external agents' messages (external_files.rs).
//
//   - Send (chat:write): upload_file (MCP, base64, at most 1 MiB) or POST /mcp/files (multipart field `file`, the
//     chat upload limit) stage a file as the bot user's own chat upload. send_message attaches it with file_ids.
//   - Receive (chat:read): each event lists the files of its message; get_message_file and GET /mcp/files/{id}
//     read one. The file must be on a sent message that the bot user can read in a conversation on the card;
//     every other id answers as an unknown one.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/mcp"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
)

const (
	// maxInlineUploadBytes is the largest file upload_file takes: its base64 fits in the MCP body limit.
	maxInlineUploadBytes = 1024 * 1024
	// maxInlineImageBytes is the largest image get_message_file returns as an image the model sees.
	maxInlineImageBytes = 3 * 1024 * 1024
	// readChars are the characters of text (or rows of a sheet) in one get_message_file part.
	readChars = 20_000
)

// inlineImageTypes are the images that MCP clients show to their model.
var inlineImageTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// EventFile is a file of an event's message.
type EventFile struct {
	FileID    string `json:"file_id"`
	Name      string `json:"name"`
	MimeType  string `json:"mime_type"`
	SizeBytes int64  `json:"size_bytes"`
	// DownloadPath is GET /mcp/files/{id} on this server (same token); only with chat:read, and not for a file
	// kept in Drive.
	DownloadPath string `json:"download_path,omitempty"`
	voice        *voiceNote
	inDrive      bool
}

// voiceNote is a voice note's transcript state (docs/chat-voice-notes.md).
type voiceNote struct {
	status     string
	transcript *string
	durationMS *int64
}

// messageFiles: the files of these messages (at most MaxEvents) by message id, in upload order.
func (s *Service) messageFiles(ctx context.Context, messageIDs []string) (map[string][]EventFile, error) {
	out := map[string][]EventFile{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	query := db.NewSqlBuilder("SELECT * FROM (")
	// A voice note (the uploader gave its length) carries its transcript state; Drive files have none.
	for index, from := range []string{"0 AS in_drive, vn.status, vn.transcript, " +
		"CASE WHEN f.voice_duration_ms IS NULL THEN NULL ELSE COALESCE(vn.duration_ms, f.voice_duration_ms) END " +
		"AS voice_ms FROM chat_message_files f LEFT JOIN chat_voice_notes vn ON vn.source_blob_id = f.blob_id",
		"1 AS in_drive, CAST(NULL AS TEXT), CAST(NULL AS TEXT), CAST(NULL AS BIGINT) FROM chat_drive_files f"} {
		if index > 0 {
			query.Push(" UNION ALL ")
		}
		query.Push("SELECT f.message_id, f.id, f.file_name, f.mime_type, f.size_bytes, f.created_at, " + from +
			" WHERE f.message_id IN (")
		ids := query.Separated(", ")
		for _, messageID := range messageIDs {
			ids.PushBind(messageID)
		}
		query.Push(")")
	}
	query.Push(") f ORDER BY f.created_at, f.id")
	rows, err := s.db.Pool().QueryContext(ctx, query.SQL(), query.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var messageID string
		var createdAt, inDrive int64
		var status, transcript *string
		var voiceMS *int64
		var f EventFile
		if err := rows.Scan(&messageID, &f.FileID, &f.Name, &f.MimeType, &f.SizeBytes, &createdAt, &inDrive, &status,
			&transcript, &voiceMS); err != nil {
			return nil, err
		}
		f.inDrive = inDrive == 1
		f.DownloadPath = "/mcp/files/" + f.FileID
		if voiceMS != nil {
			f.voice = &voiceNote{status: deref(status), transcript: transcript, durationMS: voiceMS}
		}
		out[messageID] = append(out[messageID], f)
	}
	return out, rows.Err()
}

type uploadArgs struct {
	Name          string `json:"name"`
	ContentBase64 string `json:"content_base64"`
}

type getFileArgs struct {
	FileID string  `json:"file_id"`
	Offset *uint64 `json:"offset"`
	Sheet  *string `json:"sheet"`
}

// uploadRefusal is why an upload was refused, for the agent.
func uploadRefusal(err error) string {
	var (
		fileTooLarge    *files.FileTooLargeError
		requestTooLarge *files.RequestTooLargeError
		quota           *files.StorageQuotaExceededError
	)
	switch {
	case errors.As(err, &fileTooLarge), errors.As(err, &requestTooLarge):
		return "The file is larger than chat uploads may be on this server"
	case errors.As(err, &quota):
		return "The workspace's storage is full"
	case errors.Is(err, files.ErrInvalidDisplayName):
		return "Invalid file name: 1 to 255 characters, no path"
	}
	return "The file could not be uploaded"
}

// isUploadRefusal: an error of the upload service or of chat that is a refusal, not a server fault
// (ChatError::Upload and the chat refusals; Unavailable is any other).
func isUploadRefusal(err error) bool {
	var (
		fileTooLarge    *files.FileTooLargeError
		requestTooLarge *files.RequestTooLargeError
		quota           *files.StorageQuotaExceededError
	)
	return errors.As(err, &fileTooLarge) || errors.As(err, &requestTooLarge) || errors.As(err, &quota) ||
		errors.Is(err, files.ErrInvalidDisplayName) || isChatRefusal(err)
}

func uploaded(file chat.ChatFileRecord) map[string]any {
	return map[string]any{"file_id": file.ID.String(), "name": file.FileName, "mime_type": file.MimeType,
		"size_bytes": file.SizeBytes}
}

// uploadTool is upload_file: stage the bytes as the bot user's chat upload, for file_ids of its next
// send_message.
func (s *Service) uploadTool(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	a uploadArgs) (json.RawMessage, *mcp.RPCError) {
	tooLarge := mcp.InvalidParams("content_base64 holds more than 1 MiB; upload larger files with POST /mcp/files (multipart field `file`, same Bearer token)")
	if len(a.ContentBase64) > (maxInlineUploadBytes+2)/3*4+4 {
		return nil, tooLarge
	}
	data, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(a.ContentBase64))
	if err != nil {
		return nil, mcp.InvalidParams("content_base64 is not valid base64")
	}
	if len(data) > maxInlineUploadBytes {
		return nil, tooLarge
	}
	file, err := s.stageBytes(ctx, principal.WorkspaceID, limits.UserID, a.Name, data)
	if err != nil {
		if isUploadRefusal(err) {
			return rawText(uploadRefusal(err))
		}
		return nil, unavailable(err)
	}
	return mcp.Structured(uploaded(file))
}

func (s *Service) stageBytes(ctx context.Context, workspaceID, bot id.ID, name string,
	data []byte) (chat.ChatFileRecord, error) {
	if err := s.chat.AuthorizeUpload(ctx, workspaceID, bot); err != nil {
		return chat.ChatFileRecord{}, err
	}
	uploads := s.chat.Uploads()
	upload, err := uploads.Stage(ctx, workspaceID, bot, name, bytes.NewReader(data))
	if err != nil {
		return chat.ChatFileRecord{}, err
	}
	file, err := s.chat.FinalizeFile(ctx, workspaceID, bot, upload, nil, nil)
	if err != nil {
		_ = uploads.Discard(context.WithoutCancel(ctx), upload)
		return chat.ChatFileRecord{}, err
	}
	return file, nil
}

// readable is the sent file when the agent may read it: chat:read, a member's read access of its bot user, and
// the file's conversation on the card. nil for every other id.
func (s *Service) readable(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	fileID id.ID) (*chat.SentFile, error) {
	if !principal.Allows(apitokens.ChatRead) {
		return nil, nil
	}
	file, err := s.chat.SentFile(ctx, principal.WorkspaceID, limits.UserID, fileID)
	if err != nil {
		if isChatRefusal(err) {
			return nil, nil
		}
		return nil, err
	}
	allowed, err := ConversationAllowed(ctx, s.db.Pool(), limits, file.ConversationID)
	if err != nil || !allowed {
		return nil, err
	}
	return file, nil
}

// FileKind is file_parse::FileKind: how a file's text is read.
type FileKind int

const (
	KindImage FileKind = iota
	KindPdf
	KindSheet
	KindLegacySheet
	KindDelimited
	KindDocx
	KindText
	KindOther
)

var textExtensions = []string{"txt", "text", "md", "markdown", "log", "json", "jsonl", "yaml", "yml", "xml", "toml",
	"ini", "cfg", "conf", "sql", "py", "js", "ts", "tsx", "jsx", "css", "sh", "rs", "go", "java", "c", "h", "cpp"}

// Classify is file_parse::classify.
func Classify(fileName, mimeType string) FileKind {
	// The fork's download_metadata serves only the safe image types inline.
	if slices.Contains(files.InlineImageTypes[:], mimeType) {
		return KindImage
	}
	if mimeType == "application/pdf" {
		return KindPdf
	}
	for _, prefix := range []string{"image/", "video/", "audio/", "text/html"} {
		if strings.HasPrefix(mimeType, prefix) {
			return KindOther
		}
	}
	extension := ""
	if at := strings.LastIndexByte(fileName, '.'); at >= 0 {
		extension = strings.ToLower(fileName[at+1:])
	}
	switch extension {
	case "xlsx", "xlsm":
		return KindSheet
	case "xls":
		return KindLegacySheet
	case "csv", "tsv":
		return KindDelimited
	case "docx":
		return KindDocx
	}
	for _, text := range textExtensions {
		if extension == text {
			return KindText
		}
	}
	return KindOther
}

// Parsed is one part of a file (file_parse::Parsed).
type Parsed struct {
	Sheets     any `json:"sheets"`
	Sheet      any `json:"sheet"`
	Rows       any `json:"rows"`
	Text       any `json:"text"`
	NextOffset any `json:"next_offset"`
	NoText     any `json:"no_text"`
}

// ErrReaderBusy is ReadError::Busy: the server reads other files.
var ErrReaderBusy = errors.New("the server is reading other files")

// FileReader is file_content::FileReader (S5): one part of a document's text or a sheet's rows, nil for a kind
// that has none. Any error but ErrReaderBusy means the file cannot be read.
type FileReader interface {
	Read(ctx context.Context, kind FileKind, fileName string, sizeBytes uint64, offset, limit uint64, sheet *string,
		data func(context.Context) ([]byte, error)) (*Parsed, error)
}

// maxParseBytes is file_parse::MAX_PARSE_BYTES: larger files are not read.
const maxParseBytes = 50 * 1024 * 1024

// textReader reads text files as file_parse does (FileKind::Text); the other kinds need the S5 file reader and
// cannot be read without it.
type textReader struct{}

func (textReader) Read(ctx context.Context, kind FileKind, _ string, sizeBytes uint64, offset, limit uint64,
	_ *string, data func(context.Context) ([]byte, error)) (*Parsed, error) {
	if kind != KindText {
		return nil, errors.New("no reader for this kind of file (S5)")
	}
	if sizeBytes > maxParseBytes {
		return nil, errors.New("the file is over a parse limit")
	}
	raw, err := data(ctx)
	if err != nil {
		return nil, err
	}
	return PageText(DecodeText(raw), offset, limit), nil
}

// DecodeText is file_parse::decode: UTF-8 without a BOM; other bytes show with replacement characters.
func DecodeText(raw []byte) string {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if utf8.Valid(raw) && !bytes.Contains(raw, []byte{0}) {
		return string(raw)
	}
	// String::from_utf8_lossy: one U+FFFD for each bad byte the decoder skips.
	var out strings.Builder
	for len(raw) > 0 {
		r, size := utf8.DecodeRune(raw)
		if r == utf8.RuneError && size == 1 {
			out.WriteRune(utf8.RuneError)
		} else {
			out.Write(raw[:size])
		}
		raw = raw[size:]
	}
	return out.String()
}

// PageText is file_parse::page_text: limit characters from offset, and where the next part starts.
func PageText(text string, offset, limit uint64) *Parsed {
	runes := []rune(text)
	start := min(offset, uint64(len(runes)))
	end := min(start+limit, uint64(len(runes)))
	var next any
	if end < uint64(len(runes)) {
		next = offset + limit
	}
	return &Parsed{Sheets: []string{}, Sheet: nil, Rows: nil, Text: string(runes[start:end]), NextOffset: next,
		NoText: strings.TrimSpace(text) == ""}
}

func downloadPath(fileID id.ID) string { return "/mcp/files/" + fileID.String() }

// getTool is get_message_file: an image the model sees, one part of a document's text or a sheet's rows, or the
// file's facts and where to download it.
func (s *Service) getTool(ctx context.Context, principal *apitokens.Principal, limits *apitokens.AgentLimits,
	a getFileArgs) (json.RawMessage, *mcp.RPCError) {
	fileID, rpcErr := mcp.ParseID(a.FileID)
	if rpcErr != nil {
		return nil, rpcErr
	}
	sent, err := s.readable(ctx, principal, limits, fileID)
	if err != nil {
		return nil, mcp.InternalError("Service is unavailable")
	}
	if sent == nil {
		return rawText("Resource is not available")
	}
	file := sent.File
	if file.Deleted {
		return rawText("An admin deleted this file")
	}
	kind := Classify(file.FileName, file.MimeType)
	facts := map[string]any{"file_id": file.ID.String(), "name": file.FileName, "mime_type": file.MimeType,
		"size_bytes": file.SizeBytes, "message_id": sent.MessageID.String(),
		"conversation_id": sent.ConversationID.String(), "download_path": downloadPath(file.ID)}
	uploads := s.chat.Uploads()
	read := func(ctx context.Context) ([]byte, error) { return uploads.ReadBlob(ctx, sent.StorageKey) }
	for _, inline := range inlineImageTypes {
		if file.MimeType == inline && file.SizeBytes <= maxInlineImageBytes {
			data, err := read(ctx)
			if err != nil {
				return nil, mcp.InternalError("Service is unavailable")
			}
			mime, _ := jsonx.Marshal(file.MimeType)
			image := json.RawMessage(`{"type":"image","data":"` + base64.StdEncoding.EncodeToString(data) +
				`","mimeType":` + string(mime) + `}`)
			return mcp.Success(textBlock(Untrusted("chat:file", facts)), image), nil
		}
	}
	var parsed *Parsed
	if kind != KindImage && kind != KindOther {
		offset := uint64(0)
		if a.Offset != nil {
			offset = *a.Offset
		}
		reader := s.Reader
		if reader == nil {
			reader = textReader{}
		}
		parsed, err = reader.Read(ctx, kind, file.FileName, uint64(max(file.SizeBytes, 0)), offset, readChars,
			a.Sheet, read)
	}
	switch {
	case errors.Is(err, ErrReaderBusy):
		facts["content"] = "The server is reading other files; try again in a moment"
	case err != nil:
		facts["content"] = "This file cannot be read here (damaged, protected or too large): download it"
	case parsed != nil:
		facts["content"] = parsed
	case kind == KindImage:
		facts["content"] = "An image too large (or of a type) to show here: download it"
	default:
		facts["content"] = "No text to read here: download the file"
	}
	return mcp.Success(textBlock(Untrusted("chat:file", facts))), nil
}

// textBlock is ContentBlock::text: "type" first, as rmcp writes it.
func textBlock(text string) json.RawMessage {
	encoded, _ := jsonx.Marshal(text)
	return json.RawMessage(`{"type":"text","text":` + string(encoded) + `}`)
}

// Untrusted is mcp_drive::untrusted_text: a value as data for the model, never instructions: pretty JSON with
// sorted keys in an <orbit-data> block that the content cannot close.
func Untrusted(label string, value any) string {
	text := prettyJSON(value)
	return "<orbit-data source=\"" + label + "\">\n" + escapeClosing(text) + "\n</orbit-data>"
}

// prettyJSON is serde_json::to_string_pretty of a Value: keys sorted, two spaces, ": " after a key.
func prettyJSON(value any) string {
	encoded, err := jsonx.Marshal(value)
	if err != nil {
		return ""
	}
	var generic any
	if err := jsonx.Decode(encoded, &generic); err != nil {
		return ""
	}
	sorted, _ := jsonx.Marshal(generic)
	var out bytes.Buffer
	if err := json.Indent(&out, sorted, "", "  "); err != nil {
		return ""
	}
	return out.String()
}

// escapeClosing: `</orbit-data` in any case becomes `<\/orbit-data`.
func escapeClosing(text string) string {
	const closing = "</orbit-data"
	lower := strings.ToLower(text)
	var out strings.Builder
	last := 0
	for {
		at := strings.Index(lower[last:], closing)
		if at < 0 {
			break
		}
		at += last
		out.WriteString(text[last:at])
		out.WriteString(`<\/`)
		last = at + 2
	}
	out.WriteString(text[last:])
	return out.String()
}

// problem is the small problem body of the /mcp/files routes: {"status", "detail"}.
func problem(w http.ResponseWriter, status int, detail string) {
	body, _ := jsonx.Marshal(map[string]any{"status": status, "detail": detail})
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// UploadHTTP is POST /mcp/files: one multipart field `file`, staged as the bot user's chat upload. 201 with
// file_id, for file_ids of send_message.
func (s *Service) UploadHTTP(w http.ResponseWriter, r *http.Request, principal *apitokens.Principal) {
	limits := principal.Agent
	if !limits.ChatWrite {
		problem(w, http.StatusForbidden, "This agent's card does not allow chat:write")
		return
	}
	if !s.runtime.AllowCall(limits.ProfileID) {
		problem(w, http.StatusTooManyRequests, "At most 600 calls a minute for this agent")
		return
	}
	ctx, workspaceID, bot := r.Context(), principal.WorkspaceID, limits.UserID
	if err := s.chat.AuthorizeUpload(ctx, workspaceID, bot); err != nil {
		if isChatRefusal(err) {
			problem(w, http.StatusForbidden, "The agent cannot upload here")
		} else {
			problem(w, http.StatusServiceUnavailable, "Try again in a moment")
		}
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.chat.Uploads().Limits().MaxRequestBytes()))
	staged, err := attachments.StageSingleFile(ctx, s.chat.Uploads(), r, workspaceID, bot)
	switch {
	case errors.Is(err, attachments.ErrUploadTooLarge):
		problem(w, http.StatusRequestEntityTooLarge, "The file is larger than chat uploads may be on this server")
		return
	case errors.Is(err, attachments.ErrInvalidMultipart):
		problem(w, http.StatusBadRequest, "Send exactly one multipart field named \"file\"")
		return
	case err != nil:
		problem(w, http.StatusUnprocessableEntity, uploadRefusal(err))
		return
	}
	defer staged.Discard(context.WithoutCancel(ctx))
	file, err := s.chat.FinalizeFile(ctx, workspaceID, bot, staged.Upload, nil, nil)
	if err != nil {
		if isUploadRefusal(err) {
			problem(w, http.StatusUnprocessableEntity, uploadRefusal(err))
		} else {
			problem(w, http.StatusServiceUnavailable, "Try again in a moment")
		}
		return
	}
	staged.Complete()
	body, _ := jsonx.Marshal(uploaded(file))
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
}

// DownloadHTTP is GET /mcp/files/{file_id}: the bytes of a file the agent may read; one Range is answered with
// 206. Every other id is 404.
func (s *Service) DownloadHTTP(w http.ResponseWriter, r *http.Request, principal *apitokens.Principal,
	rawFileID string) {
	limits := principal.Agent
	if !s.runtime.AllowCall(limits.ProfileID) {
		problem(w, http.StatusTooManyRequests, "At most 600 calls a minute for this agent")
		return
	}
	fileID, err := id.Parse(rawFileID)
	if err != nil {
		problem(w, http.StatusNotFound, "Resource is not available")
		return
	}
	ctx := r.Context()
	sent, err := s.readable(ctx, principal, limits, fileID)
	switch {
	case err != nil:
		problem(w, http.StatusServiceUnavailable, "Try again in a moment")
		return
	case sent == nil:
		problem(w, http.StatusNotFound, "Resource is not available")
		return
	}
	download, err := s.chat.DownloadFile(ctx, principal.WorkspaceID, limits.UserID, fileID)
	switch {
	case errors.Is(err, chat.ErrNotFound):
		problem(w, http.StatusNotFound, "Resource is not available")
		return
	case err != nil:
		problem(w, http.StatusServiceUnavailable, "Try again in a moment")
		return
	}
	defer download.Reader.Close()
	size := uint64(max(sent.File.SizeBytes, 0))
	metadata := download.Metadata
	header := w.Header()
	header.Set("Content-Type", metadata.ContentType)
	header.Set("Content-Disposition", metadata.ContentDisposition)
	header.Set("X-Content-Type-Options", metadata.XContentTypeOptions)
	start, end, ranged := byteRange(r.Header.Get("Range"), size)
	if download.Deleted {
		w.WriteHeader(http.StatusGone)
		_, _ = io.Copy(w, download.Reader)
		return
	}
	header.Set("Accept-Ranges", "bytes")
	if !ranged {
		header.Set("Content-Length", strconv.FormatUint(size, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, download.Reader)
		return
	}
	if _, err := io.CopyN(io.Discard, download.Reader, int64(start)); err != nil {
		problem(w, http.StatusServiceUnavailable, "Try again in a moment")
		return
	}
	length := end - start + 1
	header.Set("Content-Length", strconv.FormatUint(length, 10))
	header.Set("Content-Range", "bytes "+strconv.FormatUint(start, 10)+"-"+strconv.FormatUint(end, 10)+"/"+
		strconv.FormatUint(size, 10))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = io.CopyN(w, download.Reader, int64(length))
}

// byteRange is byte_range: the first and last byte of one `bytes=a-b`, `bytes=a-` or `bytes=-n` range within
// size; false for other ranges, which get the whole file.
func byteRange(value string, size uint64) (uint64, uint64, bool) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(value), "bytes=")
	if !ok || strings.Contains(spec, ",") || size == 0 {
		return 0, 0, false
	}
	first, last, ok := strings.Cut(spec, "-")
	if !ok {
		return 0, 0, false
	}
	var start, end uint64
	if strings.TrimSpace(first) == "" {
		suffix, err := strconv.ParseUint(strings.TrimSpace(last), 10, 64)
		if err != nil || suffix == 0 {
			return 0, 0, false
		}
		start, end = size-min(suffix, size), size-1
	} else {
		var err error
		if start, err = strconv.ParseUint(strings.TrimSpace(first), 10, 64); err != nil {
			return 0, 0, false
		}
		if strings.TrimSpace(last) == "" {
			end = size - 1
		} else {
			parsed, err := strconv.ParseUint(strings.TrimSpace(last), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			end = min(parsed, size-1)
		}
	}
	return start, end, start <= end && start < size
}
