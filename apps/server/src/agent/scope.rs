//! Agent sessions act as one person, but only on the work of one workspace. A request that carries
//! an agent token (`Authorization: Bearer orbit-agent.…`) passes this layer only for routes of
//! that workspace that are not about accounts, access or administration. Everything after the
//! layer is the normal session path, so every permission rule of the person still applies.

use axum::body::Body;
use axum::extract::{Request, State};
use axum::http::{Method, StatusCode, header};
use axum::middleware::Next;
use axum::response::Response;
use orbit_platform::{Database, Problem, RequestId, Row};
use sha2::{Digest, Sha256};

/// Every agent session token starts with this. Normal session tokens are base64url and never
/// contain a `.`.
pub const TOKEN_PREFIX: &str = "orbit-agent.";

/// Workspace route segments an agent session never reaches: credentials, integrations, access,
/// data export, administration, custom roles and project grants, the agent's own team instructions and its integrations. Drive too:
/// the agent uses it only through `/agent-tools/drive`, which asks the driver before it moves
/// anything to the trash or makes a public link (`super::drive`). Skills too: the agent reads its
/// own through `/agent-tools/skills` (`super::skills`), and only people manage them.
const DENIED: [&str; 20] = [
    "agent",
    "agent-integrations",
    "agent-skills",
    "agents",
    "api-tokens",
    "apps",
    "audit",
    "bots",
    "drive",
    "exports",
    "github",
    "imports",
    "invitations",
    "live",
    "project-grants",
    "restore",
    "roles",
    "storage",
    "transfer-ownership",
    "workspace-apps",
];

/// Whether an agent session of `workspace_id` may make this request.
#[must_use]
pub fn allows(workspace_id: &str, method: &Method, path: &str) -> bool {
    let Some(rest) = path
        .strip_prefix("/api/v1/workspaces/")
        .and_then(|rest| rest.strip_prefix(workspace_id))
    else {
        return false;
    };
    let rest = rest.trim_end_matches('/');
    if rest.is_empty() {
        // The workspace itself: read it, never rename or delete it.
        return method == Method::GET;
    }
    let Some(rest) = rest.strip_prefix('/') else {
        // Another workspace whose id starts with this one.
        return false;
    };
    let segment = rest.split('/').next().unwrap_or_default();
    if DENIED.contains(&segment) {
        return false;
    }
    // GitHub anywhere (also a project's pull requests): those routes act with a person's own GitHub token, which no
    // agent may use.
    if rest.split('/').any(|part| part == "github") {
        return false;
    }
    // The member list is readable; invitations, roles and removals are not for the agent.
    if segment == "members" {
        return method == Method::GET;
    }
    // The agent lists routines, reminders and scheduled messages here, and makes, changes, pauses
    // and deletes routines only through `/agent-tools/scheduled`, which asks the driver first
    // (`crate::scheduled`); only people change or cancel scheduled messages (the composer).
    // Saved scripts too: the agent saves them only through `/agent-tools/scheduled`.
    if segment == "routines" || segment == "scheduled-messages" || segment == "scripts" {
        return method == Method::GET;
    }
    // Pages, tasks and projects go to the Trash only through `/agent-tools/trash`, after the
    // driver's yes (`super::trash`); the agent never deletes anything forever or empties a trash.
    let parts: Vec<&str> = rest.split('/').collect();
    match (method, parts.as_slice()) {
        (&Method::DELETE, ["pages" | "tasks" | "projects", _] | [_, _, "permanent"])
        | (&Method::POST, [_, "trash", "empty"])
        // A database's properties, views, links and templates are deleted for good, and its rows
        // go to the Trash only through `/agent-tools/trash`: only people do these.
        | (&Method::DELETE, ["databases", ..])
        | (&Method::POST, ["databases", _, "rows", "trash"])
        // No tool sets a project's icon (as the workspace logo): only people do.
        | (&Method::PUT | &Method::DELETE, ["projects", _, "icon"]) => return false,
        _ => {}
    }
    // The agent notes and reads memory; only people delete it.
    if segment == "agent-memory" {
        return method != Method::DELETE;
    }
    // Chat files: the agent reads their content and downloads images to look at them
    // (`download_chat_file` refuses it every other file); it never uploads them.
    if let Some(file) = rest.strip_prefix("chat/files") {
        let Some(file) = file.strip_prefix('/') else {
            return false;
        };
        let id = file.strip_suffix("/content").unwrap_or(file);
        return method == Method::GET && !id.is_empty() && !id.contains('/');
    }
    true
}

