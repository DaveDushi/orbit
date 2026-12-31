package codevm

// settings.go: Admin → Code workspaces (code_vm_settings, one row). The exe.dev key is sealed with the app key and
// never leaves the server: the admin view says only whether one is set and its last characters.

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Settings are the installation's code workspace settings, without the key.
type Settings struct {
	Enabled         bool  `json:"enabled"`
	CPU             int64 `json:"cpu" default:""`
	MemoryGB        int64 `json:"memory_gb" default:""`
	IdleMinutes     int64 `json:"idle_minutes" default:""`
	MonthlyCapCents int64 `json:"monthly_cap_cents" default:""`
	TaskMinutes     int64 `json:"task_minutes" default:""`
	TaskBudgetCents int64 `json:"task_budget_cents" default:""`
}

// DefaultSettings: off; 2 vCPU / 4 GiB, pause after 15 idle minutes, $20 a month per workspace, 45 minutes and $5
// of model cost per task.
func DefaultSettings() Settings {
	return Settings{CPU: 2, MemoryGB: 4, IdleMinutes: 15, MonthlyCapCents: 2000, TaskMinutes: 45, TaskBudgetCents: 500}
}

// Size is the VM size of the settings.
func (s Settings) Size() Size { return Size{CPU: s.CPU, MemoryGB: s.MemoryGB} }

// InvalidError names the setting that is out of range.
type InvalidError struct{ Field string }

func (e *InvalidError) Error() string { return "invalid " + e.Field }

// Check is nil for settings within their ranges: 1–8 vCPU, 2–16 GiB, and at most 2 GiB per vCPU (exe.dev's limit
// for standalone VMs, docs/standalone-vms.md).
func (s Settings) Check() error {
	switch {
	case s.CPU < 1 || s.CPU > 8:
		return &InvalidError{"cpu"}
	case s.MemoryGB < 2 || s.MemoryGB > 16 || s.MemoryGB > 2*s.CPU:
		return &InvalidError{"memory_gb"}
	case s.IdleMinutes < 5 || s.IdleMinutes > 240:
		return &InvalidError{"idle_minutes"}
	case s.MonthlyCapCents < 0 || s.MonthlyCapCents > 1_000_000:
		return &InvalidError{"monthly_cap_cents"}
	case s.TaskMinutes < 5 || s.TaskMinutes > 240:
		return &InvalidError{"task_minutes"}
	case s.TaskBudgetCents < 10 || s.TaskBudgetCents > 10_000:
		return &InvalidError{"task_budget_cents"}
	}
	return nil
}

// stored is the settings row with the sealed key.
type stored struct {
	Settings
	sealed []byte
}

func (s *Service) loadStored(ctx context.Context) (*stored, error) {
	row := &stored{Settings: DefaultSettings()}
	var enabled int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT enabled, api_key_encrypted, cpu, memory_gb, idle_minutes, "+
		"monthly_cap_cents, task_minutes, task_budget_cents FROM code_vm_settings WHERE id = 1").Scan(&enabled,
		&row.sealed, &row.CPU, &row.MemoryGB, &row.IdleMinutes, &row.MonthlyCapCents, &row.TaskMinutes,
		&row.TaskBudgetCents)
	if errors.Is(err, sql.ErrNoRows) {
		return row, nil
	}
	if err != nil {
		return nil, err
	}
	row.Enabled = enabled == 1
	return row, nil
}

// LoadSettings reads the settings (the defaults when none were saved) and whether a key is set.
func (s *Service) LoadSettings(ctx context.Context) (Settings, bool, error) {
	row, err := s.loadStored(ctx)
	if err != nil {
		return DefaultSettings(), false, err
	}
	return row.Settings, len(row.sealed) > 0, nil
}

// errNoKey: the settings have no exe.dev key, or the server no app key.
var errNoKey = errors.New("no exe.dev key")

// active is the settings and the open key when code workspaces are on and a key is set; nil key otherwise.
func (s *Service) active(ctx context.Context) (Settings, string, error) {
	row, err := s.loadStored(ctx)
	if err != nil {
		return DefaultSettings(), "", err
	}
	if !row.Enabled || len(row.sealed) == 0 || s.appKey == nil {
		return row.Settings, "", nil
	}
	key, err := secretbox.DecryptSecret(s.appKey, row.sealed)
	if err != nil {
		return row.Settings, "", errNoKey
	}
	return row.Settings, key, nil
}

// keyHint is the end of the key, for the admin to tell keys apart.
func keyHint(key string) string {
	if len(key) < 12 {
		return ""
	}
	return "…" + key[len(key)-4:]
}

// ValidKey: exe.dev's API tokens start with exe1. (https://exe.dev/docs/https-api.md) and are at most 8 KB.
func ValidKey(key string) bool {
	return strings.HasPrefix(key, "exe1.") && len(key) <= 8192 && !strings.ContainsAny(key, " \t\r\n")
}

// SaveSettings saves Admin → Code workspaces with its audit row. key: nil keeps the key, "" removes it.
func (s *Service) SaveSettings(ctx context.Context, actor id.ID, settings Settings, key *string, requestID string) error {
	if err := settings.Check(); err != nil {
		return err
	}
	current, err := s.loadStored(ctx)
	if err != nil {
		return err
	}
	sealed := current.sealed
	if key != nil {
		sealed = nil
		if *key != "" {
			if !ValidKey(*key) {
				return &InvalidError{"api_key"}
			}
			if s.appKey == nil {
				return &InvalidError{"api_key"}
			}
			if sealed, err = secretbox.EncryptSecret(s.appKey, *key); err != nil {
				return err
			}
		}
	}
	enabled := int64(0)
	if settings.Enabled {
		enabled = 1
	}
	now := timestamp.Now()
	// The settings of the whole installation: the global scope.
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO code_vm_settings (id, enabled, api_key_encrypted, cpu, memory_gb, "+
		"idle_minutes, monthly_cap_cents, task_minutes, task_budget_cents, updated_at) "+
		"VALUES (1, $1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, "+
		"api_key_encrypted = excluded.api_key_encrypted, cpu = excluded.cpu, memory_gb = excluded.memory_gb, "+
		"idle_minutes = excluded.idle_minutes, monthly_cap_cents = excluded.monthly_cap_cents, "+
		"task_minutes = excluded.task_minutes, task_budget_cents = excluded.task_budget_cents, "+
		"updated_at = excluded.updated_at", enabled, sealed, settings.CPU, settings.MemoryGB, settings.IdleMinutes,
		settings.MonthlyCapCents, settings.TaskMinutes, settings.TaskBudgetCents, now); err != nil {
		return err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actor, Action: "instance.code_workspaces_updated",
		Outcome: audit.Success, ResourceType: "instance", RequestID: requestID,
		Metadata: map[string]any{"enabled": settings.Enabled, "key_changed": key != nil, "has_key": len(sealed) > 0,
			"cpu": settings.CPU, "memory_gb": settings.MemoryGB, "idle_minutes": settings.IdleMinutes,
			"monthly_cap_cents": settings.MonthlyCapCents, "task_minutes": settings.TaskMinutes,
			"task_budget_cents": settings.TaskBudgetCents}, Now: now}); err != nil {
		return err
	}
	return tx.Commit()
}
