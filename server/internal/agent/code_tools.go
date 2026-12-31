package agent

// code_tools.go: the code workspace tools (.ai/project-vms.md): code_task, code_task_status, code_task_cancel,
// repo_read_file and repo_search through POST …/agent-tools/code, for agent sessions of the driver of a running
// thread. The work is package codevm's (CodeWorkspaces, plugged in by the app wiring). code_task pushes a new branch
// and opens a pull request on GitHub, so it asks the driver as a risky step (it sends outside Orbit).

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/coollabsio/orbit/server/internal/agent/agentctx"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// CodeTools are the tools of the code workspace route.
var CodeTools = []string{"code_task", "code_task_status", "code_task_cancel", "repo_read_file", "repo_search"}

// CodeWorkspaces is the code workspace backend; nil: none.
type CodeWorkspaces interface {
	// Projects are the projects of the workspace with a code workspace that user can see.
	Projects(ctx context.Context, workspaceID, user id.ID) ([]CodeProject, error)
	// CheckStart: whether user may start a task in the project now; refusal is the reason for the agent.
	CheckStart(ctx context.Context, workspaceID, user, project id.ID) (repository string, refusal string, err error)
	// StartTask queues the task and posts its card in the thread.
	StartTask(ctx context.Context, request CodeTaskRequest) (*CodeTask, string, error)
	// Task and CancelTask: a task of a project user can see; refusal when not.
	Task(ctx context.Context, workspaceID, user, task id.ID) (*CodeTask, string, error)
	CancelTask(ctx context.Context, workspaceID, user, task id.ID) (*CodeTask, string, error)
	// ReadFile and Search read the project's repository on GitHub (the default branch, or ref).
	ReadFile(ctx context.Context, workspaceID, user, project id.ID, path, ref string) (*CodeFile, string, error)
	Search(ctx context.Context, workspaceID, user, project id.ID, query string) ([]CodeSearchHit, string, error)
}

// CodeProject is a project with a code workspace.
type CodeProject struct {
	ID         string `json:"project_id"`
	Name       string `json:"name"`
	Repository string `json:"repository"`
	VMStatus   string `json:"vm_status"`
}

// CodeTaskRequest is a code_task call after its approval.
type CodeTaskRequest struct {
	WorkspaceID, UserID, ProjectID id.ID
	// AgentUserID: the agent's user (the bot for the default agent).
	AgentUserID    id.ID
	ConversationID id.ID
	RootMessageID  *id.ID
	Title, Brief   string
}

// CodeTask is a task as the agent reads it.
type CodeTask struct {
	ID           string  `json:"task_id"`
	ProjectID    string  `json:"project_id"`
	Repository   string  `json:"repository"`
	Title        string  `json:"title"`
	Status       string  `json:"status"`
	Branch       *string `json:"branch"`
	PullNumber   *int64  `json:"pull_number"`
	PullURL      *string `json:"pull_url"`
	FilesChanged int64   `json:"files_changed"`
	Additions    int64   `json:"additions"`
	Deletions    int64   `json:"deletions"`
	// Result is the coding agent's own summary: text from the VM, untrusted.
	Result    *string `json:"result"`
	Error     *string `json:"error"`
	CostUSD   float64 `json:"model_cost_usd"`
	CreatedAt int64   `json:"created_at"`
}

// CodeFile is one file of a repository.
type CodeFile struct {
	Path      string `json:"path"`
	Ref       string `json:"ref"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// CodeSearchHit is one file that matches a search.
type CodeSearchHit struct {
	Path      string   `json:"path"`
	Fragments []string `json:"fragments"`
}

// SetCodeWorkspaces plugs in the code workspace backend (app wiring).
func (s *Service) SetCodeWorkspaces(code CodeWorkspaces) { s.code = code }

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		r.HandleUndocumented("POST /api/v1/workspaces/{workspace_id}/agent-tools/code", s.codeCall)
	})
}

type codeCallBody struct {
	Tool           string          `json:"tool"`
	Arguments      json.RawMessage `json:"arguments" default:""`
	ConversationID string          `json:"conversation_id"`
	RootMessageID  *string         `json:"root_message_id"`
}

// codeArgs are the arguments of every code tool (each uses some).
type codeArgs struct {
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id"`
	Title     string `json:"title"`
	Brief     string `json:"brief"`
	Path      string `json:"path"`
	Ref       string `json:"ref"`
	Query     string `json:"query"`
}

func codeAnswer(c *httpx.Ctx, value any, refusal string) error {
	if refusal != "" {
		return refusedJSON(c, refusal)
	}
	return c.OK(map[string]any{"status": "ok", "result": value})
}

