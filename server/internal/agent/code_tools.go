package agent

// code_tools.go: the code workspace tools (.ai/project-vms.md): code_task, code_task_status, code_task_cancel,
// repo_read_file and repo_search through POST …/agent-tools/code, for agent sessions of the driver of a running
// thread. The work is package codevm's (CodeWorkspaces, plugged in by the app wiring). code_task pushes a new branch
// and opens a pull request on GitHub, so it asks the driver as a risky step (it sends outside Orbit).

import (
	"context"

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
