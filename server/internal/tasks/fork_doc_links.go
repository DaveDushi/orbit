package tasks

// Fork: Docs pages linked to tasks (repositories/task_doc_links.rs): "Add doc" in the task detail, "Linked tasks" on
// a page. A member links a page they see to a task they see. Each side lists only what its reader sees: a task lists
// the live pages the reader sees, a page lists the live tasks of projects the reader sees. Guests reach neither.
// Links and unlinks are audited on the task with the page id only; the task activity adds the title for readers
// who see the page (addDocTitles).

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	docLinked   = "task.doc_linked"
	docUnlinked = "task.doc_unlinked"
	// pageVisible3 is pages.Visible(3): teamspace pages plus the private pages of the user bound at $3.
	pageVisible3 = "(pages.teamspace_id IS NOT NULL OR pages.owner_id = $3)"
	// linkedDocsSQL is the linked docs of task $1 in workspace $2 that the user bound at $3 sees.
	linkedDocsSQL = "SELECT pages.id, pages.title, pages.icon, pages.teamspace_id, task_doc_links.created_at " +
		"FROM task_doc_links JOIN pages ON pages.id = task_doc_links.page_id " +
		"WHERE task_doc_links.task_id = $1 AND task_doc_links.workspace_id = $2 " +
		"AND pages.workspace_id = $2 AND pages.deleted_at IS NULL AND " + pageVisible3
)

// LinkedDoc is a Docs page linked to a task, as its reader sees it.
type LinkedDoc struct {
	ID    id.ID   `json:"id"`
	Title string  `json:"title"`
	Icon  *string `json:"icon"`
	// True when the page is in the reader's private space.
	Private  bool             `json:"private"`
	LinkedAt timestamp.Millis `json:"linked_at"`
}

// LinkedTask is a task linked to a Docs page, as its reader sees it.
type LinkedTask struct {
	Task     RelatedTask      `json:"task"`
	LinkedAt timestamp.Millis `json:"linked_at"`
}

func scanLinkedDoc(scan func(dest ...any) error) (LinkedDoc, error) {
	var (
		doc       LinkedDoc
		idText    string
		teamspace *string
		createdAt int64
	)
	if err := scan(&idText, &doc.Title, &doc.Icon, &teamspace, &createdAt); err != nil {
		return LinkedDoc{}, err
	}
	parsed, err := parseStoredID(idText)
	if err != nil {
		return LinkedDoc{}, err
	}
	doc.ID, doc.Private, doc.LinkedAt = parsed, teamspace == nil, timestamp.Millis(createdAt)
	return doc, nil
}

// pageVisibleTo: pageID is a live page of the workspace that actorID sees.
func pageVisibleTo(ctx context.Context, q db.Querier, workspaceID, pageID, actorID id.ID) (bool, error) {
	var one int64
	err := q.QueryRowContext(ctx, "SELECT 1 FROM pages WHERE id = $1 AND workspace_id = $2 AND deleted_at IS NULL AND "+
		pageVisible3, pageID, workspaceID, actorID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// requireVisibleTaskInTx: the live task in a project in scope, else ErrNotFound.
func requireVisibleTaskInTx(ctx context.Context, q db.Querier, scope access.Scope, workspaceID, taskID id.ID) error {
	title, err := visibleTaskTitleInTx(ctx, q, scope, workspaceID, taskID)
	if err != nil {
		return err
	}
	if title == nil {
		return ErrNotFound
	}
	return nil
}

func recordLinkAudit(ctx context.Context, tx *sql.Tx, workspaceID, actorID id.ID, action string, taskID, pageID id.ID,
	requestID string, now timestamp.Millis) error {
	return audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: action, Outcome: audit.Success,
		ResourceType: "task", ResourceID: &taskID, RequestID: requestID,
		Metadata: map[string]any{"page_id": pageID}, Now: now})
}

