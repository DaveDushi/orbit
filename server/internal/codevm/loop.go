package codevm

// loop.go: the code-vms service. Every round (10 s) it meters running VMs, deletes the VMs of projects that turned
// the code workspace off or lost their GitHub connection, pauses VMs at the monthly cap or after the idle time, and
// moves each due task one step. exe.dev and GitHub calls happen outside write transactions; a task is claimed with a
// lease on next_step_at (one atomic UPDATE), so two servers never run the same step. A transient error (exe.dev busy,
// a lock timeout) waits for a later round; it never stops the server.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/orbit/server/internal/agent"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
)

const (
	roundEvery = 10 * time.Second
	// lease: a claimed step is not claimed again for this long (a clone or a VM start can take minutes).
	lease = 20 * time.Minute
	// pollEvery: how often a running task's state is read on the VM.
	pollEvery = 15 * time.Second
	// stepGiveUp: a task that cannot pass one step (exe.dev busy, the VM does not start) fails after this long.
	stepGiveUp = 30 * time.Minute
	// meterEvery: how often running VMs' seconds are added to the month.
	meterEvery = 60 * time.Second
	// maxParallel: steps this server runs at the same time.
	maxParallel = 4
)

// Run is the service: a round every 10 seconds until ctx ends.
func (s *Service) Run(ctx context.Context) error {
	ticker := time.NewTicker(roundEvery)
	defer ticker.Stop()
	var steps sync.WaitGroup
	defer steps.Wait()
	for {
		s.Round(ctx, &steps)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Round is one round; steps runs the task steps it starts (tests wait for it).
func (s *Service) Round(ctx context.Context, steps *sync.WaitGroup) {
	settings, key, err := s.active(ctx)
	if err != nil {
		if !errors.Is(err, errNoKey) {
			s.warn("settings", err)
			return
		}
	}
	if err := s.meter(ctx, settings); err != nil {
		s.warn("meter", err)
	}
	if key == "" {
		// Off: tasks cannot go on; VMs stay as they are (paused VMs cost only disk) until the key is back.
		if err := s.failActive(ctx, offText); err != nil {
			s.warn("off", err)
		}
		return
	}
	host := s.newHost(key)
	if err := s.housekeeping(ctx, host, settings); err != nil {
		s.warn("housekeeping", err)
	}
	if err := s.advanceDue(ctx, host, settings, steps); err != nil {
		s.warn("tasks", err)
	}
}

func (s *Service) warn(what string, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	slog.Warn("code workspaces: "+what, "error", err.Error())
}

func (s *Service) openKey(sealed []byte) (string, error) {
	if s.appKey == nil {
		return "", errNoKey
	}
	return secretbox.DecryptSecret(s.appKey, sealed)
}

// ---------------------------------------------------------------------------------------------
// VMs

// vmRow is a project VM the loop looks at.
type vmRow struct {
	projectID, workspaceID id.ID
	name, status           string
	enabled, connected     bool
	runningSince           *int64
	meteredAt              *int64
	lastActiveAt           *int64
}

func (s *Service) vms(ctx context.Context, where string, args ...any) ([]vmRow, error) {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT code_projects.project_id, code_projects.workspace_id, vm_name, "+
		"vm_status, enabled, github_project_connections.project_id IS NOT NULL, running_since, metered_at, "+
		"last_active_at FROM code_projects LEFT JOIN github_project_connections ON "+
		"github_project_connections.project_id = code_projects.project_id WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []vmRow
	for rows.Next() {
		var vm vmRow
		var enabled int64
		var connected db.Flag
		if err := rows.Scan(&vm.projectID, &vm.workspaceID, &vm.name, &vm.status, &enabled, &connected,
			&vm.runningSince, &vm.meteredAt, &vm.lastActiveAt); err != nil {
			return nil, err
		}
		vm.enabled, vm.connected = enabled == 1, bool(connected)
		list = append(list, vm)
	}
	return list, rows.Err()
}

// meter adds each running VM's seconds since it was last metered to its workspace's month (at most every minute).
func (s *Service) meter(ctx context.Context, settings Settings) error {
	now := s.now()
	list, err := s.vms(ctx, "running_since IS NOT NULL AND (metered_at IS NULL OR metered_at <= $1)",
		now-meterEvery.Milliseconds())
	if err != nil {
		return err
	}
	for _, vm := range list {
		if err := s.meterOne(ctx, vm, settings, now, false); err != nil {
			return err
		}
	}
	return nil
}

// meterOne meters one VM up to now; stop ends its running time (it paused or went).
func (s *Service) meterOne(ctx context.Context, vm vmRow, settings Settings, now int64, stop bool) error {
	if vm.runningSince == nil {
		return nil
	}
	from := *vm.runningSince
	if vm.meteredAt != nil && *vm.meteredAt > from {
		from = *vm.meteredAt
	}
	seconds := max(now-from, 0) / 1000
	cost := seconds * settings.Size().HourlyMicros() / 3600
	tx, err := s.db.WorkspaceTransaction(ctx, vm.workspaceID.String())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO code_vm_usage (workspace_id, month, seconds, cost_micros) "+
		"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id, month) DO UPDATE SET "+
		"seconds = code_vm_usage.seconds + excluded.seconds, cost_micros = code_vm_usage.cost_micros + excluded.cost_micros",
		vm.workspaceID, monthOf(now), seconds, cost); err != nil {
		return err
	}
	// The metered time ends on a whole second, so no time is lost between rounds.
	meteredAt := from + seconds*1000
	if stop {
		_, err = tx.ExecContext(ctx, "UPDATE code_projects SET running_since = NULL, metered_at = NULL WHERE project_id = $1",
			vm.projectID)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE code_projects SET metered_at = $1 WHERE project_id = $2", meteredAt, vm.projectID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// setVM writes a VM's status (and error); running starts its metered time, any other status meters and ends it.
func (s *Service) setVM(ctx context.Context, vm vmRow, settings Settings, status string, vmError *string) error {
	now := s.now()
	if status != StateRunning && vm.runningSince != nil {
		if err := s.meterOne(ctx, vm, settings, now, true); err != nil {
			return err
		}
	}
	query := "UPDATE code_projects SET vm_status = $1, vm_error = $2, updated_at = $3"
	if status == StateRunning {
		query += ", running_since = COALESCE(running_since, $3), last_active_at = $3"
	}
	if status == "none" {
		query += ", runner_version = 0, setup_hash = ''"
	}
	_, err := s.db.Pool().ExecContext(ctx, query+" WHERE project_id = $4", status, vmError, now, vm.projectID)
	return err
}

// housekeeping deletes the VMs of projects without a code workspace, and pauses VMs at the cap or idle.
func (s *Service) housekeeping(ctx context.Context, host Host, settings Settings) error {
	gone, err := s.vms(ctx, "vm_status <> 'none' AND (code_projects.enabled = 0 OR github_project_connections.project_id IS NULL)")
	if err != nil {
		return err
	}
	for _, vm := range gone {
		if err := s.cancelProjectTasks(ctx, host, vm, "The code workspace was turned off or GitHub was disconnected."); err != nil {
			return err
		}
		if err := host.Remove(ctx, vm.name); err != nil {
			if state, stateErr := host.State(ctx, vm.name); stateErr != nil || state != StateMissing {
				s.warn("delete "+vm.name, err)
				continue
			}
		}
		if err := s.setVM(ctx, vm, settings, "none", nil); err != nil {
			return err
		}
		slog.Info("code workspaces: VM deleted", "vm", vm.name)
	}
	now := s.now()
	running, err := s.vms(ctx, "vm_status = 'running'")
	if err != nil {
		return err
	}
	for _, vm := range running {
		spent, err := monthCost(ctx, s.db.Pool(), vm.workspaceID, monthOf(now))
		if err != nil {
			return err
		}
		atCap := spent >= settings.MonthlyCapCents*10_000
		busy, err := s.projectBusy(ctx, vm.projectID)
		if err != nil {
			return err
		}
		idle := !busy && vm.lastActiveAt != nil && now-*vm.lastActiveAt > settings.IdleMinutes*60_000
		if !atCap && !idle {
			continue
		}
		if atCap && busy {
			if err := s.cancelProjectTasks(ctx, host, vm, capText); err != nil {
				return err
			}
		}
		if err := host.Pause(ctx, vm.name); err != nil {
			s.warn("pause "+vm.name, err)
			continue
		}
		if err := s.setVM(ctx, vm, settings, StatePaused, nil); err != nil {
			return err
		}
		slog.Info("code workspaces: VM paused", "vm", vm.name, "cap", atCap)
	}
	return nil
}

// projectBusy: the project has a task past the queue.
func (s *Service) projectBusy(ctx context.Context, projectID id.ID) (bool, error) {
	var busy db.Flag
	err := s.db.Pool().QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM code_tasks WHERE project_id = $1 AND "+
		"status IN ('starting', 'preparing', 'running', 'publishing'))", projectID).Scan(&busy)
	return bool(busy), err
}

// cancelProjectTasks ends the project's open tasks with reason (and stops the coding agent when one runs).
func (s *Service) cancelProjectTasks(ctx context.Context, host Host, vm vmRow, reason string) error {
	rows, err := s.db.Pool().QueryContext(ctx, "SELECT "+taskColumns+" FROM code_tasks WHERE project_id = $1 AND "+
		activeSQL, vm.projectID)
	if err != nil {
		return err
	}
	var tasks []*taskRow
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return err
		}
		tasks = append(tasks, task)
	}
	rows.Close()
	for _, task := range tasks {
		if task.Status == Running && host != nil {
			_ = Cancel(ctx, host, vm.name, task.ID.String())
		}
		if err := s.finish(ctx, task, Cancelled, &reason); err != nil {
			return err
		}
	}
	return nil
}

