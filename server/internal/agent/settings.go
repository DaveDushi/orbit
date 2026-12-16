package agent

// The agent's settings that people change: its model and thinking level (one for the
// installation, set by an installation admin), and each workspace's team instructions (set by owners and admins,
// read by every member). Agent sessions reach neither: the scope layer refuses /agent of a workspace and every
// /api/v1/admin route. Not in the OpenAPI contract.

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

const (
	MinNameChars         = 2
	MaxNameChars         = 40
	MaxInstructionsChars = 4_000
)

// ThinkingLevels is Pi's thinking levels without `off` (its default); the CHECK of agent_model_settings.
var ThinkingLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// CheckedName is the trimmed name, or why it cannot be the agent's name (its @handle: word characters and single
// spaces).
func CheckedName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	count := utf8.RuneCountInString(name)
	if count < MinNameChars || count > MaxNameChars {
		return "", errInvalid("The name must have 2 to 40 characters.")
	}
	first, _ := utf8.DecodeRuneInString(name)
	if !isAlphanumeric(first) {
		return "", errInvalid("The name must start with a letter or a digit.")
	}
	for _, r := range name {
		if !isAlphanumeric(r) && !strings.ContainsRune(" -_.'", r) {
			return "", errInvalid("Use letters, digits, single spaces and - _ . ' only.")
		}
	}
	if strings.Contains(name, "  ") {
		return "", errInvalid("Use letters, digits, single spaces and - _ . ' only.")
	}
	return name, nil
}

// isAlphanumeric is the Unicode Alphabetic or Numeric property (wider than IsLetter || IsNumber), so saved
// handles keep matching.
func isAlphanumeric(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r) ||
		unicode.Is(unicode.Nl, r)
}

// checkedText is instructions as stored: \n line breaks, trimmed, at most max characters, no control characters
// but tab and line break.
func checkedText(raw string, max int, tooLong, control string) (string, error) {
	text := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if utf8.RuneCountInString(text) > max {
		return "", errInvalid(tooLong)
	}
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return "", errInvalid(control)
		}
	}
	return text, nil
}

// CheckedTeamInstructions is the team instructions as stored (at most 4,000 characters).
func CheckedTeamInstructions(raw string) (string, error) {
	return checkedText(raw, MaxInstructionsChars, "Team instructions may have at most 4,000 characters.",
		"Team instructions may not contain control characters.")
}

// SameName: two names that the sidecar cannot tell apart in @Name.
func SameName(a, b string) bool {
	return strings.ToLower(strings.TrimSpace(a)) == strings.ToLower(strings.TrimSpace(b))
}

func invalid(detail string) error {
	return apiError(http.StatusUnprocessableEntity, "validation_failed", detail)
}

// heartbeatModel is the installation's ChatGPT model of the heartbeat check; nil: the sidecar picks the cheapest.
func heartbeatModel(ctx context.Context, q db.Querier) (*string, error) {
	var m sql.NullString
	err := q.QueryRowContext(ctx, "SELECT heartbeat_model FROM agent_model_settings WHERE id = 1").Scan(&m)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return nullString(m), err
}

// modelChoice is the saved model and thinking level; nil is the sidecar's default.
func modelChoice(ctx context.Context, q db.Querier) (model, thinking *string, err error) {
	var m, t sql.NullString
	err = q.QueryRowContext(ctx, "SELECT model, thinking FROM agent_model_settings WHERE id = 1").Scan(&m, &t)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	return nullString(m), nullString(t), err
}

func nullString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}

func nullInt(value sql.NullInt64) *int64 {
	if !value.Valid {
		return nil
	}
	return &value.Int64
}

type modelOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sidecarModels struct {
	DefaultModel string        `json:"default_model"`
	Models       []modelOption `json:"models"`
}

// sidecarModels is the sidecar's models; nil when it does not answer.
func (s *Service) sidecarModels(ctx context.Context) *sidecarModels {
	value := s.callSidecar(ctx, http.MethodGet, "/models", 20*time.Second)
	if value == nil {
		return nil
	}
	defaultModel, ok := value["default_model"].(string)
	list, okList := value["models"].([]any)
	if !ok || !okList {
		return nil
	}
	models := &sidecarModels{DefaultModel: defaultModel, Models: []modelOption{}}
	for _, item := range list {
		object, _ := item.(map[string]any)
		modelID, okID := object["id"].(string)
		name, okName := object["name"].(string)
		if !okID || !okName {
			return nil
		}
		models.Models = append(models.Models, modelOption{ID: modelID, Name: name})
	}
	return models
}

