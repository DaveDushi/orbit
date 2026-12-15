package agent

// Files on the agent's emails: mail_draft and mail_send take `attachments`, and mail_attach adds files to (or
// removes them from) a draft of the driver's. Each file is one the DRIVER may read now (the agent runs as them):
// a Drive file, a chat file, a task attachment, a doc file, or an attachment of a mail thread they read. The bytes
// are copied (never moved) into Mail's own draft files, as an upload in the composer: the same upload size limit,
// and a file that makes the email too large for its send route goes as a download link (largest first).

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/attachments"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/pagefiles"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

const (
	// maxMailFiles is the files of one call (a draft holds at most 50).
	maxMailFiles = 20
	// mailFileChars is the characters (or rows: 200) mail_read gives of an attachment at a time.
	mailFileChars = 10_000
)

// mailFileSources are the kinds of file an email can carry, with their name in the approval question.
var mailFileSources = map[string]string{"drive": "from Drive", "chat": "from chat", "task": "from a task",
	"doc": "from a doc", "mail": "from mail"}

// mailFileRef names a file of the driver's: its source and id.
type mailFileRef struct {
	Source string `json:"source"`
	ID     string `json:"id"`
}

// mailFile is a file the driver may read: what the question shows, and how to read its bytes (checked again).
type mailFile struct {
	Name   string
	Size   int64
	Source string
	open   func(context.Context) (io.ReadCloser, error)
}

// mailFileRefusal is a file the agent named that is not attached; the text says why.
type mailFileRefusal string

func (r mailFileRefusal) Error() string { return string(r) }

// mailFiles is each file of refs as the driver reads it. A file the driver cannot read is a mailFileRefusal, with
// the same text whether it does not exist or is not theirs to read.
func (s *Service) mailFiles(ctx context.Context, driver *Driver, refs []mailFileRef) ([]mailFile, error) {
	if len(refs) > maxMailFiles {
		return nil, mailFileRefusal(fmt.Sprintf("Attach at most %d files at a time.", maxMailFiles))
	}
	limit := int64(min(s.mail.Uploads().Limits().MaxFileBytes(), 1<<62))
	found := make([]mailFile, 0, len(refs))
	for _, ref := range refs {
		file, err := s.mailFile(ctx, driver, ref)
		if err != nil {
			return nil, err
		}
		if file.Size > limit {
			return nil, mailFileRefusal(fmt.Sprintf("%s is %s: the largest file Mail can attach is %s. Share it "+
				"with drive_share instead and put the link in the text.", file.Name, fileSize(file.Size),
				fileSize(limit)))
		}
		found = append(found, file)
	}
	return found, nil
}

