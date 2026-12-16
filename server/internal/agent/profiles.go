package agent

// The agent cards (Rust agent/profiles.rs, second half): /api/v1/workspaces/{id}/agents — the list, custom agents
// (create, update, delete, avatar) and the default agent's card. Every member reads the list (the routine form
// picks an agent); only owners and admins change it. External agents (kind = 'external') have their own form and
// routes (S8, agent/external); their part of the card comes from ExternalCardView.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/password"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

func init() {
	extraRoutes = append(extraRoutes, func(r *httpx.Router, s *Service) {
		base := "/api/v1/workspaces/{workspace_id}/agents"
		r.HandleUndocumented("GET "+base, s.listAgents)
		r.HandleUndocumented("POST "+base, s.createAgent)
		// The default agent: no DELETE, it cannot be deleted.
		r.HandleUndocumented("PATCH "+base+"/default", s.updateDefault)
		r.HandleUndocumented("PUT "+base+"/default/avatar", s.uploadDefaultAvatar)
		r.HandleUndocumented("DELETE "+base+"/default/avatar", s.removeDefaultAvatar)
		r.HandleUndocumented("PATCH "+base+"/{agent_id}", s.updateAgent)
		r.HandleUndocumented("DELETE "+base+"/{agent_id}", s.deleteAgent)
		r.HandleUndocumented("PUT "+base+"/{agent_id}/avatar", s.uploadAvatar)
		r.HandleUndocumented("DELETE "+base+"/{agent_id}/avatar", s.removeAvatar)
	})
}

// AnswerLevels is how much an agent thinks and writes, set on its card.
var AnswerLevels = []string{"short", "normal", "thorough"}

// MaxSummaryChars is the most characters of an agent's short description.
const MaxSummaryChars = 140

// CheckedSummary is an agent's short description ("what this agent does") as stored: one trimmed line, at most 140
// characters. Empty: none.
func CheckedSummary(raw string) (string, error) {
	summary, err := checkedText(raw, MaxSummaryChars, "The short description may have at most 140 characters.",
		"The short description must be one line without control characters.")
	if err == nil && strings.ContainsAny(summary, "\n\t") {
		err = errInvalid("The short description must be one line without control characters.")
	}
	return summary, err
}

// nullIfEmpty stores an empty text as NULL.
func nullIfEmpty(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// CheckedInstructions is a custom agent's instructions as stored: \n line breaks, trimmed, at most 8,000 characters.
func CheckedInstructions(raw string) (string, error) {
	return checkedText(raw, MaxProfileInstructionsChars, "Instructions may have at most 8,000 characters.",
		"Instructions may not contain control characters.")
}

func checkedBilling(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	if !slices.Contains(Billings, *raw) {
		return nil, errInvalid("Who pays must be personal or workspace.")
	}
	return raw, nil
}

func checkedAnswerLevel(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	if !slices.Contains(AnswerLevels, *raw) {
		return nil, errInvalid("The answer level must be short, normal or thorough.")
	}
	return raw, nil
}

// ---------------------------------------------------------------------------------------------
// Save errors (Rust SaveError)

var (
	errNameTaken            = errors.New("agent name taken")
	errSaveNotFound         = errors.New("agent not found")
	errSaveForbidden        = errors.New("agents forbidden")
	errAgentLimit           = errors.New("agent limit")
	errNotInstallationAdmin = errors.New("not installation admin")
)

func forbiddenAgents() error {
	return apiError(http.StatusForbidden, "forbidden", "Only owners and admins can manage agents.")
}

// SaveFailure is the problem of a card save (Rust save_failure).
func SaveFailure(err error) error {
	var invalidErr errInvalid
	switch {
	case errors.As(err, &invalidErr):
		return invalid(string(invalidErr))
	case errors.Is(err, errNameTaken):
		return apiError(http.StatusConflict, "agent_name_taken",
			"Someone in Orbit already has this name. Mentions of the agent would reach them, so pick another name.")
	case errors.Is(err, errSaveNotFound):
		return notFound()
	case errors.Is(err, errSaveForbidden):
		return forbiddenAgents()
	case errors.Is(err, errAgentLimit):
		return apiError(http.StatusConflict, "limit_reached", "This workspace has 20 agents. Delete one first.")
	case errors.Is(err, errNotInstallationAdmin):
		return apiError(http.StatusForbidden, "installation_admin_required",
			"The default agent's name and avatar are the same in every workspace, so only an installation administrator changes them.")
	}
	return unavailable(err)
}

// manager is the caller as an owner or admin of the workspace.
func (s *Service) manager(c *httpx.Ctx) (id.ID, *policy.Actor, error) {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return id.ID{}, nil, err
	}
	if !actor.Can(policy.AgentsManage) {
		return id.ID{}, nil, forbiddenAgents()
	}
	return workspaceID, actor, nil
}

// stillManager checks the role again inside the write transaction.
func stillManager(ctx context.Context, tx *sql.Tx, workspaceID, userID id.ID) error {
	actor, err := access.Actor(ctx, tx, workspaceID, userID)
	if err != nil {
		return err
	}
	if actor == nil || !actor.Can(policy.AgentsManage) {
		return errSaveForbidden
	}
	return nil
}

// ---------------------------------------------------------------------------------------------
// Views

type channelView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// viewerIn: the viewer is a member of it (a private channel's name is only for its members and managers).
	viewerIn bool
}

// ExternalCard is an external agent's part of its card (Rust external::ExternalView, S8). The credential fields
// are for owners and admins only: the list clears them for others.
type ExternalCard struct {
	WorkspaceID string          `json:"workspace_id"`
	AgentID     string          `json:"agent_id"`
	Scopes      []string        `json:"scopes"`
	AllowDms    bool            `json:"allow_dms"`
	Projects    json.RawMessage `json:"projects"`
	LastSeenAt  *int64          `json:"last_seen_at"`
	Tokens      json.RawMessage `json:"tokens"`
	Connections json.RawMessage `json:"connections"`
	PushURL     *string         `json:"push_url"`
	PushFormat  *string         `json:"push_format"`
	PushState   *string         `json:"push_state"`
	Deliveries  json.RawMessage `json:"deliveries"`
}

// ExternalCardView is the external part of profile profileID's card, nil for an internal agent (Rust
// external::view). S8 (agent/external) sets it; while it is nil no card has an external part.
var ExternalCardView func(ctx context.Context, q db.Querier, profileID string) (*ExternalCard, error)

