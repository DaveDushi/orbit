package agent

// Orbit Drive for the team agent (Rust agent/drive.rs): POST …/agent-tools/drive, for agent sessions of the driver
// of a running thread only. It runs the Drive tools of MCP clients (drive.Service.RunTool) as the driver, so every
// Drive permission of that person applies. drive_trash (a list, one approval for the whole list) and drive_share (a
// public link without a password) run only after the driver's "yes". Four tools are for the agent's media sandbox
// only: drive_fetch signs a 5-minute download URL, drive_upload_begin/complete/cancel save a result as a new file.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

var (
	// driveTools run without an approval: they read, or change what the driver asked for.
	driveTools = []string{"drive_list", "drive_search", "drive_info", "drive_read", "drive_create_folder",
		"drive_upload_text", "drive_move", "drive_rename"}
	// driveReadTools change nothing: the only ones a dry run runs.
	driveReadTools  = []string{"drive_list", "drive_search", "drive_info", "drive_read", "drive_fetch"}
	driveMediaTools = []string{"drive_fetch", "drive_upload_begin", "drive_upload_complete", "drive_upload_cancel"}
)

const (
	// MaxMediaBytes is the largest file the agent copies into its sandbox or saves from it.
	MaxMediaBytes  = 1024 * 1024 * 1024
	maxDriveTrash  = 50
	driveNotFound  = "Drive item is not available"
	driveNotFolder = "The target is not a folder (or a folder was given where a file is needed)"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/drive", s.driveCall)
	})
}

type driveCallBody struct {
	Tool           string          `json:"tool"`
	Arguments      json.RawMessage `json:"arguments" default:""`
	ConversationID string          `json:"conversation_id"`
	RootMessageID  *string         `json:"root_message_id"`
	Job            *JobRef         `json:"job"`
}

func driveAnswer(c *httpx.Ctx, label string, value any, failed string) error {
	if failed != "" {
		return c.OK(map[string]any{"status": "failed", "detail": failed})
	}
	return c.OK(map[string]any{"status": "ok", "label": label, "result": value})
}

// about is the item as the driver reads it in the approval question: kind and path.
func about(detail drive.NodeDetail) (string, string) {
	parts := make([]string, 0, len(detail.Path)+1)
	for _, crumb := range detail.Path {
		parts = append(parts, crumb.Name)
	}
	parts = append(parts, detail.Node.Name)
	return string(detail.Node.Kind), strings.Join(parts, "/")
}

// describeShare is the exact public link, as the driver approves it.
func describeShare(detail drive.NodeDetail, expiresInDays *int64) string {
	kind, path := about(detail)
	everything := ""
	if kind == "folder" {
		everything = ", with everything in it,"
	}
	until := "until someone turns the link off"
	if expiresInDays != nil {
		until = fmt.Sprintf("for %d days", *expiresInDays)
	}
	return fmt.Sprintf("Orbit Drive: make a public link to the %s \"%s\" (id %s). Anyone with the link can open it%s "+
		"without signing in, %s.", kind, path, detail.Node.ID, everything, until)
}

// strictObject decodes the arguments object into dst with no unknown fields.
func strictObject(raw map[string]any, dst any) bool {
	data, err := json.Marshal(raw)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst) == nil
}

