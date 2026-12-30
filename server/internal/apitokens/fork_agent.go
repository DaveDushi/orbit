package apitokens

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Fork: AgentLimits is the card of the external agent a credential acts as (agent_scope::AgentLimits): the
// credential acts as its bot user and only inside its lists.
type AgentLimits struct {
	ProfileID id.ID
	// UserID is the agent's bot user, also the principal's ActorID.
	UserID   id.ID
	AllowDMs bool
	// ChatWrite is chat:write on its card: send_message, set_status and upload_file.
	ChatWrite bool
	// Powers are the card's mail:read, mail:send, browser and routines: the agent's mail, browser and routines
	// tools, which act for the person who wrote the event (agent/external/powers.go).
	Powers []string
}

// Has is the card's power.
func (l *AgentLimits) Has(power string) bool { return slices.Contains(l.Powers, power) }

// ConversationSQL is AgentLimits::conversation_sql: the SQL condition that the conversation alias (a
// chat_conversations row) is on the card. The IDs are parsed UUIDs, so they are safe as literals.
func (l *AgentLimits) ConversationSQL(alias string) string {
	dms := "1 = 0"
	if l.AllowDMs {
		dms = "1 = 1"
	}
	return "((" + alias + ".kind = 'dm' AND " + dms + ") OR " + alias + ".id IN (SELECT conversation_id FROM " +
		"agent_profile_channels WHERE agent_id = '" + l.ProfileID.String() + "'))"
}

// The card checks of agent_scope.rs: the ONE check that every tool family (chat, tasks, docs, Drive) uses for an
// external agent, on top of its bot user's own access. An ID outside the card answers like an unknown ID. A nil
// AgentLimits (a person's or a service account's credential) allows everything.

// Querier is what the checks read with: a *sql.DB, *sql.Tx or *sql.Conn.
type Querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// ConversationAllowed is conversation_allowed: the conversation is on the card.
func ConversationAllowed(ctx context.Context, q Querier, limits *AgentLimits, conversationID id.ID) (bool, error) {
	if limits == nil {
		return true, nil
	}
	var allowed db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM chat_conversations c WHERE c.id = $1 AND "+
		limits.ConversationSQL("c")+")", conversationID).Scan(&allowed)
	return bool(allowed), err
}

// MessageAllowed is message_allowed: the conversation of this message (a thread root or any message) is on the
// card.
func MessageAllowed(ctx context.Context, q Querier, limits *AgentLimits, messageID id.ID) (bool, error) {
	if limits == nil {
		return true, nil
	}
	var raw string
	err := q.QueryRowContext(ctx, "SELECT conversation_id FROM chat_messages WHERE id = $1", messageID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	conversationID, err := id.Parse(raw)
	if err != nil {
		return false, nil
	}
	return ConversationAllowed(ctx, q, limits, conversationID)
}

// TeamspaceProjectAllowed is teamspace_project_allowed: a teamspace with this stored project_id is open to the
// agent: a global one (nil), or one of its approved projects.
func TeamspaceProjectAllowed(approved []id.ID, projectID *string) bool {
	if projectID == nil {
		return true
	}
	parsed, err := id.Parse(*projectID)
	return err == nil && slices.Contains(approved, parsed)
}

// TeamspaceAllowed is teamspace_allowed: the agent may use a doc in this teamspace: a global one or one linked to
// a project on its card. Private docs (nil teamspace) and other projects' teamspaces are out.
func TeamspaceAllowed(ctx context.Context, q Querier, p *Principal, teamspaceID *id.ID) (bool, error) {
	if p.Agent == nil {
		return true, nil
	}
	if teamspaceID == nil {
		return false, nil
	}
	var project sql.NullString
	err := q.QueryRowContext(ctx, "SELECT project_id FROM teamspaces WHERE id = $1", *teamspaceID).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !project.Valid {
		return true, nil
	}
	return TeamspaceProjectAllowed(p.ProjectIDs, &project.String), nil
}

// AgentTeamspaces is TokenApi::agent_teamspaces: the teamspaces whose docs the agent may use (global ones and
// those of its card's projects that its bot user sees).
func AgentTeamspaces(ctx context.Context, q Querier, p *Principal) (map[id.ID]bool, error) {
	rows, err := q.QueryContext(ctx, "SELECT id, project_id FROM teamspaces WHERE workspace_id = $1", p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[id.ID]bool{}
	for rows.Next() {
		var raw string
		var project sql.NullString
		if err := rows.Scan(&raw, &project); err != nil {
			return nil, err
		}
		var projectID *string
		if project.Valid {
			projectID = &project.String
		}
		if parsed, err := id.Parse(raw); err == nil && TeamspaceProjectAllowed(p.ProjectIDs, projectID) {
			out[parsed] = true
		}
	}
	return out, rows.Err()
}

// DriveConversationSQL is drive_conversation_sql: the SQL condition that userID may see the Drive files of chat
// conversation alias: always for a person, and only a conversation on its card for an external agent's bot user.
// The ID is a parsed UUID, so it is safe as a literal.
func DriveConversationSQL(alias string, userID id.ID) string {
	return "NOT EXISTS (SELECT 1 FROM agent_profiles dap WHERE dap.user_id = '" + userID.String() + "' AND " +
		"dap.kind = 'external' AND NOT ((" + alias + ".kind = 'dm' AND dap.allow_dms = 1) OR " + alias + ".id IN " +
		"(SELECT dac.conversation_id FROM agent_profile_channels dac WHERE dac.agent_id = dap.id)))"
}