type agentView struct {
	ID                string        `json:"id"`
	UserID            string        `json:"user_id"`
	Name              string        `json:"name"`
	AvatarURL         *string       `json:"avatar_url"`
	Instructions      string        `json:"instructions"`
	Summary           string        `json:"summary"`
	Tools             []string      `json:"tools"`
	Model             *string       `json:"model"`
	Thinking          *string       `json:"thinking"`
	AnswerLevel       string        `json:"answer_level"`
	Billing           string        `json:"billing"`
	AllChannels       bool          `json:"all_channels"`
	Channels          []channelView `json:"channels"`
	IntegrationIDs    []string      `json:"integration_ids"`
	SelectedUsersOnly bool          `json:"selected_users_only"`
	UserIDs           []string      `json:"user_ids"`
	Usable            bool          `json:"usable"`
	CreatedAt         int64         `json:"created_at"`
	UpdatedAt         int64         `json:"updated_at"`
	Kind              string        `json:"kind"`
	External          *ExternalCard `json:"external,omitempty"`
	// RunStatus: whether it can run for the viewer now (run_status.go); empty for an external agent.
	RunStatus string `json:"run_status,omitempty"`
}

type defaultAgentView struct {
	UserID         string   `json:"user_id"`
	Name           string   `json:"name"`
	AvatarURL      *string  `json:"avatar_url"`
	Instructions   string   `json:"instructions"`
	Summary        string   `json:"summary"`
	Model          *string  `json:"model"`
	Thinking       *string  `json:"thinking"`
	AnswerLevel    string   `json:"answer_level"`
	Billing        string   `json:"billing"`
	IntegrationIDs []string `json:"integration_ids"`
	RunStatus      string   `json:"run_status"`
	// Sandbox: the Code sandbox switch in this workspace (sandbox_shell, off by default).
	Sandbox   bool `json:"sandbox"`
	CanRename bool `json:"can_rename"`
}

type integrationOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type toolView struct {
	Name   string `json:"name"`
	Group  string `json:"group"`
	Writes bool   `json:"writes"`
}

func scanStrings(ctx context.Context, q db.Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		list = append(list, value)
	}
	return list, rows.Err()
}