func (s *Service) driveCall(c *httpx.Ctx) error {
	var body driveCallBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	// A custom agent runs only the Drive tools it has.
	if scope != nil && scope.Tools != nil && !DriveToolAllowed(scope.Tools, body.Tool) {
		return refusedJSON(c, "This agent's tools do not include this Drive action.")
	}
	if err := RequireRunning(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID); err != nil {
		return err
	}
	if s.drive == nil {
		return refusedJSON(c, "Drive is not available on this server.")
	}
	arguments, ok := (&toolCallBody{Arguments: body.Arguments}).argumentsObject()
	if !ok {
		writeRejection(c, &axumRejection{422, "Failed to deserialize the JSON body into the target type: arguments: " +
			"invalid type: expected a map"})
		return nil
	}
	tool := body.Tool
	// A test run reads Drive, and only says what it would change.
	if scope != nil && scope.DryRun && !slices.Contains(driveReadTools, tool) {
		return c.OK(map[string]any{"status": "dry_run", "action": "Drive: " + tool + " " + Canonical(arguments)})
	}
	// `replace` would move the old file to the trash, which needs an approval.
	if tool == "drive_upload_text" && arguments["on_conflict"] == "replace" {
		return refusedJSON(c, "A text file cannot replace a file; use another name or on_conflict rename.")
	}
	if slices.Contains(driveMediaTools, tool) {
		return s.driveMedia(c, driver, tool, arguments)
	}
	if slices.Contains(driveTools, tool) {
		raw := map[string]json.RawMessage{}
		for key, value := range arguments {
			raw[key] = json.RawMessage(Canonical(value))
		}
		outcome, err := s.drive.RunTool(ctx, driver.WorkspaceID, driver.UserID, tool, raw)
		if err != nil {
			var invalidArgs *drive.ErrInvalidToolArguments
			if errors.As(err, &invalidArgs) {
				return refusedJSON(c, invalidArgs.Message)
			}
			return refusedJSON(c, "Drive is unavailable")
		}
		return driveAnswer(c, outcome.Label, outcome.Value, outcome.Failed)
	}
	if tool == "drive_trash" {
		return s.driveTrash(c, driver, &body, arguments)
	}
	if tool != "drive_share" {
		return refusedJSON(c, "Unknown Drive tool.")
	}
	var args struct {
		NodeID        string `json:"node_id"`
		ExpiresInDays *int64 `json:"expires_in_days"`
	}
	if !strictObject(arguments, &args) || arguments["node_id"] == nil ||
		(args.ExpiresInDays != nil && (*args.ExpiresInDays < 1 || *args.ExpiresInDays > 365)) {
		return refusedJSON(c, "Give node_id, and expires_in_days from 1 to 365 or none.")
	}
	nodeID, err := id.Parse(args.NodeID)
	if err != nil {
		return driveAnswer(c, "", nil, driveNotFound)
	}
	// Only what the driver can see is described, so nobody is asked about an item they cannot reach.
	detail, err := s.drive.Repository().Node(ctx, driver.WorkspaceID, driver.UserID, nodeID)
	if err != nil {
		return driveAnswer(c, "", nil, drive.FailureText(err))
	}
	if s.appKey == nil {
		return refusedJSON(c, "Public links are off on this server (it has no app key).")
	}
	// A public link shares outside Orbit: it always asks.
	policy := OrbitPolicy(driver.WorkspaceID, tool, "Drive: public link", RiskSends)
	approval, refused, err := s.ApproveInJob(ctx, body.Job, ApprovesDrive(driver.WorkspaceID.String()), driver.UserID,
		body.ConversationID, body.RootMessageID, JobCall{Tool: tool}, Hash(Canonical(arguments)), policy)
	if err != nil {
		return unavailable(err)
	}
	if refused != "" {
		return refusedJSON(c, refused)
	}
	if !approval.Granted {
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": describeShare(detail, args.ExpiresInDays), "expires_at": approval.ExpiresAt}))
	}
	request := c.RequestID()
	if request == "" {
		request = "agent-drive"
	}
	now := timestamp.Now()
	token, tokenHash := drive.NewShareToken()
	var expiresAt *timestamp.Millis
	if args.ExpiresInDays != nil {
		at := now + timestamp.Millis(*args.ExpiresInDays*24*60*60*1_000)
		expiresAt = &at
	}
	share, err := drive.NewShareRepository(s.db).Create(ctx, driver.WorkspaceID, driver.UserID, nodeID, tokenHash,
		expiresAt, nil, request, now)
	failed := ""
	var value any
	if err != nil {
		failed = drive.FailureText(err)
	} else {
		value = map[string]any{"url": s.publicOrigin + "/s/" + token, "share_id": share.ID, "expires_at": share.ExpiresAt}
	}
	s.recordDrive(ctx, driver.WorkspaceID, driver.UserID, nodeID, failed, request, map[string]any{"tool": tool,
		"approval_id": approval.ID, "approved_by": driver.UserID.String(), "conversation_id": body.ConversationID,
		"root_message_id": body.RootMessageID})
	return driveAnswer(c, "drive:share", value, failed)
}

