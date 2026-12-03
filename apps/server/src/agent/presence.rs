//! Agents' presence. Agents hold no live connection, so Orbit decides what the members see of them:
//! an agent shows as online while it can answer, and as offline when it cannot:
//!
//! - an internal agent (the default agent or a custom one) whose last run failed on the model
//!   provider's usage limit (`agent_usage_limits`, until a run succeeds or the limit's reset time
//!   passes), or a custom agent past its model tokens for this month;
//! - an external agent with a connection error: it has no live credential (every agent token is
//!   revoked or expired and no OAuth connection is left), or the newest push to its Push URL
//!   failed. A pull agent's quiet time is no error: Claude Code or Codex call only while they run.
//!
//! The `/live` socket's first frame lists the agents that are online (`live::socket`); a change
//! goes to every member as a `presence` frame ([`announce`]). A deleted agent's bot user is
//! suspended and is not listed. Agents are never in `LiveHub::online` (`@here`).

use axum::extract::{Extension, State};
use axum::http::{HeaderMap, StatusCode, Uri};
use axum::response::{IntoResponse, Response};
use axum::routing::post;
use axum::{Json, Router};
use orbit_platform::{Database, Flag, Id, RequestId, Row, TimestampMillis};
use serde::Deserialize;
use serde_json::json;

use super::AgentState;
use super::routes::sidecar_only;
use crate::live::LiveHub;
use crate::task_routes::ApiError;

type RequestIdExtension = Option<Extension<RequestId>>;

/// The longest wait for a usage limit's reset that a timer announces; a later one shows when the
/// agent runs again (or at the members' next connection).
const LONGEST_RESET_TIMER_MILLIS: i64 = 7 * 24 * 60 * 60 * 1000;

/// What decides an agent's presence.
#[derive(Clone, Copy, Debug, Default)]
struct Facts {
    external: bool,
    /// Internal: its last run failed on a usage limit; the limit's reset time, if the provider
    /// said it.
    usage_limit: Option<Option<i64>>,
    /// Internal: a custom agent past its model tokens for this month.
    tokens_spent: bool,
    /// External: an agent token that is not revoked or expired, or an OAuth connection.
    connected: bool,
    /// External: the newest push to its Push URL failed.
    push_failed: bool,
}

/// Online unless the agent cannot answer.
fn online(facts: &Facts, now: i64) -> bool {
    if facts.external {
        facts.connected && !facts.push_failed
    } else {
        let limited = facts
            .usage_limit
            .is_some_and(|resets_at| resets_at.is_none_or(|at| at > now));
        !limited && !facts.tokens_spent
    }
}

/// A run's error that says the model provider's usage limit, quota or rate limit was reached:
/// `Some` with the reset time when the error says it ("Try again in ~42 min."). Matches the
/// errors of Pi's providers (ChatGPT "You have hit your ChatGPT usage limit", OpenAI
/// `insufficient_quota`, gateways' "quota exceeded", "rate limit", "too many requests").
pub(crate) fn usage_limit(error: &str, now: i64) -> Option<Option<i64>> {
    const SIGNS: [&str; 10] = [
        "usage limit",
        "usage_limit",
        "usage_not_included",
        "insufficient_quota",
        "quota exceeded",
        "exceeded your current quota",
        "out of budget",
        "rate limit",
        "rate_limit",
        "too many requests",
    ];
    let error = error.to_lowercase();
    if !SIGNS.iter().any(|sign| error.contains(sign)) {
        return None;
    }
    Some(reset_after(&error).map(|millis| now.saturating_add(millis)))
}

/// "try again in ~42 min" (or seconds, hours, days) in milliseconds.
fn reset_after(error: &str) -> Option<i64> {
    let rest = &error[error.find("try again in")? + "try again in".len()..];
    let rest = rest.trim_start_matches([' ', '~']);
    let digits = rest.chars().take_while(char::is_ascii_digit).count();
    let amount: i64 = rest[..digits].parse().ok()?;
    let unit = match rest[digits..].trim_start().chars().next()? {
        's' => 1_000,
        'm' => 60_000,
        'h' => 3_600_000,
        'd' => 86_400_000,
        _ => return None,
    };
    amount.checked_mul(unit)
}

