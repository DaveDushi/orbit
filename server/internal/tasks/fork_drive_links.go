package tasks

// Fork: Drive files and folders linked to tasks ("Link from Drive" in the task detail, "Link to task…" in Drive). A
// link points at the Drive node, never a copy: a rename or move in Drive keeps it, an item in the Drive trash (or
// below a trashed folder) is hidden until a restore, and an item deleted forever takes its links with it (ON DELETE
// CASCADE).
//
// Everyone who sees the task sees its links. The reader gets the Drive item (size, type, preview) only when they see
// it in Drive (drive.ReachOf: chat folders are seen only by the conversation's readers); else only its name and kind,
// with accessible false. A member links a live item they see in Drive to a task they see (and so can edit), and
// unlinks any link of such a task. The Drive side lists the tasks of an item to readers who see the item. Links and
// unlinks are audited on the task with the node id and kind only; the task activity adds the name for readers who
// see the item (addDriveNames). Guests reach nothing.

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	driveLinked   = "task.drive_linked"
	driveUnlinked = "task.drive_unlinked"
	// MaxDriveLinks is the Drive items one task links.
	MaxDriveLinks = 100
)

// LinkedDriveItem is a Drive file or folder linked to a task, as its reader sees it.
type LinkedDriveItem struct {
	NodeID id.ID      `json:"node_id"`
	Kind   drive.Kind `json:"kind"`
	Name   string     `json:"name"`
	// Accessible is true when the reader sees the item in Drive; else Node and FolderPath are null.
	Accessible bool        `json:"accessible"`
	Node       *drive.Node `json:"node"`
	// FolderPath is the path of the item's folder ("" at the top level, else a/b).
	FolderPath *string          `json:"folder_path"`
	LinkedAt   timestamp.Millis `json:"linked_at"`
}

// linkedDriveItem is the item of a link as readerID sees it; ok is false when the item is in the trash.
func linkedDriveItem(ctx context.Context, q db.Querier, workspaceID, nodeID, readerID id.ID,
	linkedAt timestamp.Millis) (LinkedDriveItem, bool, error) {
	reach, err := drive.ReachOf(ctx, q, workspaceID, nodeID, readerID)
	if err != nil || !reach.Exists || !reach.Live {
		return LinkedDriveItem{}, false, err
	}
	item := LinkedDriveItem{NodeID: nodeID, Kind: reach.Kind, Name: reach.Name, Accessible: reach.Visible,
		LinkedAt: linkedAt}
	if reach.Visible {
		node, err := drive.LoadNode(ctx, q, workspaceID, nodeID)
		if err != nil {
			return LinkedDriveItem{}, false, err
		}
		item.Node, item.FolderPath = &node, &reach.FolderPath
	}
	return item, true, nil
}