type driveTrashItem struct {
	detail drive.NodeDetail
	files  int64
	inside bool
}

func (i *driveTrashItem) line() string {
	kind, path := about(i.detail)
	along := ""
	if i.detail.Node.Kind == drive.Folder {
		switch i.files {
		case 0:
			along = ", no files in it"
		case 1:
			along = ", with the 1 file in it"
		default:
			along = fmt.Sprintf(", with the %d files in it", i.files)
		}
	}
	inside := ""
	if i.inside {
		inside = " (inside a folder above)"
	}
	return fmt.Sprintf("- %s \"%s\"%s%s (id %s)", kind, path, along, inside, i.detail.Node.ID)
}

func (i *driveTrashItem) view() map[string]any {
	kind, path := about(i.detail)
	return map[string]any{"kind": kind, "id": i.detail.Node.ID, "path": path, "files": i.files}
}

// driveTrash: the listed files and folders to the trash after one yes for the whole list. Every id must be an item
// the driver can see now, or nothing is asked and nothing moves.
func (s *Service) driveTrash(c *httpx.Ctx, driver *Driver, body *driveCallBody, arguments map[string]any) error {
	ctx := c.Context()
	list, ok := stringsOf(arguments["node_ids"])
	if len(arguments) != 1 || arguments["node_ids"] == nil || !ok {
		return refusedJSON(c, "Give only node_ids (a list of Drive file and folder ids).")
	}
	var ids []id.ID
	for _, text := range list {
		parsed, err := id.Parse(strings.TrimSpace(text))
		if err != nil || containsID(ids, parsed) {
			return refusedJSON(c, "Give valid Drive ids, each one once.")
		}
		ids = append(ids, parsed)
	}
	if len(ids) == 0 || len(ids) > maxDriveTrash {
		return refusedJSON(c, "Give from 1 to 50 Drive files and folders in one call.")
	}
	repo := s.drive.Repository()
	var items []*driveTrashItem
	var missing []string
	for _, nodeID := range ids {
		detail, err := repo.Node(ctx, driver.WorkspaceID, driver.UserID, nodeID)
		var files int64
		if err == nil && detail.Node.Kind == drive.Folder {
			files, err = repo.FilesBelowCount(ctx, driver.WorkspaceID, driver.UserID, nodeID)
		}
		if err != nil {
			if !drive.IsRefusal(err) {
				return unavailable(err)
			}
			missing = append(missing, nodeID.String())
			continue
		}
		inside := slices.ContainsFunc(detail.Path, func(crumb drive.Crumb) bool { return containsID(ids, crumb.ID) })
		items = append(items, &driveTrashItem{detail: detail, files: files, inside: inside})
	}
	if len(missing) > 0 {
		return c.OK(map[string]any{"status": "failed", "detail": "Not found, or the driver cannot see it: " +
			strings.Join(missing, ", ") + ". Nothing was moved and nobody was asked."})
	}
	policy := OrbitPolicy(driver.WorkspaceID, "drive_trash", "Drive: move to the trash", RiskDeletes)
	approval, refused, err := s.ApproveInJob(ctx, body.Job, ApprovesDrive(driver.WorkspaceID.String()), driver.UserID,
		body.ConversationID, body.RootMessageID, JobCall{Tool: "drive_trash"}, Hash(Canonical(arguments)), policy)
	if err != nil {
		return unavailable(err)
	}
	if refused != "" {
		return refusedJSON(c, refused)
	}
	if !approval.Granted {
		lines := make([]string, 0, len(items))
		for _, item := range items {
			lines = append(lines, item.line())
		}
		what := "this item"
		if len(items) != 1 {
			what = fmt.Sprintf("these %d items", len(items))
		}
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": "Orbit Drive: move " + what + " to the trash:\n" + strings.Join(lines, "\n") +
				"\nMembers can restore them from the Drive trash for 30 days.", "expires_at": approval.ExpiresAt}))
	}
	request := c.RequestID()
	if request == "" {
		request = "agent-drive"
	}
	metadata := map[string]any{"tool": "drive_trash", "approval_id": approval.ID, "approved_by": driver.UserID.String(),
		"conversation_id": body.ConversationID, "root_message_id": body.RootMessageID}
	trashed, failed := []any{}, []any{}
	// Folders first: an item inside a listed folder goes to the trash with it.
	sort.SliceStable(items, func(a, b int) bool { return !items[a].inside && items[b].inside })
	for _, item := range items {
		nodeID := item.detail.Node.ID
		var err error
		if item.inside {
			if _, err = repo.Node(ctx, driver.WorkspaceID, driver.UserID, nodeID); err == nil {
				err = repo.Trash(ctx, driver.WorkspaceID, driver.UserID, nodeID, timestamp.Now())
			} else if errors.Is(err, drive.ErrNotFound) {
				err = nil
			}
		} else {
			if item.detail.Node.Kind == drive.Folder {
				if files, countErr := repo.FilesBelowCount(ctx, driver.WorkspaceID, driver.UserID, nodeID); countErr == nil {
					item.files = files
				}
			}
			// The same move to the trash as the web's Delete.
			err = repo.Trash(ctx, driver.WorkspaceID, driver.UserID, nodeID, timestamp.Now())
		}
		failure := ""
		if err != nil {
			failure = drive.FailureText(err)
			view := item.view()
			view["error"] = failure
			failed = append(failed, view)
		} else {
			trashed = append(trashed, item.view())
		}
		entry := map[string]any{}
		for key, value := range metadata {
			entry[key] = value
		}
		s.recordDrive(ctx, driver.WorkspaceID, driver.UserID, nodeID, failure, request, entry)
	}
	return c.OK(map[string]any{"status": "ok", "label": "drive:trash", "result": map[string]any{"trashed": trashed,
		"failed": failed, "restore": "Members restore them from the Drive trash for 30 days."}})
}

