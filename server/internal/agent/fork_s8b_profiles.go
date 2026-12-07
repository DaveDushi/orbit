package agent

// Fork (S8b): the parts of the agent profiles (Rust agent/profiles.rs, handle.rs) that the external agent card routes
// need: the manager check, the save errors, the live profile, the name check, channels, access lists, the bot
// user's @handle and the card view (agent_views / one). S7b: build the /agents routes on these (rename or move them
// into your profiles file when you port the rest; keep one copy).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/agent/external"
	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

// The save errors (SaveError); errInvalid and external.Invalid are SaveError::Invalid.
var (
	errNameTaken     = errors.New("agent name taken")
	errSaveNotFound  = errors.New("agent not found")
	errSaveForbidden = errors.New("agents.manage needed")
	errAgentLimit    = errors.New("agent limit reached")
)

func forbiddenManage() error {
	return apiError(http.StatusForbidden, "forbidden", "Only owners and admins can manage agents.")
}

// saveFailure is save_failure: the problem of a save error.
func saveFailure(err error) error {
	var invalidInput errInvalid
	var invalidCard external.Invalid
	switch {
	case errors.As(err, &invalidInput):
		return invalid(string(invalidInput))
	case errors.As(err, &invalidCard):
		return invalid(string(invalidCard))
	case errors.Is(err, errNameTaken):
		return apiError(http.StatusConflict, "agent_name_taken",
			"Someone in Orbit already has this name. Mentions of the agent would reach them, so pick another name.")
	case errors.Is(err, errSaveNotFound), errors.Is(err, external.ErrNotFound):
		return notFound()
	case errors.Is(err, errSaveForbidden):
		return forbiddenManage()
	case errors.Is(err, errAgentLimit):
		return apiError(http.StatusConflict, "limit_reached", "This workspace has 20 agents. Delete one first.")
	}
	return unavailable(err)
}

// manager is manager: the caller as an owner or admin (agents.manage) of the workspace.
func (s *Service) manager(c *httpx.Ctx) (id.ID, *policy.Actor, error) {
	workspaceID, actor, err := s.member(c)
	if err != nil {
		return id.ID{}, nil, err
	}
	if !actor.Can(policy.AgentsManage) {
		return id.ID{}, nil, forbiddenManage()
	}
	return workspaceID, actor, nil
}

// stillManager checks the role again in the write transaction.
func stillManager(ctx context.Context, q db.Querier, workspaceID, userID id.ID) error {
	actor, err := access.Actor(ctx, q, workspaceID, userID)
	if err != nil {
		return err
	}
	if actor == nil || !actor.Can(policy.AgentsManage) {
		return errSaveForbidden
	}
	return nil
}

// loadLive is load_live: the live profile agentID of the workspace, in a write transaction.
func loadLive(ctx context.Context, q db.Querier, workspaceID, agentID id.ID) (*LiveAgent, error) {
	var (
		userID      id.ID
		allChannels db.Flag
	)
	err := q.QueryRowContext(ctx, "SELECT user_id, all_channels FROM agent_profiles WHERE id = $1 AND workspace_id = $2 "+
		"AND deleted_at IS NULL", agentID, workspaceID).Scan(&userID, &allChannels)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errSaveNotFound
	}
	if err != nil {
		return nil, err
	}
	return &LiveAgent{ProfileID: agentID, UserID: userID, AllChannels: bool(allChannels)}, nil
}

// nameTaken is name_taken: whether another account has this name (any case, trimmed).
func nameTaken(ctx context.Context, q db.Querier, own *id.ID, name string) (bool, error) {
	ownText := ""
	if own != nil {
		ownText = own.String()
	}
	rows, err := q.QueryContext(ctx, "SELECT DISTINCT display_name FROM users WHERE id <> $1", ownText)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return false, err
		}
		if SameName(other, name) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// setChannels is set_channels: joins the bot user to the listed channels and takes it out of channels it left.
// The channels must be in the workspace, and a private one must have the caller in it.
func setChannels(ctx context.Context, q db.Querier, workspaceID, actor id.ID, agent *LiveAgent, channelIDs []id.ID,
	now timestamp.Millis) error {
	if len(channelIDs) > MaxChannels {
		return errInvalid("An agent can have at most 100 channels.")
	}
	for _, channel := range channelIDs {
		var visible db.Flag
		if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_conversations c WHERE c.id = $1 AND c.workspace_id = $2 "+
			"AND c.kind <> 'dm' AND (c.kind = 'public' OR EXISTS (SELECT 1 FROM chat_members m "+
			"WHERE m.conversation_id = c.id AND m.user_id = $3)))", channel, workspaceID, actor).Scan(&visible); err != nil {
			return err
		}
		if !visible {
			return errInvalid("One of the channels does not exist or is not yours to pick.")
		}
	}
	old, err := scanStrings(ctx, q, "SELECT conversation_id FROM agent_profile_channels WHERE agent_id = $1", agent.ProfileID)
	if err != nil {
		return err
	}
	for _, gone := range old {
		kept := false
		for _, channel := range channelIDs {
			kept = kept || channel.String() == gone
		}
		if kept {
			continue
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM agent_profile_channels WHERE agent_id = $1 AND conversation_id = $2",
			agent.ProfileID, gone); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM chat_members WHERE conversation_id = $1 AND user_id = $2", gone,
			agent.UserID); err != nil {
			return err
		}
	}
	for _, channel := range channelIDs {
		if _, err := q.ExecContext(ctx, "INSERT INTO agent_profile_channels (agent_id, conversation_id) VALUES ($1, $2) "+
			"ON CONFLICT (agent_id, conversation_id) DO NOTHING", agent.ProfileID, channel); err != nil {
			return err
		}
		// In with everything read, as a member brought in by a mention (inputs::record).
		if _, err := q.ExecContext(ctx, "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, "+
			"last_read_message_id, read_count, joined_at) SELECT c.id, $2, c.workspace_id, 'mentions', NULL, "+
			"c.message_count, $3 FROM chat_conversations c WHERE c.id = $1 ON CONFLICT (conversation_id, user_id) DO NOTHING",
			channel, agent.UserID, now); err != nil {
			return err
		}
	}
	return nil
}

