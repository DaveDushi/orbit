package drive

// Drive files in Docs pages (repositories/drive_refs.rs, page_drive_routes.rs). A driveFile block holds a reference
// (the Drive's workspace id and the node id), never a copy. Every read resolves the references again for the reader:
// a reader without Drive access to the file's workspace gets locked (no name, no URL), and a file in the trash,
// deleted or not a file gets unavailable.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/collab"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/pages"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

// DriveFileBlock is the block type of a Drive file reference (packages/editor/src/schema.ts).
const DriveFileBlock = "driveFile"

const (
	writeAttempts = 3
	maxResolve    = 100
)

// Ref is one driveFile block of a page.
type Ref struct {
	BlockID, WorkspaceID, NodeID string
	// Position is the block's index among the page's top-level blocks; -1 for a nested block.
	Position int
}

// RefStatus is what one reader may see of a reference.
type RefStatus string

const (
	RefAvailable   RefStatus = "available"
	RefLocked      RefStatus = "locked"
	RefUnavailable RefStatus = "unavailable"
)

// RefState is a resolved reference: the node when it is available.
type RefState struct {
	Status RefStatus
	Node   *Node
}

func str(value any) string {
	text, _ := value.(string)
	return text
}

// Refs is the driveFile blocks of blocks, nested blocks included, in document order.
func Refs(blocks []any) []Ref {
	var out []Ref
	var visit func(blocks []any, top bool)
	visit = func(blocks []any, top bool) {
		for index, raw := range blocks {
			block, _ := raw.(map[string]any)
			if block == nil {
				continue
			}
			if str(block["type"]) == DriveFileBlock {
				props, _ := block["props"].(map[string]any)
				position := -1
				if top {
					position = index
				}
				out = append(out, Ref{BlockID: str(block["id"]), WorkspaceID: str(props["workspaceId"]),
					NodeID: str(props["nodeId"]), Position: position})
			}
			if children, ok := block["children"].([]any); ok {
				visit(children, false)
			}
		}
	}
	visit(blocks, true)
	return out
}

// FileBlock is a new driveFile block.
func FileBlock(workspaceID, nodeID id.ID) map[string]any {
	return map[string]any{"id": id.New().String(), "type": DriveFileBlock,
		"props": map[string]any{"workspaceId": workspaceID.String(), "nodeId": nodeID.String()}, "children": []any{}}
}

// Resolve is what userID may see of the file nodeID of the Drive of workspaceID. Checked on every call.
func Resolve(ctx context.Context, q db.Querier, userID id.ID, workspace, node string) (RefState, error) {
	workspaceID, err1 := id.Parse(workspace)
	nodeID, err2 := id.Parse(node)
	if err1 != nil || err2 != nil {
		return RefState{Status: RefUnavailable}, nil
	}
	// Membership first: a reader without Drive access learns nothing, not even whether the file exists.
	actor, err := access.Actor(ctx, q, workspaceID, userID)
	if err != nil {
		return RefState{}, err
	}
	if actor == nil {
		return RefState{Status: RefLocked}, nil
	}
	chain, err := LiveChain(ctx, q, workspaceID, nodeID, &userID)
	if errors.Is(err, ErrNotFound) {
		return RefState{Status: RefUnavailable}, nil
	}
	if err != nil {
		return RefState{}, err
	}
	if chain[len(chain)-1].Kind != File {
		return RefState{Status: RefUnavailable}, nil
	}
	loaded, err := LoadNode(ctx, q, workspaceID, nodeID)
	if errors.Is(err, ErrNotFound) {
		return RefState{Status: RefUnavailable}, nil
	}
	if err != nil {
		return RefState{}, err
	}
	return RefState{Status: RefAvailable, Node: &loaded}, nil
}

// PageUse is a page that shows a Drive file.
type PageUse struct {
	PageID id.ID  `json:"page_id"`
	Title  string `json:"title"`
	Blocks int64  `json:"blocks"`
}

var (
	// ErrFileNotFound: no live Drive file with this id that the caller can see.
	ErrFileNotFound = errors.New("Drive file was not found")
	// ErrBlockNotFound: no driveFile block with this id on the page.
	ErrBlockNotFound = errors.New("Drive file block was not found")
)

