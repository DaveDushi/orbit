//! The team agent, Orbit's side. The agent itself runs in a Node sidecar (`apps/agent`) on Pi
//! Durable; Orbit keeps who it is in chat (the bot user), the queue of chat messages for it, the
//! state of its threads, each person's sealed ChatGPT sign-in, and the short sessions it uses to
//! act as one person. Design and its reasons: `.ai/agent-design.md`.

pub(crate) mod bot;
pub(crate) mod credentials;
mod drive;
pub mod egress_proxy;
pub(crate) mod external;
pub(crate) mod external_files;
pub mod external_push;
mod graphql;
pub mod handle;
pub mod inputs;
pub(crate) mod integrations;
mod jobs;
mod mcp_oauth;
pub mod memory;
mod memory_routes;
mod oauth;
mod outbound;
pub mod presence;
pub mod profiles;
pub(crate) mod routes;
pub mod sandbox;
pub mod scope;
pub(crate) mod sessions;
pub mod settings;
mod shopify;
pub(crate) mod skill_package;
mod skills;
pub(crate) mod trash;
pub(crate) mod task_runs;

use std::sync::Arc;

/// The agent's routes: the sidecar's, the ChatGPT connection, the memory, the integrations (and a
/// Drive image to Shopify, and jobs: one approval for many writes), Drive, pages and tasks to the Trash, and routines, reminders and scheduled messages.
pub fn router(state: AgentState) -> axum::Router {
    routes::router(state.clone())
        .merge(memory_routes::router(state.clone()))
        .merge(integrations::router(state.clone()))
        .merge(jobs::router(state.clone()))
        .merge(shopify::router(state.clone()))
        .merge(drive::router(state.clone()))
        .merge(trash::router(state.clone()))
        .merge(profiles::router(state.clone()))
        .merge(external::router(state.clone()))
        .merge(external_push::router(state.clone()))
        .merge(skills::router(state.clone()))
        .merge(sandbox::router(state.clone()))
        .merge(presence::router(state.clone()))
        .merge(crate::scheduled::router(state))
}

use crate::auth_routes::CookieMode;

/// Emails workspace admins when the sign-in of a connected MCP server ends within 14 days.
pub async fn send_sign_in_notices(
    database: &orbit_platform::Database,
    mailer: &crate::mail::Mailer,
) -> Result<(), sqlx::Error> {
    mcp_oauth::send_notices(database, mailer).await
}
use crate::chat_routes::ChatState;
use crate::repositories::identity::IdentityRepository;

/// How Orbit reaches the sidecar. Without it the agent is off.
#[derive(Clone)]
pub struct AgentConfig {
    /// The sidecar's base URL, for example `http://127.0.0.1:8790`.
    pub url: String,
    /// Shared by Orbit and the sidecar; each sends it to the other.
    pub secret: String,
}

impl std::fmt::Debug for AgentConfig {
    fn fmt(&self, formatter: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        formatter
            .debug_struct("AgentConfig")
            .field("url", &self.url)
            .field("secret", &"[REDACTED]")
            .finish()
    }
}

impl AgentConfig {
    /// `ORBIT_AGENT_URL` with `ORBIT_AGENT_SECRET` (or `ORBIT_AGENT_SECRET_FILE`). `None` when
    /// `ORBIT_AGENT_URL` is not set.
    pub fn from_env() -> Result<Option<Self>, String> {
        let Some(url) = std::env::var("ORBIT_AGENT_URL")
            .ok()
            .filter(|url| !url.trim().is_empty())
        else {
            return Ok(None);
        };
        let secret = match std::env::var("ORBIT_AGENT_SECRET_FILE") {
            Ok(path) => std::fs::read_to_string(&path)
                .map_err(|error| format!("ORBIT_AGENT_SECRET_FILE {path}: {error}"))?,
            Err(_) => std::env::var("ORBIT_AGENT_SECRET").unwrap_or_default(),
        };
        let secret = secret.trim().to_owned();
        if secret.len() < 32 {
            return Err("ORBIT_AGENT_SECRET must have at least 32 characters".to_owned());
        }
        Ok(Some(Self {
            url: url.trim().trim_end_matches('/').to_owned(),
            secret,
        }))
    }
}

