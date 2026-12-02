//! What an external agent may reach through MCP: the ONE check that every tool family (chat,
//! tasks, docs) uses. An external agent acts as its bot user, a normal `member`, so the usual
//! access checks of each repository still apply; on top, its card limits it:
//!
//! - **Conversations:** a channel on its card's list (`agent_profile_channels`), or a DM or group
//!   DM when its card allows DMs. Never another channel, even a public one.
//! - **Projects:** the projects on its card that the bot user sees (`ApiTokenPrincipal::project_ids`
//!   is built from them, so every task tool already keeps to them).
//! - **Docs** (with a docs scope): the workspace's global teamspaces (no project link) and the
//!   teamspaces of its projects; never a private space or another project's teamspace.
//! - **Drive** (with a Drive scope): the workspace's Drive as its bot user sees it, but the files of
//!   chat (`drive_nodes.chat_conversation_id`) only of conversations on its card
//!   ([`drive_conversation_sql`]).
//!
//! An ID outside the card answers exactly like an unknown ID, so nothing tells that it exists.
//! Lists filter in SQL ([`AgentLimits::conversation_sql`]), not after the fetch.

use orbit_platform::{Flag, Id};
use sqlx::AnyConnection;

/// The card of the external agent a credential acts as (`ApiTokenPrincipal::agent`).
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct AgentLimits {
    pub profile_id: Id,
    /// The agent's bot user, also the principal's `actor_id`.
    pub user_id: Id,
    pub allow_dms: bool,
    /// `chat:write` on its card: `send_message` and `set_status`.
    pub chat_write: bool,
}

impl AgentLimits {
    /// The SQL condition that the conversation `alias` (a `chat_conversations` row) is on the
    /// card. The IDs are parsed UUIDs, so they are safe as literals.
    #[must_use]
    pub fn conversation_sql(&self, alias: &str) -> String {
        let dms = if self.allow_dms { "1 = 1" } else { "1 = 0" };
        format!(
            "(({alias}.kind = 'dm' AND {dms}) OR {alias}.id IN (SELECT conversation_id FROM \
             agent_profile_channels WHERE agent_id = '{}'))",
            self.profile_id
        )
    }
}

/// Whether the agent may use the conversation. `None` (a person's credential) allows all.
pub async fn conversation_allowed(
    conn: &mut AnyConnection,
    limits: Option<&AgentLimits>,
    conversation_id: Id,
) -> Result<bool, sqlx::Error> {
    let Some(limits) = limits else {
        return Ok(true);
    };
    let Flag(allowed) = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT EXISTS (SELECT 1 FROM chat_conversations c WHERE c.id = $1 AND {})",
        limits.conversation_sql("c")
    )))
    .bind(conversation_id.to_string())
    .fetch_one(&mut *conn)
    .await?;
    Ok(allowed)
}

/// Whether the agent may use the conversation of this message (a thread root or any message).
pub async fn message_allowed(
    conn: &mut AnyConnection,
    limits: Option<&AgentLimits>,
    message_id: Id,
) -> Result<bool, sqlx::Error> {
    if limits.is_none() {
        return Ok(true);
    }
    let conversation: Option<String> =
        sqlx::query_scalar("SELECT conversation_id FROM chat_messages WHERE id = $1")
            .bind(message_id.to_string())
            .fetch_optional(&mut *conn)
            .await?;
    match conversation.and_then(|id| id.parse().ok()) {
        Some(conversation) => conversation_allowed(conn, limits, conversation).await,
        None => Ok(false),
    }
}

/// Whether a project is one the credential may use: `approved` is the principal's
/// `project_ids`, which for an agent are its card's projects that its bot user sees.
#[must_use]
pub fn project_allowed(approved: &[Id], project_id: Id) -> bool {
    approved.contains(&project_id)
}

/// Whether the agent may use a doc in this teamspace: a global one (no project link) or one linked to
/// a project on its card. Private docs (`None`) and the teamspaces of other projects are out. `None`
/// limits (a person) allow all.
pub async fn teamspace_allowed(
    conn: &mut AnyConnection,
    limits: Option<&AgentLimits>,
    approved: &[Id],
    teamspace_id: Option<Id>,
) -> Result<bool, sqlx::Error> {
    if limits.is_none() {
        return Ok(true);
    }
    let Some(teamspace_id) = teamspace_id else {
        return Ok(false);
    };
    let project: Option<Option<String>> =
        sqlx::query_scalar("SELECT project_id FROM teamspaces WHERE id = $1")
            .bind(teamspace_id.to_string())
            .fetch_optional(&mut *conn)
            .await?;
    Ok(match project {
        None => false,
        Some(project) => teamspace_project_allowed(approved, project.as_deref()),
    })
}

/// Whether a teamspace with this stored `project_id` is open to the agent: a global one, or one of
/// its projects.
#[must_use]
pub fn teamspace_project_allowed(approved: &[Id], project_id: Option<&str>) -> bool {
    project_id.is_none_or(|id| {
        id.parse()
            .is_ok_and(|project| project_allowed(approved, project))
    })
}

/// The SQL condition that `user_id` may see the Drive files of chat conversation `alias`, on top of
/// reading it: always for a person, and only a conversation on its card
/// ([`AgentLimits::conversation_sql`]) for an external agent's bot user. The ID is a parsed UUID, so
/// it is safe as a literal.
#[must_use]
pub fn drive_conversation_sql(alias: &str, user_id: Id) -> String {
    format!(
        "NOT EXISTS (SELECT 1 FROM agent_profiles dap WHERE dap.user_id = '{user_id}' AND dap.kind = 'external' \
         AND NOT (({alias}.kind = 'dm' AND dap.allow_dms = 1) OR {alias}.id IN (SELECT dac.conversation_id \
         FROM agent_profile_channels dac WHERE dac.agent_id = dap.id)))"
    )
}

#[cfg(test)]
mod tests {
    use orbit_platform::Id;

    use super::{AgentLimits, project_allowed, teamspace_project_allowed};

    #[test]
    fn the_conversation_condition_keeps_dms_only_when_allowed() {
        let mut limits = AgentLimits {
            profile_id: Id::new_v7(),
            user_id: Id::new_v7(),
            allow_dms: true,
            chat_write: false,
        };
        assert!(
            limits
                .conversation_sql("c")
                .contains("c.kind = 'dm' AND 1 = 1")
        );
        limits.allow_dms = false;
        let sql = limits.conversation_sql("c");
        assert!(sql.contains("c.kind = 'dm' AND 1 = 0"));
        assert!(sql.contains(&format!("agent_id = '{}'", limits.profile_id)));
    }

    #[test]
    fn only_approved_projects_are_allowed() {
        let (one, two) = (Id::new_v7(), Id::new_v7());
        assert!(project_allowed(&[one], one));
        assert!(!project_allowed(&[one], two));
        assert!(!project_allowed(&[], one));
    }

    #[test]
    fn global_teamspaces_and_card_projects_teamspaces_are_allowed() {
        let (one, two) = (Id::new_v7(), Id::new_v7());
        assert!(teamspace_project_allowed(&[], None));
        assert!(teamspace_project_allowed(&[one], Some(&one.to_string())));
        assert!(!teamspace_project_allowed(&[one], Some(&two.to_string())));
        assert!(!teamspace_project_allowed(&[one], Some("not-an-id")));
    }
}