/// The largest tool request a sandbox call's token may send (the platform layer caps every body before this).
const SANDBOX_BODY_MAX: usize = 32 * 1024 * 1024;

/// The thread a tool request names: its `conversation_id` and `root_message_id` (`None`: not a JSON object with a
/// conversation).
fn body_thread(body: &[u8]) -> Option<(String, Option<String>)> {
    let value: serde_json::Value = serde_json::from_slice(body).ok()?;
    let conversation = value.get("conversation_id")?.as_str()?.to_owned();
    let root = match value.get("root_message_id") {
        None | Some(serde_json::Value::Null) => None,
        Some(root) => Some(root.as_str()?.to_owned()),
    };
    Some((conversation, root))
}

/// A dry run's session (a routine's test run, or a script changed since its approval): set on the
/// request by [`layer`], so the agent tool routes answer a write with what it would do.
#[derive(Clone, Copy, Debug)]
pub struct DryRun;

/// The agent of an agent session (`None`: the default agent), set on the request by [`layer`]. Routes
/// that keep something per agent (memory) take the agent from here, never from the request.
#[derive(Clone, Debug)]
pub struct SessionAgent(pub Option<String>);

/// Whether a dry run's session may make this request: reads, and the agent tool routes, which run
/// reads and answer writes with `dry_run` themselves. Every other write is refused here, so no
/// tool can write in a dry run, whatever the sidecar or the model does.
#[must_use]
pub fn dry_allows(method: &Method, path: &str) -> bool {
    if method == Method::GET || method == Method::HEAD {
        return true;
    }
    // A database query is a read sent as POST (its filter is a body).
    if method == Method::POST
        && path.ends_with("/query")
        && path.split('/').rev().nth(2) == Some("databases")
    {
        return true;
    }
    method == Method::POST
        && [
            "/agent-tools/call",
            "/agent-tools/drive",
            "/agent-tools/scheduled",
            "/agent-tools/shopify-image",
            "/agent-tools/trash",
        ]
        .iter()
        .any(|tool| path.ends_with(tool))
}

/// Whether a custom agent with these tools may make this request (after [`allows`]): only the
/// routes its tools need (`profiles::route_need`).
#[must_use]
pub fn custom_allows(workspace_id: &str, tools: &[String], method: &Method, path: &str) -> bool {
    let rest = path
        .strip_prefix("/api/v1/workspaces/")
        .and_then(|rest| rest.strip_prefix(workspace_id))
        .unwrap_or_default()
        .trim_end_matches('/');
    let rest = rest.strip_prefix('/').unwrap_or(rest);
    super::profiles::tools_allow(tools, method, rest)
}