// LinkedDocs is the docs linked to a task that actorID sees, oldest link first.
func (s *Store) LinkedDocs(ctx context.Context, workspaceID, taskID, actorID id.ID) ([]LinkedDoc, error) {
	if _, err := s.GetTask(ctx, workspaceID, taskID, actorID); err != nil {
		return nil, err
	}
	rows, err := s.db.Pool().QueryContext(ctx, linkedDocsSQL+" ORDER BY task_doc_links.created_at, task_doc_links.id",
		taskID, workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs := []LinkedDoc{}
	for rows.Next() {
		doc, err := scanLinkedDoc(rows.Scan)
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	return docs, rows.Err()
}

// LinkedTasks is the tasks linked to a page that actorID sees (live tasks of projects they see), oldest link first;
// ErrNotFound unless the actor sees the page.
func (s *Store) LinkedTasks(ctx context.Context, workspaceID, pageID, actorID id.ID) ([]LinkedTask, error) {
	pool := s.db.Pool()
	actor, err := access.Require(ctx, pool, workspaceID, actorID)
	if err != nil {
		return nil, err
	}
	visible, err := pageVisibleTo(ctx, pool, workspaceID, pageID, actorID)
	if err != nil {
		return nil, err
	}
	if !visible {
		return nil, ErrNotFound
	}
	return linkedTasks(ctx, pool, access.ScopeOf(actor), "task_doc_links", "page_id", pageID, workspaceID)
}

// linkedTasks is the live tasks in scope that table (task_doc_links, task_drive_links) links to targetID in its
// column, oldest link first.
func linkedTasks(ctx context.Context, q db.Querier, scope access.Scope, table, column string, targetID,
	workspaceID id.ID) ([]LinkedTask, error) {
	rows, err := q.QueryContext(ctx, "SELECT tasks.id, tasks.project_id, tasks.number, tasks.title, "+
		"tasks.status_id, tasks.version, l.created_at FROM "+table+" l "+
		"JOIN tasks ON tasks.id = l.task_id JOIN projects ON projects.id = tasks.project_id "+
		"WHERE l."+column+" = $1 AND l.workspace_id = $2 "+
		"AND tasks.deleted_at IS NULL AND projects.deleted_at IS NULL AND "+scope.Project("tasks.project_id")+
		" ORDER BY l.created_at, l.id", targetID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := []LinkedTask{}
	for rows.Next() {
		var (
			idText, projectText, statusText string
			number                          *int64
			version, createdAt              int64
			linked                          LinkedTask
		)
		if err := rows.Scan(&idText, &projectText, &number, &linked.Task.Title, &statusText, &version,
			&createdAt); err != nil {
			return nil, err
		}
		for _, field := range []struct {
			text string
			dst  *id.ID
		}{{idText, &linked.Task.ID}, {projectText, &linked.Task.ProjectID}, {statusText, &linked.Task.StatusID}} {
			if *field.dst, err = parseStoredID(field.text); err != nil {
				return nil, err
			}
		}
		if number != nil {
			linked.Task.Number = *number
		}
		if version < 0 {
			return nil, ErrConflict
		}
		linked.Task.Version = uint64(version)
		linked.LinkedAt = timestamp.Millis(createdAt)
		tasks = append(tasks, linked)
	}
	return tasks, rows.Err()
}

// LinkDoc links a page to a task; linking it again changes nothing. The task must be one the actor sees
// (ErrNotFound), the page one they see (Invalid page_id).
func (s *Store) LinkDoc(ctx context.Context, workspaceID, taskID, actorID, pageID id.ID, requestID string,
	now timestamp.Millis) (LinkedDoc, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return LinkedDoc{}, err
	}
	defer tx.Rollback()
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return LinkedDoc{}, err
	}
	if err := requireVisibleTaskInTx(ctx, tx, access.ScopeOf(actor), workspaceID, taskID); err != nil {
		return LinkedDoc{}, err
	}
	visible, err := pageVisibleTo(ctx, tx, workspaceID, pageID, actorID)
	if err != nil {
		return LinkedDoc{}, err
	}
	if !visible {
		return LinkedDoc{}, Invalid("page_id")
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO task_doc_links (id, workspace_id, task_id, page_id, created_by, "+
		"created_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (task_id, page_id) DO NOTHING",
		id.New(), workspaceID, taskID, pageID, actorID, now)
	if err != nil {
		return LinkedDoc{}, err
	}
	if inserted, err := result.RowsAffected(); err != nil {
		return LinkedDoc{}, err
	} else if inserted == 1 {
		if err := recordLinkAudit(ctx, tx, workspaceID, actorID, docLinked, taskID, pageID, requestID, now); err != nil {
			return LinkedDoc{}, err
		}
	}
	doc, err := scanLinkedDoc(tx.QueryRowContext(ctx, linkedDocsSQL+" AND pages.id = $4",
		taskID, workspaceID, actorID, pageID).Scan)
	if err != nil {
		return LinkedDoc{}, err
	}
	return doc, tx.Commit()
}

// UnlinkDoc removes a page's link from a task; ErrNotFound unless the actor sees both and they are linked.
func (s *Store) UnlinkDoc(ctx context.Context, workspaceID, taskID, actorID, pageID id.ID, requestID string,
	now timestamp.Millis) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return err
	}
	if err := requireVisibleTaskInTx(ctx, tx, access.ScopeOf(actor), workspaceID, taskID); err != nil {
		return err
	}
	visible, err := pageVisibleTo(ctx, tx, workspaceID, pageID, actorID)
	if err != nil {
		return err
	}
	if !visible {
		return ErrNotFound
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM task_doc_links WHERE task_id = $1 AND page_id = $2 "+
		"AND workspace_id = $3", taskID, pageID, workspaceID)
	if err != nil {
		return err
	}
	if deleted, err := result.RowsAffected(); err != nil {
		return err
	} else if deleted == 0 {
		return ErrNotFound
	}
	if err := recordLinkAudit(ctx, tx, workspaceID, actorID, docUnlinked, taskID, pageID, requestID, now); err != nil {
		return err
	}
	return tx.Commit()
}

