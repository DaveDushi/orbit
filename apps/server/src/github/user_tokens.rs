//! Each member's GitHub App user token: stored encrypted, renewed shortly before it expires. A refresh token works
//! once, so two servers that renew at the same time race: the loser finds the winner's new token in the row.

use std::time::Duration;

use axum::http::StatusCode;
use orbit_platform::{Id, RequestId, Row, TimestampMillis};

use super::GithubError;
use crate::integration_routes::{ApiError, IntegrationState};
use crate::secret_box::{decrypt_secret, encrypt_secret};

/// Renew this long before the access token expires.
const RENEW_BEFORE_MS: i64 = 5 * 60 * 1000;
/// How long a refresh loser waits for the winner's row (polls × interval).
const RACE_POLLS: u32 = 15;
const RACE_POLL_INTERVAL: Duration = Duration::from_millis(100);

/// A usable token and the GitHub account it belongs to.
#[derive(Clone, Debug)]
pub struct UserToken {
    pub token: String,
    pub github_user_id: i64,
    pub login: String,
}

#[derive(Debug)]
pub enum TokenError {
    /// The member never connected GitHub (or disconnected).
    NotConnected,
    /// GitHub no longer accepts the connection; the member must connect again.
    Broken,
    /// The workspace has no GitHub App.
    AppMissing,
    /// The workspace's app is from before PR review: it has no OAuth client.
    NeedsRecreate,
    /// GitHub did not answer as it should (outage, rate limit, rejected app credentials).
    Github(GithubError),
    Database,
}

impl TokenError {
    pub(crate) fn into_api(self, request_id: Option<&RequestId>) -> ApiError {
        let (code, title, detail) = match self {
            Self::NotConnected => (
                "github_not_connected",
                "Connect GitHub",
                "Connect your GitHub account to use pull requests in Orbit.",
            ),
            Self::Broken => (
                "github_reconnect",
                "Reconnect GitHub",
                "GitHub no longer accepts your connection. Connect GitHub again.",
            ),
            Self::AppMissing => (
                "github_app_missing",
                "No GitHub App",
                "This workspace has no GitHub App. Ask an admin to add one.",
            ),
            Self::NeedsRecreate => (
                "github_app_recreate",
                "Upgrade the GitHub App",
                "This workspace's GitHub App is from an older Orbit version. Ask an admin to upgrade it.",
            ),
            Self::Github(error) => return error.into_api(request_id),
            Self::Database => return ApiError::internal(request_id),
        };
        ApiError::new(StatusCode::CONFLICT, code, title, detail, request_id)
    }
}

/// The workspace app's OAuth client, decrypted.
pub(crate) struct AppClient {
    pub(crate) client_id: String,
    pub(crate) client_secret: String,
}

pub(crate) async fn app_client(
    state: &IntegrationState,
    workspace: &Id,
) -> Result<AppClient, TokenError> {
    let row = sqlx::query(
        "SELECT client_id, client_secret_encrypted FROM github_apps WHERE workspace_id = $1",
    )
    .bind(workspace.to_string())
    .fetch_optional(state.database().pool())
    .await
    .map_err(|_| TokenError::Database)?
    .ok_or(TokenError::AppMissing)?;
    let client_id: Option<String> = row.get("client_id");
    let secret: Option<Vec<u8>> = row.get("client_secret_encrypted");
    let (Some(client_id), Some(secret)) = (client_id, secret) else {
        return Err(TokenError::NeedsRecreate);
    };
    let key = state.encryption_key().ok_or(TokenError::Database)?;
    Ok(AppClient {
        client_id,
        client_secret: decrypt_secret(&key, &secret).map_err(|_| TokenError::NeedsRecreate)?,
    })
}

