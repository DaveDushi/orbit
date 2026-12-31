package codevm

// tasks.go: code tasks as agents start and read them (agent.CodeWorkspaces), and their card in the chat thread. The
// loop (loop.go) moves each task through its steps.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// Task statuses.
const (
	Queued     = "queued"
	Starting   = "starting"
	Preparing  = "preparing"
	Running    = "running"
	Publishing = "publishing"
	Done       = "done"
	Failed     = "failed"
	Cancelled  = "cancelled"
)

// activeSQL is the condition of a task that is not over.
const activeSQL = "status NOT IN ('done', 'failed', 'cancelled')"

// MaxBriefChars is the longest brief.
const MaxBriefChars = 16_000

var _ agent.CodeWorkspaces = (*Service)(nil)

func monthOf(now int64) string { return time.UnixMilli(now).UTC().Format("2006-01") }

func monthCost(ctx context.Context, q db.Querier, workspaceID id.ID, month string) (int64, error) {
	var spent int64
	err := q.QueryRowContext(ctx, "SELECT CAST(COALESCE(SUM(cost_micros), 0) AS BIGINT) FROM code_vm_usage "+
		"WHERE workspace_id = $1 AND month = $2", workspaceID, month).Scan(&spent)
	return spent, err
}

// taskRow is a code_tasks row.
type taskRow struct {
	ID, WorkspaceID, ProjectID, RequestedBy id.ID
	AgentUserID                             *id.ID
	ConversationID, RootMessageID, Message  *string
	Brief, Status, Repository               string
	CancelRequested                         bool
	BaseBranch, BaseSHA, Branch             *string
	PullNumber                              *int64
	PullURL, Result, Error                  *string
	FilesChanged, Additions, Deletions      int64
	ModelCostMicros, NextStepAt             int64
	StartedAt, FinishedAt                   *int64
	CreatedAt, UpdatedAt                    int64
}

const taskColumns = "id, workspace_id, project_id, requested_by, agent_user_id, conversation_id, root_message_id, " +
	"message_id, brief, status, repository, cancel_requested, base_branch, base_sha, branch, pr_number, pr_url, " +
	"result_text, error, files_changed, additions, deletions, model_cost_micros, next_step_at, started_at, " +
	"finished_at, created_at, updated_at"

func scanTask(row interface{ Scan(...any) error }) (*taskRow, error) {
	t := &taskRow{}
	var cancel int64
	err := row.Scan(&t.ID, &t.WorkspaceID, &t.ProjectID, &t.RequestedBy, &t.AgentUserID, &t.ConversationID,
		&t.RootMessageID, &t.Message, &t.Brief, &t.Status, &t.Repository, &cancel, &t.BaseBranch, &t.BaseSHA, &t.Branch,
		&t.PullNumber, &t.PullURL, &t.Result, &t.Error, &t.FilesChanged, &t.Additions, &t.Deletions,
		&t.ModelCostMicros, &t.NextStepAt, &t.StartedAt, &t.FinishedAt, &t.CreatedAt, &t.UpdatedAt)
	t.CancelRequested = cancel == 1
	return t, err
}