/// The layer: checks agent tokens, leaves every other request alone. A custom agent's session
/// also passes only for the routes of its tools, and carries them for the Drive route.
pub async fn layer(State(database): State<Database>, mut request: Request, next: Next) -> Response {
    // The session path reads a cookie before the bearer, so an agent token sent as a cookie would act as the person
    // with none of the checks below. People's cookies never hold one (their tokens have no `.`); code in an agent
    // sandbox has its call token and may send any header.
    if request
        .headers()
        .get_all(header::COOKIE)
        .iter()
        .any(|cookie| String::from_utf8_lossy(cookie.as_bytes()).contains(TOKEN_PREFIX))
    {
        return refuse(
            &request,
            StatusCode::UNAUTHORIZED,
            "authentication_required",
            "An agent session is sent as a bearer token only.",
        );
    }
    let Some(token) = orbit_platform::bearer_token(request.headers())
        .filter(|token| token.starts_with(TOKEN_PREFIX))
        .map(str::to_owned)
    else {
        return next.run(request).await;
    };
    let hash: [u8; 32] = Sha256::digest(token.as_bytes()).into();
    let row = sqlx::query(
        "SELECT agent_sessions.workspace_id, agent_sessions.agent_user_id, agent_sessions.dry_run, p.tools, p.deleted_at, \
         agent_sessions.sandbox_call_id, t.conversation_id AS call_conversation, t.root_message_id AS call_root \
         FROM sessions JOIN agent_sessions ON agent_sessions.session_id = sessions.id \
         LEFT JOIN agent_profiles p ON p.user_id = agent_sessions.agent_user_id \
         LEFT JOIN agent_sandbox_calls c ON c.id = agent_sessions.sandbox_call_id \
         LEFT JOIN agent_threads t ON t.thread_key = c.thread_key \
         WHERE sessions.token_hash = $1 AND sessions.revoked_at IS NULL",
    )
    .bind(hash.to_vec())
    .fetch_optional(database.pool())
    .await;
    let row = match row {
        Ok(Some(row)) => row,
        Ok(None) => {
            return refuse(
                &request,
                StatusCode::UNAUTHORIZED,
                "authentication_required",
                "The agent session is not valid.",
            );
        }
        Err(error) => {
            tracing::warn!(%error, "agent session scope");
            return refuse(
                &request,
                StatusCode::SERVICE_UNAVAILABLE,
                "unavailable",
                "Try again in a moment.",
            );
        }
    };
    let workspace_id: String = row.get("workspace_id");
    // A custom agent: its tools, or none at all once it is deleted.
    let custom = row.get::<Option<String>, _>("agent_user_id").map(|_| {
        match row.get::<Option<i64>, _>("deleted_at") {
            None => row
                .get::<Option<String>, _>("tools")
                .and_then(|tools| serde_json::from_str::<Vec<String>>(&tools).ok())
                .unwrap_or_default(),
            Some(_) => Vec::new(),
        }
    });
    let path = request.uri().path().to_owned();
    let method = request.method().clone();
    let allowed = allows(&workspace_id, &method, &path)
        && custom
            .as_ref()
            .is_none_or(|tools| custom_allows(&workspace_id, tools, &method, &path));
    if !allowed {
        return refuse(
            &request,
            StatusCode::FORBIDDEN,
            "agent_scope",
            if custom.is_some() {
                "This agent's tools do not include this."
            } else {
                "The agent cannot use this route."
            },
        );
    }
    let dry = row.get::<bool, _>("dry_run");
    if dry && !dry_allows(&method, &path) {
        return refuse(
            &request,
            StatusCode::CONFLICT,
            "agent_dry_run",
            "Test run: Orbit did not do this write.",
        );
    }
    if dry {
        request.extensions_mut().insert(DryRun);
    }
    // A sandbox call's token (code in the agent's sandbox holds it) acts only in the call's own thread: the tool routes
    // find the driver's "yes" by the thread in the body, so another thread's yes must not count.
    if row.get::<Option<String>, _>("sandbox_call_id").is_some()
        && method == Method::POST
        && path.contains("/agent-tools/")
    {
        let thread = row
            .get::<Option<String>, _>("call_conversation")
            .map(|conversation| (conversation, row.get::<Option<String>, _>("call_root")));
        let (parts, body) = request.into_parts();
        let Ok(bytes) = axum::body::to_bytes(body, SANDBOX_BODY_MAX).await else {
            return refuse(
                &Request::from_parts(parts, Body::empty()),
                StatusCode::PAYLOAD_TOO_LARGE,
                "payload_too_large",
                "The request body is too large.",
            );
        };
        request = Request::from_parts(parts, Body::from(bytes.clone()));
        if thread.is_none() || body_thread(&bytes) != thread {
            return refuse(
                &request,
                StatusCode::FORBIDDEN,
                "agent_scope",
                "A sandbox command acts only in its own thread.",
            );
        }
    }
    request
        .extensions_mut()
        .insert(SessionAgent(row.get("agent_user_id")));
    if let Some(tools) = custom {
        request
            .extensions_mut()
            .insert(super::profiles::AgentTools(std::sync::Arc::new(tools)));
    }
    next.run(request).await
}