/// SQL condition: `user` (an expression) is a person who may use GitHub in workspace `workspace`: a member who is
/// not a guest, not suspended or deleted, and not an agent's bot user. Their GitHub token, notices and live pull
/// request events depend on it; a suspended member's connection stays but cannot be used.
#[must_use]
pub(crate) fn github_person_sql(workspace: &str, user: &str) -> String {
    format!(
        "EXISTS (SELECT 1 FROM memberships gm JOIN users gu ON gu.id = gm.user_id \
         WHERE gm.workspace_id = {workspace} AND gm.user_id = {user} AND gm.role <> 'guest' \
         AND gu.suspended_at IS NULL AND gu.deleted_at IS NULL \
         AND NOT EXISTS (SELECT 1 FROM agent_bot WHERE agent_bot.user_id = gm.user_id) \
         AND NOT EXISTS (SELECT 1 FROM agent_profiles WHERE agent_profiles.user_id = gm.user_id))"
    )
}

/// Whether `user` may use GitHub in `workspace` ([`github_person_sql`]).
pub(crate) async fn github_person(state: &IntegrationState, workspace: &Id, user: &Id) -> Result<bool, TokenError> {
    let orbit_platform::Flag(allowed) = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT {}",
        github_person_sql("$1", "$2")
    )))
    .bind(workspace.to_string())
    .bind(user.to_string())
    .fetch_one(state.database().pool())
    .await
    .map_err(|_| TokenError::Database)?;
    Ok(allowed)
}

/// The tokens of a workspace's member connections and the OAuth client they belong to, to revoke on GitHub.
pub(crate) struct Revocation {
    client: AppClient,
    tokens: Vec<String>,
}

impl Revocation {
    /// Revokes each token on GitHub; best effort (a token GitHub no longer knows is gone already).
    pub(crate) async fn revoke_all(self, github: &super::GithubClient) {
        for token in &self.tokens {
            if let Err(error) = github.revoke_user_token(&self.client.client_id, &self.client.client_secret, token).await {
                tracing::warn!(?error, "GitHub user token not revoked");
            }
        }
    }
}

/// The access tokens of every member connection of `workspace` (`None` without an OAuth client).
pub(crate) async fn workspace_tokens(state: &IntegrationState, workspace: &Id) -> Result<Option<Revocation>, TokenError> {
    let Ok(client) = app_client(state, workspace).await else { return Ok(None) };
    let key = state.encryption_key().ok_or(TokenError::Database)?;
    let stored: Vec<Vec<u8>> =
        sqlx::query_scalar("SELECT access_token_encrypted FROM github_user_connections WHERE workspace_id = $1")
            .bind(workspace.to_string())
            .fetch_all(state.database().pool())
            .await
            .map_err(|_| TokenError::Database)?;
    let tokens = stored.iter().filter_map(|token| decrypt_secret(&key, token).ok()).collect();
    Ok(Some(Revocation { client, tokens }))
}

/// The member's own access token (`None`: not connected or unreadable), to revoke on GitHub at disconnect.
pub(crate) async fn member_token(state: &IntegrationState, workspace: &Id, user: &Id) -> Result<Option<Revocation>, TokenError> {
    let Ok(client) = app_client(state, workspace).await else { return Ok(None) };
    let key = state.encryption_key().ok_or(TokenError::Database)?;
    let Some(stored) = load(state, &key, workspace, user).await.ok().flatten() else { return Ok(None) };
    Ok(Some(Revocation { client, tokens: vec![stored.token.token] }))
}

struct Stored {
    token: UserToken,
    access_expires_at: Option<i64>,
    refresh: Option<Vec<u8>>,
    refresh_expires_at: Option<i64>,
    broken: bool,
}

impl Stored {
    fn fresh(&self, now: i64) -> bool {
        self.access_expires_at
            .is_none_or(|expires| expires - RENEW_BEFORE_MS > now)
    }
}