func (s *Service) loadTask(ctx context.Context, q db.Querier, taskID id.ID) (*taskRow, error) {
	t, err := scanTask(q.QueryRowContext(ctx, "SELECT "+taskColumns+" FROM code_tasks WHERE id = $1", taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return t, err
}

// title is the brief's first line, at most 72 characters.
func title(brief string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(brief), "\n")
	line = strings.TrimSpace(strings.TrimLeft(line, "# "))
	if utf8.RuneCountInString(line) > 72 {
		runes := []rune(line)
		line = strings.TrimSpace(string(runes[:71])) + "…"
	}
	if line == "" {
		line = "Code task"
	}
	return line
}

func (t *taskRow) view() *agent.CodeTask {
	return &agent.CodeTask{ID: t.ID.String(), ProjectID: t.ProjectID.String(), Repository: t.Repository,
		Title: title(t.Brief), Status: t.Status, Branch: t.Branch, PullNumber: t.PullNumber, PullURL: t.PullURL,
		FilesChanged: t.FilesChanged, Additions: t.Additions, Deletions: t.Deletions, Result: t.Result, Error: t.Error,
		CostUSD: usd(t.ModelCostMicros), CreatedAt: t.CreatedAt}
}

// Projects are the workspace's projects with a code workspace on, that user can see.
func (s *Service) Projects(ctx context.Context, workspaceID, user id.ID) ([]agent.CodeProject, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT projects.id, projects.name, "+
		"github_project_connections.repository, code_projects.vm_status FROM code_projects "+
		"JOIN projects ON projects.id = code_projects.project_id AND projects.deleted_at IS NULL "+
		"JOIN github_project_connections ON github_project_connections.project_id = code_projects.project_id "+
		"WHERE code_projects.workspace_id = $1 AND code_projects.enabled = 1 AND "+
		access.UserSeesProjectSQL("projects.id", "$2")+" ORDER BY projects.name", workspaceID, user.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []agent.CodeProject{}
	for rows.Next() {
		var p agent.CodeProject
		if err := rows.Scan(&p.ID, &p.Name, &p.Repository, &p.VMStatus); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// refusal texts
const (
	noProject   = "That project is not available, or it has no code workspace. Call code_task_status without a task_id for the projects with one."
	offText     = "Code workspaces are off on this server (an installation admin turns them on in Admin → Code workspaces)."
	noKeyText   = "Code tasks use the workspace's Anthropic key, and this workspace has none. Owners and admins set it in Settings → Agents → Models & billing."
	capText     = "This workspace reached its monthly cap for code workspace VMs. An installation admin can raise it in Admin → Code workspaces."
	noTaskText  = "That code task is not available."
	guestRefuse = "Guests cannot start code tasks."
)

// startCheck is CheckStart's work: the project as user sees it, or why not.
func (s *Service) startCheck(ctx context.Context, workspaceID, user, projectID id.ID) (*project, string, error) {
	p, err := s.loadProject(ctx, workspaceID.String(), projectID.String(), user)
	if errors.Is(err, errProjectNotFound) {
		return nil, noProject, nil
	}
	if err != nil {
		return nil, "", err
	}
	actor, err := access.Actor(ctx, s.db.Pool(), workspaceID, user)
	if err != nil {
		return nil, "", err
	}
	if actor == nil || actor.Role == policy.Guest {
		return nil, guestRefuse, nil
	}
	if p.row == nil || !p.row.Enabled || p.repository == nil {
		return nil, noProject, nil
	}
	settings, key, err := s.active(ctx)
	if err != nil && !errors.Is(err, errNoKey) {
		return nil, "", err
	}
	if key == "" {
		return nil, offText, nil
	}
	model, err := agent.WorkspaceKeyModel(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return nil, "", err
	}
	if model == "" {
		return nil, noKeyText, nil
	}
	spent, err := monthCost(ctx, s.db.Pool(), workspaceID, monthOf(s.now()))
	if err != nil {
		return nil, "", err
	}
	if spent >= settings.MonthlyCapCents*10_000 {
		return nil, capText, nil
	}
	return p, "", nil
}

func (s *Service) CheckStart(ctx context.Context, workspaceID, user, projectID id.ID) (string, string, error) {
	p, refusal, err := s.startCheck(ctx, workspaceID, user, projectID)
	if err != nil || refusal != "" {
		return "", refusal, err
	}
	return *p.repository, "", nil
}

// StartTask queues a task (after the driver's approval) and posts its card.
func (s *Service) StartTask(ctx context.Context, r agent.CodeTaskRequest) (*agent.CodeTask, string, error) {
	brief := strings.TrimSpace(r.Brief)
	if brief == "" || utf8.RuneCountInString(brief) > MaxBriefChars {
		return nil, fmt.Sprintf("Give a brief of 1 to %d characters.", MaxBriefChars), nil
	}
	if t := strings.TrimSpace(r.Title); t != "" {
		brief = t + "\n\n" + brief
	}
	p, refusal, err := s.startCheck(ctx, r.WorkspaceID, r.UserID, r.ProjectID)
	if err != nil || refusal != "" {
		return nil, refusal, err
	}
	taskID := id.New()
	now := s.now()
	conversation := r.ConversationID.String()
	var root *string
	if r.RootMessageID != nil {
		root = ptr(r.RootMessageID.String())
	}
	tx, err := s.db.WorkspaceTransaction(ctx, r.WorkspaceID.String())
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO code_tasks (id, workspace_id, project_id, requested_by, agent_user_id, "+
		"conversation_id, root_message_id, brief, status, repository, next_step_at, created_at, updated_at) "+
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'queued', $9, $10, $10, $10)", taskID, r.WorkspaceID, r.ProjectID,
		r.UserID, r.AgentUserID, conversation, root, brief, *p.repository, now); err != nil {
		return nil, "", err
	}
	if err := audit.Record(ctx, tx, r.WorkspaceID, audit.Entry{ActorID: &r.UserID, Action: "agent.code_task_started",
		Outcome: audit.Success, ResourceType: "project", ResourceID: &r.ProjectID, RequestID: "code-task",
		Metadata: map[string]any{"task_id": taskID.String(), "agent_user_id": r.AgentUserID.String(),
			"repository": *p.repository, "title": title(brief)}, Now: timestamp.Millis(now)}); err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	task, err := s.loadTask(ctx, s.db.Pool(), taskID)
	if err != nil || task == nil {
		return nil, "", errors.Join(err, errors.New("the new task is gone"))
	}
	s.postCard(ctx, task)
	return task.view(), "", nil
}

// visibleTask is a task of the workspace whose project user can see; nil when not.
func (s *Service) visibleTask(ctx context.Context, workspaceID, user, taskID id.ID) (*taskRow, *project, error) {
	task, err := s.loadTask(ctx, s.db.Pool(), taskID)
	if err != nil || task == nil || task.WorkspaceID != workspaceID {
		return nil, nil, err
	}
	p, err := s.loadProject(ctx, workspaceID.String(), task.ProjectID.String(), user)
	if errors.Is(err, errProjectNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return task, p, nil
}

func (s *Service) Task(ctx context.Context, workspaceID, user, taskID id.ID) (*agent.CodeTask, string, error) {
	task, _, err := s.visibleTask(ctx, workspaceID, user, taskID)
	if err != nil || task == nil {
		return nil, noTaskText, err
	}
	return task.view(), "", nil
}

// CancelTask asks the loop to stop the task: the person who asked for it, or an owner or admin.
func (s *Service) CancelTask(ctx context.Context, workspaceID, user, taskID id.ID) (*agent.CodeTask, string, error) {
	task, p, err := s.visibleTask(ctx, workspaceID, user, taskID)
	if err != nil || task == nil {
		return nil, noTaskText, err
	}
	if task.RequestedBy != user && !p.canManage {
		return nil, "Only the person who asked for the task, or an owner or admin, can cancel it.", nil
	}
	if isOver(task.Status) {
		return task.view(), "", nil
	}
	now := s.now()
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE code_tasks SET cancel_requested = 1, next_step_at = $1, "+
		"updated_at = $1 WHERE id = $2 AND "+activeSQL, now, taskID); err != nil {
		return nil, "", err
	}
	task.CancelRequested = true
	return task.view(), "", nil
}

func isOver(status string) bool { return status == Done || status == Failed || status == Cancelled }

// lastTask is the project's newest task for the settings view.
func (s *Service) lastTask(ctx context.Context, projectID id.ID) (*agent.CodeTask, error) {
	task, err := scanTask(s.db.Pool().QueryRowContext(ctx, "SELECT "+taskColumns+" FROM code_tasks "+
		"WHERE project_id = $1 ORDER BY created_at DESC LIMIT 1", projectID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return task.view(), nil
}

// ---------------------------------------------------------------------------------------------
// The card: a normal message of the agent in the thread, edited at each step (so every app shows it as it is).

var statusText = map[string]string{
	Queued:     "Waiting for the project VM…",
	Starting:   "Starting the project VM…",
	Preparing:  "Getting the latest code…",
	Running:    "The coding agent is working…",
	Publishing: "Opening the pull request…",
	Done:       "Done",
	Failed:     "Failed",
	Cancelled:  "Cancelled",
}

// CardText is the card's Markdown. The coding agent's text is untrusted: it goes in a quote, without mentions.
func CardText(t *taskRow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Code task** · %s\n%s\n\n", t.Repository, title(t.Brief))
	fmt.Fprintf(&b, "Status: %s", statusText[t.Status])
	if t.PullURL != nil && t.PullNumber != nil {
		fmt.Fprintf(&b, "\nPull request: [#%d](%s) on branch `%s` · %d files, +%d −%d", *t.PullNumber, *t.PullURL,
			deref(t.Branch), t.FilesChanged, t.Additions, t.Deletions)
	}
	if t.Error != nil {
		fmt.Fprintf(&b, "\n%s", *t.Error)
	}
	if t.Result != nil && strings.TrimSpace(*t.Result) != "" {
		text := strings.NewReplacer("<@", "<​@", "@here", "@​here", "@channel", "@​channel").
			Replace(strings.TrimSpace(*t.Result))
		if utf8.RuneCountInString(text) > 1500 {
			text = string([]rune(text)[:1500]) + "…"
		}
		b.WriteString("\n\nThe coding agent's summary:\n> " + strings.ReplaceAll(text, "\n", "\n> "))
	}
	if t.Status == Done || t.Status == Failed {
		b.WriteString("\n\nMerging stays your step: review the pull request on GitHub or in Orbit.")
	}
	return b.String()
}

func deref(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// postCard posts the card in the task's thread as the agent (no push: the last edit notifies).
func (s *Service) postCard(ctx context.Context, t *taskRow) {
	if s.chat == nil || t.ConversationID == nil || t.AgentUserID == nil {
		return
	}
	conversation, err := id.Parse(*t.ConversationID)
	if err != nil {
		return
	}
	input := chat.SendInput{ConversationID: conversation, Body: CardText(t), Nonce: "code-task:" + t.ID.String()}
	if t.RootMessageID != nil {
		if root, err := id.Parse(*t.RootMessageID); err == nil {
			input.ThreadRootID = &root
		}
	}
	message, err := s.chat.Send(ctx, t.WorkspaceID, *t.AgentUserID, input, false)
	if err != nil {
		slog.Warn("code task card", "error", err.Error())
		return
	}
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE code_tasks SET message_id = $1 WHERE id = $2", message.ID,
		t.ID); err != nil {
		slog.Warn("code task card", "error", err.Error())
	}
}

// editCard shows the task's new state; the end notifies the thread.
func (s *Service) editCard(ctx context.Context, t *taskRow) {
	if s.chat == nil || t.Message == nil || t.AgentUserID == nil {
		return
	}
	message, err := id.Parse(*t.Message)
	if err != nil {
		return
	}
	if err := s.chat.EditAgentMessage(ctx, t.WorkspaceID, *t.AgentUserID, message, CardText(t), nil,
		isOver(t.Status)); err != nil {
		slog.Warn("code task card", "error", err.Error())
	}
}
