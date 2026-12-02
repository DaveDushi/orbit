//! Turns a user into an acting workspace member (`Actor`), which carries the role, the custom role
//! and the project grants every permission rule needs. Checks that only ask "is this user a member" together with something
//! else in one query (a live session, a visible page, an OAuth grant) keep their own SQL.

use orbit_domain::{Actor, Permission, PermissionSet, ProjectGrants, WorkspaceRole};
use orbit_platform::Id;
use sqlx::Any;

/// The caller as a member of a live workspace, or `None` for outsiders, guests and trashed
/// workspaces. Repositories call this inside their own transaction, so the rule holds for every
/// caller (HTTP sessions, API tokens, MCP, webhooks) and cannot go stale before the write.
pub(crate) async fn actor<'e, E>(
    executor: E,
    workspace_id: Id,
    user_id: Id,
) -> Result<Option<Actor>, sqlx::Error>
where
    E: sqlx::Executor<'e, Database = Any>,
{
    actor_in(executor, workspace_id, user_id, false).await
}

/// As `actor`, for a workspace in the trash when `trashed` is set.
pub(crate) async fn actor_in<'e, E>(
    executor: E,
    workspace_id: Id,
    user_id: Id,
    trashed: bool,
) -> Result<Option<Actor>, sqlx::Error>
where
    E: sqlx::Executor<'e, Database = Any>,
{
    Ok(any_actor(executor, workspace_id, user_id, trashed)
        .await?
        .filter(|actor| !actor.is_guest()))
}

/// As `actor`, but guests too: only chat calls it, and chat checks each conversation itself.
pub(crate) async fn chat_actor<'e, E>(
    executor: E,
    workspace_id: Id,
    user_id: Id,
) -> Result<Option<Actor>, sqlx::Error>
where
    E: sqlx::Executor<'e, Database = Any>,
{
    any_actor(executor, workspace_id, user_id, false).await
}

async fn any_actor<'e, E>(
    executor: E,
    workspace_id: Id,
    user_id: Id,
    trashed: bool,
) -> Result<Option<Actor>, sqlx::Error>
where
    E: sqlx::Executor<'e, Database = Any>,
{
    // The first branch is the membership (one row, no project); the others are the member's
    // grants in single projects, from their custom role and direct ones.
    let rows: Vec<ActorRow> = sqlx::query_as(sqlx::AssertSqlSafe(format!(
        "SELECT memberships.role, workspace_roles.permissions, \
         CAST(NULL AS TEXT) AS project_id, CAST(NULL AS TEXT) AS permission \
         FROM memberships JOIN workspaces ON workspaces.id = memberships.workspace_id \
         LEFT JOIN workspace_roles ON {role_join} \
         WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 \
         AND (CASE WHEN workspaces.deleted_at IS NULL THEN 0 ELSE 1 END) = $3 \
         UNION ALL SELECT memberships.role, CAST(NULL AS TEXT), grants.project_id, grants.permission \
         FROM memberships JOIN workspace_roles ON {role_join} \
         JOIN workspace_role_projects AS grants ON grants.role_id = workspace_roles.id \
         JOIN projects ON projects.id = grants.project_id AND projects.workspace_id = memberships.workspace_id \
         WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 \
         UNION ALL SELECT memberships.role, CAST(NULL AS TEXT), grants.project_id, grants.permission \
         FROM memberships JOIN member_project_grants AS grants \
         ON grants.workspace_id = memberships.workspace_id AND grants.user_id = memberships.user_id \
         JOIN projects ON projects.id = grants.project_id AND projects.workspace_id = memberships.workspace_id \
         WHERE memberships.workspace_id = $1 AND memberships.user_id = $2 AND {holder}",
        role_join = custom_role_join("memberships", "workspace_roles"),
        holder = may_hold_grants_sql("memberships"),
    )))
    .bind(workspace_id.to_string())
    .bind(user_id.to_string())
    .bind(i64::from(trashed))
    .fetch_all(executor)
    .await?;
    let Some((role, permissions, _, _)) = rows.iter().find(|row| row.2.is_none()) else {
        return Ok(None);
    };
    // The schema only stores known roles; an unknown one grants nothing.
    let Some(role) = WorkspaceRole::parse(role) else {
        return Ok(None);
    };
    let projects = ProjectGrants::new(rows.iter().filter_map(|(_, _, project_id, permission)| {
        Some((
            project_id.as_deref()?.parse().ok()?,
            Permission::parse(permission.as_deref()?)?,
        ))
    }));
    Ok(Some(Actor::new(user_id, role).with_custom_role(
        parse_permissions(permissions.as_deref()),
        projects,
    )))
}

/// Role, the custom role's permissions (JSON), and a project grant (project id, permission).
type ActorRow = (String, Option<String>, Option<String>, Option<String>);

/// SQL condition: the membership row `membership` (a table name or alias) may hold a custom role
/// and project grants. Only an ordinary member does: not a guest, a suspended or deleted account or
/// an agent's bot user, whatever rows they have.
#[must_use]
pub(crate) fn may_hold_grants_sql(membership: &str) -> String {
    format!(
        "({membership}.role = 'member' \
         AND EXISTS (SELECT 1 FROM users AS grantee WHERE grantee.id = {membership}.user_id \
         AND grantee.suspended_at IS NULL AND grantee.deleted_at IS NULL) \
         AND NOT EXISTS (SELECT 1 FROM agent_bot WHERE agent_bot.user_id = {membership}.user_id) \
         AND NOT EXISTS (SELECT 1 FROM agent_profiles AS grantee_agent WHERE grantee_agent.user_id = {membership}.user_id))"
    )
}

/// SQL condition: `role` (a `workspace_roles` row) is the custom role that `membership` holds. A
/// role of another workspace never counts.
#[must_use]
pub(crate) fn custom_role_join(membership: &str, role: &str) -> String {
    format!(
        "{role}.id = {membership}.custom_role_id AND {role}.workspace_id = {membership}.workspace_id AND {}",
        may_hold_grants_sql(membership)
    )
}

/// The permissions that a custom role stores (a JSON array of names). Unknown names and names
/// that a custom role may not carry add nothing.
pub(crate) fn parse_permissions(stored: Option<&str>) -> PermissionSet {
    let names: Vec<String> = stored
        .and_then(|stored| serde_json::from_str(stored).ok())
        .unwrap_or_default();
    PermissionSet::of(names.iter().filter_map(|name| Permission::parse(name)))
}
