// Package codevm is Project VMs (.ai/project-vms.md): a GitHub-connected project's own exe.dev standalone VM where a
// coding agent (Claude Code, headless) works on a brief. Orbit drives the VM over exe.dev's API, reads the change,
// and makes the commit, the new branch and the pull request itself with a GitHub App token that never goes to the VM.
package codevm

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/chat"
	"github.com/coollabsio/orbit/server/internal/github"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
	"github.com/coollabsio/orbit/server/internal/session"
)

// Options are the service's parts.
type Options struct {
	DB       *db.Database
	Auth     *session.Authenticator
	Identity *identity.Store
	AppKey   *[32]byte
	Github   *github.Client
	Chat     *chat.AgentChat
	Agent    *agent.Service
	// Origin is where VMs reach Orbit's model proxy (the app origin outside a login gateway, else the public one).
	Origin string
	// NewHost is the exe.dev client for a key; nil: the real API. Tests give a fake.
	NewHost func(key string) Host
}

// Service is the code workspaces of this server.
type Service struct {
	db       *db.Database
	auth     *session.Authenticator
	identity *identity.Store
	appKey   *[32]byte
	github   *github.Client
	chat     *chat.AgentChat
	agent    *agent.Service
	origin   string
	newHost  func(key string) Host
	now      func() int64
	// busy: tasks this process advances now (a step can take minutes).
	mu   sync.Mutex
	busy map[string]bool
}

// New is the service.
func New(o Options) *Service {
	newHost := o.NewHost
	if newHost == nil {
		newHost = func(key string) Host { return NewExeHost("", key) }
	}
	return &Service{db: o.DB, auth: o.Auth, identity: o.Identity, appKey: o.AppKey, github: o.Github, chat: o.Chat,
		agent: o.Agent, origin: strings.TrimRight(o.Origin, "/"), newHost: newHost,
		now: func() int64 { return int64(timestamp.Now()) }, busy: map[string]bool{}}
}

// Register adds the routes.
func Register(r *httpx.Router, s *Service) {
	r.HandleUndocumented("GET /api/v1/admin/settings/code-workspaces", s.adminView)
	r.HandleUndocumented("PUT /api/v1/admin/settings/code-workspaces", s.adminSave)
	r.HandleUndocumented("POST /api/v1/admin/settings/code-workspaces/test", s.adminTest)
	base := "/api/v1/workspaces/{workspace_id}/projects/{project_id}/code-workspace"
	r.HandleUndocumented("GET "+base, s.projectView)
	r.HandleUndocumented("PUT "+base, s.projectSave)
	r.HandleUndocumented("POST "+ProxyPath, s.modelProxy)
}

var errAgentSession = httpx.NewError(http.StatusForbidden, "forbidden", "Action forbidden",
	"Agents cannot change code workspace settings.")

// person is the caller's own session, never an agent's.
func (s *Service) person(c *httpx.Ctx) (*session.Session, error) {
	current, err := s.auth.Require(c)
	if err != nil {
		return nil, err
	}
	var found string
	err = s.db.Pool().QueryRowContext(c.Context(), "SELECT session_id FROM agent_sessions WHERE session_id = $1",
		current.ID).Scan(&found)
	if err == nil {
		return nil, errAgentSession
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, httpx.Internal(err)
	}
	return current, nil
}

func (s *Service) requireAdmin(c *httpx.Ctx) (id.ID, error) {
	current, err := s.person(c)
	if err != nil {
		return id.ID{}, err
	}
	admin, err := s.identity.IsInstallationAdmin(c.Context(), current.User.ID)
	if err != nil {
		return id.ID{}, httpx.Internal(err)
	}
	if !admin {
		return id.ID{}, httpx.NewError(http.StatusForbidden, "installation_admin_required",
			"Installation administrator required", "Only an installation administrator may do this.")
	}
	return current.User.ID, nil
}

// adminVM is one project VM in Admin → Code workspaces.
type adminVM struct {
	ProjectID    string  `json:"project_id"`
	ProjectName  string  `json:"project_name"`
	Workspace    string  `json:"workspace_name"`
	Repository   *string `json:"repository"`
	Name         string  `json:"vm_name"`
	Status       string  `json:"vm_status"`
	Enabled      bool    `json:"enabled"`
	LastActiveAt *int64  `json:"last_active_at"`
	Error        *string `json:"vm_error"`
}