/// Everything the agent routes need.
#[derive(Clone)]
pub struct AgentState {
    pub(crate) config: Option<AgentConfig>,
    pub(crate) chat: ChatState,
    pub(crate) identity: Arc<IdentityRepository>,
    pub(crate) cookie_mode: CookieMode,
    /// Seals the ChatGPT credentials; without it nobody can connect.
    pub(crate) app_key: Option<[u8; 32]>,
    pub(crate) http: reqwest::Client,
    /// Calls to the integrations' MCP servers and HTTP APIs.
    pub(crate) outbound: outbound::Outbound,
    /// The integrations' OAuth access tokens, only in memory.
    pub(crate) tokens: oauth::TokenCache,
    /// One refresh at a time per connected MCP server (`mcp_oauth`).
    pub(crate) connect_locks: mcp_oauth::RefreshLocks,
    /// Orbit's public URL: the redirect URI of an MCP server's sign-in starts with it.
    pub(crate) public_origin: Option<String>,
    /// Orbit Drive for the agent's Drive tools; absent: they answer that Drive is not available.
    pub(crate) drive: Option<drive::AgentDrive>,
    /// Where agent skills are downloaded from (`skills`): GitHub, or a local server in tests.
    pub(crate) skill_sources: skill_package::SkillSources,
    /// The agent sandbox broker key (`sandbox`); absent: sandboxes are off.
    pub(crate) sandbox: Option<sandbox::SandboxKeys>,
    /// Sends external agents' pushes (`external_push`).
    pub(crate) push: Arc<crate::chat_routes::interactions::ClickSender>,
}

impl AgentState {
    #[must_use]
    pub fn new(
        config: Option<AgentConfig>,
        chat: ChatState,
        identity: Arc<IdentityRepository>,
        cookie_mode: CookieMode,
        app_key: Option<[u8; 32]>,
    ) -> Self {
        Self {
            config,
            chat,
            identity,
            cookie_mode,
            app_key,
            http: reqwest::Client::builder()
                .timeout(std::time::Duration::from_secs(20))
                .build()
                .unwrap_or_default(),
            outbound: outbound::Outbound::new(outbound::TestHosts::from_env()),
            tokens: oauth::TokenCache::default(),
            connect_locks: mcp_oauth::RefreshLocks::default(),
            public_origin: None,
            drive: None,
            skill_sources: skill_package::SkillSources::from_env(),
            sandbox: None,
            push: Arc::new(crate::chat_routes::interactions::ClickSender::for_agent_push(false)),
        }
    }

    /// Lets external agents' pushes reach http and local URLs: development and tests only
    /// (`external_push::allow_local_from_env`).
    #[must_use]
    pub fn with_local_push(mut self, allow: bool) -> Self {
        self.push = Arc::new(crate::chat_routes::interactions::ClickSender::for_agent_push(allow));
        self
    }

    /// Turns on the agent's Drive tools; share links start with `public_origin`.
    #[must_use]
    pub fn with_drive(mut self, drive: crate::drive::DriveService, public_origin: &str) -> Self {
        self.drive = Some(drive::AgentDrive {
            service: drive,
            reader: crate::file_content::FileReader::new(),
            public_origin: public_origin.to_owned(),
        });
        self
    }

    /// Turns agent sandboxes on with the broker key (`sandbox::SandboxKeys`); `None` keeps them off.
    #[must_use]
    pub fn with_sandbox(mut self, keys: Option<sandbox::SandboxKeys>) -> Self {
        self.sandbox = keys;
        self
    }

    /// Lets admins connect remote MCP servers with OAuth; the sign-in comes back below `public_origin`.
    #[must_use]
    pub fn with_public_origin(mut self, public_origin: &str) -> Self {
        self.public_origin = Some(public_origin.trim_end_matches('/').to_owned());
        self
    }

    /// Lets integrations reach these hosts over plain HTTP and on local addresses: for tests only.
    #[must_use]
    pub fn with_integration_test_hosts(mut self, hosts: &[&str]) -> Self {
        self.outbound = outbound::Outbound::new(outbound::TestHosts::new(hosts.iter().copied()));
        self
    }

    /// Downloads agent skills from these GitHub API and raw file hosts: for tests only (the hosts
    /// must also be integration test hosts to be local).
    #[must_use]
    pub fn with_skill_sources(mut self, api: &str, raw: &str) -> Self {
        self.skill_sources = skill_package::SkillSources {
            api: url::Url::parse(api).expect("a valid skills API URL"),
            raw: url::Url::parse(raw).expect("a valid skills raw URL"),
        };
        self
    }

    pub(crate) fn database(&self) -> &orbit_platform::Database {
        self.identity.database()
    }
}