/// The agents of a workspace (at most one per custom agent and the default agent) and whether
/// each is online.
async fn agents(database: &Database, workspace_id: Id) -> Result<Vec<(Id, bool)>, sqlx::Error> {
    let now = TimestampMillis::now().as_millis();
    Ok(sqlx::query(
        "SELECT u.id AS user_id, p.kind, l.agent_user_id AS limited, l.resets_at, \
         ss.model_tokens_month, COALESCE(su.model_tokens, 0) AS model_tokens, \
         (EXISTS (SELECT 1 FROM agent_tokens t WHERE t.agent_id = p.id AND t.revoked_at IS NULL \
           AND t.expires_at > $2) \
          OR EXISTS (SELECT 1 FROM oauth_grants g WHERE g.agent_profile_id = p.id \
           AND g.revoked_at IS NULL)) AS connected, \
         (SELECT CAST(CASE WHEN d.status BETWEEN 200 AND 299 THEN 0 ELSE 1 END AS BIGINT) \
          FROM agent_push_deliveries d WHERE d.agent_id = p.id AND p.push_url IS NOT NULL \
          ORDER BY d.created_at DESC, d.id DESC LIMIT 1) AS push_failed \
         FROM memberships m \
         JOIN users u ON u.id = m.user_id AND u.suspended_at IS NULL \
         LEFT JOIN agent_profiles p ON p.user_id = u.id \
         LEFT JOIN agent_usage_limits l ON l.agent_user_id = u.id \
         LEFT JOIN agent_sandbox_settings ss ON ss.agent_user_id = u.id \
         LEFT JOIN agent_sandbox_usage su ON su.agent_user_id = u.id AND su.month = $3 \
         WHERE m.workspace_id = $1 \
         AND ((p.id IS NOT NULL AND p.deleted_at IS NULL AND p.workspace_id = $1) \
          OR u.id IN (SELECT user_id FROM agent_bot))",
    )
    .bind(workspace_id.to_string())
    .bind(now)
    .bind(super::sandbox::month(now))
    .fetch_all(database.pool())
    .await?
    .iter()
    .filter_map(|row| {
        let user_id = row.get::<String, _>("user_id").parse().ok()?;
        let facts = Facts {
            external: row.get::<Option<String>, _>("kind").as_deref() == Some("external"),
            usage_limit: row
                .get::<Option<String>, _>("limited")
                .map(|_| row.get::<Option<i64>, _>("resets_at")),
            tokens_spent: row
                .get::<Option<i64>, _>("model_tokens_month")
                .is_some_and(|limit| row.get::<i64, _>("model_tokens") >= limit),
            connected: row.get::<Flag, _>("connected").0,
            push_failed: row.get::<Option<i64>, _>("push_failed") == Some(1),
        };
        Some((user_id, online(&facts, now)))
    })
    .collect())
}

/// The agents of a workspace that show as online.
pub async fn online_agents(database: &Database, workspace_id: Id) -> Result<Vec<Id>, sqlx::Error> {
    Ok(agents(database, workspace_id)
        .await?
        .into_iter()
        .filter_map(|(user_id, online)| online.then_some(user_id))
        .collect())
}

/// Tells the members of every workspace of the agent whether it is online now. Something about
/// it changed (a run, a push, a credential); a failure only costs the frame: the next connection
/// gets the right list.
pub(crate) async fn announce(database: &Database, user_id: Id) {
    let result: Result<(), sqlx::Error> = async {
        let workspaces = sqlx::query_scalar::<_, String>(
            "SELECT m.workspace_id FROM memberships m JOIN workspaces w ON w.id = m.workspace_id \
             WHERE m.user_id = $1 AND w.deleted_at IS NULL",
        )
        .bind(user_id.to_string())
        .fetch_all(database.pool())
        .await?;
        let hub = LiveHub::of(database);
        for workspace_id in workspaces.iter().filter_map(|id| id.parse::<Id>().ok()) {
            let online = agents(database, workspace_id)
                .await?
                .contains(&(user_id, true));
            hub.agent_presence(workspace_id, user_id, online);
        }
        Ok(())
    }
    .await;
    if let Err(error) = result {
        tracing::warn!(%error, agent = %user_id, "agent presence");
    }
}

/// [`announce`] for an agent profile (an external agent's credential changed).
pub(crate) async fn announce_profile(database: &Database, profile_id: Id) {
    let user_id =
        sqlx::query_scalar::<_, String>("SELECT user_id FROM agent_profiles WHERE id = $1")
            .bind(profile_id.to_string())
            .fetch_optional(database.pool())
            .await;
    match user_id.map(|user_id| user_id.and_then(|user_id| user_id.parse().ok())) {
        Ok(Some(user_id)) => announce(database, user_id).await,
        Ok(None) => {}
        Err(error) => tracing::warn!(%error, agent = %profile_id, "agent presence"),
    }
}

pub(crate) fn router(state: AgentState) -> Router {
    Router::new()
        .route("/api/internal/agent/health", post(report))
        .with_state(state)
}

#[derive(Deserialize)]
struct ReportBody {
    /// A custom agent; none: the default agent.
    #[serde(default)]
    agent_user_id: Option<Id>,
    /// Why the run failed; none: it succeeded.
    #[serde(default)]
    error: Option<String>,
}

