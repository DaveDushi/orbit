package huddles

// settings.go: the installation's Cloudflare Realtime app (Admin → Huddles) and the month's egress estimate. The
// app secret and the TURN key token are sealed with the app key and are write-only: no answer carries them.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

const (
	// FreeTierGB is Cloudflare Realtime's free egress in a month (SFU and TURN together).
	FreeTierGB = 1000
	// DefaultCapGB is where Orbit stops new joins and video: below the free tier, as the estimate is not the bill.
	DefaultCapGB = 900
	gigabyte     = 1_000_000_000
)

// The associated data of the two sealed secrets.
var (
	appSecretAAD = []byte("huddle-settings:app-secret")
	turnTokenAAD = []byte("huddle-settings:turn-token")
)

// ErrNoAppKey: the server has no app key, so it cannot keep the Cloudflare secrets.
var ErrNoAppKey = errors.New("no app key")

// settings is the saved Cloudflare app with its secrets in clear, for calls to Cloudflare.
type settings struct {
	App   App
	Turn  *TurnKey
	CapGB int64
}

// settings is the saved app; nil when huddles are off.
func (s *Store) settings(ctx context.Context) (*settings, error) {
	if s.appKey == nil {
		return nil, nil
	}
	var (
		saved      settings
		secret     []byte
		turnKeyID  *string
		turnSealed []byte
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT app_id, app_secret_sealed, turn_key_id, turn_token_sealed, "+
		"egress_cap_gb FROM huddle_settings WHERE id = 1").Scan(&saved.App.ID, &secret, &turnKeyID, &turnSealed, &saved.CapGB)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	opened, err := secretbox.Open(s.appKey, appSecretAAD, secret)
	if err != nil {
		return nil, errors.New("the saved Cloudflare app secret cannot be opened with this app key")
	}
	saved.App.Secret = string(opened)
	if turnKeyID != nil {
		token, err := secretbox.Open(s.appKey, turnTokenAAD, turnSealed)
		if err != nil {
			return nil, errors.New("the saved TURN key token cannot be opened with this app key")
		}
		saved.Turn = &TurnKey{ID: *turnKeyID, Token: string(token)}
	}
	return &saved, nil
}

// Enabled is whether a Cloudflare app is saved.
func (s *Store) Enabled(ctx context.Context) (bool, error) {
	if s.appKey == nil {
		return false, nil
	}
	var one int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT 1 FROM huddle_settings WHERE id = 1").Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// month is the key of huddle_usage for a time (UTC).
func month(at time.Time) string { return at.UTC().Format("2006-01") }

// usage is the estimate of this month's egress in bytes.
func (s *Store) usage(ctx context.Context) (int64, error) {
	var bytes int64
	err := s.db.Pool().QueryRowContext(ctx, "SELECT egress_bytes FROM huddle_usage WHERE month = $1",
		month(time.Now())).Scan(&bytes)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return bytes, err
}

// overCap is whether this month's estimate reached the cap.
func (s *Store) overCap(ctx context.Context, saved *settings) (bool, error) {
	bytes, err := s.usage(ctx)
	return bytes >= saved.CapGB*gigabyte, err
}

// SettingsView is what Admin → Huddles shows. No secret is in it.
type SettingsView struct {
	Configured bool    `json:"configured"`
	AppID      *string `json:"app_id"`
	// Turn is whether a TURN key is saved, for networks that block UDP.
	TurnKeyID   *string `json:"turn_key_id"`
	EgressCapGB int64   `json:"egress_cap_gb"`
	FreeTierGB  int64   `json:"free_tier_gb"`
	// UsageMonth and UsageBytes are Orbit's estimate of the data Cloudflare sent in the current month (UTC).
	UsageMonth string `json:"usage_month"`
	UsageBytes int64  `json:"usage_bytes"`
}

// Settings is the saved app for Admin → Huddles.
func (s *Store) Settings(ctx context.Context) (*SettingsView, error) {
	view := &SettingsView{EgressCapGB: DefaultCapGB, FreeTierGB: FreeTierGB, UsageMonth: month(time.Now())}
	var err error
	if view.UsageBytes, err = s.usage(ctx); err != nil {
		return nil, err
	}
	var (
		appID     string
		turnKeyID *string
	)
	err = s.db.Pool().QueryRowContext(ctx, "SELECT app_id, turn_key_id, egress_cap_gb FROM huddle_settings "+
		"WHERE id = 1").Scan(&appID, &turnKeyID, &view.EgressCapGB)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return nil, err
	}
	view.Configured, view.AppID, view.TurnKeyID = true, &appID, turnKeyID
	return view, nil
}