func (s *Service) mailFile(ctx context.Context, driver *Driver, ref mailFileRef) (mailFile, error) {
	source, known := mailFileSources[ref.Source]
	if !known {
		return mailFile{}, mailFileRefusal("source must be drive, chat, task, doc or mail.")
	}
	gone := mailFileRefusal(fmt.Sprintf("The %s file %s is not available to the driver.", ref.Source, ref.ID))
	fileID, err := id.Parse(ref.ID)
	if err != nil {
		return mailFile{}, gone
	}
	workspaceID, user := driver.WorkspaceID, driver.UserID
	file := mailFile{Source: source}
	switch ref.Source {
	case "drive":
		if s.drive == nil {
			return mailFile{}, mailFileRefusal("Drive is not available on this server.")
		}
		detail, err := s.drive.Repository().Node(ctx, workspaceID, user, fileID)
		if errors.Is(err, drive.ErrNotFound) || errors.Is(err, drive.ErrForbidden) {
			return mailFile{}, gone
		}
		if err != nil {
			return mailFile{}, err
		}
		if detail.Node.Kind != drive.File || detail.Node.Size == nil {
			return mailFile{}, mailFileRefusal(detail.Node.Name + " is a folder: attach its files.")
		}
		file.Name, file.Size = detail.Node.Name, *detail.Node.Size
		file.open = func(ctx context.Context) (io.ReadCloser, error) {
			objects, err := s.drive.Repository().Objects(ctx, workspaceID, user, []id.ID{fileID})
			if err != nil {
				return nil, err
			}
			if len(objects) == 0 {
				return nil, gone
			}
			return s.driveObject(ctx, workspaceID, objects[0].R2Key, gone)
		}
	case "chat":
		store := s.chat.Store()
		found, err := store.FileSource(ctx, workspaceID, user, fileID)
		if errors.Is(err, chat.ErrNotFound) {
			return mailFile{}, gone
		}
		if err != nil {
			return mailFile{}, err
		}
		if found.Deleted || (found.Drive && (found.ObjectKey == nil || s.drive == nil)) {
			return mailFile{}, gone
		}
		file.Name, file.Size = found.FileName, found.SizeBytes
		if found.Drive {
			bucket, err := s.drive.Bucket(workspaceID)
			if err != nil {
				return mailFile{}, err
			}
			size, exists, err := bucket.Size(ctx, *found.ObjectKey)
			if err != nil {
				return mailFile{}, err
			}
			if !exists {
				return mailFile{}, gone
			}
			file.Size = int64(min(size, 1<<62))
		}
		file.open = func(ctx context.Context) (io.ReadCloser, error) {
			// Read the source again as the driver: their access may have ended since the question.
			again, err := store.FileSource(ctx, workspaceID, user, fileID)
			switch {
			case errors.Is(err, chat.ErrNotFound) || again.Deleted:
				return nil, gone
			case err != nil:
				return nil, err
			case again.Drive && again.ObjectKey != nil:
				return s.driveObject(ctx, workspaceID, *again.ObjectKey, gone)
			case again.Drive:
				return nil, gone
			}
			return s.mail.Uploads().OpenBlob(ctx, again.StorageKey)
		}
	case "task":
		var (
			taskID    id.ID
			commentID *id.ID
			deleted   *int64
		)
		err := s.db.Pool().QueryRowContext(ctx, "SELECT r.task_id, r.comment_id, r.display_name, r.byte_size, "+
			"b.deleted_at FROM attachment_references r JOIN attachment_blobs b ON b.id = r.blob_id "+
			"WHERE r.id = $1 AND r.workspace_id = $2", fileID, workspaceID).
			Scan(&taskID, &commentID, &file.Name, &file.Size, &deleted)
		if errors.Is(err, sql.ErrNoRows) {
			return mailFile{}, gone
		}
		if err != nil {
			return mailFile{}, err
		}
		store := attachments.NewStore(s.db, s.mail.Uploads())
		caller := attachments.MemberCaller(user)
		if err := store.AuthorizeTask(ctx, caller, workspaceID, taskID); err != nil {
			if errors.Is(err, attachments.ErrNotFound) || errors.Is(err, attachments.ErrForbidden) {
				return mailFile{}, gone
			}
			return mailFile{}, err
		}
		if deleted != nil {
			return mailFile{}, gone
		}
		file.open = func(ctx context.Context) (io.ReadCloser, error) {
			download, err := store.Download(ctx, caller, workspaceID, taskID, commentID, fileID)
			if errors.Is(err, files.ErrUnauthorized) {
				return nil, gone
			}
			return downloadReader(download, err, gone)
		}
	case "doc":
		var pageID id.ID
		err := s.db.Pool().QueryRowContext(ctx, "SELECT page_id, file_name FROM page_files WHERE id = $1 "+
			"AND workspace_id = $2", fileID, workspaceID).Scan(&pageID, &file.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return mailFile{}, gone
		}
		if err != nil {
			return mailFile{}, err
		}
		store := pagefiles.NewStore(s.db, s.mail.Uploads())
		download := func(ctx context.Context) (*files.BlobDownload, uint64, error) {
			download, size, err := store.DownloadSized(ctx, workspaceID, pageID, fileID, user)
			if errors.Is(err, pagefiles.ErrNotFound) {
				return nil, 0, gone
			}
			if err == nil && download.Deleted {
				download.Reader.Close()
				return nil, 0, gone
			}
			return download, size, err
		}
		// The read checks the driver's access; the bytes are read again after the question.
		opened, size, err := download(ctx)
		if err != nil {
			return mailFile{}, err
		}
		opened.Reader.Close()
		file.Size = int64(min(size, 1<<62))
		file.open = func(ctx context.Context) (io.ReadCloser, error) {
			opened, _, err := download(ctx)
			if err != nil {
				return nil, err
			}
			return opened.Reader, nil
		}
	case "mail":
		content, err := s.mail.AttachmentContent(ctx, workspaceID, user, fileID, nil)
		if err != nil {
			if _, known := mailFailure(err); known || errors.Is(err, mailstore.ErrNotFound) {
				return mailFile{}, gone
			}
			return mailFile{}, err
		}
		file.Name, file.Size = attachmentName(content.Part.Filename), int64(len(content.Bytes))
		file.open = func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(content.Bytes)), nil
		}
	}
	return file, nil
}