type modelView struct {
	Model    *string `json:"model"`
	Thinking *string `json:"thinking"`
	// nil when the sidecar is offline: then only "default" can be saved.
	Available      *sidecarModels `json:"available"`
	ThinkingLevels []string       `json:"thinking_levels"`
	UpdatedAt      *int64         `json:"updated_at"`
	UpdatedByName  *string        `json:"updated_by_name"`
	// HeartbeatModel is the ChatGPT model of the heartbeat check (a workspace agent's check uses Claude Haiku); nil:
	// the cheapest ChatGPT model.
	HeartbeatModel *string `json:"heartbeat_model"`
}

type modelBody struct {
	Model    *string `json:"model"`
	Thinking *string `json:"thinking"`
}

// installationAdmin is the signed-in installation admin.
func (s *Service) installationAdmin(c *httpx.Ctx) (id.ID, error) {
	session, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, err
	}
	admin, err := s.identity.IsInstallationAdmin(c.Context(), session.User.ID)
	if err != nil {
		return id.ID{}, unavailable(err)
	}
	if !admin {
		return id.ID{}, apiError(http.StatusForbidden, "installation_admin_required",
			"Only an installation administrator may do this.")
	}
	if s.config == nil {
		return id.ID{}, agentOff()
	}
	return session.User.ID, nil
}

func (s *Service) modelView(ctx context.Context) (modelView, error) {
	var (
		model, thinking, name, heartbeat sql.NullString
		updatedAt                        sql.NullInt64
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT s.model, s.thinking, s.updated_at, u.display_name, s.heartbeat_model "+
		"FROM agent_model_settings s LEFT JOIN users u ON u.id = s.updated_by WHERE s.id = 1").
		Scan(&model, &thinking, &updatedAt, &name, &heartbeat)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return modelView{}, err
	}
	return modelView{Model: nullString(model), Thinking: nullString(thinking), Available: s.sidecarModels(ctx),
		ThinkingLevels: ThinkingLevels, UpdatedAt: nullInt(updatedAt), UpdatedByName: nullString(name),
		HeartbeatModel: nullString(heartbeat)}, nil
}