fn refuse(request: &Request, status: StatusCode, code: &str, detail: &str) -> Response {
    let request_id = request
        .extensions()
        .get::<RequestId>()
        .cloned()
        .unwrap_or_else(RequestId::new);
    let problem = Problem {
        type_uri: format!("https://docs.orbit.dev/problems/{code}"),
        title: status.canonical_reason().unwrap_or("Error").to_owned(),
        status: status.as_u16(),
        code: code.to_owned(),
        detail: detail.to_owned(),
        instance: request.uri().path().to_owned(),
        request_id: request_id.to_string(),
        errors: None,
        conflict: None,
    };
    Response::builder()
        .status(status)
        .header(header::CONTENT_TYPE, "application/problem+json")
        .body(Body::from(serde_json::to_vec(&problem).unwrap_or_default()))
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use axum::http::Method;

    use super::{allows, dry_allows};

    const WORKSPACE: &str = "0199c3a0-0000-7000-8000-000000000001";

    fn path(rest: &str) -> String {
        format!("/api/v1/workspaces/{WORKSPACE}{rest}")
    }

    #[test]
    fn no_github_route_is_allowed() {
        // these act with a person's own GitHub token
        for (method, rest) in [
            (Method::GET, "/projects/abc/github/pulls"),
            (Method::GET, "/projects/abc/github"),
            (Method::GET, "/github/pulls/acme/repo/1"),
            (Method::POST, "/github/pulls/acme/repo/1/merge"),
            (Method::DELETE, "/github/pulls/acme/repo/1/branch"),
            (Method::GET, "/github/me"),
            (Method::PUT, "/github/client"),
        ] {
            assert!(!allows(WORKSPACE, &method, &path(rest)), "{method} {rest}");
        }
    }

    #[test]
    fn work_routes_of_its_workspace_are_allowed() {
        for (method, rest) in [
            (Method::GET, "/tasks"),
            (Method::POST, "/tasks"),
            (Method::PATCH, "/tasks/abc"),
            (Method::GET, "/pages/search"),
            (Method::PATCH, "/pages/abc"),
            (Method::GET, "/pages/abc/files"),
            (Method::GET, "/pages/abc/files/def/content"),
            (Method::PUT, "/pages/abc/files/def/content"),
            (Method::POST, "/tasks/abc/comments"),
            (Method::GET, "/chat/threads/abc"),
            (Method::GET, "/chat/files/abc/content"),
            (Method::GET, "/chat/files/abc"),
            (Method::GET, "/chat/conversations/abc/files"),
            (Method::GET, "/members"),
            (Method::GET, ""),
            (Method::POST, "/agent-memory/team"),
            (Method::GET, "/agent-memory/private/wake"),
            (Method::GET, "/agent-tools"),
            (Method::POST, "/agent-tools/call"),
            (Method::POST, "/agent-tools/drive"),
            (Method::POST, "/agent-tools/scheduled"),
            (Method::POST, "/agent-tools/trash"),
            (Method::DELETE, "/tasks/abc/followers/me"),
            (Method::DELETE, "/tasks/abc/linked-docs/def"),
            (Method::DELETE, "/pages/abc/drive-files/x"),
            (Method::POST, "/pages/abc/restore"),
            (
                Method::GET,
                "/agent-tools/skills/pdf-forms/files/scripts/fill.sh",
            ),
            (Method::GET, "/routines"),
            (Method::GET, "/scheduled-messages"),
        ] {
            assert!(allows(WORKSPACE, &method, &path(rest)), "{method} {rest}");
        }
    }

    #[test]
    fn account_access_and_admin_routes_are_refused() {
        for (method, rest) in [
            (Method::POST, "/api-tokens"),
            (Method::GET, "/api-tokens"),
            // databases: deletes are for good, and rows go to the Trash only with the driver's yes
            (Method::DELETE, "/databases/abc/properties/def"),
            (Method::DELETE, "/databases/abc/views/def"),
            (Method::POST, "/databases/abc/rows/trash"),
            (Method::GET, "/agent-skills"),
            (Method::POST, "/agent-skills/install"),
            (Method::PATCH, "/agent-skills/abc"),
            (Method::GET, "/audit"),
            (Method::POST, "/invitations"),
            (Method::PATCH, "/members/abc"),
            (Method::DELETE, "/members/abc"),
            (Method::PUT, "/members/abc/custom-role"),
            (Method::GET, "/roles"),
            (Method::POST, "/roles"),
            (Method::PATCH, "/roles/abc"),
            (Method::GET, "/project-grants"),
            (Method::PUT, "/project-grants"),
            (Method::DELETE, "/project-grants/abc/def"),
            (Method::POST, "/transfer-ownership"),
            (Method::PUT, "/storage/bucket"),
            (Method::POST, "/imports/notion"),
            (Method::POST, "/exports"),
            (Method::GET, "/exports/abc/download"),
            (Method::PATCH, ""),
            (Method::DELETE, ""),
            (Method::GET, "/agent"),
            (Method::PUT, "/agent"),
            (Method::DELETE, "/agent-memory/team/memories/3"),
            (Method::DELETE, "/agent-memory/private/summaries/0-1"),
            (Method::GET, "/agent-integrations"),
            (Method::POST, "/agent-integrations/abc/test"),
            (Method::GET, "/apps"),
            (Method::GET, "/apps/demo/frame"),
            (Method::GET, "/workspace-apps"),
            (Method::POST, "/workspace-apps/abc/rotate-secret"),
            (Method::GET, "/agents"),
            (Method::POST, "/agents"),
            (Method::PATCH, "/agents/abc"),
            (Method::GET, "/bots"),
            (Method::POST, "/bots/abc/secret"),
            (Method::POST, "/chat/files"),
            (Method::GET, "/chat/files"),
            (Method::PUT, "/chat/files/abc/content"),
            (Method::GET, "/chat/files//content"),
            (Method::GET, "/chat/files/abc/def/content"),
            (Method::GET, "/chat/filesabc/content"),
            (Method::GET, "/chat/files/abc/preview"),
            (Method::DELETE, "/chat/files/abc"),
            (Method::GET, "/drive/nodes"),
            (Method::POST, "/drive/nodes/abc/trash"),
            (Method::POST, "/drive/nodes/abc/shares"),
            (Method::DELETE, "/drive/nodes/abc"),
            (Method::POST, "/drive/trash/empty"),
            (Method::POST, "/routines"),
            (Method::POST, "/scheduled-messages"),
            (Method::PATCH, "/routines/abc"),
            (Method::DELETE, "/routines/abc"),
            (Method::POST, "/routines/abc"),
            (Method::PATCH, "/scheduled-messages/abc"),
            (Method::DELETE, "/scheduled-messages/abc"),
            (Method::DELETE, "/pages/abc"),
            (Method::DELETE, "/pages/abc/permanent"),
            (Method::POST, "/pages/trash/empty"),
            (Method::DELETE, "/tasks/abc"),
            (Method::DELETE, "/tasks/abc/permanent"),
            (Method::POST, "/tasks/trash/empty"),
            (Method::DELETE, "/projects/abc"),
            (Method::DELETE, "/projects/abc/permanent"),
            (Method::PUT, "/projects/abc/icon"),
            (Method::DELETE, "/projects/abc/icon"),
        ] {
            assert!(!allows(WORKSPACE, &method, &path(rest)), "{method} {rest}");
        }
        for other in [
            "/api/v1/auth/me",
            "/api/v1/auth/password",
            "/api/v1/admin/users",
            "/api/v1/admin/agent",
            "/api/v1/admin/agent/model",
            "/api/v1/workspaces",
            "/api/v1/workspaces/0199c3a0-0000-7000-8000-000000000002/tasks",
            "/api/v1/workspaces/0199c3a0-0000-7000-8000-0000000000012/tasks",
            "/api/internal/agent/inputs",
            "/mcp",
            "/api/public/v1/me",
            "/api/public/v1/workspaces/0199c3a0-0000-7000-8000-000000000001/tasks/trash",
        ] {
            assert!(!allows(WORKSPACE, &Method::GET, other), "{other}");
        }
    }

    #[test]
    fn a_dry_run_reads_and_reaches_only_the_agent_tool_routes() {
        for (method, rest) in [
            (Method::GET, "/tasks"),
            (Method::GET, "/chat/search"),
            (Method::POST, "/agent-tools/call"),
            (Method::POST, "/agent-tools/drive"),
            (Method::POST, "/agent-tools/scheduled"),
            (Method::POST, "/agent-tools/shopify-image"),
            (Method::POST, "/agent-tools/trash"),
            // a database query is a read with a body
            (Method::POST, "/databases/abc/query"),
        ] {
            assert!(dry_allows(&method, &path(rest)), "{method} {rest}");
        }
        for (method, rest) in [
            (Method::POST, "/tasks"),
            (Method::PATCH, "/tasks/abc"),
            (Method::POST, "/tasks/abc/comments"),
            (Method::PUT, "/tasks/abc/followers/me"),
            (Method::POST, "/pages"),
            (Method::PATCH, "/pages/abc"),
            (Method::PUT, "/pages/abc/files/def/content"),
            (Method::POST, "/pages/abc/drive-files"),
            (Method::POST, "/chat/conversations/abc/messages"),
            (Method::POST, "/agent-memory/team"),
            (Method::POST, "/agent-memory/team/summaries"),
            (Method::DELETE, "/pages/abc/drive-files/x"),
            (Method::POST, "/databases/abc/agent-rows"),
            (Method::PATCH, "/databases/abc/agent-rows/def"),
            (Method::POST, "/databases/abc/rows"),
            (Method::POST, "/pages/query"),
        ] {
            assert!(!dry_allows(&method, &path(rest)), "{method} {rest}");
        }
    }
}