// driveObject is the reader of a Drive object (gone when it is missing).
func (s *Service) driveObject(ctx context.Context, workspaceID id.ID, key string, gone error) (io.ReadCloser, error) {
	bucket, err := s.drive.Bucket(workspaceID)
	if err != nil {
		return nil, err
	}
	reader, found, err := bucket.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, gone
	}
	return reader, nil
}

func downloadReader(download *files.BlobDownload, err error, gone error) (io.ReadCloser, error) {
	if err != nil {
		return nil, err
	}
	if download.Deleted {
		download.Reader.Close()
		return nil, gone
	}
	return download.Reader, nil
}

// attachmentName is a received attachment's file name ("attachment" without one).
func attachmentName(filename *string) string {
	if filename != nil {
		if name := strings.TrimSpace(path.Base(strings.ReplaceAll(*filename, "\\", "/"))); name != "" && name != "." &&
			name != "/" {
			return name
		}
	}
	return "attachment"
}

// linkPlan is which of the new files go as download links: the largest first, until the email fits its send
// route's limit (as the composer offers); none without a limit. existing are the draft's files already.
func linkPlan(draft mailstore.Draft, existing []mailstore.DraftFile, added []mailFile, limit *int64) []bool {
	links := make([]bool, len(added))
	if limit == nil || *limit <= 0 {
		return links
	}
	draft.Files = slices.Clone(existing)
	for _, file := range added {
		draft.Files = append(draft.Files, mailstore.DraftFile{Filename: file.Name, Size: file.Size})
	}
	order := make([]int, len(added))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return int(min(max(added[b].Size-added[a].Size, -1), 1)) })
	for _, i := range order {
		if mailstore.EncodedSize(&draft) <= *limit {
			break
		}
		links[i] = true
		draft.Files[len(existing)+i].AsLink = true
	}
	return links
}

// plannedFiles are the new files as the draft will hold them (for the approval question).
func plannedFiles(added []mailFile, links []bool) []mailstore.DraftFile {
	planned := make([]mailstore.DraftFile, len(added))
	for i, file := range added {
		planned[i] = mailstore.DraftFile{Filename: file.Name, Size: file.Size, AsLink: links[i]}
	}
	return planned
}

// fileList is the files as the driver reads them in a question: name, size, source, and "as a link".
func fileList(planned []mailstore.DraftFile, added []mailFile) []string {
	names := make([]string, 0, len(planned))
	for i, file := range planned {
		about := fileSize(file.Size)
		if i < len(added) {
			about += ", " + added[i].Source
		}
		name := fmt.Sprintf("%s (%s)", file.Filename, about)
		if file.AsLink {
			name += " as a link"
		}
		names = append(names, name)
	}
	return names
}

// attachMailFiles copies the files into the driver's draft, each as a new upload of the driver's. A file that
// fails stops the rest; the ones before it stay on the draft.
func (s *Service) attachMailFiles(ctx context.Context, driver *Driver, membership, draftID id.ID, added []mailFile,
	links []bool) ([]mailstore.DraftFile, error) {
	uploads := s.mail.Uploads()
	made := make([]mailstore.DraftFile, 0, len(added))
	for i, file := range added {
		reader, err := file.open(ctx)
		if err != nil {
			return made, err
		}
		staged, err := uploads.StageOriginal(ctx, driver.WorkspaceID, driver.UserID, file.Name, reader)
		reader.Close()
		if err != nil {
			return made, err
		}
		draftFile, err := s.mail.AddDraftFile(ctx, membership, driver.WorkspaceID, draftID, staged, nil)
		if err != nil {
			_ = uploads.Discard(context.WithoutCancel(ctx), staged)
			return made, err
		}
		if links[i] {
			if draftFile, err = s.mail.SetFileAsLink(ctx, membership, draftID, draftFile.ID, true); err != nil {
				return made, err
			}
		}
		made = append(made, draftFile)
	}
	return made, nil
}