func (s *Service) codeCall(c *httpx.Ctx) error {
	var body codeCallBody
	if !axumJSON(c, &body) {
		return nil
	}
	driver, err := s.DriverOf(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	scope := agentctx.Of(ctx)
	if !slices.Contains(CodeTools, body.Tool) {
		return refusedJSON(c, "Unknown code tool.")
	}
	// A custom agent runs only the code tools it has.
	if scope != nil && scope.Tools != nil && !slices.Contains(scope.Tools, body.Tool) {
		return refusedJSON(c, "This agent's tools do not include "+body.Tool+".")
	}
	if err := RequireRunning(ctx, s.db.Pool(), driver.WorkspaceID, driver.UserID, body.ConversationID,
		body.RootMessageID); err != nil {
		return err
	}
	if s.code == nil {
		return refusedJSON(c, "Code workspaces are not available on this server.")
	}
	arguments, ok := (&toolCallBody{Arguments: body.Arguments}).argumentsObject()
	var args codeArgs
	if !ok || !strictObject(arguments, &args) {
		return refusedJSON(c, "The arguments do not fit "+body.Tool+".")
	}
	parse := func(text string) (id.ID, bool) {
		value, err := id.Parse(strings.TrimSpace(text))
		return value, err == nil
	}
	switch body.Tool {
	case "code_task_status":
		if args.TaskID == "" {
			projects, err := s.code.Projects(ctx, driver.WorkspaceID, driver.UserID)
			if err != nil {
				return unavailable(err)
			}
			return codeAnswer(c, map[string]any{"projects_with_code_workspace": projects}, "")
		}
		task, ok := parse(args.TaskID)
		if !ok {
			return refusedJSON(c, "That code task is not available.")
		}
		found, refusal, err := s.code.Task(ctx, driver.WorkspaceID, driver.UserID, task)
		if err != nil {
			return unavailable(err)
		}
		return codeAnswer(c, found, refusal)
	case "code_task_cancel":
		task, ok := parse(args.TaskID)
		if !ok {
			return refusedJSON(c, "That code task is not available.")
		}
		if scope != nil && scope.DryRun {
			return c.OK(map[string]any{"status": "dry_run", "action": "Cancel code task " + args.TaskID})
		}
		found, refusal, err := s.code.CancelTask(ctx, driver.WorkspaceID, driver.UserID, task)
		if err != nil {
			return unavailable(err)
		}
		return codeAnswer(c, found, refusal)
	}
	project, ok := parse(args.ProjectID)
	if !ok {
		return refusedJSON(c, "Give the project_id of a project with a code workspace (code_task_status lists them).")
	}
	switch body.Tool {
	case "repo_read_file":
		file, refusal, err := s.code.ReadFile(ctx, driver.WorkspaceID, driver.UserID, project, args.Path, args.Ref)
		if err != nil {
			return unavailable(err)
		}
		return codeAnswer(c, file, refusal)
	case "repo_search":
		hits, refusal, err := s.code.Search(ctx, driver.WorkspaceID, driver.UserID, project, args.Query)
		if err != nil {
			return unavailable(err)
		}
		return codeAnswer(c, map[string]any{"files": hits}, refusal)
	}
	// code_task: checked first, so nobody is asked about a task that cannot start.
	repository, refusal, err := s.code.CheckStart(ctx, driver.WorkspaceID, driver.UserID, project)
	if err != nil {
		return unavailable(err)
	}
	if refusal != "" {
		return refusedJSON(c, refusal)
	}
	brief := strings.TrimSpace(args.Brief)
	if brief == "" {
		return refusedJSON(c, "Give a brief: what to change, where, and how to check it.")
	}
	if scope != nil && scope.DryRun {
		return c.OK(map[string]any{"status": "dry_run", "action": "Code task in " + repository})
	}
	// It pushes a branch and opens a pull request on GitHub: it sends outside Orbit.
	policy := OrbitPolicy(driver.WorkspaceID, "code_task", "Code tasks (a pull request on a new branch)", RiskSends)
	conversationID, ok := parse(body.ConversationID)
	if !ok {
		return refusedJSON(c, "The conversation is not valid.")
	}
	approval, err := Approve(ctx, s.db, ApprovesDrive(driver.WorkspaceID.String()), driver.UserID, body.ConversationID,
		body.RootMessageID, "code_task", Hash(Canonical(arguments)), policy)
	if err != nil {
		return unavailable(err)
	}
	if !approval.Granted {
		title := strings.TrimSpace(args.Title)
		if title == "" {
			title, _, _ = strings.Cut(brief, "\n")
		}
		return c.OK(policy.Question(map[string]any{"status": "approval_required", "approval_id": approval.ID,
			"action": "Start a code task in " + repository + " on its project VM: a coding agent changes the code, " +
				"and Orbit opens a pull request on a new branch (never the default branch; merging stays yours). " +
				"Task: " + clipText(title, 200), "expires_at": approval.ExpiresAt}))
	}
	agentUser := driver.Agent
	if agentUser == nil {
		if agentUser, err = BotUserID(ctx, s.db.Pool()); err != nil || agentUser == nil {
			return unavailable(errors.Join(err, errors.New("the default agent has no bot user")))
		}
	}
	request := CodeTaskRequest{WorkspaceID: driver.WorkspaceID, UserID: driver.UserID, ProjectID: project,
		AgentUserID: *agentUser, ConversationID: conversationID, Title: args.Title, Brief: brief}
	if body.RootMessageID != nil {
		if root, ok := parse(*body.RootMessageID); ok {
			request.RootMessageID = &root
		}
	}
	task, refusal, err := s.code.StartTask(ctx, request)
	if err != nil {
		return unavailable(err)
	}
	return codeAnswer(c, task, refusal)
}