// RefRepository reads and changes the Drive file references of pages, as one member.
type RefRepository struct {
	db    *db.Database
	pages *pages.Store
}

func NewRefRepository(database *db.Database) *RefRepository {
	return &RefRepository{db: database, pages: pages.NewStore(database)}
}

type RefWithState struct {
	Ref   Ref
	State RefState
}

// PageFiles is what actorID may see of each reference of the page (when they can see the page).
func (r *RefRepository) PageFiles(ctx context.Context, workspaceID, pageID, actorID id.ID) ([]RefWithState, error) {
	page, err := r.pages.Get(ctx, workspaceID, pageID, actorID)
	if err != nil {
		return nil, err
	}
	refs := Refs(page.Content)
	states := map[[2]string]RefState{}
	out := make([]RefWithState, 0, len(refs))
	for _, ref := range refs {
		key := [2]string{ref.WorkspaceID, ref.NodeID}
		state, ok := states[key]
		if !ok {
			if state, err = Resolve(ctx, r.db.Pool(), actorID, ref.WorkspaceID, ref.NodeID); err != nil {
				return nil, err
			}
			states[key] = state
		}
		out = append(out, RefWithState{Ref: ref, State: state})
	}
	return out, nil
}

// ResolveForPage is what actorID may see of references (workspace id, node id) when they can see the page.
func (r *RefRepository) ResolveForPage(ctx context.Context, workspaceID, pageID, actorID id.ID, references [][2]string) ([]RefState, error) {
	if err := r.visible(ctx, workspaceID, pageID, actorID); err != nil {
		return nil, err
	}
	states := map[[2]string]RefState{}
	out := make([]RefState, 0, len(references))
	for _, reference := range references {
		state, ok := states[reference]
		if !ok {
			var err error
			if state, err = Resolve(ctx, r.db.Pool(), actorID, reference[0], reference[1]); err != nil {
				return nil, err
			}
			states[reference] = state
		}
		out = append(out, state)
	}
	return out, nil
}

// visible is PageRepository::get_visible: the page is live and visible to a member (no collab flush).
func (r *RefRepository) visible(ctx context.Context, workspaceID, pageID, actorID id.ID) error {
	if _, err := access.Require(ctx, r.db.Pool(), workspaceID, actorID); err != nil {
		return err
	}
	var one int64
	err := r.db.Pool().QueryRowContext(ctx, "SELECT 1 FROM pages WHERE id = $1 AND workspace_id = $2 "+
		"AND deleted_at IS NULL AND "+pages.Visible(3), pageID, workspaceID, actorID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return pages.ErrNotFound
	}
	return err
}