func (s *Service) readModel(c *httpx.Ctx) error {
	if _, err := s.installationAdmin(c); err != nil {
		return err
	}
	view, err := s.modelView(c.Context())
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

// saveModel sets the model and thinking level of every run from now on; null is the default. A model must be one
// the sidecar offers now.
func (s *Service) saveModel(c *httpx.Ctx) error {
	var body modelBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	admin, err := s.installationAdmin(c)
	if err != nil {
		return err
	}
	thinking := body.Thinking
	if thinking != nil && *thinking == "" {
		thinking = nil
	}
	if thinking != nil && !slices.Contains(ThinkingLevels, *thinking) {
		return invalid("The thinking level must be minimal, low, medium, high, xhigh or max.")
	}
	var model *string
	if body.Model != nil {
		if trimmed := strings.TrimSpace(*body.Model); trimmed != "" {
			model = &trimmed
		}
	}
	ctx := c.Context()
	if model != nil {
		available := s.sidecarModels(ctx)
		if available == nil {
			return apiError(http.StatusBadGateway, "agent_offline",
				"The agent service is offline, so the model cannot be checked. Try again when it runs.")
		}
		if !slices.ContainsFunc(available.Models, func(option modelOption) bool { return option.ID == *model }) {
			return invalid("The agent does not know this model.")
		}
	}
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		now := timestamp.Now()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_model_settings (id, model, thinking, updated_by, updated_at) "+
			"VALUES (1, $1, $2, $3, $4) ON CONFLICT (id) DO UPDATE SET model = excluded.model, "+
			"thinking = excluded.thinking, updated_by = excluded.updated_by, updated_at = excluded.updated_at",
			model, thinking, admin, now); err != nil {
			return err
		}
		if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &admin, Action: "agent.model_changed",
			Outcome: audit.Success, ResourceType: "agent", RequestID: c.RequestID(),
			Metadata: map[string]any{"model": model, "thinking": thinking}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	view, err := s.modelView(ctx)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

// saveHeartbeatModel sets the ChatGPT model of every heartbeat check from now on; null is the cheapest one. A model
// must be one the sidecar offers now.
func (s *Service) saveHeartbeatModel(c *httpx.Ctx) error {
	var body struct {
		Model *string `json:"model"`
	}
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	admin, err := s.installationAdmin(c)
	if err != nil {
		return err
	}
	var model *string
	if body.Model != nil {
		if trimmed := strings.TrimSpace(*body.Model); trimmed != "" {
			model = &trimmed
		}
	}
	ctx := c.Context()
	if model != nil {
		available := s.sidecarModels(ctx)
		if available == nil {
			return apiError(http.StatusBadGateway, "agent_offline",
				"The agent service is offline, so the model cannot be checked. Try again when it runs.")
		}
		if !slices.ContainsFunc(available.Models, func(option modelOption) bool { return option.ID == *model }) {
			return invalid("The agent does not know this model.")
		}
	}
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		now := timestamp.Now()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_model_settings (id, heartbeat_model, updated_by, updated_at) "+
			"VALUES (1, $1, $2, $3) ON CONFLICT (id) DO UPDATE SET heartbeat_model = excluded.heartbeat_model, "+
			"updated_by = excluded.updated_by, updated_at = excluded.updated_at", model, admin, now); err != nil {
			return err
		}
		if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &admin, Action: "agent.heartbeat_model_changed",
			Outcome: audit.Success, ResourceType: "agent", RequestID: c.RequestID(),
			Metadata: map[string]any{"model": model}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	view, err := s.modelView(ctx)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

type teamView struct {
	Instructions  string  `json:"instructions"`
	CanEdit       bool    `json:"can_edit"`
	MaxChars      int     `json:"max_chars"`
	UpdatedAt     *int64  `json:"updated_at"`
	UpdatedByName *string `json:"updated_by_name"`
}

type teamBody struct {
	Instructions string `json:"instructions"`
}

// member is the caller's role in the workspace: 404 for outsiders and when the agent is off.
func (s *Service) member(c *httpx.Ctx) (id.ID, *policy.Actor, error) {
	session, err := s.auth.Require(c)
	if err != nil {
		return id.ID{}, nil, err
	}
	if s.config == nil {
		return id.ID{}, nil, agentOff()
	}
	workspaceID, err := pathID(c, "workspace_id")
	if err != nil {
		return id.ID{}, nil, err
	}
	actor, err := access.Actor(c.Context(), s.db.Pool(), workspaceID, session.User.ID)
	if err != nil {
		return id.ID{}, nil, unavailable(err)
	}
	if actor == nil {
		return id.ID{}, nil, notFound()
	}
	return workspaceID, actor, nil
}

func (s *Service) teamView(ctx context.Context, workspaceID id.ID, actor *policy.Actor) (teamView, error) {
	var (
		body, name sql.NullString
		updatedAt  sql.NullInt64
	)
	err := s.db.Pool().QueryRowContext(ctx, "SELECT t.body, t.updated_at, u.display_name FROM agent_team_instructions t "+
		"LEFT JOIN users u ON u.id = t.updated_by WHERE t.workspace_id = $1", workspaceID).Scan(&body, &updatedAt, &name)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return teamView{}, err
	}
	return teamView{Instructions: body.String, CanEdit: actor.Can(policy.AgentsManage), MaxChars: MaxInstructionsChars,
		UpdatedAt: nullInt(updatedAt), UpdatedByName: nullString(name)}, nil
}

func (s *Service) readTeam(c *httpx.Ctx) error {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return err
	}
	view, err := s.teamView(c.Context(), workspaceID, actor)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

// saveTeam replaces the team instructions. The role is checked again in the write transaction.
func (s *Service) saveTeam(c *httpx.Ctx) error {
	var body teamBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return err
	}
	forbidden := apiError(http.StatusForbidden, "forbidden", "Only owners and admins can change the team instructions.")
	if !actor.Can(policy.AgentsManage) {
		return forbidden
	}
	text, err := CheckedTeamInstructions(body.Instructions)
	if err != nil {
		return invalid(err.Error())
	}
	ctx := c.Context()
	saved, err := func() (bool, error) {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		current, err := access.Actor(ctx, tx, workspaceID, actor.UserID)
		if err != nil {
			return false, err
		}
		if current == nil || !current.Can(policy.AgentsManage) {
			return false, nil
		}
		now := timestamp.Now()
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_team_instructions (workspace_id, body, updated_by, updated_at) "+
			"VALUES ($1, $2, $3, $4) ON CONFLICT (workspace_id) DO UPDATE SET body = excluded.body, "+
			"updated_by = excluded.updated_by, updated_at = excluded.updated_at",
			workspaceID, text, actor.UserID, now); err != nil {
			return false, err
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID,
			Action: "agent.instructions_updated", Outcome: audit.Success, ResourceType: "workspace",
			ResourceID: &workspaceID, RequestID: c.RequestID(),
			Metadata: map[string]any{"chars": utf8.RuneCountInString(text)}, Now: now}); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}()
	if err != nil {
		return unavailable(err)
	}
	if !saved {
		return forbidden
	}
	view, err := s.teamView(ctx, workspaceID, actor)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}