// failActive fails every open task (code workspaces are off).
func (s *Service) failActive(ctx context.Context, reason string) error {
	ids, err := s.dueIDs(ctx, "SELECT id FROM code_tasks WHERE "+activeSQL+" LIMIT 200")
	if err != nil {
		return err
	}
	for _, taskID := range ids {
		task, err := s.loadTask(ctx, s.db.Pool(), taskID)
		if err != nil {
			return err
		}
		if task != nil && !isOver(task.Status) {
			if err := s.finish(ctx, task, Failed, &reason); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) dueIDs(ctx context.Context, query string, args ...any) ([]id.ID, error) {
	rows, err := s.db.Pool().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []id.ID
	for rows.Next() {
		var taskID id.ID
		if err := rows.Scan(&taskID); err != nil {
			return nil, err
		}
		ids = append(ids, taskID)
	}
	return ids, rows.Err()
}

// ---------------------------------------------------------------------------------------------
// Tasks

// advanceDue claims due tasks and runs their next step in the background.
func (s *Service) advanceDue(ctx context.Context, host Host, settings Settings, steps *sync.WaitGroup) error {
	now := s.now()
	ids, err := s.dueIDs(ctx, "SELECT id FROM code_tasks WHERE "+activeSQL+" AND next_step_at <= $1 "+
		"ORDER BY next_step_at LIMIT 50", now)
	if err != nil {
		return err
	}
	for _, taskID := range ids {
		key := taskID.String()
		s.mu.Lock()
		if s.busy[key] || len(s.busy) >= maxParallel {
			s.mu.Unlock()
			continue
		}
		s.mu.Unlock()
		claimed, err := s.claim(ctx, taskID, now)
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		s.mu.Lock()
		s.busy[key] = true
		s.mu.Unlock()
		steps.Add(1)
		go func() {
			defer steps.Done()
			defer func() { s.mu.Lock(); delete(s.busy, key); s.mu.Unlock() }()
			if err := s.step(ctx, host, settings, taskID); err != nil {
				s.warn("task "+key, err)
			}
		}()
	}
	return nil
}

// claim moves the task's next step a lease ahead, if no one else did it first.
func (s *Service) claim(ctx context.Context, taskID id.ID, now int64) (bool, error) {
	result, err := s.db.Pool().ExecContext(ctx, "UPDATE code_tasks SET next_step_at = $1 WHERE id = $2 AND "+
		"next_step_at <= $3 AND "+activeSQL, now+lease.Milliseconds(), taskID, now)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// later sets the task's next step; the task stays where it is.
func (s *Service) later(ctx context.Context, task *taskRow, wait time.Duration) error {
	_, err := s.db.Pool().ExecContext(ctx, "UPDATE code_tasks SET next_step_at = $1 WHERE id = $2", s.now()+wait.Milliseconds(),
		task.ID)
	return err
}

// move puts the task in a new status (next step now) and shows it on the card.
func (s *Service) move(ctx context.Context, task *taskRow, status string, set string, args ...any) error {
	now := s.now()
	query := "UPDATE code_tasks SET status = $1, next_step_at = $2, updated_at = $2"
	if set != "" {
		query += ", " + set
	}
	all := append([]any{status, now}, args...)
	all = append(all, task.ID)
	if _, err := s.db.Pool().ExecContext(ctx, query+fmt.Sprintf(" WHERE id = $%d", len(all)), all...); err != nil {
		return err
	}
	fresh, err := s.loadTask(ctx, s.db.Pool(), task.ID)
	if err != nil || fresh == nil {
		return err
	}
	*task = *fresh
	s.editCard(ctx, task)
	return nil
}

// finish ends a task: its model token stops working, the VM's idle time starts.
func (s *Service) finish(ctx context.Context, task *taskRow, status string, reason *string) error {
	now := s.now()
	if err := s.move(ctx, task, status, "error = COALESCE($3, error), finished_at = $4, model_token_hash = NULL, "+
		"model_token_expires_at = NULL", reason, now); err != nil {
		return err
	}
	_, err := s.db.Pool().ExecContext(ctx, "UPDATE code_projects SET last_active_at = $1 WHERE project_id = $2", now,
		task.ProjectID)
	return err
}

// stepFailed: a step's error. A transient one waits (until stepGiveUp in the same status); another fails the task.
func (s *Service) stepFailed(ctx context.Context, task *taskRow, what string, err error) error {
	if IsTransient(err) && s.now()-task.UpdatedAt < stepGiveUp.Milliseconds() {
		slog.Info("code workspaces: retry later", "task", task.ID.String(), "step", what, "error", err.Error())
		return s.later(ctx, task, 30*time.Second)
	}
	reason := fmt.Sprintf("%s: %s", what, oneLine(err.Error(), 600))
	return s.finish(ctx, task, Failed, &reason)
}

func oneLine(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > n {
		return text[:n] + "…"
	}
	return text
}

// step runs the task's next step.
func (s *Service) step(ctx context.Context, host Host, settings Settings, taskID id.ID) error {
	task, err := s.loadTask(ctx, s.db.Pool(), taskID)
	if err != nil || task == nil || isOver(task.Status) {
		return err
	}
	projectRow, err := s.projectRow(ctx, s.db.Pool(), task.ProjectID)
	if err != nil {
		return err
	}
	if projectRow == nil || !projectRow.Enabled {
		return s.finish(ctx, task, Cancelled, ptr("The code workspace was turned off."))
	}
	vm := vmRow{projectID: task.ProjectID, workspaceID: task.WorkspaceID, name: projectRow.VMName,
		status: projectRow.VMStatus, runningSince: projectRow.RunningSince, meteredAt: projectRow.MeteredAt}
	if task.CancelRequested {
		if task.Status == Running {
			if err := Cancel(ctx, host, vm.name, task.ID.String()); err != nil && IsTransient(err) {
				return s.later(ctx, task, 30*time.Second)
			}
		}
		return s.finish(ctx, task, Cancelled, ptr("Cancelled before it ended."))
	}
	switch task.Status {
	case Queued:
		busy, err := s.projectBusy(ctx, task.ProjectID)
		if err != nil {
			return err
		}
		if busy {
			return s.later(ctx, task, pollEvery)
		}
		if _, refusal, err := s.startCheck(ctx, task.WorkspaceID, task.RequestedBy, task.ProjectID); err != nil {
			return err
		} else if refusal != "" {
			return s.finish(ctx, task, Failed, &refusal)
		}
		return s.move(ctx, task, Starting, "started_at = $3", s.now())
	case Starting:
		return s.stepStart(ctx, host, settings, task, vm, projectRow)
	case Preparing:
		return s.stepPrepare(ctx, host, settings, task, vm, projectRow)
	case Running:
		return s.stepPoll(ctx, host, settings, task, vm)
	case Publishing:
		return s.stepPublish(ctx, host, task, vm)
	}
	return nil
}

// stepStart makes the VM run: create it, or resume it, then install the runner when it is new or old.
func (s *Service) stepStart(ctx context.Context, host Host, settings Settings, task *taskRow, vm vmRow, row *projectRow) error {
	state, err := host.State(ctx, vm.name)
	if err != nil {
		return s.stepFailed(ctx, task, "exe.dev", err)
	}
	switch state {
	case StateMissing:
		if err := s.setVM(ctx, vm, settings, "creating", nil); err != nil {
			return err
		}
		if err := host.Create(ctx, vm.name, settings.Size()); err != nil {
			message := oneLine(err.Error(), 400)
			_ = s.setVM(ctx, vm, settings, "failed", &message)
			return s.stepFailed(ctx, task, "Creating the VM", err)
		}
		row.RunnerVersion = 0
		slog.Info("code workspaces: VM created", "vm", vm.name)
		return s.later(ctx, task, 5*time.Second)
	case StatePaused:
		if err := host.Resume(ctx, vm.name); err != nil {
			return s.stepFailed(ctx, task, "Resuming the VM", err)
		}
		return s.later(ctx, task, 5*time.Second)
	case StateRunning:
	default:
		// starting, resuming: look again soon.
		if s.now()-task.UpdatedAt > stepGiveUp.Milliseconds() {
			return s.finish(ctx, task, Failed, ptr("The VM did not start (exe.dev says "+oneLine(state, 40)+")."))
		}
		return s.later(ctx, task, 10*time.Second)
	}
	if err := s.setVM(ctx, vm, settings, StateRunning, nil); err != nil {
		return err
	}
	if row.RunnerVersion != RunnerVersion {
		if err := Provision(ctx, host, vm.name); err != nil {
			return s.stepFailed(ctx, task, "Setting up the VM", err)
		}
		if _, err := s.db.Pool().ExecContext(ctx, "UPDATE code_projects SET runner_version = $1 WHERE project_id = $2",
			RunnerVersion, task.ProjectID); err != nil {
			return err
		}
	}
	return s.move(ctx, task, Preparing, "")
}

// repoAccess is the GitHub App and installation of the project's connection.
type repoAccess struct {
	repository   string
	installation int64
	appID        int64
	privateKey   string
}

func (s *Service) repoAccessOf(ctx context.Context, workspaceID, projectID id.ID) (*repoAccess, error) {
	var a repoAccess
	var sealed []byte
	err := s.db.Pool().QueryRowContext(ctx, "SELECT github_project_connections.repository, "+
		"github_project_connections.installation_id, github_apps.app_id, github_apps.private_key_encrypted "+
		"FROM github_project_connections JOIN github_apps ON github_apps.workspace_id = github_project_connections.workspace_id "+
		"WHERE github_project_connections.project_id = $1 AND github_project_connections.workspace_id = $2",
		projectID, workspaceID).Scan(&a.repository, &a.installation, &a.appID, &sealed)
	if err != nil {
		return nil, err
	}
	if s.appKey == nil {
		return nil, errNoKey
	}
	if a.privateKey, err = secretbox.DecryptSecret(s.appKey, sealed); err != nil {
		return nil, errors.New("the GitHub App key cannot be read")
	}
	return &a, nil
}

// token mints an installation token for the one repository with only these permissions.
func (s *Service) token(ctx context.Context, a *repoAccess, permissions map[string]string) (string, error) {
	return s.github.RepoToken(ctx, a.appID, a.privateKey, a.installation, a.repository, permissions)
}

// stepPrepare fetches the default branch on the VM with a read token, then starts the coding agent with a task token.
func (s *Service) stepPrepare(ctx context.Context, host Host, settings Settings, task *taskRow, vm vmRow, row *projectRow) error {
	repo, err := s.repoAccessOf(ctx, task.WorkspaceID, task.ProjectID)
	if err != nil {
		return s.stepFailed(ctx, task, "GitHub", err)
	}
	if !strings.EqualFold(repo.repository, task.Repository) {
		return s.finish(ctx, task, Failed, ptr("The project's GitHub repository changed."))
	}
	read, err := s.token(ctx, repo, map[string]string{"contents": "read", "metadata": "read"})
	if err != nil {
		return s.stepFailed(ctx, task, "GitHub", err)
	}
	branch, err := defaultBranch(ctx, s.github, read, repo.repository)
	if err != nil {
		return s.stepFailed(ctx, task, "GitHub", err)
	}
	base, err := Prepare(ctx, host, vm.name, task.ID.String(), repo.repository, branch, read, row.SetupScript)
	if err != nil {
		return s.stepFailed(ctx, task, "Getting the code", err)
	}
	model, err := agent.WorkspaceKeyModel(ctx, s.db.Pool(), task.WorkspaceID)
	if err != nil {
		return err
	}
	if model == "" {
		return s.finish(ctx, task, Failed, ptr(noKeyText))
	}
	modelToken, hash := newModelToken()
	expires := s.now() + (time.Duration(settings.TaskMinutes)*time.Minute + 10*time.Minute).Milliseconds()
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE code_tasks SET base_branch = $1, base_sha = $2, "+
		"model_token_hash = $3, model_token_expires_at = $4 WHERE id = $5", branch, base, hash, expires, task.ID); err != nil {
		return err
	}
	if err := Start(ctx, host, vm.name, task.ID.String(), StartInput{Brief: task.Brief, Prompt: AgentPrompt(repo.repository),
		BaseURL: s.origin + ProxyBase, ModelToken: modelToken, Model: model, Minutes: settings.TaskMinutes,
		BudgetUSD: float64(settings.TaskBudgetCents) / 100}); err != nil {
		return s.stepFailed(ctx, task, "Starting the coding agent", err)
	}
	return s.move(ctx, task, Running, "")
}

// newModelToken is a task's model token and its hash (only the hash is kept).
func newModelToken() (string, string) {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	token := ModelTokenPrefix + hex.EncodeToString(raw[:])
	return token, hashToken(token)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// stepPoll reads the coding agent's state; at the end the change is published.
func (s *Service) stepPoll(ctx context.Context, host Host, settings Settings, task *taskRow, vm vmRow) error {
	state, err := Status(ctx, host, vm.name, task.ID.String())
	if err != nil {
		return s.stepFailed(ctx, task, "Reading the task on the VM", err)
	}
	if _, err := s.db.Pool().ExecContext(ctx, "UPDATE code_projects SET last_active_at = $1 WHERE project_id = $2",
		s.now(), task.ProjectID); err != nil {
		return err
	}
	switch state.State {
	case "finished":
		result := oneLineKeep(state.Result, 4000)
		if state.Exit != 0 || state.Failed {
			reason := fmt.Sprintf("The coding agent stopped with an error (exit %d).", state.Exit)
			if state.Exit == 124 || state.Exit == 137 {
				reason = fmt.Sprintf("The coding agent reached the time limit (%d minutes).", settings.TaskMinutes)
			}
			if _, err := s.db.Pool().ExecContext(ctx, "UPDATE code_tasks SET result_text = $1 WHERE id = $2", result,
				task.ID); err != nil {
				return err
			}
			return s.finish(ctx, task, Failed, &reason)
		}
		return s.move(ctx, task, Publishing, "result_text = $3, model_token_hash = NULL", result)
	case "missing":
		return s.finish(ctx, task, Failed, ptr("The task is gone from the VM (did the VM restart?)."))
	}
	started := task.UpdatedAt
	if s.now()-started > (time.Duration(settings.TaskMinutes)*time.Minute + 5*time.Minute).Milliseconds() {
		_ = Cancel(ctx, host, vm.name, task.ID.String())
		return s.finish(ctx, task, Failed, ptr(fmt.Sprintf("The coding agent reached the time limit (%d minutes).",
			settings.TaskMinutes)))
	}
	return s.later(ctx, task, pollEvery)
}

// oneLineKeep trims text to n bytes, keeping its lines.
func oneLineKeep(text string, n int) string {
	text = strings.TrimSpace(text)
	if len(text) > n {
		text = text[:n] + "…"
	}
	return text
}

// stepPublish reads the change and makes the commit, the branch and the pull request on GitHub.
func (s *Service) stepPublish(ctx context.Context, host Host, task *taskRow, vm vmRow) error {
	if task.BaseSHA == nil || task.BaseBranch == nil {
		return s.finish(ctx, task, Failed, ptr("The task has no base commit."))
	}
	manifest, err := ReadManifest(ctx, host, vm.name, task.ID.String(), *task.BaseSHA)
	if err != nil {
		var runner *RunnerError
		if errors.As(err, &runner) && runner.Exit == 4 {
			return s.finish(ctx, task, Failed, ptr(oneLine(runner.Stderr, 300)))
		}
		return s.stepFailed(ctx, task, "Reading the change", err)
	}
	if len(manifest.Files) == 0 {
		return s.finish(ctx, task, Done, ptr("The coding agent changed no files, so there is no pull request."))
	}
	repo, err := s.repoAccessOf(ctx, task.WorkspaceID, task.ProjectID)
	if err != nil {
		return s.stepFailed(ctx, task, "GitHub", err)
	}
	write, err := s.token(ctx, repo, map[string]string{"contents": "write", "pull_requests": "write", "metadata": "read"})
	if err != nil {
		return s.stepFailed(ctx, task, "GitHub", err)
	}
	pull, err := s.publish(ctx, write, task, manifest)
	if err != nil {
		return s.stepFailed(ctx, task, "Opening the pull request", err)
	}
	if err := s.move(ctx, task, Publishing, "branch = $3, pr_number = $4, pr_url = $5, files_changed = $6, "+
		"additions = $7, deletions = $8", pull.branch, pull.number, pull.url, len(manifest.Files), manifest.Additions,
		manifest.Deletions); err != nil {
		return err
	}
	return s.finish(ctx, task, Done, nil)
}