func (s *Service) adminView(c *httpx.Ctx) error {
	if _, err := s.requireAdmin(c); err != nil {
		return err
	}
	ctx := c.Context()
	row, err := s.loadStored(ctx)
	if err != nil {
		return httpx.Internal(err)
	}
	hint := ""
	if _, key, err := s.active(ctx); err == nil && key != "" {
		hint = keyHint(key)
	}
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT code_projects.project_id, projects.name, workspaces.name, "+
		"github_project_connections.repository, code_projects.vm_name, code_projects.vm_status, code_projects.enabled, "+
		"code_projects.last_active_at, code_projects.vm_error FROM code_projects "+
		"JOIN projects ON projects.id = code_projects.project_id "+
		"JOIN workspaces ON workspaces.id = code_projects.workspace_id "+
		"LEFT JOIN github_project_connections ON github_project_connections.project_id = code_projects.project_id "+
		"ORDER BY workspaces.name, projects.name")
	if err != nil {
		return httpx.Internal(err)
	}
	defer rows.Close()
	vms := []adminVM{}
	for rows.Next() {
		var vm adminVM
		var enabled int64
		if err := rows.Scan(&vm.ProjectID, &vm.ProjectName, &vm.Workspace, &vm.Repository, &vm.Name, &vm.Status,
			&enabled, &vm.LastActiveAt, &vm.Error); err != nil {
			return httpx.Internal(err)
		}
		vm.Enabled = enabled == 1
		vms = append(vms, vm)
	}
	if err := rows.Err(); err != nil {
		return httpx.Internal(err)
	}
	var spent int64
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT CAST(COALESCE(SUM(cost_micros), 0) AS BIGINT) FROM code_vm_usage "+
		"WHERE month = $1", monthOf(s.now())).Scan(&spent); err != nil {
		return httpx.Internal(err)
	}
	return c.OK(map[string]any{"settings": row.Settings, "has_api_key": len(row.sealed) > 0, "api_key_hint": hint,
		"app_key": s.appKey != nil, "vms": vms, "month_cost_usd": usd(spent),
		"hourly_usd": usd(row.Size().HourlyMicros()), "tag": Tag,
		"key_command": "ssh exe.dev ssh-key generate-api-key --label=orbit-code --cmds=new,ls,ssh,pause,resume,rm " +
			"--tag=" + Tag + " --exp=365d"})
}

type adminBody struct {
	Enabled         bool  `json:"enabled"`
	CPU             int64 `json:"cpu" default:""`
	MemoryGB        int64 `json:"memory_gb" default:""`
	IdleMinutes     int64 `json:"idle_minutes" default:""`
	MonthlyCapCents int64 `json:"monthly_cap_cents" default:""`
	TaskMinutes     int64 `json:"task_minutes" default:""`
	TaskBudgetCents int64 `json:"task_budget_cents" default:""`
	// APIKey: absent keeps the key, "" removes it.
	APIKey *string `json:"api_key"`
}

func (s *Service) adminSave(c *httpx.Ctx) error {
	d := DefaultSettings()
	body := adminBody{CPU: d.CPU, MemoryGB: d.MemoryGB, IdleMinutes: d.IdleMinutes, MonthlyCapCents: d.MonthlyCapCents,
		TaskMinutes: d.TaskMinutes, TaskBudgetCents: d.TaskBudgetCents}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	actor, err := s.requireAdmin(c)
	if err != nil {
		return err
	}
	if body.APIKey != nil {
		trimmed := strings.TrimSpace(*body.APIKey)
		body.APIKey = &trimmed
	}
	settings := Settings{Enabled: body.Enabled, CPU: body.CPU, MemoryGB: body.MemoryGB, IdleMinutes: body.IdleMinutes,
		MonthlyCapCents: body.MonthlyCapCents, TaskMinutes: body.TaskMinutes, TaskBudgetCents: body.TaskBudgetCents}
	if err := s.SaveSettings(c.Context(), actor, settings, body.APIKey, c.RequestID()); err != nil {
		var invalid *InvalidError
		if errors.As(err, &invalid) {
			return httpx.Validation(invalid.Field)
		}
		return httpx.Internal(err)
	}
	return s.adminView(c)
}

// adminTest tries the saved key with `ls`.
func (s *Service) adminTest(c *httpx.Ctx) error {
	if _, err := s.requireAdmin(c); err != nil {
		return err
	}
	row, err := s.loadStored(c.Context())
	if err != nil {
		return httpx.Internal(err)
	}
	if len(row.sealed) == 0 || s.appKey == nil {
		return c.OK(map[string]any{"ok": false, "detail": "No exe.dev key is saved."})
	}
	key, err := s.openKey(row.sealed)
	if err != nil {
		return c.OK(map[string]any{"ok": false, "detail": "The saved key cannot be read (the app key changed?)."})
	}
	if err := s.newHost(key).Check(c.Context()); err != nil {
		return c.OK(map[string]any{"ok": false, "detail": err.Error()})
	}
	return c.OK(map[string]any{"ok": true, "detail": "exe.dev accepted the key."})
}