async fn load(
    state: &IntegrationState,
    key: &[u8; 32],
    workspace: &Id,
    user: &Id,
) -> Result<Option<Stored>, TokenError> {
    let row = sqlx::query(
        "SELECT github_user_id, login, access_token_encrypted, access_expires_at, refresh_token_encrypted, \
         refresh_expires_at, broken FROM github_user_connections WHERE workspace_id = $1 AND user_id = $2",
    )
    .bind(workspace.to_string())
    .bind(user.to_string())
    .fetch_optional(state.database().pool())
    .await
    .map_err(|_| TokenError::Database)?;
    let Some(row) = row else { return Ok(None) };
    let access: Vec<u8> = row.get("access_token_encrypted");
    Ok(Some(Stored {
        token: UserToken {
            token: decrypt_secret(key, &access).map_err(|_| TokenError::Broken)?,
            github_user_id: row.get("github_user_id"),
            login: row.get("login"),
        },
        access_expires_at: row.get("access_expires_at"),
        refresh: row.get("refresh_token_encrypted"),
        refresh_expires_at: row.get("refresh_expires_at"),
        broken: row.get::<i64, _>("broken") != 0,
    }))
}

/// The member's GitHub token, renewed when it expires within five minutes.
pub async fn user_token(
    state: &IntegrationState,
    workspace: &Id,
    user: &Id,
) -> Result<UserToken, TokenError> {
    // Orbit first: a guest, a suspended member or a bot never uses a GitHub token, also one stored before.
    if !github_person(state, workspace, user).await? {
        return Err(TokenError::NotConnected);
    }
    let client = app_client(state, workspace).await?;
    let key = state.encryption_key().ok_or(TokenError::Database)?;
    let stored = load(state, &key, workspace, user)
        .await?
        .ok_or(TokenError::NotConnected)?;
    if stored.broken {
        return Err(TokenError::Broken);
    }
    if stored.fresh(TimestampMillis::now().as_millis()) {
        return Ok(stored.token);
    }
    // One refresh at a time in this process; another server may still race (handled below).
    let lock = state.refresh_lock(workspace, user);
    let _guard = lock.lock().await;
    let stored = load(state, &key, workspace, user)
        .await?
        .ok_or(TokenError::NotConnected)?;
    if stored.broken {
        return Err(TokenError::Broken);
    }
    let now = TimestampMillis::now().as_millis();
    if stored.fresh(now) {
        return Ok(stored.token);
    }
    let old = stored.refresh.clone();
    let refresh = match (&stored.refresh, stored.refresh_expires_at) {
        (Some(refresh), expires) if expires.is_none_or(|expires| expires > now) => {
            decrypt_secret(&key, refresh).map_err(|_| TokenError::Broken)?
        }
        _ => {
            mark_broken_if(state, workspace, user, old.as_deref()).await?;
            return Err(TokenError::Broken);
        }
    };
    let renewed = state
        .github_client()
        .ok_or(TokenError::Database)?
        .oauth_token(&[
            ("grant_type", "refresh_token"),
            ("client_id", &client.client_id),
            ("client_secret", &client.client_secret),
            ("refresh_token", &refresh),
        ])
        .await;
    match renewed {
        Ok(tokens) => {
            let now = TimestampMillis::now().as_millis();
            let access = encrypt_secret(&key, &tokens.access_token).map_err(|_| TokenError::Database)?;
            let refresh = tokens
                .refresh_token
                .as_deref()
                .map(|token| encrypt_secret(&key, token))
                .transpose()
                .map_err(|_| TokenError::Database)?;
            let mut tx = state
                .database()
                .workspace_transaction(*workspace)
                .await
                .map_err(|_| TokenError::Database)?;
            let updated = sqlx::query(
                "UPDATE github_user_connections SET access_token_encrypted = $1, access_expires_at = $2, \
                 refresh_token_encrypted = $3, refresh_expires_at = $4, broken = 0, updated_at = $5 \
                 WHERE workspace_id = $6 AND user_id = $7 AND refresh_token_encrypted IS NOT DISTINCT FROM $8",
            )
            .bind(access)
            .bind(tokens.expires_in.map(|seconds| now + seconds * 1000))
            .bind(refresh)
            .bind(tokens.refresh_token_expires_in.map(|seconds| now + seconds * 1000))
            .bind(now)
            .bind(workspace.to_string())
            .bind(user.to_string())
            .bind(old.clone())
            .execute(&mut *tx)
            .await
            .map_err(|_| TokenError::Database)?;
            tx.commit().await.map_err(|_| TokenError::Database)?;
            if updated.rows_affected() == 1 {
                return Ok(UserToken {
                    token: tokens.access_token,
                    ..stored.token
                });
            }
            // The row changed under us: someone else renewed or disconnected. Use what is there now.
            winner(state, &key, workspace, user, old.as_deref()).await
        }
        Err(GithubError::Unauthorized) => {
            // GitHub refused our refresh token: another server may have used it a moment ago.
            match winner(state, &key, workspace, user, old.as_deref()).await {
                Ok(token) => Ok(token),
                Err(TokenError::Broken) => {
                    mark_broken_if(state, workspace, user, old.as_deref()).await?;
                    Err(TokenError::Broken)
                }
                Err(error) => Err(error),
            }
        }
        // GitHub unreachable or refusing the app: keep the connection; the caller fails this once.
        Err(error) => Err(TokenError::Github(error)),
    }
}

