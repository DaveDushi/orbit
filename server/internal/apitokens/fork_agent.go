package apitokens

import "github.com/coollabsio/orbit/server/internal/platform/id"

// Fork: AgentLimits is the card of the external agent a credential acts as (agent_scope::AgentLimits): the
// credential acts as its bot user and only inside its lists.
type AgentLimits struct {
	ProfileID id.ID
	// UserID is the agent's bot user, also the principal's ActorID.
	UserID   id.ID
	AllowDMs bool
	// ChatWrite is chat:write on its card: send_message, set_status and upload_file.
	ChatWrite bool
}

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