func (s *Service) agentViews(ctx context.Context, workspaceID, viewer id.ID, only *id.ID) ([]agentView, error) {
	pool := s.db.Pool()
	query := "SELECT p.id, p.user_id, u.display_name, a.updated_at AS avatar_at, p.instructions, p.tools, " +
		"p.model, p.thinking, p.answer_level, p.all_channels, p.created_at, p.updated_at, p.kind, " +
		"p.selected_users_only, p.billing, COALESCE(p.summary, '') AS summary FROM agent_profiles p " +
		"JOIN users u ON u.id = p.user_id LEFT JOIN user_avatars a ON a.user_id = p.user_id " +
		"WHERE p.deleted_at IS NULL AND p.workspace_id = $1"
	args := []any{workspaceID}
	if only != nil {
		query += " AND p.id = $2"
		args = append(args, *only)
	}
	query += " ORDER BY lower(u.display_name), p.id"
	rows, err := pool.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	views := []agentView{}
	for rows.Next() {
		var (
			view                       agentView
			avatarAt                   sql.NullInt64
			tools                      string
			model, thinking            sql.NullString
			allChannels, selectedUsers db.Flag
		)
		if err := rows.Scan(&view.ID, &view.UserID, &view.Name, &avatarAt, &view.Instructions, &tools, &model, &thinking,
			&view.AnswerLevel, &allChannels, &view.CreatedAt, &view.UpdatedAt, &view.Kind, &selectedUsers,
			&view.Billing, &view.Summary); err != nil {
			rows.Close()
			return nil, err
		}
		if user, err := id.Parse(view.UserID); err == nil {
			view.AvatarURL = identity.AvatarURL(user, nullInt(avatarAt))
		}
		if view.Tools = decodeTools(sql.NullString{String: tools, Valid: true}); view.Tools == nil {
			view.Tools = []string{}
		}
		view.Model, view.Thinking = nullString(model), nullString(thinking)
		view.AllChannels, view.SelectedUsersOnly = bool(allChannels), bool(selectedUsers)
		views = append(views, view)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range views {
		view := &views[i]
		channelRows, err := pool.QueryContext(ctx, "SELECT c.id, c.name, c.kind, EXISTS (SELECT 1 FROM chat_members m "+
			"WHERE m.conversation_id = c.id AND m.user_id = $2) AS viewer_in FROM agent_profile_channels a "+
			"JOIN chat_conversations c ON c.id = a.conversation_id WHERE a.agent_id = $1 ORDER BY c.name", view.ID, viewer)
		if err != nil {
			return nil, err
		}
		view.Channels = []channelView{}
		for channelRows.Next() {
			var channel channelView
			var viewerIn db.Flag
			if err := channelRows.Scan(&channel.ID, &channel.Name, &channel.Kind, &viewerIn); err != nil {
				channelRows.Close()
				return nil, err
			}
			channel.viewerIn = bool(viewerIn)
			view.Channels = append(view.Channels, channel)
		}
		channelRows.Close()
		if view.IntegrationIDs, err = scanStrings(ctx, pool, "SELECT integration_id FROM agent_profile_integrations "+
			"WHERE agent_id = $1 ORDER BY integration_id", view.ID); err != nil {
			return nil, err
		}
		// Only people who are still members (not guests): a member who left keeps no place on it.
		if view.UserIDs, err = scanStrings(ctx, pool, "SELECT a.user_id FROM agent_profile_users a JOIN memberships m "+
			"ON m.user_id = a.user_id AND m.workspace_id = $2 AND m.role <> 'guest' WHERE a.agent_id = $1 "+
			"ORDER BY a.user_id", view.ID, workspaceID); err != nil {
			return nil, err
		}
		view.Usable = !view.SelectedUsersOnly || slices.Contains(view.UserIDs, viewer.String())
		if ExternalCardView != nil {
			if view.External, err = ExternalCardView(ctx, pool, view.ID); err != nil {
				return nil, err
			}
		}
	}
	return views, nil
}

// workspaceIntegrations is the workspace's integrations, by name: the ticks of every agent card.
func workspaceIntegrations(ctx context.Context, q db.Querier, workspaceID id.ID) ([]integrationOption, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, name, kind FROM agent_integrations WHERE workspace_id = $1 "+
		"ORDER BY lower(name), id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []integrationOption{}
	for rows.Next() {
		var option integrationOption
		if err := rows.Scan(&option.ID, &option.Name, &option.Kind); err != nil {
			return nil, err
		}
		list = append(list, option)
	}
	return list, rows.Err()
}

// IntegrationAccess is what one agent may use of the workspace's integrations, before each integration's role
// rule: the default agent every integration but Off (new ones are on), a custom agent only On (new ones are off).
type IntegrationAccess struct {
	Default bool
	List    []string
}

// Allows reports whether the integration is on for the agent.
func (a IntegrationAccess) Allows(integrationID string) bool {
	if a.Default {
		return !slices.Contains(a.List, integrationID)
	}
	return slices.Contains(a.List, integrationID)
}

// IntegrationAccessOf is what agent (nil: the default agent) may use in the workspace. A deleted agent: nothing.
func IntegrationAccessOf(ctx context.Context, q db.Querier, workspaceID id.ID, agent *id.ID) (IntegrationAccess, error) {
	if agent == nil {
		off, err := scanStrings(ctx, q, "SELECT o.integration_id FROM agent_default_integrations_off o "+
			"JOIN agent_integrations i ON i.id = o.integration_id WHERE i.workspace_id = $1", workspaceID)
		return IntegrationAccess{Default: true, List: off}, err
	}
	on, err := scanStrings(ctx, q, "SELECT a.integration_id FROM agent_profile_integrations a "+
		"JOIN agent_profiles p ON p.id = a.agent_id "+
		"WHERE p.workspace_id = $1 AND p.user_id = $2 AND p.deleted_at IS NULL", workspaceID, *agent)
	return IntegrationAccess{List: on}, err
}

// checkedIntegrations is the listed integrations, each once, if every one is the workspace's.
func checkedIntegrations(ctx context.Context, q db.Querier, workspaceID id.ID, ids []string) ([]string, error) {
	known, err := workspaceIntegrations(ctx, q, workspaceID)
	if err != nil {
		return nil, err
	}
	knownIDs := make([]string, 0, len(known))
	for _, integration := range known {
		knownIDs = append(knownIDs, integration.ID)
	}
	for _, wanted := range ids {
		if !slices.Contains(knownIDs, wanted) {
			return nil, errInvalid("One of the connected services is not this workspace's.")
		}
	}
	list := []string{}
	for _, known := range knownIDs {
		if slices.Contains(ids, known) {
			list = append(list, known)
		}
	}
	return list, nil
}

func setIntegrations(ctx context.Context, q db.Querier, profileID id.ID, ids []string) error {
	if _, err := q.ExecContext(ctx, "DELETE FROM agent_profile_integrations WHERE agent_id = $1", profileID); err != nil {
		return err
	}
	for _, integration := range ids {
		if _, err := q.ExecContext(ctx, "INSERT INTO agent_profile_integrations (agent_id, integration_id) "+
			"VALUES ($1, $2)", profileID, integration); err != nil {
			return err
		}
	}
	return nil
}

// SetAccess sets who can use the agent: everyone (selectedOnly false; the list is kept for a later switch back)
// or the people in userIDs, each a member of the workspace who is not a guest or an agent. A nil list keeps the
// old one. A list with nobody is refused.
func SetAccess(ctx context.Context, q db.Querier, workspaceID, profileID id.ID, selectedOnly *bool, userIDs []id.ID,
	setUsers bool) error {
	if setUsers {
		if len(userIDs) > MaxAgentUsers {
			return errInvalid("An agent's list can have at most 200 people.")
		}
		for _, user := range userIDs {
			var person db.Flag
			if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM memberships m JOIN users u ON u.id = m.user_id "+
				"WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.role <> 'guest' "+
				"AND NOT EXISTS (SELECT 1 FROM agent_profiles p WHERE p.user_id = m.user_id) "+
				"AND NOT EXISTS (SELECT 1 FROM agent_bot b WHERE b.user_id = m.user_id))", workspaceID, user).
				Scan(&person); err != nil {
				return err
			}
			if !bool(person) {
				return errInvalid("One of the people is not a member of this workspace.")
			}
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM agent_profile_users WHERE agent_id = $1", profileID); err != nil {
			return err
		}
		if len(userIDs) > 0 {
			builder := db.NewSqlBuilder("INSERT INTO agent_profile_users (agent_id, user_id) VALUES ")
			for index, user := range userIDs {
				if index > 0 {
					builder.Push(", ")
				}
				builder.Push("(").PushBind(profileID).Push(", ").PushBind(user).Push(")")
			}
			builder.Push(" ON CONFLICT (agent_id, user_id) DO NOTHING")
			if _, err := q.ExecContext(ctx, builder.SQL(), builder.Args()...); err != nil {
				return err
			}
		}
	}
	if selectedOnly != nil {
		if _, err := q.ExecContext(ctx, "UPDATE agent_profiles SET selected_users_only = $1 WHERE id = $2",
			boolFlag(*selectedOnly), profileID); err != nil {
			return err
		}
	}
	var empty db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles p WHERE p.id = $1 "+
		"AND p.selected_users_only = 1 AND NOT EXISTS (SELECT 1 FROM agent_profile_users a WHERE a.agent_id = p.id))",
		profileID).Scan(&empty); err != nil {
		return err
	}
	if bool(empty) {
		return errInvalid("Pick at least one person who can use this agent.")
	}
	return nil
}

// SetChannels joins the agent's bot user to the listed channels and takes it out of channels it left. The
// channels must be in the workspace, and a private one must have the caller in it.
func SetChannels(ctx context.Context, q db.Querier, workspaceID, actor id.ID, agent *LiveAgent, channelIDs []id.ID,
	now timestamp.Millis) error {
	if len(channelIDs) > MaxChannels {
		return errInvalid("An agent can have at most 100 channels.")
	}
	for _, channel := range channelIDs {
		var visible db.Flag
		if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_conversations c WHERE c.id = $1 "+
			"AND c.workspace_id = $2 AND c.kind <> 'dm' AND (c.kind = 'public' OR EXISTS (SELECT 1 FROM chat_members m "+
			"WHERE m.conversation_id = c.id AND m.user_id = $3)))", channel, workspaceID, actor).Scan(&visible); err != nil {
			return err
		}
		if !bool(visible) {
			return errInvalid("One of the channels does not exist or is not yours to pick.")
		}
	}
	old, err := scanStrings(ctx, q, "SELECT conversation_id FROM agent_profile_channels WHERE agent_id = $1",
		agent.ProfileID)
	if err != nil {
		return err
	}
	for _, gone := range old {
		if slices.ContainsFunc(channelIDs, func(channel id.ID) bool { return channel.String() == gone }) {
			continue
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM agent_profile_channels WHERE agent_id = $1 AND conversation_id = $2",
			agent.ProfileID, gone); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM chat_members WHERE conversation_id = $1 AND user_id = $2",
			gone, agent.UserID); err != nil {
			return err
		}
	}
	for _, channel := range channelIDs {
		if _, err := q.ExecContext(ctx, "INSERT INTO agent_profile_channels (agent_id, conversation_id) VALUES ($1, $2) "+
			"ON CONFLICT (agent_id, conversation_id) DO NOTHING", agent.ProfileID, channel); err != nil {
			return err
		}
		// In with everything read, as a member brought in by a mention (inputs record).
		if _, err := q.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, "+
			"last_read_message_id, read_count, joined_at) SELECT c.id, $2, c.workspace_id, 'mentions', NULL, "+
			"c.message_count, $3 FROM chat_conversations c WHERE c.id = $1 ON CONFLICT (conversation_id, user_id) DO NOTHING",
			channel, agent.UserID, now); err != nil {
			return err
		}
	}
	return nil
}