// PagesUsing is the live pages of the workspace that actorID can see and that show the file nodeID.
func (r *RefRepository) PagesUsing(ctx context.Context, workspaceID, actorID, nodeID id.ID) ([]PageUse, error) {
	pool := r.db.Pool()
	if _, err := access.Require(ctx, pool, workspaceID, actorID); err != nil {
		return nil, err
	}
	if hub := collab.Existing(r.db); hub != nil {
		hub.FlushWorkspace(ctx, workspaceID)
	}
	// The id is a UUID, so a text match finds every candidate; the JSON check below drops ids in text.
	rows, err := pool.QueryContext(ctx, "SELECT id, title, content_json FROM pages WHERE workspace_id = $1 AND "+
		"deleted_at IS NULL AND "+pages.Visible(2)+" AND content_json LIKE $3 ORDER BY lower(title), id",
		workspaceID, actorID, "%"+nodeID.String()+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	uses := []PageUse{}
	for rows.Next() {
		var use PageUse
		var content string
		if err := rows.Scan(&use.PageID, &use.Title, &content); err != nil {
			return nil, err
		}
		var blocks []any
		if err := json.Unmarshal([]byte(content), &blocks); err != nil {
			return nil, pages.ErrCorrupt
		}
		for _, ref := range Refs(blocks) {
			if ref.WorkspaceID == workspaceID.String() && ref.NodeID == nodeID.String() {
				use.Blocks++
			}
		}
		if use.Blocks > 0 {
			uses = append(uses, use)
		}
	}
	return uses, rows.Err()
}

func (r *RefRepository) liveFile(ctx context.Context, workspaceID, actorID, nodeID id.ID) (Node, error) {
	state, err := Resolve(ctx, r.db.Pool(), actorID, workspaceID.String(), nodeID.String())
	if err != nil {
		return Node{}, err
	}
	if state.Status != RefAvailable {
		return Node{}, ErrFileNotFound
	}
	return *state.Node, nil
}

// Insert adds a reference to the file nodeID of the page's Drive at position (an index among the top-level
// blocks; nil: at the end). The actor needs Drive access to the file and may edit the page.
func (r *RefRepository) Insert(ctx context.Context, workspaceID, pageID, actorID, nodeID id.ID, position *int64,
	requestID string) (Ref, Node, error) {
	node, err := r.liveFile(ctx, workspaceID, actorID, nodeID)
	if err != nil {
		return Ref{}, Node{}, err
	}
	block := FileBlock(workspaceID, nodeID)
	blockID := block["id"].(string)
	page, err := r.edit(ctx, workspaceID, pageID, actorID, requestID, func(content []any) ([]any, error) {
		index := len(content)
		if position != nil {
			index = int(min(max(*position, 0), int64(len(content))))
		}
		content = append(content[:index], append([]any{block}, content[index:]...)...)
		return content, nil
	})
	if err != nil {
		return Ref{}, Node{}, err
	}
	return findRef(page.Content, blockID, node)
}

func findRef(content []any, blockID string, node Node) (Ref, Node, error) {
	for _, ref := range Refs(content) {
		if ref.BlockID == blockID {
			return ref, node, nil
		}
	}
	return Ref{}, Node{}, pages.ErrCorrupt
}

// Replace points the reference blockID at the file nodeID of the page's Drive.
func (r *RefRepository) Replace(ctx context.Context, workspaceID, pageID, actorID id.ID, blockID string, nodeID id.ID,
	requestID string) (Ref, Node, error) {
	node, err := r.liveFile(ctx, workspaceID, actorID, nodeID)
	if err != nil {
		return Ref{}, Node{}, err
	}
	page, err := r.edit(ctx, workspaceID, pageID, actorID, requestID, func(content []any) ([]any, error) {
		block := findBlock(content, blockID)
		if block == nil {
			return nil, ErrBlockNotFound
		}
		block["props"] = map[string]any{"workspaceId": workspaceID.String(), "nodeId": nodeID.String()}
		return content, nil
	})
	if err != nil {
		return Ref{}, Node{}, err
	}
	return findRef(page.Content, blockID, node)
}

// Remove removes the reference blockID from the page (the file stays in Drive).
func (r *RefRepository) Remove(ctx context.Context, workspaceID, pageID, actorID id.ID, blockID, requestID string) error {
	_, err := r.edit(ctx, workspaceID, pageID, actorID, requestID, func(content []any) ([]any, error) {
		content, removed := removeBlock(content, blockID)
		if !removed {
			return nil, ErrBlockNotFound
		}
		return content, nil
	})
	return err
}

// edit changes the page's current content and writes it at the revision it read (so a co-edit in between is never
// overwritten); a lost race reads the page again.
func (r *RefRepository) edit(ctx context.Context, workspaceID, pageID, actorID id.ID, requestID string,
	change func([]any) ([]any, error)) (pages.Record, error) {
	for attempt := 1; ; attempt++ {
		page, err := r.pages.Get(ctx, workspaceID, pageID, actorID)
		if err != nil {
			return pages.Record{}, err
		}
		content, err := change(deepCopy(page.Content))
		if err != nil {
			return pages.Record{}, err
		}
		written, err := r.pages.UpdateAtRevision(ctx, workspaceID, pageID, actorID,
			pages.Revision(page.Version, page.UpdatedAt), pages.Changes{Content: content, HasContent: true}, requestID,
			timestamp.Now())
		var conflict *pages.VersionConflictError
		if errors.As(err, &conflict) && attempt < writeAttempts {
			continue
		}
		return written, err
	}
}

func deepCopy(content []any) []any {
	raw, _ := json.Marshal(content)
	var out []any
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = []any{}
	}
	return out
}