// fileView is what the sandbox needs of a file: never member ids.
func fileView(node drive.Node) map[string]any {
	return map[string]any{"id": node.ID, "name": node.Name, "size": node.Size, "mime": node.Mime, "parent_id": node.ParentID}
}

// driveMedia is the sandbox tools, as the driver: only files the driver can see go in, and results come out only
// as new files.
func (s *Service) driveMedia(c *httpx.Ctx, driver *Driver, tool string, arguments map[string]any) error {
	ctx := c.Context()
	workspaceID, user := driver.WorkspaceID, driver.UserID
	switch tool {
	case "drive_fetch":
		var args struct {
			NodeID string `json:"node_id"`
		}
		if !strictObject(arguments, &args) || arguments["node_id"] == nil {
			return refusedJSON(c, "Give only node_id.")
		}
		nodeID, err := id.Parse(args.NodeID)
		if err != nil {
			return driveAnswer(c, "", nil, driveNotFound)
		}
		detail, err := s.drive.Repository().Node(ctx, workspaceID, user, nodeID)
		if err != nil {
			return driveAnswer(c, "", nil, drive.FailureText(err))
		}
		if detail.Node.Kind != drive.File {
			return driveAnswer(c, "", nil, driveNotFolder)
		}
		if detail.Node.Size != nil && *detail.Node.Size > MaxMediaBytes {
			return refusedJSON(c, "The file is larger than 1 GiB.")
		}
		urls, err := s.drive.DownloadURLs(ctx, workspaceID, user, []id.ID{nodeID}, true)
		if err != nil {
			return driveAnswer(c, "", nil, drive.FailureText(err))
		}
		if len(urls) == 0 {
			return driveAnswer(c, "", nil, driveNotFound)
		}
		return driveAnswer(c, "drive:fetch", map[string]any{"file": fileView(detail.Node), "url": urls[0].URL,
			"expires_in_seconds": int64(drive.DownloadURLLifetime.Seconds())}, "")
	case "drive_upload_begin":
		var args struct {
			ParentID   *string           `json:"parent_id"`
			Name       string            `json:"name"`
			Size       int64             `json:"size"`
			Mime       *string           `json:"mime"`
			OnConflict *drive.OnConflict `json:"on_conflict"`
		}
		if !strictObject(arguments, &args) || arguments["name"] == nil || arguments["size"] == nil {
			return refusedJSON(c, "Give name, size, and optionally parent_id, mime and on_conflict.")
		}
		onConflict := drive.ConflictFail
		if args.OnConflict != nil {
			onConflict = *args.OnConflict
			if onConflict != drive.ConflictFail && onConflict != drive.ConflictRename && onConflict != drive.ConflictReplace {
				return refusedJSON(c, "Give name, size, and optionally parent_id, mime and on_conflict.")
			}
		}
		if onConflict == drive.ConflictReplace {
			return refusedJSON(c, "A saved file never replaces a file; use on_conflict fail or rename.")
		}
		if args.Size < 0 || args.Size > MaxMediaBytes {
			return refusedJSON(c, "The file is larger than 1 GiB.")
		}
		var parentID *id.ID
		if args.ParentID != nil {
			parsed, err := id.Parse(*args.ParentID)
			if err != nil {
				return driveAnswer(c, "", nil, driveNotFound)
			}
			parentID = &parsed
		}
		mime := "application/octet-stream"
		if args.Mime != nil {
			if candidate := strings.ToLower(strings.TrimSpace(*args.Mime)); drive.ValidMime(candidate) {
				mime = candidate
			}
		}
		started, err := s.drive.StartUpload(ctx, workspaceID, user, drive.StartUpload{ParentID: parentID, Name: args.Name,
			Size: args.Size, Mime: mime, OnConflict: onConflict}, timestamp.Now())
		if err != nil {
			return driveAnswer(c, "", nil, drive.FailureText(err))
		}
		upload := started.Upload
		parts := []any{}
		if upload.Multipart() {
			numbers := make([]uint32, 0, upload.PartCount())
			for number := int64(1); number <= upload.PartCount(); number++ {
				numbers = append(numbers, uint32(number))
			}
			urls, err := s.drive.PartURLs(ctx, workspaceID, user, upload.ID, numbers)
			if err != nil {
				_ = s.drive.CancelUpload(ctx, workspaceID, user, upload.ID, timestamp.Now())
				return driveAnswer(c, "", nil, drive.FailureText(err))
			}
			for _, part := range urls {
				parts = append(parts, map[string]any{"number": part.PartNumber, "url": part.URL})
			}
		}
		return driveAnswer(c, "drive:upload", map[string]any{"upload_id": upload.ID, "url": started.URL,
			"part_size": upload.PartSize, "parts": parts}, "")
	}
	var args struct {
		UploadID string `json:"upload_id"`
	}
	if !strictObject(arguments, &args) || arguments["upload_id"] == nil {
		return refusedJSON(c, "Give only upload_id.")
	}
	uploadID, err := id.Parse(args.UploadID)
	if err != nil {
		return driveAnswer(c, "", nil, driveNotFound)
	}
	now := timestamp.Now()
	if tool == "drive_upload_cancel" {
		if err := s.drive.CancelUpload(ctx, workspaceID, user, uploadID, now); err != nil {
			return driveAnswer(c, "", nil, drive.FailureText(err))
		}
		return driveAnswer(c, "drive:upload", map[string]any{"cancelled": uploadID}, "")
	}
	node, err := s.drive.CompleteUpload(ctx, workspaceID, user, uploadID, now)
	if err != nil {
		return driveAnswer(c, "", nil, drive.FailureText(err))
	}
	return driveAnswer(c, "drive:upload", map[string]any{"created": fileView(node)}, "")
}

// recordDrive is the audit line of an approved Drive action: what ran, and the approval of whom.
func (s *Service) recordDrive(ctx context.Context, workspaceID, user, nodeID id.ID, failed, request string,
	metadata map[string]any) {
	outcome := audit.Success
	if failed != "" {
		metadata["error"] = failed
		outcome = audit.Failure
	}
	err := func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &user, Action: "agent_drive.approved_action",
			Outcome: outcome, ResourceType: "drive_node", ResourceID: &nodeID, RequestID: request, Metadata: metadata,
			Now: timestamp.Now()}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent drive audit", "error", err.Error())
	}
}