// addDocTitles adds page_title to the doc link events whose page actorID sees (a live page); the others keep only
// the page id.
func (s *Store) addDocTitles(ctx context.Context, workspaceID, actorID id.ID, events []audit.Event) error {
	for i := range events {
		event := &events[i]
		if event.Action != docLinked && event.Action != docUnlinked {
			continue
		}
		metadata, ok := event.Metadata.(map[string]any)
		if !ok {
			continue
		}
		pageID, ok := metadata["page_id"].(string)
		if !ok {
			continue
		}
		var title string
		err := s.db.Pool().QueryRowContext(ctx, "SELECT title FROM pages WHERE id = $1 AND workspace_id = $2 "+
			"AND deleted_at IS NULL AND "+pageVisible3, pageID, workspaceID, actorID).Scan(&title)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		metadata["page_title"] = title
	}
	return nil
}

func (h *routes) registerForkDocLinks(r *httpx.Router) {
	r.Handle("GET "+tasksBase+"/{task_id}/linked-docs", h.listLinkedDocs)
	r.Handle("POST "+tasksBase+"/{task_id}/linked-docs", h.linkDoc)
	r.Handle("DELETE "+tasksBase+"/{task_id}/linked-docs/{page_id}", h.unlinkDoc)
	r.Handle("GET /api/v1/workspaces/{workspace_id}/pages/{page_id}/linked-tasks", h.listLinkedTasks)
}

func (h *routes) listLinkedDocs(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	docs, err := h.store.LinkedDocs(c.Context(), workspaceID, taskID, actorID)
	if err != nil {
		return Problem(err)
	}
	return c.OK(docs)
}

// linkDocBody is LinkDocBody.
type linkDocBody struct {
	PageID string `json:"page_id"`
}

func (h *routes) linkDoc(c *httpx.Ctx) error {
	var body linkDocBody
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
	pageID, err := id.Parse(body.PageID)
	if err != nil {
		return httpx.Validation("page_id")
	}
	doc, err := h.store.LinkDoc(c.Context(), workspaceID, taskID, actorID, pageID, c.RequestID(), timestamp.Now())
	if err != nil {
		return Problem(err)
	}
	return c.Created(doc)
}

func (h *routes) unlinkDoc(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	taskID, err := ParseID(c.Path("task_id"))
	if err != nil {
		return err
	}
	pageID, err := ParseID(c.Path("page_id"))
	if err != nil {
		return err
	}
	if err := h.store.UnlinkDoc(c.Context(), workspaceID, taskID, actorID, pageID, c.RequestID(),
		timestamp.Now()); err != nil {
		return Problem(err)
	}
	return c.NoContent()
}

func (h *routes) listLinkedTasks(c *httpx.Ctx) error {
	workspaceID, actorID, err := h.scope(c)
	if err != nil {
		return err
	}
	pageID, err := ParseID(c.Path("page_id"))
	if err != nil {
		return err
	}
	tasks, err := h.store.LinkedTasks(c.Context(), workspaceID, pageID, actorID)
	if err != nil {
		return Problem(err)
	}
	return c.OK(tasks)
}
