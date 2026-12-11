package agent

// Docs pages and tasks to the Trash for the team agent (Rust agent/trash.rs): POST …/agent-tools/trash, for agent
// sessions of the driver of a running thread only. One tool, move_to_trash, takes pages and tasks together, so a
// batch needs one approval with the whole list. It runs the web's own soft deletes as the driver: a page takes its
// live sub-pages along, a task its live sub-issues, and members restore them from the Trash for 30 days.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/pages"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/jsonx"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/tasks"
)

// TrashTool is the agent's one Trash tool.
const TrashTool = "move_to_trash"

// maxTrashItems is the most pages and tasks one call (one approval) moves.
const maxTrashItems = 50

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/trash", s.trashCall)
	})
}

// toolCallBody is the body of the agent tool routes that take a tool and its arguments object.
type toolCallBody struct {
	Tool           string          `json:"tool"`
	Arguments      json.RawMessage `json:"arguments" default:""`
	ConversationID string          `json:"conversation_id"`
	RootMessageID  *string         `json:"root_message_id"`
}

// argumentsObject is the arguments as a JSON object (absent: {}); false when they are not an object.
func (b *toolCallBody) argumentsObject() (map[string]any, bool) {
	if len(b.Arguments) == 0 {
		return map[string]any{}, true
	}
	var object map[string]any
	if jsonx.Decode(b.Arguments, &object) != nil || object == nil {
		return nil, false
	}
	return object, true
}

type trashItem struct {
	page     bool
	id       id.ID
	title    string
	children int
}

func (i *trashItem) line() string {
	kind, child, children := "Task", "sub-issue", "sub-issues"
	if i.page {
		kind, child, children = "Docs page", "sub-page", "sub-pages"
	}
	along := ""
	switch i.children {
	case 0:
	case 1:
		along = ", also moves 1 " + child + " to the Trash"
	default:
		along = fmt.Sprintf(", also moves %d %s to the Trash", i.children, children)
	}
	return fmt.Sprintf("- %s \"%s\"%s (id %s)", kind, i.title, along, i.id)
}

func (i *trashItem) view() map[string]any {
	if i.page {
		return map[string]any{"kind": "page", "id": i.id, "title": i.title, "sub_pages": i.children}
	}
	return map[string]any{"kind": "task", "id": i.id, "title": i.title, "sub_issues": i.children}
}

// subPageCount is the live pages below pageID at every depth: what the delete trashes along with it.
func subPageCount(ctx context.Context, q db.Querier, pageID id.ID) (int, error) {
	var count int64
	// Fork: subtree CROSS JOIN pages fixes the join order (index pages_parent, migration 20261211084507);
	// SQLite 3.54 otherwise scanned pages once per row of a big database.
	err := q.QueryRowContext(ctx, "WITH RECURSIVE subtree(id) AS ( SELECT $1 UNION ALL SELECT pages.id FROM subtree "+
		"CROSS JOIN pages WHERE pages.parent_id = subtree.id AND pages.deleted_at IS NULL ) SELECT COUNT(*) FROM subtree",
		pageID).Scan(&count)
	return int(max(count-1, 0)), err
}

// liveSubIssues is the live descendants of a task at every depth (tasks liveDescendants).
func liveSubIssues(ctx context.Context, q db.Querier, taskID id.ID) (int, error) {
	var count int64
	err := q.QueryRowContext(ctx, "WITH RECURSIVE subtree(id) AS ( SELECT tasks.id FROM tasks WHERE tasks.parent_task_id = $1 "+
		"AND tasks.deleted_at IS NULL UNION ALL SELECT tasks.id FROM tasks JOIN subtree ON tasks.parent_task_id = subtree.id "+
		"WHERE tasks.deleted_at IS NULL ) SELECT COUNT(*) FROM subtree", taskID).Scan(&count)
	return int(count), err
}

