package oauth

// Fork (S6b): connections "as agent" (oauth.rs approve_agent, agent/external.rs consent_agents and approvable).
// The grant's user is the agent's bot user; its card (read on each request through AgentHooks.Principal) sets
// what the connection may do.

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/identity"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// consentAgents is consent_agents: the live external agents of the workspaces where user is an owner or admin,
// with their card, read only.
func consentAgents(ctx context.Context, tx *sql.Tx, user id.ID) ([]any, error) {
	rows, err := tx.QueryContext(ctx, "SELECT p.id, p.workspace_id, w.name AS workspace_name, u.display_name, p.scopes, p.allow_dms, "+
		"a.updated_at AS avatar_at, p.user_id FROM agent_profiles p JOIN users u ON u.id = p.user_id "+
		"JOIN workspaces w ON w.id = p.workspace_id "+
		"JOIN memberships m ON m.workspace_id = p.workspace_id AND m.user_id = $1 AND m.role IN ('owner', 'admin') "+
		"LEFT JOIN user_avatars a ON a.user_id = p.user_id "+
		"WHERE p.kind = 'external' AND p.deleted_at IS NULL AND u.suspended_at IS NULL AND w.deleted_at IS NULL "+
		"ORDER BY w.name, lower(u.display_name), p.id", user.String())
	if err != nil {
		return nil, err
	}
	type agentRow struct {
		id, workspaceID, workspaceName, name, scopes, userID string
		allowDMs                                             db.Flag
		avatarAt                                             *int64
	}
	var list []agentRow
	for rows.Next() {
		var r agentRow
		if err := rows.Scan(&r.id, &r.workspaceID, &r.workspaceName, &r.name, &r.scopes, &r.allowDMs, &r.avatarAt, &r.userID); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	agents := make([]any, 0, len(list))
	for _, r := range list {
		channels, err := names(ctx, tx, "SELECT c.name FROM agent_profile_channels a JOIN chat_conversations c ON c.id = a.conversation_id "+
			"WHERE a.agent_id = $1 AND c.archived_at IS NULL ORDER BY c.name", r.id)
		if err != nil {
			return nil, err
		}
		projects, err := names(ctx, tx, "SELECT p.name FROM agent_profile_projects a JOIN projects p ON p.id = a.project_id "+
			"WHERE a.agent_id = $1 AND p.deleted_at IS NULL ORDER BY p.name", r.id)
		if err != nil {
			return nil, err
		}
		var avatarURL *string
		if userID, err := id.Parse(r.userID); err == nil {
			avatarURL = identity.AvatarURL(userID, r.avatarAt)
		}
		cardScopes := strings.Fields(r.scopes)
		if cardScopes == nil {
			cardScopes = []string{}
		}
		agents = append(agents, map[string]any{"id": r.id, "name": r.name, "avatar_url": avatarURL,
			"workspace_id": r.workspaceID, "workspace_name": r.workspaceName, "scopes": cardScopes,
			"allow_dms": bool(r.allowDMs), "channels": channels, "projects": projects})
	}
	return agents, nil
}

func names(ctx context.Context, tx *sql.Tx, query, agent string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, agent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		list = append(list, name)
	}
	return list, rows.Err()
}

// approveAgent is approve_agent: the grant of a connection "as agent", made when approver (an owner or admin of
// the agent's workspace) may connect the live external agent now. It stores every scope and all projects: the
// card limits them on each request, and a refresh never finds it without a project. The grant is its own group.
func approveAgent(ctx context.Context, tx *sql.Tx, approver, agent id.ID, clientID, resource string, now int64) (id.ID, error) {
	var rawWorkspace, rawBot string
	err := tx.QueryRowContext(ctx, "SELECT p.workspace_id, p.user_id FROM agent_profiles p JOIN users u ON u.id = p.user_id "+
		"JOIN workspaces w ON w.id = p.workspace_id "+
		"JOIN memberships m ON m.workspace_id = p.workspace_id AND m.user_id = $2 AND m.role IN ('owner', 'admin') "+
		"WHERE p.id = $1 AND p.kind = 'external' AND p.deleted_at IS NULL AND u.suspended_at IS NULL "+
		"AND w.deleted_at IS NULL", agent.String(), approver.String()).Scan(&rawWorkspace, &rawBot)
	if errors.Is(err, sql.ErrNoRows) {
		return id.ID{}, invalid("invalid_request")
	}
	if err != nil {
		return id.ID{}, dbErr(err)
	}
	workspaceID, err1 := id.Parse(rawWorkspace)
	bot, err2 := id.Parse(rawBot)
	if err1 != nil || err2 != nil {
		return id.ID{}, invalid("invalid_request")
	}
	grant := id.New()
	extra := strings.Join(scopes[1:], " ")
	if _, err := tx.ExecContext(ctx, "INSERT INTO oauth_grants (id, client_id, user_id, workspace_id, project_ids, resource, scope, created_at, mcp_scopes, all_projects, group_id, agent_profile_id, approved_by) VALUES ($1, $2, $3, $4, '[]', $5, 'tasks:read', $6, $7, 1, $1, $8, $9)",
		grant.String(), clientID, bot.String(), workspaceID.String(), resource, now, extra, agent.String(), approver.String()); err != nil {
		return id.ID{}, dbErr(err)
	}
	actor := approver
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actor, Action: "oauth.grant.created",
		Outcome: audit.Success, ResourceType: "oauth_grant", ResourceID: &grant, RequestID: "oauth-consent",
		Metadata: map[string]any{"agent_profile_id": agent}, Now: timestamp.Millis(now)}); err != nil {
		return id.ID{}, dbErr(err)
	}
	return grant, nil
}
