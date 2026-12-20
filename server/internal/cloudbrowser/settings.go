package cloudbrowser

// settings.go: Admin → Cloud browser (cloud_browser_settings, one row) and each person's choice of browser for
// agents (cloud_browser_users).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// Settings are the installation's cloud browser settings.
type Settings struct {
	Enabled        bool     `json:"enabled"`
	Access         string   `json:"access" default:""`
	AllowedUserIDs []string `json:"allowed_user_ids" default:""`
	MaxConcurrent  int64    `json:"max_concurrent" default:""`
	IdleMinutes    int64    `json:"idle_minutes" default:""`
	MemoryMB       int64    `json:"memory_mb" default:""`
}

// DefaultSettings: off; when on, every member, 3 browsers, 10 idle minutes, 1 GB each.
func DefaultSettings() Settings {
	return Settings{Access: AccessEveryone, AllowedUserIDs: []string{}, MaxConcurrent: 3, IdleMinutes: 10, MemoryMB: 1024}
}

const (
	AccessEveryone = "everyone"
	AccessAdmins   = "admins"
	AccessList     = "list"
)

// Preferences: which browser agents use for the person.
const (
	DesktopFirst = "desktop_first"
	CloudOnly    = "cloud_only"
	DesktopOnly  = "desktop_only"
)

// InvalidError names the setting that is out of range.
type InvalidError struct{ Field string }

func (e *InvalidError) Error() string { return "invalid " + e.Field }

// Check is nil for settings within their ranges.
func (s Settings) Check() error {
	switch {
	case !slices.Contains([]string{AccessEveryone, AccessAdmins, AccessList}, s.Access):
		return &InvalidError{"access"}
	case s.MaxConcurrent < 1 || s.MaxConcurrent > 10:
		return &InvalidError{"max_concurrent"}
	case s.IdleMinutes < 2 || s.IdleMinutes > 120:
		return &InvalidError{"idle_minutes"}
	case s.MemoryMB < 512 || s.MemoryMB > 4096:
		return &InvalidError{"memory_mb"}
	case len(s.AllowedUserIDs) > 500:
		return &InvalidError{"allowed_user_ids"}
	}
	for _, user := range s.AllowedUserIDs {
		if _, err := id.Parse(user); err != nil {
			return &InvalidError{"allowed_user_ids"}
		}
	}
	return nil
}

// LoadSettings reads the settings (the defaults when none were saved).
func (s *Service) LoadSettings(ctx context.Context) (Settings, error) {
	settings := DefaultSettings()
	var enabled int64
	var allowed string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT enabled, access, allowed_user_ids, max_concurrent, idle_minutes, "+
		"memory_mb FROM cloud_browser_settings WHERE id = 1").Scan(&enabled, &settings.Access, &allowed,
		&settings.MaxConcurrent, &settings.IdleMinutes, &settings.MemoryMB)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	settings.Enabled = enabled == 1
	if json.Unmarshal([]byte(allowed), &settings.AllowedUserIDs) != nil || settings.AllowedUserIDs == nil {
		settings.AllowedUserIDs = []string{}
	}
	return settings, nil
}

// SaveSettings saves Admin → Cloud browser, with its audit row.
func (s *Service) SaveSettings(ctx context.Context, actor id.ID, settings Settings, requestID string) error {
	if err := settings.Check(); err != nil {
		return err
	}
	slices.Sort(settings.AllowedUserIDs)
	settings.AllowedUserIDs = slices.Compact(settings.AllowedUserIDs)
	allowed, _ := json.Marshal(settings.AllowedUserIDs)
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
	if _, err := tx.ExecContext(ctx, "INSERT INTO cloud_browser_settings (id, enabled, access, allowed_user_ids, "+
		"max_concurrent, idle_minutes, memory_mb, updated_at) VALUES (1, $1, $2, $3, $4, $5, $6, $7) "+
		"ON CONFLICT (id) DO UPDATE SET enabled = excluded.enabled, access = excluded.access, "+
		"allowed_user_ids = excluded.allowed_user_ids, max_concurrent = excluded.max_concurrent, "+
		"idle_minutes = excluded.idle_minutes, memory_mb = excluded.memory_mb, updated_at = excluded.updated_at",
		enabled, settings.Access, string(allowed), settings.MaxConcurrent, settings.IdleMinutes, settings.MemoryMB,
		now); err != nil {
		return err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actor, Action: "instance.cloud_browser_updated",
		Outcome: audit.Success, ResourceType: "instance", RequestID: requestID,
		Metadata: map[string]any{"enabled": settings.Enabled, "access": settings.Access,
			"allowed_users": len(settings.AllowedUserIDs), "max_concurrent": settings.MaxConcurrent,
			"idle_minutes": settings.IdleMinutes, "memory_mb": settings.MemoryMB}, Now: now}); err != nil {
		return err
	}
	return tx.Commit()
}