/// Waits briefly for another server's renewal to appear (a changed refresh token) and returns its token.
async fn winner(
    state: &IntegrationState,
    key: &[u8; 32],
    workspace: &Id,
    user: &Id,
    old: Option<&[u8]>,
) -> Result<UserToken, TokenError> {
    for _ in 0..RACE_POLLS {
        let Some(stored) = load(state, key, workspace, user).await? else {
            return Err(TokenError::NotConnected);
        };
        if stored.refresh.as_deref() != old && !stored.broken {
            return Ok(stored.token);
        }
        tokio::time::sleep(RACE_POLL_INTERVAL).await;
    }
    Err(TokenError::Broken)
}

async fn mark_broken_if(
    state: &IntegrationState,
    workspace: &Id,
    user: &Id,
    old: Option<&[u8]>,
) -> Result<(), TokenError> {
    let mut tx = state
        .database()
        .workspace_transaction(*workspace)
        .await
        .map_err(|_| TokenError::Database)?;
    sqlx::query(
        "UPDATE github_user_connections SET broken = 1, updated_at = $1 WHERE workspace_id = $2 AND user_id = $3 \
         AND refresh_token_encrypted IS NOT DISTINCT FROM $4",
    )
    .bind(TimestampMillis::now().as_millis())
    .bind(workspace.to_string())
    .bind(user.to_string())
    .bind(old.map(<[u8]>::to_vec))
    .execute(&mut *tx)
    .await
    .map_err(|_| TokenError::Database)?;
    tx.commit().await.map_err(|_| TokenError::Database)
}

/// Marks the connection broken after GitHub answered 401 to `token`. Does nothing when the connection holds another
/// token by now (renewed meanwhile): GitHub revokes the old access token on renewal.
pub async fn mark_broken(
    state: &IntegrationState,
    workspace: &Id,
    user: &Id,
    token: &str,
) -> Result<(), TokenError> {
    let key = state.encryption_key().ok_or(TokenError::Database)?;
    let mut tx = state
        .database()
        .workspace_transaction(*workspace)
        .await
        .map_err(|_| TokenError::Database)?;
    let stored: Option<Vec<u8>> = sqlx::query_scalar(
        "SELECT access_token_encrypted FROM github_user_connections WHERE workspace_id = $1 AND user_id = $2",
    )
    .bind(workspace.to_string())
    .bind(user.to_string())
    .fetch_optional(&mut *tx)
    .await
    .map_err(|_| TokenError::Database)?;
    let Some(stored) = stored else { return Ok(()) };
    if decrypt_secret(&key, &stored).ok().as_deref() != Some(token) {
        return Ok(());
    }
    sqlx::query(
        "UPDATE github_user_connections SET broken = 1, updated_at = $1 WHERE workspace_id = $2 AND user_id = $3 \
         AND access_token_encrypted = $4",
    )
    .bind(TimestampMillis::now().as_millis())
    .bind(workspace.to_string())
    .bind(user.to_string())
    .bind(stored)
    .execute(&mut *tx)
    .await
    .map_err(|_| TokenError::Database)?;
    tx.commit().await.map_err(|_| TokenError::Database)
}