func findBlock(blocks []any, blockID string) map[string]any {
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block == nil {
			continue
		}
		if str(block["type"]) == DriveFileBlock && str(block["id"]) == blockID {
			return block
		}
		if children, ok := block["children"].([]any); ok {
			if found := findBlock(children, blockID); found != nil {
				return found
			}
		}
	}
	return nil
}

func removeBlock(blocks []any, blockID string) ([]any, bool) {
	for index, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block != nil && str(block["type"]) == DriveFileBlock && str(block["id"]) == blockID {
			return append(blocks[:index], blocks[index+1:]...), true
		}
	}
	for _, raw := range blocks {
		block, _ := raw.(map[string]any)
		if block == nil {
			continue
		}
		if children, ok := block["children"].([]any); ok {
			if rest, removed := removeBlock(children, blockID); removed {
				block["children"] = rest
				return blocks, true
			}
		}
	}
	return blocks, false
}

type pageRefRoutes struct {
	auth  *session.Authenticator
	drive *Service
	refs  *RefRepository
}

// RegisterPageFiles adds the page Drive file routes (page_drive_router).
func RegisterPageFiles(r *httpx.Router, auth *session.Authenticator, drive *Service) {
	h := &pageRefRoutes{auth: auth, drive: drive, refs: NewRefRepository(drive.Repository().Database())}
	const page = "/api/v1/workspaces/{workspace_id}/pages/{page_id}/drive-files"
	r.Handle("GET "+page, h.list)
	r.Handle("POST "+page, h.insert)
	r.Handle("POST "+page+"/resolve", h.resolve)
	r.Handle("PUT "+page+"/{block_id}", h.replace)
	r.Handle("DELETE "+page+"/{block_id}", h.remove)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/pages/drive-file-uses/{node_id}", h.uses)
}

// ReferenceView is a reference as the caller may see it (DriveFileReference).
type ReferenceView struct {
	WorkspaceID string    `json:"workspace_id"`
	NodeID      string    `json:"node_id"`
	Status      RefStatus `json:"status"`
	File        *Node     `json:"file"`
	URL         *string   `json:"url"`
}

type pageFileView struct {
	BlockID  string `json:"block_id"`
	Position *int64 `json:"position"`
	ReferenceView
}

func refProblem(err error) error {
	switch {
	case errors.Is(err, ErrFileNotFound):
		return Problem(ErrNotFound)
	case errors.Is(err, ErrBlockNotFound):
		return httpx.NewError(http.StatusNotFound, "drive_file_block_not_found", "Not found",
			"The page has no Drive file block with this id.")
	}
	return pages.Problem(err)
}

func (h *pageRefRoutes) call(c *httpx.Ctx) (Caller, id.ID, error) {
	s, err := h.auth.Require(c)
	if err != nil {
		return Caller{}, id.ID{}, err
	}
	workspaceID, err := id.Parse(c.Path("workspace_id"))
	if err != nil {
		return Caller{}, id.ID{}, pages.NotFound()
	}
	caller := Caller{UserID: s.User.ID, WorkspaceID: workspaceID}
	if c.R.PathValue("page_id") == "" {
		return caller, id.ID{}, nil
	}
	pageID, err := id.Parse(c.Path("page_id"))
	if err != nil {
		return Caller{}, id.ID{}, pages.NotFound()
	}
	return caller, pageID, nil
}

// View is what a caller sees of a resolved reference: the file with its thumbnail URLs, and an inline URL for
// images and videos (the service checks the caller's access again; no bucket: no URL).
func (s *Service) View(ctx context.Context, userID id.ID, workspace, node string, state RefState) ReferenceView {
	view := ReferenceView{WorkspaceID: workspace, NodeID: node, Status: state.Status}
	workspaceID, err := id.Parse(workspace)
	if state.Node == nil || err != nil {
		return view
	}
	nodes := []Node{*state.Node}
	s.SignMedia(workspaceID, nodes)
	file := nodes[0]
	view.File = &file
	if file.Mime != nil && (strings.HasPrefix(*file.Mime, "image/") || strings.HasPrefix(*file.Mime, "video/")) {
		if urls, err := s.DownloadURLs(ctx, workspaceID, userID, []id.ID{file.ID}, true); err == nil && len(urls) > 0 {
			view.URL = &urls[0].URL
		}
	}
	return view
}