/// The sidecar's report of the end of one run. A failure on the model provider's usage limit takes
/// the agent offline; a run that succeeds brings it back. Other failures change nothing.
async fn report(
    State(state): State<AgentState>,
    headers: HeaderMap,
    uri: Uri,
    request_id: RequestIdExtension,
    Json(body): Json<ReportBody>,
) -> Result<Response, ApiError> {
    sidecar_only(&state, &headers, &uri, &request_id)?;
    let database = state.database();
    let agent = match body.agent_user_id {
        Some(user_id) => Some(user_id),
        None => {
            let mut conn = database
                .pool()
                .acquire()
                .await
                .map_err(|failure| unavailable(&failure, &uri, &request_id))?;
            super::inputs::bot_user_id(&mut conn)
                .await
                .map_err(|failure| unavailable(&failure, &uri, &request_id))?
        }
    };
    let Some(agent) = agent else {
        return Ok(StatusCode::NO_CONTENT.into_response());
    };
    let now = TimestampMillis::now().as_millis();
    let limit = body
        .error
        .as_deref()
        .and_then(|error| usage_limit(error, now));
    let changed = match (&body.error, limit) {
        (_, Some(resets_at)) => {
            sqlx::query(
                "INSERT INTO agent_usage_limits (agent_user_id, limited_at, resets_at) \
                 SELECT id, $2, $3 FROM users WHERE id = $1 \
                 ON CONFLICT (agent_user_id) DO UPDATE SET limited_at = $2, resets_at = $3",
            )
            .bind(agent.to_string())
            .bind(now)
            .bind(resets_at)
            .execute(database.pool())
            .await
            .map_err(|failure| unavailable(&failure, &uri, &request_id))?;
            if let Some(at) = resets_at.filter(|at| at - now <= LONGEST_RESET_TIMER_MILLIS) {
                let database = database.clone();
                let wait = u64::try_from(at - now).unwrap_or_default() + 1_000;
                tokio::spawn(async move {
                    tokio::time::sleep(std::time::Duration::from_millis(wait)).await;
                    announce(&database, agent).await;
                });
            }
            true
        }
        (None, None) => {
            sqlx::query("DELETE FROM agent_usage_limits WHERE agent_user_id = $1")
                .bind(agent.to_string())
                .execute(database.pool())
                .await
                .map_err(|failure| unavailable(&failure, &uri, &request_id))?
                .rows_affected()
                > 0
        }
        (Some(_), None) => false,
    };
    if changed {
        announce(database, agent).await;
    }
    Ok(Json(json!({ "usage_limited": limit.is_some() })).into_response())
}

fn unavailable(failure: &sqlx::Error, uri: &Uri, request_id: &RequestIdExtension) -> ApiError {
    tracing::warn!(error = %failure, "agent presence");
    let status = StatusCode::SERVICE_UNAVAILABLE;
    let title = status.canonical_reason().unwrap_or("Error");
    ApiError::new(
        status,
        "unavailable",
        title,
        "Try again in a moment.",
        uri.path(),
        request_id.as_ref(),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    const NOW: i64 = 1_800_000_000_000;

    #[test]
    fn agents_are_online_unless_they_cannot_answer() {
        let internal = Facts::default();
        assert!(online(&internal, NOW));
        let limited = Facts {
            usage_limit: Some(None),
            ..internal
        };
        assert!(!online(&limited, NOW));
        let resets_later = Facts {
            usage_limit: Some(Some(NOW + 1)),
            ..internal
        };
        assert!(!online(&resets_later, NOW));
        let reset_passed = Facts {
            usage_limit: Some(Some(NOW)),
            ..internal
        };
        assert!(online(&reset_passed, NOW));
        let spent = Facts {
            tokens_spent: true,
            ..internal
        };
        assert!(!online(&spent, NOW));

        let external = Facts {
            external: true,
            connected: true,
            ..Facts::default()
        };
        assert!(online(&external, NOW));
        assert!(!online(
            &Facts {
                connected: false,
                ..external
            },
            NOW
        ));
        assert!(!online(
            &Facts {
                push_failed: true,
                ..external
            },
            NOW
        ));
        // An internal agent's limits do not apply to an external one, which pays its own model.
        assert!(online(
            &Facts {
                usage_limit: Some(None),
                tokens_spent: true,
                ..external
            },
            NOW
        ));
    }

    #[test]
    fn usage_errors_are_told_from_other_errors() {
        assert_eq!(
            usage_limit(
                "error: You have hit your ChatGPT usage limit (plus plan). Try again in ~42 min.",
                NOW
            ),
            Some(Some(NOW + 42 * 60_000))
        );
        assert_eq!(
            usage_limit("error: 429 insufficient_quota: check your plan", NOW),
            Some(None)
        );
        assert_eq!(
            usage_limit(
                "error: subscription_sharing_usage_limit_exceeded\nCheck your ChatGPT usage",
                NOW
            ),
            Some(None)
        );
        assert_eq!(
            usage_limit("Rate limit reached. Try again in 20 seconds", NOW),
            Some(Some(NOW + 20_000))
        );
        assert_eq!(
            usage_limit("Too many requests, try again in 2 hours", NOW),
            Some(Some(NOW + 7_200_000))
        );
        assert_eq!(usage_limit("Monthly usage limit reached", NOW), Some(None));
        assert_eq!(usage_limit("aborted: the run was stopped", NOW), None);
        assert_eq!(usage_limit("error: fetch failed (ECONNRESET)", NOW), None);
        assert_eq!(usage_limit("error: 401 refresh token expired", NOW), None);
    }
}