// attachFailure is the text of a failed attach; ok false for an unexpected error.
func attachFailure(err error) (string, bool) {
	var refusal mailFileRefusal
	var tooLarge *files.FileTooLargeError
	var quota *files.StorageQuotaExceededError
	switch {
	case errors.As(err, &refusal):
		return string(refusal), true
	case errors.As(err, &tooLarge):
		return "A file is larger than Mail can attach: share it with drive_share and put the link in the text.", true
	case errors.As(err, &quota):
		return "The workspace's storage is full: no file was copied.", true
	case errors.Is(err, files.ErrInvalidDisplayName):
		return "A file's name cannot be used for an attachment.", true
	}
	return mailFailure(err)
}

// draftFileViews are a draft's files as the agent reads them.
func draftFileViews(list []mailstore.DraftFile) []map[string]any {
	views := make([]map[string]any, 0, len(list))
	for _, file := range list {
		views = append(views, map[string]any{"file_id": file.ID, "name": file.Filename, "size": file.Size,
			"as_link": file.AsLink})
	}
	return views
}

// mailAttach adds files to a draft of the driver's, or removes them, after the driver's yes (the drafts rule).
func (s *Service) mailAttach(c *httpx.Ctx, driver *Driver, body *driveCallBody, arguments map[string]any) error {
	ctx := c.Context()
	var args struct {
		DraftID     string        `json:"draft_id"`
		Attachments []mailFileRef `json:"attachments"`
		Remove      []string      `json:"remove"`
	}
	if !strictObject(arguments, &args) || (len(args.Attachments) == 0 && len(args.Remove) == 0) {
		return refusedJSON(c, "Give draft_id, and attachments to add or remove (file_ids of the draft's files).")
	}
	failed := func(err error) error {
		if text, ok := attachFailure(err); ok {
			return driveAnswer(c, "", nil, text)
		}
		return unavailable(err)
	}
	membership, err := s.mail.MailMembership(ctx, driver.WorkspaceID, driver.UserID)
	if err != nil {
		return failed(err)
	}
	draftID, err := id.Parse(args.DraftID)
	if err != nil {
		return driveAnswer(c, "", nil, "The draft is not one of the driver's drafts.")
	}
	draft, err := s.mail.GetDraft(ctx, membership, draftID)
	if errors.Is(err, mailstore.ErrNotFound) {
		return driveAnswer(c, "", nil, "The draft is not one of the driver's drafts.")
	}
	if err != nil {
		return failed(err)
	}
	removed := make([]id.ID, 0, len(args.Remove))
	var removedNames []string
	for _, raw := range args.Remove {
		i := slices.IndexFunc(draft.Files, func(f mailstore.DraftFile) bool { return f.ID.String() == raw })
		if i < 0 {
			return refusedJSON(c, "The draft has no file "+raw+": give the file_id of one of its files.")
		}
		removed = append(removed, draft.Files[i].ID)
		removedNames = append(removedNames, draft.Files[i].Filename)
	}
	added, err := s.mailFiles(ctx, driver, args.Attachments)
	if err != nil {
		return failed(err)
	}
	kept := slices.DeleteFunc(slices.Clone(draft.Files), func(f mailstore.DraftFile) bool {
		return slices.Contains(removed, f.ID)
	})
	addresses, err := s.mail.FromAddresses(ctx, membership, driver.WorkspaceID, nil)
	if err != nil {
		return unavailable(err)
	}
	var limit *int64
	if i := slices.IndexFunc(addresses, func(a mailstore.FromAddress) bool { return a.AddressID == draft.FromAddressID }); i >= 0 {
		limit = addresses[i].MaxMessageBytes
	}
	links := linkPlan(draft, kept, added, limit)

	action := "Mail: change the files of the draft \"" + draft.Subject + "\" (not sent)"
	if len(added) > 0 {
		action += "; attach " + strings.Join(fileList(plannedFiles(added, links), added), ", ")
	}
	if len(removedNames) > 0 {
		action += "; remove " + strings.Join(removedNames, ", ")
	}
	policy := OrbitPolicy(driver.WorkspaceID, "mail_draft", "Mail: save drafts", "")
	approval, refused, err := s.ApproveInJob(ctx, body.Job, ApprovesMail(driver.WorkspaceID.String()), driver.UserID,
		body.ConversationID, body.RootMessageID, JobCall{Tool: "mail_attach"}, Hash(Canonical(arguments)+"\n"+action),
		policy)
	if err != nil {
		return unavailable(err)
	}
	if refused != "" {
		return refusedJSON(c, refused)
	}
	if !approval.Granted {
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": action, "expires_at": approval.ExpiresAt}))
	}
	for _, fileID := range removed {
		if err := s.mail.RemoveDraftFile(ctx, membership, draftID, fileID); err != nil &&
			!errors.Is(err, mailstore.ErrNotFound) {
			return failed(err)
		}
	}
	if _, err := s.attachMailFiles(ctx, driver, membership, draftID, added, links); err != nil {
		return failed(err)
	}
	if draft, err = s.mail.GetDraft(ctx, membership, draftID); err != nil {
		return failed(err)
	}
	return driveAnswer(c, "mail:draft", map[string]any{"draft_id": draft.ID, "subject": draft.Subject,
		"files": draftFileViews(draft.Files), "note": "The draft's files are changed. It is not sent."}, "")
}