// LinkedDriveItems is the Drive items linked to a task that actorID sees (any but those in the trash), oldest link
// first.
func (s *Store) LinkedDriveItems(ctx context.Context, workspaceID, taskID, actorID id.ID) ([]LinkedDriveItem, error) {
	if _, err := s.GetTask(ctx, workspaceID, taskID, actorID); err != nil {
		return nil, err
	}
	pool := s.db.Pool()
	rows, err := pool.QueryContext(ctx, "SELECT node_id, created_at FROM task_drive_links WHERE task_id = $1 "+
		"AND workspace_id = $2 ORDER BY created_at, id", taskID, workspaceID)
	if err != nil {
		return nil, err
	}
	type link struct {
		nodeID   id.ID
		linkedAt int64
	}
	var links []link
	for rows.Next() {
		var row link
		if err := rows.Scan(&row.nodeID, &row.linkedAt); err != nil {
			rows.Close()
			return nil, err
		}
		links = append(links, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	items := []LinkedDriveItem{}
	for _, row := range links {
		item, ok, err := linkedDriveItem(ctx, pool, workspaceID, row.nodeID, actorID, timestamp.Millis(row.linkedAt))
		if err != nil {
			return nil, err
		}
		if ok {
			items = append(items, item)
		}
	}
	return items, nil
}

// DriveLinkedTasks is the tasks linked to a Drive item that actorID sees (live tasks of projects they see), oldest
// link first; ErrNotFound unless the actor sees the live item in Drive.
func (s *Store) DriveLinkedTasks(ctx context.Context, workspaceID, nodeID, actorID id.ID) ([]LinkedTask, error) {
	pool := s.db.Pool()
	actor, err := access.Require(ctx, pool, workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	reach, err := drive.ReachOf(ctx, pool, workspaceID, nodeID, actorID)
	if err != nil {
		return nil, err
	}
	if !reach.Live || !reach.Visible {
		return nil, ErrNotFound
	}
	return linkedTasks(ctx, pool, access.ScopeOf(actor), "task_drive_links", "node_id", nodeID, workspaceID)
}

// requireDriveLinkTask: the live task in a project the actor sees (who sees a task may edit it), in tx.
func requireDriveLinkTask(ctx context.Context, tx *sql.Tx, workspaceID, taskID, actorID id.ID) error {
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	return requireVisibleTaskInTx(ctx, tx, access.ScopeOf(actor), workspaceID, taskID)
}

func recordDriveLinkAudit(ctx context.Context, tx *sql.Tx, workspaceID, actorID id.ID, action string, taskID,
	nodeID id.ID, kind drive.Kind, requestID string, now timestamp.Millis) error {
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: action, Outcome: audit.Success,
		ResourceType: "task", ResourceID: &taskID, RequestID: requestID,
		Metadata: map[string]any{"node_id": nodeID, "kind": kind}, Now: now})
}

// LinkDriveItem links a Drive file or folder to a task; linking it again changes nothing. The task must be one the
// actor sees (ErrNotFound), the item a live one they see in Drive (Invalid node_id, also for an unknown id).
func (s *Store) LinkDriveItem(ctx context.Context, workspaceID, taskID, actorID, nodeID id.ID, requestID string,
	now timestamp.Millis) (LinkedDriveItem, error) {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return LinkedDriveItem{}, err
	}
	defer tx.Rollback()
	if err := requireDriveLinkTask(ctx, tx, workspaceID, taskID, actorID); err != nil {
		return LinkedDriveItem{}, err
	}
	reach, err := drive.ReachOf(ctx, tx, workspaceID, nodeID, actorID)
	if err != nil {
		return LinkedDriveItem{}, err
	}
	if !reach.Live || !reach.Visible {
		return LinkedDriveItem{}, Invalid("node_id")
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM task_drive_links WHERE task_id = $1 AND node_id <> $2",
		taskID, nodeID).Scan(&count); err != nil {
		return LinkedDriveItem{}, err
	}
	if count >= MaxDriveLinks {
		return LinkedDriveItem{}, &RefusedError{Message: "A task can link at most 100 Drive items."}
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO task_drive_links (id, workspace_id, task_id, node_id, created_by, "+
		"created_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (task_id, node_id) DO NOTHING",
		id.New(), workspaceID, taskID, nodeID, actorID, now)
	if err != nil {
		return LinkedDriveItem{}, err
	}
	if inserted, err := result.RowsAffected(); err != nil {
		return LinkedDriveItem{}, err
	} else if inserted == 1 {
		if err := recordDriveLinkAudit(ctx, tx, workspaceID, actorID, driveLinked, taskID, nodeID, reach.Kind,
			requestID, now); err != nil {
			return LinkedDriveItem{}, err
		}
	}
	var linkedAt int64
	if err := tx.QueryRowContext(ctx, "SELECT created_at FROM task_drive_links WHERE task_id = $1 AND node_id = $2",
		taskID, nodeID).Scan(&linkedAt); err != nil {
		return LinkedDriveItem{}, err
	}
	item, _, err := linkedDriveItem(ctx, tx, workspaceID, nodeID, actorID, timestamp.Millis(linkedAt))
	if err != nil {
		return LinkedDriveItem{}, err
	}
	return item, tx.Commit()
}

// UnlinkDriveItem removes a Drive item's link from a task the actor sees; the actor need not see the item (a link
// they cannot open can still go). ErrNotFound when the task is hidden or the item is not linked.
func (s *Store) UnlinkDriveItem(ctx context.Context, workspaceID, taskID, actorID, nodeID id.ID, requestID string,
	now timestamp.Millis) error {
	tx, err := s.db.WorkspaceTransaction(ctx, workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireDriveLinkTask(ctx, tx, workspaceID, taskID, actorID); err != nil {
		return err
	}
	var kind string
	err = tx.QueryRowContext(ctx, "SELECT drive_nodes.kind FROM task_drive_links JOIN drive_nodes "+
		"ON drive_nodes.id = task_drive_links.node_id WHERE task_drive_links.task_id = $1 "+
		"AND task_drive_links.node_id = $2 AND task_drive_links.workspace_id = $3", taskID, nodeID,
		workspaceID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM task_drive_links WHERE task_id = $1 AND node_id = $2",
		taskID, nodeID); err != nil {
		return err
	}
	if err := recordDriveLinkAudit(ctx, tx, workspaceID, actorID, driveUnlinked, taskID, nodeID, drive.Kind(kind),
		requestID, now); err != nil {
		return err
	}
	return tx.Commit()
}

// addDriveNames adds drive_name to the Drive link events whose item actorID sees in Drive (also in the trash); the
// others keep only the node id.
func (s *Store) addDriveNames(ctx context.Context, workspaceID, actorID id.ID, events []audit.Event) error {
	for i := range events {
		event := &events[i]
		if event.Action != driveLinked && event.Action != driveUnlinked {
			continue
		}
		metadata, ok := event.Metadata.(map[string]any)
		if !ok {
			continue
		}
		text, ok := metadata["node_id"].(string)
		if !ok {
			continue
		}
		nodeID, err := id.Parse(text)
		if err != nil {
			continue
		}
		reach, err := drive.ReachOf(ctx, s.db.Pool(), workspaceID, nodeID, actorID)
		if err != nil {
			return err
		}
		if reach.Exists && reach.Visible {
			metadata["drive_name"] = reach.Name
		}
	}
	return nil
}

func (h *routes) registerForkDriveLinks(r *httpx.Router) {
	r.Handle("GET "+tasksBase+"/{task_id}/drive-links", h.listDriveLinks)
	r.Handle("POST "+tasksBase+"/{task_id}/drive-links", h.linkDriveItem)
	r.Handle("DELETE "+tasksBase+"/{task_id}/drive-links/{node_id}", h.unlinkDriveItem)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/drive/nodes/{node_id}/linked-tasks", h.listDriveLinkedTasks)
}

func (h *routes) listDriveLinks(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	items, err := h.store.LinkedDriveItems(c.Context(), workspaceID, taskID, actorID)
	if err != nil {
		return Problem(err)
	}
	return c.OK(items)
}

// linkDriveItemBody is LinkDriveItemBody.
type linkDriveItemBody struct {
	NodeID string `json:"node_id"`
}

func (h *routes) linkDriveItem(c *httpx.Ctx) error {
	var body linkDriveItemBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	nodeID, err := id.Parse(body.NodeID)
	if err != nil {
		return httpx.Validation("node_id")
	}
	item, err := h.store.LinkDriveItem(c.Context(), workspaceID, taskID, actorID, nodeID, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.Created(item)
}

func (h *routes) unlinkDriveItem(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	nodeID, err := ParseID(c.Path("node_id"))
	if err != nil {
		return err
	}
	if err := h.store.UnlinkDriveItem(c.Context(), workspaceID, taskID, actorID, nodeID, c.RequestID(),
		timestamp.Now()); err != nil {
		return Problem(err)
	}
	return c.NoContent()
}

func (h *routes) listDriveLinkedTasks(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	nodeID, err := ParseID(c.Path("node_id"))
	if err != nil {
		return err
	}
	tasks, err := h.store.DriveLinkedTasks(c.Context(), workspaceID, nodeID, actorID)
	if err != nil {
		return Problem(err)
	}
	return c.OK(tasks)
}