// NameTaken reports whether another account has this name (any case, trimmed): `@Name` must reach one account.
func NameTaken(ctx context.Context, q db.Querier, own *id.ID, name string) (bool, error) {
	ownText := ""
	if own != nil {
		ownText = own.String()
	}
	names, err := scanStrings(ctx, q, "SELECT DISTINCT display_name FROM users WHERE id <> $1", ownText)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(names, func(other string) bool { return SameName(other, name) }), nil
}

// LoadLive is the live profile agentID of the workspace.
func LoadLive(ctx context.Context, q db.Querier, workspaceID, agentID id.ID) (*LiveAgent, error) {
	var (
		userText string
		all      db.Flag
	)
	err := q.QueryRowContext(ctx, "SELECT user_id, all_channels FROM agent_profiles WHERE id = $1 AND workspace_id = $2 "+
		"AND deleted_at IS NULL", agentID, workspaceID).Scan(&userText, &all)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errSaveNotFound
	}
	if err != nil {
		return nil, err
	}
	userID, err := id.Parse(userText)
	if err != nil {
		return nil, errSaveNotFound
	}
	return &LiveAgent{ProfileID: agentID, UserID: userID, AllChannels: bool(all)}, nil
}

// IsExternal reports whether the profile is an external agent (deleted ones too).
func IsExternal(ctx context.Context, q db.Querier, profileID id.ID) (bool, error) {
	var external db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles WHERE id = $1 AND kind = 'external')",
		profileID).Scan(&external)
	return bool(external), err
}

// RevokeExternal stops every grant and token of the agent at once (Rust external::revoke_all), in the delete's
// transaction.
func RevokeExternal(ctx context.Context, q db.Querier, profileID id.ID, now timestamp.Millis) error {
	for _, statement := range []string{
		"UPDATE oauth_grants SET revoked_at = $1 WHERE agent_profile_id = $2 AND revoked_at IS NULL",
		"UPDATE agent_tokens SET revoked_at = $1 WHERE agent_id = $2 AND revoked_at IS NULL",
	} {
		if _, err := q.ExecContext(ctx, statement, now, profileID); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, "UPDATE agent_profiles SET push_url = NULL, push_secret = NULL WHERE id = $1", profileID)
	return err
}

// ---------------------------------------------------------------------------------------------
// Model check

// checkedModel is the model and thinking level, checked against what the sidecar offers. An empty value is null.
func (s *Service) checkedModel(ctx context.Context, model, thinking httpx.Patch[string]) (httpx.Patch[string],
	httpx.Patch[string], error) {
	if thinking.Value != nil && *thinking.Value == "" {
		thinking.Value = nil
	}
	if thinking.Value != nil && !slices.Contains(ThinkingLevels, *thinking.Value) {
		return model, thinking, invalid("The thinking level must be minimal, low, medium, high, xhigh or max.")
	}
	if model.Value != nil {
		trimmed := strings.TrimFunc(*model.Value, unicode.IsSpace)
		if trimmed == "" {
			model.Value = nil
		} else {
			model.Value = &trimmed
		}
	}
	if model.Value != nil {
		available := s.sidecarModels(ctx)
		if available == nil {
			return model, thinking, apiError(http.StatusBadGateway, "agent_offline",
				"The agent service is offline, so the model cannot be checked. Try again when it runs.")
		}
		if !slices.ContainsFunc(available.Models, func(option modelOption) bool { return option.ID == *model.Value }) {
			return model, thinking, invalid("The agent does not know this model.")
		}
	}
	return model, thinking, nil
}

// ---------------------------------------------------------------------------------------------
// Routes

func (s *Service) listAgents(c *httpx.Ctx) error {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	agents, err := s.agentViews(ctx, workspaceID, actor.UserID, nil)
	if err != nil {
		return unavailable(err)
	}
	canManage := actor.Can(policy.AgentsManage)
	// Who can use an agent is for owners and admins; others see only the agents they may use.
	if !canManage {
		usable := []agentView{}
		for _, agent := range agents {
			if agent.Usable {
				agent.UserIDs = []string{}
				usable = append(usable, agent)
			}
		}
		agents = usable
		for i := range agents {
			agent := &agents[i]
			// A private channel's name only for its members; the connected services' ids only with their names.
			channels := []channelView{}
			for _, channel := range agent.Channels {
				if channel.Kind == "public" || channel.viewerIn {
					channels = append(channels, channel)
				}
			}
			agent.Channels, agent.IntegrationIDs = channels, []string{}
			// An external agent's credentials and project list are for owners and admins only.
			if external := agent.External; external != nil {
				empty := json.RawMessage("[]")
				external.Tokens, external.Connections, external.Deliveries, external.Projects = empty, empty, empty, empty
				external.PushURL, external.PushFormat, external.PushState = nil, nil, nil
			}
		}
	}
	canRename, _ := s.identity.IsInstallationAdmin(ctx, actor.UserID)
	defaultAgent, err := s.defaultView(ctx, workspaceID, canRename)
	if err != nil {
		return unavailable(err)
	}
	if !canManage {
		defaultAgent.IntegrationIDs = []string{}
	}
	payer, err := s.viewerPayer(ctx, workspaceID, actor.UserID)
	if err != nil {
		return unavailable(err)
	}
	defaultAgent.RunStatus = payer.status(defaultAgent.Billing, false)
	for i := range agents {
		if agents[i].Kind == "external" {
			continue
		}
		spent, err := agentTokensSpent(ctx, s.db.Pool(), agents[i].UserID)
		if err != nil {
			return unavailable(err)
		}
		agents[i].RunStatus = payer.status(agents[i].Billing, spent)
	}
	integrations := []integrationOption{}
	if canManage {
		if integrations, err = workspaceIntegrations(ctx, s.db.Pool(), workspaceID); err != nil {
			return unavailable(err)
		}
	}
	tools := make([]toolView, 0, len(ToolCatalog))
	for _, tool := range ToolCatalog {
		tools = append(tools, toolView{Name: tool.Name, Group: tool.Group, Writes: tool.Writes})
	}
	var models *sidecarModels
	if canManage {
		models = s.sidecarModels(ctx)
	}
	workspaceModel, err := workspaceModelSummary(ctx, s.db.Pool(), workspaceID)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(map[string]any{
		"workspace_model":        workspaceModel,
		"default_agent":          defaultAgent,
		"agents":                 agents,
		"integrations":           integrations,
		"can_manage":             canManage,
		"tools":                  tools,
		"models":                 models,
		"thinking_levels":        ThinkingLevels,
		"max_instructions_chars": MaxProfileInstructionsChars,
		"max_agents":             MaxAgents,
		"agent_sandbox":          s.sandboxKeysValue != nil,
	})
}