// ---------------------------------------------------------------------------------------------
// Project settings → GitHub → Code workspace

// project is a project as the caller sees it, with its connection and code workspace.
type project struct {
	workspaceID, projectID id.ID
	canManage              bool
	repository             *string
	installation           *int64
	row                    *projectRow
}

// projectRow is a code_projects row.
type projectRow struct {
	Enabled       bool
	SetupScript   string
	VMName        string
	VMStatus      string
	RunnerVersion int64
	SetupHash     string
	LastActiveAt  *int64
	RunningSince  *int64
	MeteredAt     *int64
	VMError       *string
}

var errProjectNotFound = httpx.NewError(http.StatusNotFound, "project_not_found", "Project not found",
	"The project was not found.")

// loadProject checks that user may see the project in the workspace (IDOR: a project of another workspace, or a
// private one they are not in, is "not found"), and that they are a member who is not a guest.
func (s *Service) loadProject(ctx context.Context, workspace, projectText string, user id.ID) (*project, error) {
	workspaceID, err := id.Parse(workspace)
	if err != nil {
		return nil, errProjectNotFound
	}
	projectID, err := id.Parse(projectText)
	if err != nil {
		return nil, errProjectNotFound
	}
	pool := s.db.Pool()
	actor, err := access.Actor(ctx, pool, workspaceID, user)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	if actor == nil {
		return nil, errProjectNotFound
	}
	var exists db.Flag
	if err := pool.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1 AND workspace_id = $2 "+
		"AND deleted_at IS NULL AND "+access.UserSeesProjectSQL("projects.id", "$3")+")", projectID, workspaceID,
		user.String()).Scan(&exists); err != nil {
		return nil, httpx.Internal(err)
	}
	if !exists {
		return nil, errProjectNotFound
	}
	p := &project{workspaceID: workspaceID, projectID: projectID, canManage: actor.Can(policy.IntegrationsManage)}
	err = pool.QueryRowContext(ctx, "SELECT repository, installation_id FROM github_project_connections "+
		"WHERE project_id = $1 AND workspace_id = $2", projectID, workspaceID).Scan(&p.repository, &p.installation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, httpx.Internal(err)
	}
	if p.row, err = s.projectRow(ctx, pool, projectID); err != nil {
		return nil, httpx.Internal(err)
	}
	return p, nil
}