// mailAttachmentText is one part of a received attachment's text (mail_read with attachment_id), as drive_read
// gives a file's: PDF, Word, spreadsheets and text.
func (s *Service) mailAttachmentText(c *httpx.Ctx, driver *Driver, attachmentID string, offset uint64) error {
	ctx := c.Context()
	gone := "The attachment is not available to the driver."
	fileID, err := id.Parse(attachmentID)
	if err != nil {
		return driveAnswer(c, "", nil, gone)
	}
	content, err := s.mail.AttachmentContent(ctx, driver.WorkspaceID, driver.UserID, fileID, nil)
	if err != nil {
		if _, known := mailFailure(err); known || errors.Is(err, mailstore.ErrNotFound) {
			return driveAnswer(c, "", nil, gone)
		}
		return unavailable(err)
	}
	name := attachmentName(content.Part.Filename)
	mediaType := content.Part.SniffedType
	if byName := mime.TypeByExtension(path.Ext(name)); byName != "" && mediaType == "application/octet-stream" {
		mediaType, _, _ = strings.Cut(byName, ";")
	}
	kind := fileparse.Classify(name, mediaType)
	about := map[string]any{"attachment_id": fileID, "name": name, "size": len(content.Bytes), "kind": kind}
	count := uint64(mailFileChars)
	if kind == fileparse.Sheet || kind == fileparse.LegacySheet || kind == fileparse.Delimited {
		count = 200
	}
	parsed, err := fileparse.Shared().Read(ctx, kind, name, uint64(len(content.Bytes)),
		fileparse.TextQuery(offset, count, nil), func(context.Context) ([]byte, error) { return content.Bytes, nil })
	switch {
	case err == nil && parsed != nil:
		about["rows"], about["text"], about["next_offset"], about["no_text"] = parsed.Rows, parsed.Text,
			parsed.NextOffset, parsed.NoText
		about["note"] = mailUntrusted
		return driveAnswer(c, "mail:attachment", about, "")
	case err == nil:
		return driveAnswer(c, "", nil, "This attachment has no text to read (an image or another binary file). "+
			"It can still be attached to an email.")
	case errors.Is(err, fileparse.ErrBusy):
		return driveAnswer(c, "", nil, "The server is reading other files; try again in a moment.")
	}
	return driveAnswer(c, "", nil, "This attachment cannot be read (damaged, protected, too large or too complex).")
}