type agentBody struct {
	Name         *string             `json:"name"`
	Instructions *string             `json:"instructions"`
	Summary      *string             `json:"summary"`
	Tools        *[]string           `json:"tools"`
	Model        httpx.Patch[string] `json:"model"`
	Thinking     httpx.Patch[string] `json:"thinking"`
	AnswerLevel  *string             `json:"answer_level"`
	Billing      *string             `json:"billing"`
	AllChannels  *bool               `json:"all_channels"`
	ChannelIDs   *[]id.ID            `json:"channel_ids"`
	// The integrations it may use; absent on update keeps them.
	IntegrationIDs *[]string `json:"integration_ids"`
	// Only UserIDs may use it; absent keeps it (everyone on create).
	SelectedUsersOnly *bool `json:"selected_users_only"`
	// The people who may use it when SelectedUsersOnly; absent keeps them (the creator on create).
	UserIDs *[]id.ID `json:"user_ids"`
}

func deref[T any](value *T) T {
	var zero T
	if value == nil {
		return zero
	}
	return *value
}

func lenOf[T any](value *[]T) any {
	if value == nil {
		return nil
	}
	return len(*value)
}

func toolsJSON(tools []string) string {
	data, err := json.Marshal(tools)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func (s *Service) createAgent(c *httpx.Ctx) error {
	var body agentBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	name, err := CheckedName(deref(body.Name))
	if err != nil {
		return invalid(err.Error())
	}
	instructions, err := CheckedInstructions(deref(body.Instructions))
	if err != nil {
		return invalid(err.Error())
	}
	summary, err := CheckedSummary(deref(body.Summary))
	if err != nil {
		return invalid(err.Error())
	}
	tools, err := CheckedTools(deref(body.Tools))
	if err != nil {
		return invalid(err.Error())
	}
	level, err := checkedAnswerLevel(body.AnswerLevel)
	if err != nil {
		return invalid(err.Error())
	}
	answerLevel := "normal"
	if level != nil {
		answerLevel = *level
	}
	pays, err := checkedBilling(body.Billing)
	if err != nil {
		return invalid(err.Error())
	}
	billing := "personal"
	if pays != nil {
		billing = *pays
	}
	ctx := c.Context()
	model, thinking, err := s.checkedModel(ctx, body.Model, body.Thinking)
	if err != nil {
		return err
	}
	// The hash of a random secret that is thrown away: no password signs in as the agent.
	hash, err := password.NewService().Hash(identity.GenerateOpaqueToken())
	if err != nil {
		return unavailable(err)
	}
	allChannels := deref(body.AllChannels)
	users := []id.ID{actor.UserID}
	if body.UserIDs != nil {
		users = *body.UserIDs
	}
	created, err := func() (id.ID, error) {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return id.ID{}, err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return id.ID{}, err
		}
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM agent_profiles WHERE workspace_id = $1 "+
			"AND deleted_at IS NULL", workspaceID).Scan(&count); err != nil {
			return id.ID{}, err
		}
		if count >= MaxAgents {
			return id.ID{}, errAgentLimit
		}
		if taken, err := NameTaken(ctx, tx, nil, name); err != nil || taken {
			if err == nil {
				err = errNameTaken
			}
			return id.ID{}, err
		}
		now := timestamp.Now()
		userID, profileID := id.New(), id.New()
		email, err := HandleEmail(ctx, tx, workspaceID, userID, name)
		if err != nil {
			return id.ID{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO users (id, email, normalized_email, display_name, password_hash, "+
			"created_at, updated_at) VALUES ($1, $2, $2, $3, $4, $5, $5)", userID, email, name, hash, now); err != nil {
			return id.ID{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, "+
			"updated_at) VALUES ($1, $2, $3, 'member', 0, $4, $4)", id.New(), workspaceID, userID, now); err != nil {
			return id.ID{}, err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_profiles (id, workspace_id, user_id, instructions, tools, "+
			"model, thinking, all_channels, created_by, created_at, updated_at, answer_level, billing, summary) "+
			"VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10, $11, $12, $13)", profileID, workspaceID, userID,
			instructions, toolsJSON(tools), model.Value, thinking.Value, boolFlag(allChannels), actor.UserID, now,
			answerLevel, billing, nullIfEmpty(summary)); err != nil {
			return id.ID{}, err
		}
		agent := &LiveAgent{ProfileID: profileID, UserID: userID, AllChannels: allChannels}
		if err := SetChannels(ctx, tx, workspaceID, actor.UserID, agent, deref(body.ChannelIDs), now); err != nil {
			return id.ID{}, err
		}
		integrations, err := checkedIntegrations(ctx, tx, workspaceID, deref(body.IntegrationIDs))
		if err != nil {
			return id.ID{}, err
		}
		if err := setIntegrations(ctx, tx, profileID, integrations); err != nil {
			return id.ID{}, err
		}
		if err := SetAccess(ctx, tx, workspaceID, profileID, body.SelectedUsersOnly, users, true); err != nil {
			return id.ID{}, err
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_profile.create",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &profileID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name, "tools": len(tools), "integrations": len(integrations),
				"selected_users_only": deref(body.SelectedUsersOnly), "users": len(users), "billing": billing},
			Now: now}); err != nil {
			return id.ID{}, err
		}
		return profileID, tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	return s.oneAgent(c, workspaceID, actor.UserID, created)
}

func (s *Service) oneAgent(c *httpx.Ctx, workspaceID, viewer, profileID id.ID) error {
	views, err := s.agentViews(c.Context(), workspaceID, viewer, &profileID)
	if err != nil {
		return unavailable(err)
	}
	if len(views) == 0 {
		return notFound()
	}
	return c.OK(views[0])
}

func (s *Service) updateAgent(c *httpx.Ctx) error {
	var body agentBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	var name, instructions, summary *string
	if body.Name != nil {
		checked, err := CheckedName(*body.Name)
		if err != nil {
			return invalid(err.Error())
		}
		name = &checked
	}
	if body.Instructions != nil {
		checked, err := CheckedInstructions(*body.Instructions)
		if err != nil {
			return invalid(err.Error())
		}
		instructions = &checked
	}
	if body.Summary != nil {
		checked, err := CheckedSummary(*body.Summary)
		if err != nil {
			return invalid(err.Error())
		}
		summary = &checked
	}
	var tools []string
	if body.Tools != nil {
		if tools, err = CheckedTools(*body.Tools); err != nil {
			return invalid(err.Error())
		}
	}
	answerLevel, err := checkedAnswerLevel(body.AnswerLevel)
	if err != nil {
		return invalid(err.Error())
	}
	billing, err := checkedBilling(body.Billing)
	if err != nil {
		return invalid(err.Error())
	}
	ctx := c.Context()
	model, thinking, err := s.checkedModel(ctx, body.Model, body.Thinking)
	if err != nil {
		return err
	}
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		agent, err := LoadLive(ctx, tx, workspaceID, agentID)
		if err != nil {
			return err
		}
		if external, err := IsExternal(ctx, tx, agentID); err != nil || external {
			if err == nil {
				err = errInvalid("Edit an external agent with its own form.")
			}
			return err
		}
		now := timestamp.Now()
		if name != nil {
			if taken, err := NameTaken(ctx, tx, &agent.UserID, *name); err != nil || taken {
				if err == nil {
					err = errNameTaken
				}
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE users SET display_name = $1, updated_at = $2, version = version + 1 "+
				"WHERE id = $3", *name, now, agent.UserID); err != nil {
				return err
			}
			if err := SyncHandle(ctx, tx, workspaceID, agent.UserID, *name, now); err != nil {
				return err
			}
		}
		update := db.NewSqlBuilder("UPDATE agent_profiles SET updated_at = ").PushBind(now)
		if instructions != nil {
			update.Push(", instructions = ").PushBind(*instructions)
		}
		if summary != nil {
			update.Push(", summary = ").PushBind(nullIfEmpty(*summary))
		}
		if body.Tools != nil {
			update.Push(", tools = ").PushBind(toolsJSON(tools))
		}
		if model.Set {
			update.Push(", model = ").PushBind(model.Value)
		}
		if thinking.Set {
			update.Push(", thinking = ").PushBind(thinking.Value)
		}
		if answerLevel != nil {
			update.Push(", answer_level = ").PushBind(*answerLevel)
		}
		if billing != nil {
			update.Push(", billing = ").PushBind(*billing)
		}
		if body.AllChannels != nil {
			update.Push(", all_channels = ").PushBind(boolFlag(*body.AllChannels))
			agent.AllChannels = *body.AllChannels
		}
		update.Push(" WHERE id = ").PushBind(agentID)
		if _, err := tx.ExecContext(ctx, update.SQL(), update.Args()...); err != nil {
			return err
		}
		if body.Tools != nil && !slices.Contains(tools, SandboxTool) {
			if err := SwitchOffSandbox(ctx, tx, agent.UserID, "the sandbox tool was turned off for this agent",
				int64(now)); err != nil {
				return err
			}
		}
		if body.ChannelIDs != nil {
			if err := SetChannels(ctx, tx, workspaceID, actor.UserID, agent, *body.ChannelIDs, now); err != nil {
				return err
			}
		}
		var integrations any
		if body.IntegrationIDs != nil {
			ids, err := checkedIntegrations(ctx, tx, workspaceID, *body.IntegrationIDs)
			if err != nil {
				return err
			}
			if err := setIntegrations(ctx, tx, agentID, ids); err != nil {
				return err
			}
			integrations = len(ids)
		}
		if err := SetAccess(ctx, tx, workspaceID, agentID, body.SelectedUsersOnly, deref(body.UserIDs),
			body.UserIDs != nil); err != nil {
			return err
		}
		var toolCount any
		if body.Tools != nil {
			toolCount = len(tools)
		}
		var selected any
		if body.SelectedUsersOnly != nil {
			selected = *body.SelectedUsersOnly
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_profile.update",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &agentID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name, "tools": toolCount, "integrations": integrations,
				"selected_users_only": selected, "users": lenOf(body.UserIDs), "billing": billing}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	return s.oneAgent(c, workspaceID, actor.UserID, agentID)
}

// deleteAgent: nobody can reach the agent any more, its routines pause, its waiting inputs go, and its bot user is
// suspended and renamed "<name> (deleted)", so its messages and DMs stay readable and its name is free again.
func (s *Service) deleteAgent(c *httpx.Ctx) error {
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return err
	}
	ctx := c.Context()
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		agent, err := LoadLive(ctx, tx, workspaceID, agentID)
		if err != nil {
			return err
		}
		now := timestamp.Now()
		if err := RevokeExternal(ctx, tx, agentID, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE agent_profiles SET deleted_at = $1, updated_at = $1 WHERE id = $2",
			now, agentID); err != nil {
			return err
		}
		var name string
		if err := tx.QueryRowContext(ctx, "SELECT display_name FROM users WHERE id = $1", agent.UserID).Scan(&name); err != nil {
			return err
		}
		for _, step := range []struct {
			query string
			args  []any
		}{
			{"UPDATE users SET display_name = $1, suspended_at = $2, updated_at = $2, version = version + 1 WHERE id = $3",
				[]any{name + " (deleted)", now, agent.UserID}},
			{"UPDATE agent_routines SET status = 'paused', paused_reason = $1, next_run_at = NULL, " +
				"pending_run_id = NULL, updated_at = $2 WHERE agent_user_id = $3",
				[]any{"Paused: its agent was deleted.", now, agent.UserID}},
			{"UPDATE agent_inputs SET acked_at = $1 WHERE agent_user_id = $2 AND acked_at IS NULL",
				[]any{now, agent.UserID}},
			{"UPDATE agent_threads SET status = 'idle', waiting_for_user_id = NULL, updated_at = $1 " +
				"WHERE agent_user_id = $2", []any{now, agent.UserID}},
		} {
			if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
				return err
			}
		}
		if err := SwitchOffSandbox(ctx, tx, agent.UserID, "the agent was deleted", int64(now)); err != nil {
			return err
		}
		// Its sessions end now: a run that is going cannot act any more.
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE id IN (SELECT session_id FROM agent_sessions "+
			"WHERE agent_user_id = $1)", agent.UserID); err != nil {
			return err
		}
		actorID := actor.UserID
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_profile.delete",
			Outcome: audit.Success, ResourceType: "agent_profile", ResourceID: &agentID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name}, Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	return c.NoContent()
}