func (s *Service) projectRow(ctx context.Context, q db.Querier, projectID id.ID) (*projectRow, error) {
	row := &projectRow{}
	var enabled int64
	err := q.QueryRowContext(ctx, "SELECT enabled, setup_script, vm_name, vm_status, runner_version, setup_hash, "+
		"last_active_at, running_since, metered_at, vm_error FROM code_projects WHERE project_id = $1", projectID).Scan(
		&enabled, &row.SetupScript, &row.VMName, &row.VMStatus, &row.RunnerVersion, &row.SetupHash, &row.LastActiveAt,
		&row.RunningSince, &row.MeteredAt, &row.VMError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	row.Enabled = enabled == 1
	return row, nil
}

// VMName is the project's VM name: orbit- and the end of its id (ids are 32 hex digits, time first).
func VMName(projectID id.ID) string {
	text := strings.ToLower(strings.ReplaceAll(projectID.String(), "-", ""))
	if len(text) > 12 {
		text = text[len(text)-12:]
	}
	return "orbit-" + text
}

func (s *Service) projectView(c *httpx.Ctx) error {
	current, err := s.auth.Require(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	p, err := s.loadProject(ctx, c.Path("workspace_id"), c.Path("project_id"), current.User.ID)
	if err != nil {
		return err
	}
	return s.writeProjectView(c, p)
}

func (s *Service) writeProjectView(c *httpx.Ctx, p *project) error {
	ctx := c.Context()
	settings, key, err := s.active(ctx)
	if err != nil && !errors.Is(err, errNoKey) {
		return httpx.Internal(err)
	}
	view := map[string]any{"available": key != "", "connected": p.repository != nil, "repository": p.repository,
		"enabled": false, "vm_status": "none", "last_active_at": nil, "vm_error": nil, "can_manage": p.canManage,
		"hourly_usd": usd(settings.Size().HourlyMicros()), "cap_usd": usd(settings.MonthlyCapCents * 10_000)}
	if p.row != nil {
		view["enabled"], view["vm_status"], view["last_active_at"] = p.row.Enabled, p.row.VMStatus, p.row.LastActiveAt
		if p.canManage {
			view["vm_error"] = p.row.VMError
		}
	}
	if p.canManage {
		script := ""
		if p.row != nil {
			script = p.row.SetupScript
		}
		view["setup_script"] = script
	}
	spent, err := monthCost(ctx, s.db.Pool(), p.workspaceID, monthOf(s.now()))
	if err != nil {
		return httpx.Internal(err)
	}
	view["month_cost_usd"] = usd(spent)
	last, err := s.lastTask(ctx, p.projectID)
	if err != nil {
		return httpx.Internal(err)
	}
	view["last_task"] = last
	return c.OK(view)
}

type projectBody struct {
	Enabled     bool    `json:"enabled"`
	SetupScript *string `json:"setup_script" default:""`
}

func (s *Service) projectSave(c *httpx.Ctx) error {
	var body projectBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	current, err := s.person(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	p, err := s.loadProject(ctx, c.Path("workspace_id"), c.Path("project_id"), current.User.ID)
	if err != nil {
		return err
	}
	if !p.canManage {
		return httpx.NewError(http.StatusForbidden, "code_workspace_manager_required", "Manager required",
			"Only workspace owners and admins can change the code workspace.")
	}
	script := ""
	if p.row != nil {
		script = p.row.SetupScript
	}
	if body.SetupScript != nil {
		script = strings.ReplaceAll(*body.SetupScript, "\r\n", "\n")
		if len(script) > 8000 {
			return httpx.Validation("setup_script")
		}
	}
	if body.Enabled {
		_, key, err := s.active(ctx)
		if err != nil && !errors.Is(err, errNoKey) {
			return httpx.Internal(err)
		}
		if key == "" {
			return httpx.NewError(http.StatusConflict, "code_workspaces_off", "Code workspaces are off",
				"An installation admin must turn on code workspaces and save the exe.dev key (Admin → Code workspaces).")
		}
		if p.repository == nil {
			return httpx.NewError(http.StatusConflict, "github_not_connected", "No GitHub repository",
				"Connect a GitHub repository to this project first.")
		}
	}
	enabled := int64(0)
	if body.Enabled {
		enabled = 1
	}
	now := s.now()
	tx, err := s.db.WorkspaceTransaction(ctx, p.workspaceID.String())
	if err != nil {
		return httpx.Internal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO code_projects (project_id, workspace_id, enabled, setup_script, "+
		"vm_name, updated_at, updated_by) VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (project_id) DO UPDATE SET "+
		"enabled = excluded.enabled, setup_script = excluded.setup_script, updated_at = excluded.updated_at, "+
		"updated_by = excluded.updated_by", p.projectID, p.workspaceID, enabled, script, VMName(p.projectID), now,
		current.User.ID); err != nil {
		return httpx.Internal(err)
	}
	if !body.Enabled {
		// Turning it off stops the tasks; the loop deletes the VM.
		if _, err := tx.ExecContext(ctx, "UPDATE code_tasks SET cancel_requested = 1, next_step_at = $1, updated_at = $1 "+
			"WHERE project_id = $2 AND status NOT IN ('done', 'failed', 'cancelled')", now, p.projectID); err != nil {
			return httpx.Internal(err)
		}
	}
	if err := audit.Record(ctx, tx, p.workspaceID, audit.Entry{ActorID: &current.User.ID,
		Action: "project.code_workspace_updated", Outcome: audit.Success, ResourceType: "project",
		ResourceID: &p.projectID, RequestID: c.RequestID(),
		Metadata: map[string]any{"enabled": body.Enabled, "setup_script": script != ""}, Now: timestamp.Millis(now)}); err != nil {
		return httpx.Internal(err)
	}
	if err := tx.Commit(); err != nil {
		return httpx.Internal(err)
	}
	if p.row, err = s.projectRow(ctx, s.db.Pool(), p.projectID); err != nil {
		return httpx.Internal(err)
	}
	return s.writeProjectView(c, p)
}

func ptr[T any](value T) *T { return &value }

// usd is micro-dollars as dollars with 4 decimals ($0.105 an hour stays $0.105).
func usd(micros int64) float64 { return math.Round(float64(micros)/100) / 10_000 }