// SettingsInput is a save of Admin → Huddles. A nil secret keeps the saved one.
type SettingsInput struct {
	AppID     string
	AppSecret *string
	// TurnKeyID "" saves no TURN key (and removes a saved one).
	TurnKeyID   string
	TurnToken   *string
	EgressCapGB int64
}

// SaveSettings checks the credentials against Cloudflare (a new session, new TURN credentials) and saves them.
// An *APIError is Cloudflare's refusal.
func (s *Store) SaveSettings(ctx context.Context, actorID id.ID, input SettingsInput, requestID string) error {
	if s.appKey == nil {
		return ErrNoAppKey
	}
	input.AppID, input.TurnKeyID = strings.TrimSpace(input.AppID), strings.TrimSpace(input.TurnKeyID)
	if input.AppID == "" || len(input.AppID) > 64 {
		return &InvalidError{"app_id"}
	}
	if len(input.TurnKeyID) > 64 {
		return &InvalidError{"turn_key_id"}
	}
	if input.EgressCapGB < 1 || input.EgressCapGB > 100000 {
		return &InvalidError{"egress_cap_gb"}
	}
	saved, err := s.settings(ctx)
	if err != nil {
		// A secret that this app key cannot open is replaced by the new one.
		saved = nil
	}
	app := App{ID: input.AppID}
	switch {
	case input.AppSecret != nil && strings.TrimSpace(*input.AppSecret) != "":
		app.Secret = strings.TrimSpace(*input.AppSecret)
	case saved != nil && saved.App.ID == input.AppID:
		app.Secret = saved.App.Secret
	default:
		return &InvalidError{"app_secret"}
	}
	var turn *TurnKey
	if input.TurnKeyID != "" {
		turn = &TurnKey{ID: input.TurnKeyID}
		switch {
		case input.TurnToken != nil && strings.TrimSpace(*input.TurnToken) != "":
			turn.Token = strings.TrimSpace(*input.TurnToken)
		case saved != nil && saved.Turn != nil && saved.Turn.ID == input.TurnKeyID:
			turn.Token = saved.Turn.Token
		default:
			return &InvalidError{"turn_key_token"}
		}
	}
	// Before the transaction: the checks are network calls.
	if _, err := s.client.NewSession(ctx, app); err != nil {
		return err
	}
	if turn != nil {
		if _, err := s.client.IceServers(ctx, *turn, time.Minute); err != nil {
			return err
		}
	}
	secret, err := secretbox.Seal(s.appKey, appSecretAAD, []byte(app.Secret))
	if err != nil {
		return err
	}
	// Both nil (SQL NULL) without a TURN key: a nil []byte would be an empty value, not NULL, for some drivers.
	var turnKeyID, turnToken any
	if turn != nil {
		sealed, err := secretbox.Seal(s.appKey, turnTokenAAD, []byte(turn.Token))
		if err != nil {
			return err
		}
		turnKeyID, turnToken = turn.ID, sealed
	}
	now := timestamp.Now()
	// The settings of the whole installation: the global scope.
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO huddle_settings (id, app_id, app_secret_sealed, turn_key_id, "+
		"turn_token_sealed, egress_cap_gb, updated_at) VALUES (1, $1, $2, $3, $4, $5, $6) "+
		"ON CONFLICT (id) DO UPDATE SET app_id = excluded.app_id, app_secret_sealed = excluded.app_secret_sealed, "+
		"turn_key_id = excluded.turn_key_id, turn_token_sealed = excluded.turn_token_sealed, "+
		"egress_cap_gb = excluded.egress_cap_gb, updated_at = excluded.updated_at",
		app.ID, secret, turnKeyID, turnToken, input.EgressCapGB, now); err != nil {
		return err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actorID, Action: "instance.huddles_updated",
		Outcome: audit.Success, ResourceType: "instance", RequestID: requestID,
		Metadata: map[string]any{"app_id": app.ID, "turn": turn != nil, "egress_cap_gb": input.EgressCapGB},
		Now:      now}); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveSettings turns huddles off: the saved app goes, and every live huddle ends.
func (s *Store) RemoveSettings(ctx context.Context, actorID id.ID, requestID string) error {
	saved, _ := s.settings(ctx)
	now := timestamp.Now()
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM huddle_settings WHERE id = 1")
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actorID, Action: "instance.huddles_removed",
		Outcome: audit.Success, ResourceType: "instance", RequestID: requestID, Now: now}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	live, err := participantsWhere(ctx, s.db.Pool(), "1 = 1")
	if err != nil {
		return err
	}
	for _, p := range live {
		if err := s.remove(ctx, p, "huddles_off", &actorID, requestID); err != nil {
			return err
		}
		if saved != nil {
			s.evict(saved.App, p.sessionID)
		}
	}
	return nil
}