func (h *pageRefRoutes) view(ctx context.Context, userID id.ID, ref Ref, state RefState) pageFileView {
	view := pageFileView{BlockID: ref.BlockID, ReferenceView: h.drive.View(ctx, userID, ref.WorkspaceID, ref.NodeID, state)}
	if ref.Position >= 0 {
		position := int64(ref.Position)
		view.Position = &position
	}
	return view
}

func (h *pageRefRoutes) list(c *httpx.Ctx) error {
	caller, pageID, err := h.call(c)
	if err != nil {
		return err
	}
	files, err := h.refs.PageFiles(c.Context(), caller.WorkspaceID, pageID, caller.UserID)
	if err != nil {
		return refProblem(err)
	}
	items := make([]pageFileView, 0, len(files))
	for _, file := range files {
		items = append(items, h.view(c.Context(), caller.UserID, file.Ref, file.State))
	}
	return c.OK(map[string]any{"items": items})
}

func (h *pageRefRoutes) resolve(c *httpx.Ctx) error {
	var body struct {
		References []struct {
			WorkspaceID string `json:"workspace_id"`
			NodeID      string `json:"node_id"`
		} `json:"references"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, pageID, err := h.call(c)
	if err != nil {
		return err
	}
	if len(body.References) > maxResolve {
		return httpx.Validation("references")
	}
	references := make([][2]string, 0, len(body.References))
	for _, reference := range body.References {
		references = append(references, [2]string{reference.WorkspaceID, reference.NodeID})
	}
	states, err := h.refs.ResolveForPage(c.Context(), caller.WorkspaceID, pageID, caller.UserID, references)
	if err != nil {
		return refProblem(err)
	}
	items := make([]ReferenceView, 0, len(states))
	for i, state := range states {
		items = append(items, h.drive.View(c.Context(), caller.UserID, references[i][0], references[i][1], state))
	}
	return c.OK(map[string]any{"items": items})
}

func (h *pageRefRoutes) insert(c *httpx.Ctx) error {
	var body struct {
		NodeID   string `json:"node_id"`
		Position *int64 `json:"position"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, pageID, err := h.call(c)
	if err != nil {
		return err
	}
	nodeID, err := id.Parse(body.NodeID)
	if err != nil {
		return refProblem(ErrFileNotFound)
	}
	ref, node, err := h.refs.Insert(c.Context(), caller.WorkspaceID, pageID, caller.UserID, nodeID, body.Position,
		c.RequestID())
	if err != nil {
		return refProblem(err)
	}
	return c.Created(h.view(c.Context(), caller.UserID, ref, RefState{Status: RefAvailable, Node: &node}))
}

func (h *pageRefRoutes) replace(c *httpx.Ctx) error {
	var body struct {
		NodeID string `json:"node_id"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	caller, pageID, err := h.call(c)
	if err != nil {
		return err
	}
	nodeID, err := id.Parse(body.NodeID)
	if err != nil {
		return refProblem(ErrFileNotFound)
	}
	ref, node, err := h.refs.Replace(c.Context(), caller.WorkspaceID, pageID, caller.UserID, c.Path("block_id"), nodeID,
		c.RequestID())
	if err != nil {
		return refProblem(err)
	}
	return c.OK(h.view(c.Context(), caller.UserID, ref, RefState{Status: RefAvailable, Node: &node}))
}

func (h *pageRefRoutes) remove(c *httpx.Ctx) error {
	caller, pageID, err := h.call(c)
	if err != nil {
		return err
	}
	if err := h.refs.Remove(c.Context(), caller.WorkspaceID, pageID, caller.UserID, c.Path("block_id"),
		c.RequestID()); err != nil {
		return refProblem(err)
	}
	return c.NoContent()
}

func (h *pageRefRoutes) uses(c *httpx.Ctx) error {
	caller, _, err := h.call(c)
	if err != nil {
		return err
	}
	nodeID, err := id.Parse(c.Path("node_id"))
	if err != nil {
		return refProblem(ErrFileNotFound)
	}
	uses, err := h.refs.PagesUsing(c.Context(), caller.WorkspaceID, caller.UserID, nodeID)
	if err != nil {
		return refProblem(err)
	}
	return c.OK(map[string]any{"items": uses})
}