// Preference is the person's choice of browser for agents.
func (s *Service) Preference(ctx context.Context, user id.ID) (string, error) {
	var preference string
	err := s.db.Pool().QueryRowContext(ctx, "SELECT preference FROM cloud_browser_users WHERE user_id = $1", user).
		Scan(&preference)
	if errors.Is(err, sql.ErrNoRows) {
		return DesktopFirst, nil
	}
	return preference, err
}

// SetPreference saves it (one atomic upsert of the person's own row).
func (s *Service) SetPreference(ctx context.Context, user id.ID, preference string) error {
	if !slices.Contains([]string{DesktopFirst, CloudOnly, DesktopOnly}, preference) {
		return &InvalidError{"preference"}
	}
	_, err := s.db.Pool().ExecContext(ctx, "INSERT INTO cloud_browser_users (user_id, preference, updated_at) "+
		"VALUES ($1, $2, $3) ON CONFLICT (user_id) DO UPDATE SET preference = excluded.preference, "+
		"updated_at = excluded.updated_at", user, preference, timestamp.Now())
	return err
}

// Access says whether the person may use a cloud browser now, and if not, why (for the person and the model).
func (s *Service) Access(ctx context.Context, user id.ID) (bool, string, error) {
	if s.client == nil {
		return false, "The cloud browser is not installed on this server.", nil
	}
	settings, err := s.LoadSettings(ctx)
	if err != nil {
		return false, "", err
	}
	if !settings.Enabled {
		return false, "An administrator has not turned on the cloud browser (Admin → Cloud browser).", nil
	}
	var admin, member int64
	if err := s.db.Pool().QueryRowContext(ctx, "SELECT installation_admin, CAST((SELECT COUNT(*) FROM memberships m "+
		"WHERE m.user_id = users.id AND m.role <> 'guest') AS BIGINT) FROM users WHERE id = $1 AND suspended_at IS NULL",
		user).Scan(&admin, &member); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, "This account cannot use the cloud browser.", nil
		}
		return false, "", err
	}
	agent, err := s.isAgentUser(ctx, user)
	if err != nil {
		return false, "", err
	}
	switch {
	case agent:
		return false, "Agents use the cloud browser of the person they work for.", nil
	case settings.Access == AccessAdmins && admin != 1:
		return false, "Only installation administrators may use the cloud browser.", nil
	case settings.Access == AccessList && !slices.Contains(settings.AllowedUserIDs, user.String()):
		return false, "An administrator has not given you the cloud browser (Admin → Cloud browser).", nil
	case settings.Access == AccessEveryone && member == 0 && admin != 1:
		return false, "Guests cannot use the cloud browser.", nil
	}
	return true, "", nil
}

// isAgentUser: an agent's bot user (the default agent or a custom one) never owns a cloud browser.
func (s *Service) isAgentUser(ctx context.Context, user id.ID) (bool, error) {
	var found int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT CAST((SELECT COUNT(*) FROM agent_bot WHERE user_id = $1) + "+
		"(SELECT COUNT(*) FROM agent_profiles WHERE user_id = $1) AS BIGINT)", user).Scan(&found)
	return found > 0, err
}