// agentUser is the bot user of a live agent of the workspace, for an owner or admin.
func (s *Service) agentUser(c *httpx.Ctx) (id.ID, error) {
	workspaceID, _, err := s.manager(c)
	if err != nil {
		return id.ID{}, err
	}
	agentID, err := pathID(c, "agent_id")
	if err != nil {
		return id.ID{}, err
	}
	agent, err := LoadLive(c.Context(), s.db.Pool(), workspaceID, agentID)
	if errors.Is(err, errSaveNotFound) {
		return id.ID{}, notFound()
	}
	if err != nil {
		return id.ID{}, unavailable(err)
	}
	return agent.UserID, nil
}

// multipartBoundary is the boundary of a multipart/form-data request; without one Rust's Multipart extractor
// answers a plain-text 400 before the handler.
func multipartBoundary(c *httpx.Ctx) (string, bool) {
	mediaType, params, err := mime.ParseMediaType(c.R.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
		c.W.WriteHeader(http.StatusBadRequest)
		_, _ = c.W.Write([]byte("Invalid `boundary` for `multipart/form-data` request"))
		return "", false
	}
	return params["boundary"], true
}

const maxAvatarBytes = 512 * 1024

// setAvatar is the avatar of user: a PNG, JPEG or WebP image of at most 512 KiB in the multipart field `file`.
func (s *Service) setAvatar(c *httpx.Ctx, boundary string, user id.ID) error {
	bad := apiError(http.StatusBadRequest, "invalid_multipart", `Send the image as the multipart field "file".`)
	// Rust's default body limit (2 MiB) ends a larger upload as a multipart error.
	reader := multipart.NewReader(http.MaxBytesReader(c.W, c.R.Body, 2<<20), boundary)
	var image []byte
	found := false
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return bad
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return bad
		}
		if part.FormName() == "file" {
			image, found = data, true
		}
	}
	if !found {
		return bad
	}
	if len(image) > maxAvatarBytes {
		return apiError(http.StatusRequestEntityTooLarge, "avatar_too_large", "The image must be at most 512 KiB.")
	}
	mimeType := identity.AvatarMimeType(image)
	if mimeType == "" {
		return invalid("Upload a PNG, JPEG or WebP image.")
	}
	if err := identity.SetUserAvatar(c.Context(), s.db, s.uploads, user, mimeType, image, c.RequestID(),
		timestamp.Now()); err != nil {
		return apiError(http.StatusInternalServerError, "internal", "The avatar could not be changed.")
	}
	return c.NoContent()
}

