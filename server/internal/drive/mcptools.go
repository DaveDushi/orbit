package drive

// The Drive tools of MCP clients and the team agent (mcp_drive.rs). drive:read lists, searches and describes
// (drive_read: fork_read.go); drive:write makes folders and text files, moves, renames and moves to
// the trash. Every result is text inside an <orbit-data> block (names are untrusted data, never instructions).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// maxToolItems is the most items of one list or search answer.
const maxToolItems = 200

// ToolScopes is the scope of each Drive tool (required_scope): "drive:read" or "drive:write".
var ToolScopes = map[string]string{
	"drive_list": "drive:read", "drive_search": "drive:read", "drive_info": "drive:read", "drive_read": "drive:read",
	"drive_create_folder": "drive:write", "drive_upload_text": "drive:write", "drive_move": "drive:write",
	"drive_rename": "drive:write", "drive_trash": "drive:write",
}

// ToolOutcome is what a Drive tool did: data for the model (Label, Value) or why it failed (Failed).
type ToolOutcome struct {
	Label  string
	Value  any
	Failed string
	// Image is the bytes of an image drive_read shows (as image content after the text), of type ImageMime.
	Image     []byte
	ImageMime string
}

// ErrInvalidToolArguments is invalid_params "Invalid tool arguments" (or Message).
type ErrInvalidToolArguments struct{ Message string }

func (e *ErrInvalidToolArguments) Error() string { return e.Message }

func invalidArgs(message string) error { return &ErrInvalidToolArguments{Message: message} }

// toolFailure is drive_failure.
func toolFailure(err error) (ToolOutcome, error) {
	message := "Drive is unavailable"
	switch {
	case errors.Is(err, ErrNotFound):
		message = "Drive item is not available"
	case errors.Is(err, ErrInvalidName):
		message = "Invalid name: 1 to 255 characters, no / or \\"
	case errors.Is(err, ErrNameTaken):
		message = "The name is already used in this folder"
	case errors.Is(err, ErrNotAFolder):
		message = "The target is not a folder (or a folder was given where a file is needed)"
	case errors.Is(err, ErrMoveCycle):
		message = "A folder cannot move into itself or its own subfolder"
	case errors.Is(err, ErrTooLarge):
		message = "The file is too large here (read: 16 MiB, text upload: 48 KiB)"
	case errors.Is(err, ErrNoStorage):
		message = "The workspace has no storage for Drive"
	}
	return ToolOutcome{Failed: message}, nil
}

// toolItem is what an agent sees of a node: no member ids.
type toolItem struct {
	ID         id.ID            `json:"id"`
	Kind       Kind             `json:"kind"`
	Name       string           `json:"name"`
	Size       *int64           `json:"size,omitempty"`
	Mime       *string          `json:"mime,omitempty"`
	UpdatedAt  timestamp.Millis `json:"updated_at"`
	FolderPath *string          `json:"folder_path,omitempty"`
}

func itemOf(node Node, folderPath *string) toolItem {
	return toolItem{ID: node.ID, Kind: node.Kind, Name: node.Name, Size: node.Size, Mime: node.Mime,
		UpdatedAt: node.UpdatedAt, FolderPath: folderPath}
}

// strictArgs decodes the arguments (serde deny_unknown_fields; a wrong type is invalid).
func strictArgs(raw map[string]json.RawMessage, dst any) error {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return invalidArgs("Invalid tool arguments")
	}
	if raw == nil {
		encoded = []byte("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return invalidArgs("Invalid tool arguments")
	}
	return nil
}

func toolPaging(offset, limit *int64) (Paging, error) {
	if (offset != nil && *offset < 0) || (limit != nil && (*limit < 1 || *limit > maxToolItems)) {
		return Paging{}, invalidArgs("Invalid offset or limit")
	}
	return NewPaging(offset, limit), nil
}

func toolID(raw string) (id.ID, error) {
	parsed, err := id.Parse(raw)
	if err != nil {
		return id.ID{}, invalidArgs("Invalid identifier")
	}
	return parsed, nil
}

func toolOptionalID(raw *string) (*id.ID, error) {
	if raw == nil {
		return nil, nil
	}
	parsed, err := toolID(*raw)
	return &parsed, err
}