// setAccess is set_access: who can use the agent: everyone (selectedOnly false; the list is kept) or the people in
// userIDs, members who are not guests or agents. A nil list keeps the old one; a list with nobody is refused.
func setAccess(ctx context.Context, q db.Querier, workspaceID, profileID id.ID, selectedOnly *bool,
	userIDs []id.ID, listGiven bool) error {
	if listGiven {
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
			if !person {
				return errInvalid("One of the people is not a member of this workspace.")
			}
		}
		if _, err := q.ExecContext(ctx, "DELETE FROM agent_profile_users WHERE agent_id = $1", profileID); err != nil {
			return err
		}
		if len(userIDs) > 0 {
			var sqlText strings.Builder
			sqlText.WriteString("INSERT INTO agent_profile_users (agent_id, user_id) VALUES ")
			args := make([]any, 0, 2*len(userIDs))
			for index, user := range userIDs {
				if index > 0 {
					sqlText.WriteString(", ")
				}
				fmt.Fprintf(&sqlText, "($%d, $%d)", 2*index+1, 2*index+2)
				args = append(args, profileID, user)
			}
			sqlText.WriteString(" ON CONFLICT (agent_id, user_id) DO NOTHING")
			if _, err := q.ExecContext(ctx, sqlText.String(), args...); err != nil {
				return err
			}
		}
	}
	if selectedOnly != nil {
		if _, err := q.ExecContext(ctx, "UPDATE agent_profiles SET selected_users_only = $1 WHERE id = $2",
			boolInt(*selectedOnly), profileID); err != nil {
			return err
		}
	}
	var empty db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM agent_profiles p WHERE p.id = $1 AND p.selected_users_only = 1 "+
		"AND NOT EXISTS (SELECT 1 FROM agent_profile_users a WHERE a.agent_id = p.id))", profileID).Scan(&empty); err != nil {
		return err
	}
	if empty {
		return errInvalid("Pick at least one person who can use this agent.")
	}
	return nil
}

func scanStrings(ctx context.Context, q db.Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

// The @handle of an agent's bot user (handle.rs): the email <handle>@agents.orbit.invalid.
const (
	handleDomain = "agents.orbit.invalid"
	handleMaxLen = 32
)

// handleSlug is handle::slug: lowercase ASCII letters and digits, other characters as one -; agent when empty.
func handleSlug(name string) string {
	var slug []byte
	for _, r := range strings.ToLower(name) {
		switch {
		case r < 128 && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9'):
			slug = append(slug, byte(r))
		case len(slug) > 0 && slug[len(slug)-1] != '-':
			slug = append(slug, '-')
		}
	}
	if len(slug) > handleMaxLen {
		slug = slug[:handleMaxLen]
	}
	out := strings.TrimRight(string(slug), "-")
	if out == "" {
		return "agent"
	}
	return out
}

// handleEmail is handle::email: the email of the bot user with a handle from name that no other member of the
// workspace and no other agent has.
func handleEmail(ctx context.Context, q db.Querier, workspaceID, userID id.ID, name string) (string, error) {
	base := handleSlug(name)
	for number := 1; ; number++ {
		handle := base
		if number > 1 {
			handle = fmt.Sprintf("%s-%d", base, number)
		}
		email := handle + "@" + handleDomain
		var taken int64
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM users u WHERE u.id <> $1 AND (u.normalized_email = $2 "+
			"OR (lower(u.email) LIKE $3 AND EXISTS (SELECT 1 FROM memberships m "+
			"WHERE m.user_id = u.id AND m.workspace_id = $4)))", userID, email, handle+"@%", workspaceID).
			Scan(&taken); err != nil {
			return "", err
		}
		if taken == 0 {
			return email, nil
		}
	}
}

// handleSync is handle::sync: gives the bot user the handle of name (after a rename).
func handleSync(ctx context.Context, q db.Querier, workspaceID, userID id.ID, name string, now timestamp.Millis) error {
	email, err := handleEmail(ctx, q, workspaceID, userID, name)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, "UPDATE users SET email = $1, normalized_email = $1, updated_at = $2, version = version + 1 "+
		"WHERE id = $3 AND normalized_email <> $1", email, now, userID)
	return err
}