// knownRefusal: a page or task error that says "not found or not yours", not a broken database.
func knownRefusal(err error) bool {
	var pageConflict *pages.VersionConflictError
	var taskConflict *tasks.VersionConflictError
	return errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) || errors.Is(err, tasks.ErrNotFound) ||
		errors.Is(err, tasks.ErrForbidden) || errors.As(err, &pageConflict) || errors.As(err, &taskConflict)
}

func trashFailure(err error) string {
	var pageConflict *pages.VersionConflictError
	var taskConflict *tasks.VersionConflictError
	switch {
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, tasks.ErrNotFound):
		return "not found, or the driver cannot see it"
	case errors.As(err, &pageConflict), errors.As(err, &taskConflict):
		return "it changed meanwhile; ask again"
	case errors.Is(err, pages.ErrForbidden), errors.Is(err, tasks.ErrForbidden):
		return "the driver may not delete it"
	}
	return "Orbit could not move it to the Trash"
}

func (s *Service) trashCall(c *httpx.Ctx) error {
	var body toolCallBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	if body.Tool != TrashTool {
		return refusedJSON(c, "Unknown tool.")
	}
	ctx := c.Context()
	// The scope layer lets a custom agent reach this route only with the tool; checked again here.
	if scope := agentctx.Of(ctx); scope != nil && scope.Tools != nil && !containsString(scope.Tools, TrashTool) {
		return refusedJSON(c, "This agent's tools do not include move_to_trash.")
	}
	pool := s.db.Pool()
	if err := RequireRunning(ctx, pool, driver.WorkspaceID, driver.UserID, body.ConversationID, body.RootMessageID); err != nil {
		return err
	}
	raw, ok := body.argumentsObject()
	if !ok {
		writeRejection(c, &axumRejection{422, "Failed to deserialize the JSON body into the target type: arguments: " +
			"invalid type: expected a map"})
		return nil
	}
	pageIDs, okPages := stringsOf(raw["page_ids"])
	taskIDs, okTasks := stringsOf(raw["task_ids"])
	for key, value := range raw {
		if (key != "page_ids" && key != "task_ids") || value == nil {
			okPages = false
		}
	}
	if !okPages || !okTasks {
		return refusedJSON(c, "Give page_ids and/or task_ids (lists of ids).")
	}
	var seen []id.ID
	parse := func(list []string) ([]id.ID, bool) {
		var ids []id.ID
		for _, text := range list {
			parsed, err := id.Parse(strings.TrimSpace(text))
			if err != nil || containsID(seen, parsed) {
				return nil, false
			}
			seen = append(seen, parsed)
			ids = append(ids, parsed)
		}
		return ids, true
	}
	pageList, okPages := parse(pageIDs)
	taskList, okTasks := parse(taskIDs)
	if !okPages || !okTasks {
		return refusedJSON(c, "Give valid page and task ids, each one once.")
	}
	if len(seen) == 0 || len(seen) > maxTrashItems {
		return refusedJSON(c, "Give from 1 to 50 pages and tasks in one call.")
	}
	// A test run only says what it would move.
	if scope := agentctx.Of(ctx); scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Move to the Trash: " + Canonical(raw)})
	}
	pageStore, taskStore := pages.NewStore(s.db), s.tasks
	// Only what the driver can see is described, so nobody is asked about an item they cannot reach.
	var items []*trashItem
	var missing []string
	for _, pageID := range pageList {
		page, err := pageStore.Get(ctx, driver.WorkspaceID, pageID, driver.UserID)
		if err != nil {
			if !knownRefusal(err) {
				return unavailable(err)
			}
			missing = append(missing, "page "+pageID.String())
			continue
		}
		children, err := subPageCount(ctx, pool, pageID)
		if err != nil {
			return unavailable(err)
		}
		items = append(items, &trashItem{page: true, id: pageID, title: page.Title, children: children})
	}
	for _, taskID := range taskList {
		task, err := taskStore.GetTask(ctx, driver.WorkspaceID, taskID, driver.UserID)
		if err != nil {
			if !knownRefusal(err) {
				return unavailable(err)
			}
			missing = append(missing, "task "+taskID.String())
			continue
		}
		children, _ := liveSubIssues(ctx, pool, taskID)
		items = append(items, &trashItem{id: taskID, title: task.Title, children: children})
	}
	if len(missing) > 0 {
		return c.OK(map[string]any{"status": "failed", "detail": "Not found, or the driver cannot see it: " +
			strings.Join(missing, ", ") + ". Nothing was moved and nobody was asked."})
	}
	policy := OrbitPolicy(driver.WorkspaceID, TrashTool, "Move to the Trash", RiskDeletes)
	approval, err := Approve(ctx, s.db, ApprovesTrash(driver.WorkspaceID.String()), driver.UserID, body.ConversationID,
		body.RootMessageID, TrashTool, Hash(Canonical(raw)), policy)
	if err != nil {
		return unavailable(err)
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
			"action": "Orbit: move " + what + " to the Trash:\n" + strings.Join(lines, "\n") +
				"\nMembers can restore them from the Trash for 30 days.", "expires_at": approval.ExpiresAt}))
	}
	request := c.RequestID()
	if request == "" {
		request = "agent-trash"
	}
	trashed, failed := []any{}, []any{}
	for _, item := range items {
		now := timestamp.Now()
		// The same soft delete as the web's Delete, at the version the driver approves now.
		var err error
		if item.page {
			var page pages.Record
			if page, err = pageStore.Get(ctx, driver.WorkspaceID, item.id, driver.UserID); err == nil {
				if count, countErr := subPageCount(ctx, pool, item.id); countErr == nil {
					item.children = count
				}
				err = pageStore.Delete(ctx, driver.WorkspaceID, item.id, driver.UserID, page.Version, request, now)
			}
		} else {
			var task tasks.TaskRecord
			if task, err = taskStore.GetTask(ctx, driver.WorkspaceID, item.id, driver.UserID); err == nil {
				if count, countErr := liveSubIssues(ctx, pool, item.id); countErr == nil {
					item.children = count
				}
				err = taskStore.DeleteTask(ctx, driver.WorkspaceID, item.id, driver.UserID, task.Version, request, now)
			}
		}
		view := item.view()
		if err != nil {
			view["error"] = trashFailure(err)
			failed = append(failed, view)
		} else {
			trashed = append(trashed, view)
		}
	}
	s.recordTrash(ctx, driver.WorkspaceID, driver.UserID, trashed, failed, request, map[string]any{"tool": TrashTool,
		"approval_id": approval.ID, "approved_by": driver.UserID.String(), "conversation_id": body.ConversationID,
		"root_message_id": body.RootMessageID})
	return c.OK(map[string]any{"status": "ok", "label": "trash", "result": map[string]any{"trashed": trashed,
		"failed": failed, "restore": "Members restore them from the Trash (Tasks → Trash, Docs → Trash) for 30 days."}})
}