func (s *Service) clearAvatar(c *httpx.Ctx, user id.ID) error {
	if err := identity.RemoveUserAvatar(c.Context(), s.db, user, c.RequestID(), timestamp.Now()); err != nil {
		return apiError(http.StatusInternalServerError, "internal", "The avatar could not be changed.")
	}
	return c.NoContent()
}

func (s *Service) uploadAvatar(c *httpx.Ctx) error {
	boundary, ok := multipartBoundary(c)
	if !ok {
		return nil
	}
	user, err := s.agentUser(c)
	if err != nil {
		return err
	}
	return s.setAvatar(c, boundary, user)
}

func (s *Service) removeAvatar(c *httpx.Ctx) error {
	user, err := s.agentUser(c)
	if err != nil {
		return err
	}
	return s.clearAvatar(c, user)
}

// ---------------------------------------------------------------------------------------------
// The default agent's card

func (s *Service) defaultView(ctx context.Context, workspaceID id.ID, canRename bool) (*defaultAgentView, error) {
	pool := s.db.Pool()
	userID, err := EnsureBot(ctx, s.db)
	if err != nil {
		return nil, err
	}
	view := &defaultAgentView{UserID: userID.String(), AnswerLevel: "normal", Billing: "personal", CanRename: canRename}
	var avatarAt sql.NullInt64
	if err := pool.QueryRowContext(ctx, "SELECT u.display_name, a.updated_at AS avatar_at FROM users u "+
		"LEFT JOIN user_avatars a ON a.user_id = u.id WHERE u.id = $1", userID).Scan(&view.Name, &avatarAt); err != nil {
		return nil, err
	}
	view.AvatarURL = identity.AvatarURL(userID, nullInt(avatarAt))
	var model, thinking sql.NullString
	var sandbox int64
	err = pool.QueryRowContext(ctx, "SELECT instructions, model, thinking, answer_level, billing, sandbox_shell, "+
		"COALESCE(summary, '') AS summary FROM agent_default_profiles WHERE workspace_id = $1", workspaceID).Scan(
		&view.Instructions, &model, &thinking, &view.AnswerLevel, &view.Billing, &sandbox, &view.Summary)
	view.Sandbox = sandbox == 1
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	view.Model, view.Thinking = nullString(model), nullString(thinking)
	accessOf, err := IntegrationAccessOf(ctx, pool, workspaceID, nil)
	if err != nil {
		return nil, err
	}
	integrations, err := workspaceIntegrations(ctx, pool, workspaceID)
	if err != nil {
		return nil, err
	}
	view.IntegrationIDs = []string{}
	for _, integration := range integrations {
		if accessOf.Allows(integration.ID) {
			view.IntegrationIDs = append(view.IntegrationIDs, integration.ID)
		}
	}
	return view, nil
}

type defaultBody struct {
	// Installation admins only.
	Name           *string             `json:"name"`
	Instructions   *string             `json:"instructions"`
	Summary        *string             `json:"summary"`
	Model          httpx.Patch[string] `json:"model"`
	Thinking       httpx.Patch[string] `json:"thinking"`
	AnswerLevel    *string             `json:"answer_level"`
	Billing        *string             `json:"billing"`
	IntegrationIDs *[]string           `json:"integration_ids"`
	Sandbox        *bool               `json:"sandbox"`
}