// agentViews is agent_views: the live agents of the workspace (or only one), as the card shows them (keys sorted,
// as serde_json writes json!(view)).
func agentViews(ctx context.Context, database *db.Database, workspaceID, viewer id.ID, only *id.ID) (
	[]map[string]any, error) {
	query := "SELECT p.id, p.user_id, u.display_name, a.updated_at AS avatar_at, p.instructions, p.tools, " +
		"p.model, p.thinking, p.answer_level, p.all_channels, p.created_at, p.updated_at, p.kind, " +
		"p.selected_users_only FROM agent_profiles p " +
		"JOIN users u ON u.id = p.user_id LEFT JOIN user_avatars a ON a.user_id = p.user_id " +
		"WHERE p.deleted_at IS NULL AND p.workspace_id = $1"
	args := []any{workspaceID}
	if only != nil {
		query += " AND p.id = $2"
		args = append(args, *only)
	}
	query += " ORDER BY lower(u.display_name), p.id"
	type profileRow struct {
		id, userID, name, instructions, answerLevel, kind string
		avatarAt                                          sql.NullInt64
		tools, model, thinking                            sql.NullString
		allChannels, selectedOnly                         db.Flag
		createdAt, updatedAt                              int64
	}
	rows, err := database.Pool().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var profiles []profileRow
	for rows.Next() {
		var p profileRow
		if err := rows.Scan(&p.id, &p.userID, &p.name, &p.avatarAt, &p.instructions, &p.tools, &p.model, &p.thinking,
			&p.answerLevel, &p.allChannels, &p.createdAt, &p.updatedAt, &p.kind, &p.selectedOnly); err != nil {
			rows.Close()
			return nil, err
		}
		profiles = append(profiles, p)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	q := database.Pool()
	views := []map[string]any{}
	for _, p := range profiles {
		channelRows, err := q.QueryContext(ctx, "SELECT c.id, c.name, c.kind FROM agent_profile_channels a "+
			"JOIN chat_conversations c ON c.id = a.conversation_id WHERE a.agent_id = $1 ORDER BY c.name", p.id)
		if err != nil {
			return nil, err
		}
		channels := []map[string]any{}
		for channelRows.Next() {
			var channelID, name, kind string
			if err := channelRows.Scan(&channelID, &name, &kind); err != nil {
				channelRows.Close()
				return nil, err
			}
			channels = append(channels, map[string]any{"id": channelID, "name": name, "kind": kind})
		}
		if err := channelRows.Close(); err != nil {
			return nil, err
		}
		integrationIDs, err := scanStrings(ctx, q, "SELECT integration_id FROM agent_profile_integrations WHERE agent_id = $1 "+
			"ORDER BY integration_id", p.id)
		if err != nil {
			return nil, err
		}
		// Only people who are still members (not guests): a member who left keeps no place on it.
		userIDs, err := scanStrings(ctx, q, "SELECT a.user_id FROM agent_profile_users a JOIN memberships m ON m.user_id = a.user_id "+
			"AND m.workspace_id = $2 AND m.role <> 'guest' WHERE a.agent_id = $1 ORDER BY a.user_id", p.id, workspaceID)
		if err != nil {
			return nil, err
		}
		usable := !bool(p.selectedOnly)
		for _, user := range userIDs {
			usable = usable || user == viewer.String()
		}
		var avatar any
		if userID, err := id.Parse(p.userID); err == nil {
			var at *int64
			if p.avatarAt.Valid {
				at = &p.avatarAt.Int64
			}
			if url := identity.AvatarURL(userID, at); url != nil {
				avatar = *url
			}
		}
		tools := decodeTools(p.tools)
		if tools == nil {
			tools = []string{}
		}
		view := map[string]any{"id": p.id, "user_id": p.userID, "name": p.name, "avatar_url": avatar,
			"instructions": p.instructions, "tools": tools, "model": nullText(p.model), "thinking": nullText(p.thinking),
			"answer_level": p.answerLevel, "all_channels": bool(p.allChannels), "channels": channels,
			"integration_ids": integrationIDs, "selected_users_only": bool(p.selectedOnly), "user_ids": userIDs,
			"usable": usable, "created_at": p.createdAt, "updated_at": p.updatedAt, "kind": p.kind}
		externalView, err := external.View(ctx, q, p.id)
		if err != nil {
			return nil, err
		}
		if externalView != nil {
			view["external"] = externalView
		}
		views = append(views, view)
	}
	return views, nil
}

func nullText(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}

// one is one: the card of one agent, as the caller sees it.
func (s *Service) one(c *httpx.Ctx, workspaceID, viewer, profileID id.ID) error {
	views, err := agentViews(c.Context(), s.db, workspaceID, viewer, &profileID)
	if err != nil {
		return unavailable(err)
	}
	if len(views) == 0 {
		return notFound()
	}
	return c.OK(views[0])
}

// boolInt is a 0/1 flag to bind.
func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}