// recordTrash writes one audit line per item: what moved, and the approval of whom.
func (s *Service) recordTrash(ctx context.Context, workspaceID, user id.ID, trashed, failed []any, request string,
	metadata map[string]any) {
	err := func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		write := func(items []any, outcome audit.Outcome) error {
			for _, item := range items {
				view := item.(map[string]any)
				entry := map[string]any{}
				for key, value := range metadata {
					entry[key] = value
				}
				if why, ok := view["error"]; ok {
					entry["error"] = why
				}
				resource := view["id"].(id.ID)
				if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &user, Action: "agent_trash.approved_action",
					Outcome: outcome, ResourceType: view["kind"].(string), ResourceID: &resource, RequestID: request,
					Metadata: entry, Now: timestamp.Now()}); err != nil {
					return err
				}
			}
			return nil
		}
		if err := write(trashed, audit.Success); err != nil {
			return err
		}
		if err := write(failed, audit.Failure); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		slog.Warn("agent trash audit", "error", err.Error())
	}
}

// stringsOf is a JSON list of strings (absent: empty); false for anything else.
func stringsOf(value any) ([]string, bool) {
	if value == nil {
		return nil, true
	}
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	list := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		list = append(list, text)
	}
	return list, true
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func containsID(list []id.ID, value id.ID) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