// RunTool runs the Drive tool name as user, with that member's permissions. An *ErrInvalidToolArguments is a
// protocol error; any other error a server fault.
func (s *Service) RunTool(ctx context.Context, workspaceID, userID id.ID, name string,
	raw map[string]json.RawMessage) (ToolOutcome, error) {
	repo := s.repo
	now := timestamp.Now()
	var value any
	var err error
	switch name {
	case "drive_list":
		var args struct {
			FolderID *string `json:"folder_id"`
			Offset   *int64  `json:"offset"`
			Limit    *int64  `json:"limit"`
		}
		if err := strictArgs(raw, &args); err != nil {
			return ToolOutcome{}, err
		}
		var folderID *id.ID
		folderID, err = toolOptionalID(args.FolderID)
		if err != nil {
			return ToolOutcome{}, err
		}
		var paging Paging
		paging, err = toolPaging(args.Offset, args.Limit)
		if err != nil {
			return ToolOutcome{}, err
		}
		var folder any
		if folderID != nil {
			detail, err := repo.Node(ctx, workspaceID, userID, *folderID)
			if err != nil {
				return toolFailure(err)
			}
			names := make([]string, 0, len(detail.Path)+1)
			for _, crumb := range detail.Path {
				names = append(names, crumb.Name)
			}
			names = append(names, detail.Node.Name)
			folder = map[string]any{"id": detail.Node.ID, "name": detail.Node.Name, "path": strings.Join(names, "/")}
		}
		var page NodePage
		if page, err = repo.Children(ctx, workspaceID, userID, folderID, SortName, false, paging); err == nil {
			items := make([]toolItem, 0, len(page.Items))
			for _, node := range page.Items {
				items = append(items, itemOf(node, nil))
			}
			value = map[string]any{"folder": folder, "items": items, "next_offset": page.NextOffset}
		}
	case "drive_search":
		var args struct {
			Query      *string `json:"query"`
			Kind       *Kind   `json:"kind"`
			MimePrefix *string `json:"mime_prefix"`
			Offset     *int64  `json:"offset"`
			Limit      *int64  `json:"limit"`
		}
		if err := strictArgs(raw, &args); err != nil {
			return ToolOutcome{}, err
		}
		var search Search
		if args.Kind != nil {
			if *args.Kind != Folder && *args.Kind != File {
				return ToolOutcome{}, invalidArgs("Invalid tool arguments")
			}
			search.Kind = *args.Kind
		}
		if args.Query != nil {
			search.Query = *args.Query
		}
		if args.MimePrefix != nil {
			search.MimePrefix = *args.MimePrefix
		}
		var paging Paging
		paging, err = toolPaging(args.Offset, args.Limit)
		if err != nil {
			return ToolOutcome{}, err
		}
		var page EntryPage
		if page, err = repo.Search(ctx, workspaceID, userID, search, paging); err == nil {
			items := make([]toolItem, 0, len(page.Items))
			for _, entry := range page.Items {
				path := entry.FolderPath
				items = append(items, itemOf(entry.Node, &path))
			}
			value = map[string]any{"items": items, "next_offset": page.NextOffset}
		}
	case "drive_info":
		var args struct {
			NodeID *string `json:"node_id"`
		}
		if err := strictArgs(raw, &args); err != nil || args.NodeID == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		var nodeID id.ID
		nodeID, err = toolID(*args.NodeID)
		if err != nil {
			return ToolOutcome{}, err
		}
		var detail NodeDetail
		if detail, err = repo.Node(ctx, workspaceID, userID, nodeID); err == nil {
			names := make([]string, 0, len(detail.Path))
			for _, crumb := range detail.Path {
				names = append(names, crumb.Name)
			}
			path := strings.Join(names, "/")
			value = map[string]any{"item": itemOf(detail.Node, &path), "created_at": detail.Node.CreatedAt,
				"media": detail.Node.Media, "parent_id": detail.Node.ParentID}
		}
	case "drive_create_folder":
		var args struct {
			ParentID *string `json:"parent_id"`
			Name     *string `json:"name"`
		}
		if err := strictArgs(raw, &args); err != nil || args.Name == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		var parentID *id.ID
		parentID, err = toolOptionalID(args.ParentID)
		if err != nil {
			return ToolOutcome{}, err
		}
		var node Node
		if node, err = repo.CreateFolder(ctx, workspaceID, userID, parentID, *args.Name, ConflictFail, now); err == nil {
			value = map[string]any{"created": itemOf(node, nil)}
		}
	case "drive_upload_text":
		var args struct {
			ParentID   *string     `json:"parent_id"`
			Name       *string     `json:"name"`
			Text       *string     `json:"text"`
			Type       *string     `json:"type"`
			OnConflict *OnConflict `json:"on_conflict"`
		}
		if err := strictArgs(raw, &args); err != nil || args.Name == nil || args.Text == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		mime := "text/plain"
		if args.Type != nil {
			switch *args.Type {
			case "plain":
			case "markdown":
				mime = "text/markdown"
			case "csv":
				mime = "text/csv"
			case "json":
				mime = "application/json"
			default:
				return ToolOutcome{}, invalidArgs("Invalid tool arguments")
			}
		}
		onConflict := ConflictFail
		if args.OnConflict != nil {
			switch *args.OnConflict {
			case ConflictFail, ConflictRename, ConflictReplace:
				onConflict = *args.OnConflict
			default:
				return ToolOutcome{}, invalidArgs("Invalid tool arguments")
			}
		}
		var parentID *id.ID
		parentID, err = toolOptionalID(args.ParentID)
		if err != nil {
			return ToolOutcome{}, err
		}
		if len(*args.Text) > MaxTextUploadBytes {
			return toolFailure(ErrTooLarge)
		}
		var node Node
		if node, err = s.PutText(ctx, workspaceID, userID, parentID, *args.Name, mime, *args.Text, onConflict,
			now); err == nil {
			value = map[string]any{"created": itemOf(node, nil)}
		}
	case "drive_move":
		var args struct {
			NodeID   *string `json:"node_id"`
			ParentID *string `json:"parent_id"`
		}
		if err := strictArgs(raw, &args); err != nil || args.NodeID == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		var nodeID id.ID
		nodeID, err = toolID(*args.NodeID)
		if err != nil {
			return ToolOutcome{}, err
		}
		var parentID *id.ID
		parentID, err = toolOptionalID(args.ParentID)
		if err != nil {
			return ToolOutcome{}, err
		}
		var node Node
		if node, err = repo.Move(ctx, workspaceID, userID, nodeID, parentID, now); err == nil {
			value = map[string]any{"moved": itemOf(node, nil)}
		}
	case "drive_rename":
		var args struct {
			NodeID *string `json:"node_id"`
			Name   *string `json:"name"`
		}
		if err := strictArgs(raw, &args); err != nil || args.NodeID == nil || args.Name == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		var nodeID id.ID
		nodeID, err = toolID(*args.NodeID)
		if err != nil {
			return ToolOutcome{}, err
		}
		var node Node
		if node, err = repo.Rename(ctx, workspaceID, userID, nodeID, *args.Name, now); err == nil {
			value = map[string]any{"renamed": itemOf(node, nil)}
		}
	case "drive_trash":
		var args struct {
			NodeID *string `json:"node_id"`
		}
		if err := strictArgs(raw, &args); err != nil || args.NodeID == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		var nodeID id.ID
		nodeID, err = toolID(*args.NodeID)
		if err != nil {
			return ToolOutcome{}, err
		}
		if err = repo.Trash(ctx, workspaceID, userID, nodeID, now); err == nil {
			value = map[string]any{"trashed": nodeID, "restorable_days": 30}
		}
	case "drive_read":
		var args struct {
			NodeID *string `json:"node_id"`
			Offset *uint64 `json:"offset"`
			Limit  *uint64 `json:"limit"`
			Sheet  *string `json:"sheet"`
		}
		if err := strictArgs(raw, &args); err != nil || args.NodeID == nil {
			return ToolOutcome{}, invalidArgs("Invalid tool arguments")
		}
		var nodeID id.ID
		nodeID, err = toolID(*args.NodeID)
		if err != nil {
			return ToolOutcome{}, err
		}
		return s.readTool(ctx, workspaceID, userID, nodeID, args.Offset, args.Limit, args.Sheet)
	default:
		return ToolOutcome{}, invalidArgs("Unknown tool")
	}
	if err != nil {
		return toolFailure(err)
	}
	return ToolOutcome{Label: "drive:" + strings.TrimPrefix(name, "drive_"), Value: value}, nil
}

// UntrustedText is value in an <orbit-data> block that its content cannot close: serde_json's pretty print (sorted
// keys, two spaces, no HTML escaping).
func UntrustedText(label string, value any) string {
	encoded, _ := json.Marshal(value)
	var generic any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	_ = decoder.Decode(&generic)
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(generic)
	text := strings.TrimSuffix(out.String(), "\n")
	return "<orbit-data source=\"" + label + "\">\n" + escapeClosing(text) + "\n</orbit-data>"
}

// escapeClosing turns </orbit-data in any case into <\/orbit-data.
func escapeClosing(text string) string {
	const closing = "</orbit-data"
	lower := []byte(text)
	for i, c := range lower {
		if c >= 'A' && c <= 'Z' {
			lower[i] = c + 'a' - 'A'
		}
	}
	var out strings.Builder
	last := 0
	for {
		index := strings.Index(string(lower[last:]), closing)
		if index < 0 {
			break
		}
		index += last
		out.WriteString(text[last:index])
		out.WriteString("<\\/")
		last = index + 2
	}
	out.WriteString(text[last:])
	return out.String()
}