// updateDefault changes the default agent: its name (for the whole installation), and in this workspace its
// instructions, model, thinking level, integrations and Code sandbox switch. Absent fields stay.
func (s *Service) updateDefault(c *httpx.Ctx) error {
	var body defaultBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, actor, err := s.manager(c)
	if err != nil {
		return err
	}
	ctx := c.Context()
	canRename, _ := s.identity.IsInstallationAdmin(ctx, actor.UserID)
	var name, instructions, summary *string
	if body.Name != nil {
		checked, err := CheckedName(*body.Name)
		if err != nil {
			return invalid(err.Error())
		}
		name = &checked
	}
	if body.Instructions != nil {
		checked, err := CheckedInstructions(*body.Instructions)
		if err != nil {
			return invalid(err.Error())
		}
		instructions = &checked
	}
	if body.Summary != nil {
		checked, err := CheckedSummary(*body.Summary)
		if err != nil {
			return invalid(err.Error())
		}
		summary = &checked
	}
	answerLevel, err := checkedAnswerLevel(body.AnswerLevel)
	if err != nil {
		return invalid(err.Error())
	}
	billing, err := checkedBilling(body.Billing)
	if err != nil {
		return invalid(err.Error())
	}
	model, thinking, err := s.checkedModel(ctx, body.Model, body.Thinking)
	if err != nil {
		return err
	}
	bot, err := EnsureBot(ctx, s.db)
	if err != nil {
		return unavailable(err)
	}
	err = func() error {
		tx, err := s.db.ImmediateTransaction(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := stillManager(ctx, tx, workspaceID, actor.UserID); err != nil {
			return err
		}
		now := timestamp.Now()
		actorID := actor.UserID
		if name != nil {
			if !canRename {
				return errNotInstallationAdmin
			}
			if taken, err := NameTaken(ctx, tx, &bot, *name); err != nil || taken {
				if err == nil {
					err = errNameTaken
				}
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE users SET display_name = $1, updated_at = $2, version = version + 1 "+
				"WHERE id = $3", *name, now, bot); err != nil {
				return err
			}
			if err := audit.RecordGlobal(ctx, tx, audit.Entry{ActorID: &actorID, Action: "agent.renamed",
				Outcome: audit.Success, ResourceType: "user", ResourceID: &bot, RequestID: c.RequestID(),
				Metadata: map[string]any{"name": *name}, Now: now}); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO agent_default_profiles (workspace_id, updated_by, updated_at) "+
			"VALUES ($1, $2, $3) ON CONFLICT (workspace_id) DO UPDATE SET updated_by = excluded.updated_by, "+
			"updated_at = excluded.updated_at", workspaceID, actor.UserID, now); err != nil {
			return err
		}
		var sandboxWas int64
		if err := tx.QueryRowContext(ctx, "SELECT sandbox_shell FROM agent_default_profiles WHERE workspace_id = $1",
			workspaceID).Scan(&sandboxWas); err != nil {
			return err
		}
		update := db.NewSqlBuilder("UPDATE agent_default_profiles SET updated_at = ").PushBind(now)
		if instructions != nil {
			update.Push(", instructions = ").PushBind(*instructions)
		}
		if summary != nil {
			update.Push(", summary = ").PushBind(nullIfEmpty(*summary))
		}
		if model.Set {
			update.Push(", model = ").PushBind(model.Value)
		}
		if thinking.Set {
			update.Push(", thinking = ").PushBind(thinking.Value)
		}
		if answerLevel != nil {
			update.Push(", answer_level = ").PushBind(*answerLevel)
		}
		if billing != nil {
			update.Push(", billing = ").PushBind(*billing)
		}
		if body.Sandbox != nil {
			update.Push(", sandbox_shell = ").PushBind(boolFlag(*body.Sandbox))
		}
		update.Push(" WHERE workspace_id = ").PushBind(workspaceID)
		if _, err := tx.ExecContext(ctx, update.SQL(), update.Args()...); err != nil {
			return err
		}
		// Switched off: the default agent's running sandbox calls end now (the broker stops its thread sandboxes).
		if body.Sandbox != nil && !*body.Sandbox && sandboxWas == 1 {
			if err := SwitchOffSandbox(ctx, tx, bot, "the code sandbox was turned off for the default agent",
				int64(now)); err != nil {
				return err
			}
		}
		var off any
		if body.IntegrationIDs != nil {
			on, err := checkedIntegrations(ctx, tx, workspaceID, *body.IntegrationIDs)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM agent_default_integrations_off WHERE integration_id IN "+
				"(SELECT id FROM agent_integrations WHERE workspace_id = $1)", workspaceID); err != nil {
				return err
			}
			all, err := workspaceIntegrations(ctx, tx, workspaceID)
			if err != nil {
				return err
			}
			count := 0
			for _, integration := range all {
				if slices.Contains(on, integration.ID) {
					continue
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO agent_default_integrations_off (integration_id) VALUES ($1)",
					integration.ID); err != nil {
					return err
				}
				count++
			}
			off = count
		}
		var chars any
		if instructions != nil {
			chars = utf8.RuneCountInString(*instructions)
		}
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "agent_default.update",
			Outcome: audit.Success, ResourceType: "workspace", ResourceID: &workspaceID, RequestID: c.RequestID(),
			Metadata: map[string]any{"name": name, "instructions": chars, "integrations_off": off, "billing": billing,
				"sandbox": body.Sandbox},
			Now: now}); err != nil {
			return err
		}
		return tx.Commit()
	}()
	if err != nil {
		return SaveFailure(err)
	}
	view, err := s.defaultView(ctx, workspaceID, canRename)
	if err != nil {
		return unavailable(err)
	}
	return c.OK(view)
}

// defaultUser is the default agent's bot user, for an owner or admin of the workspace who is an installation
// admin: its avatar shows in every workspace.
func (s *Service) defaultUser(c *httpx.Ctx) (id.ID, error) {
	_, actor, err := s.manager(c)
	if err != nil {
		return id.ID{}, err
	}
	if admin, _ := s.identity.IsInstallationAdmin(c.Context(), actor.UserID); !admin {
		return id.ID{}, SaveFailure(errNotInstallationAdmin)
	}
	bot, err := EnsureBot(c.Context(), s.db)
	if err != nil {
		return id.ID{}, unavailable(err)
	}
	return bot, nil
}

func (s *Service) uploadDefaultAvatar(c *httpx.Ctx) error {
	boundary, ok := multipartBoundary(c)
	if !ok {
		return nil
	}
	user, err := s.defaultUser(c)
	if err != nil {
		return err
	}
	return s.setAvatar(c, boundary, user)
}

func (s *Service) removeDefaultAvatar(c *httpx.Ctx) error {
	user, err := s.defaultUser(c)
	if err != nil {
		return err
	}
	return s.clearAvatar(c, user)
}
