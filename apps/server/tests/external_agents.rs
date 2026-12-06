//! External agents (phase 1): an outside client runs an agent profile through MCP, as its bot
//! user. Its card (scopes, channels, projects, DMs) limits every tool family; it pulls its inputs
//! with `wait_for_messages` (at least once, acknowledged per agent), answers with `send_message`,
//! never joins a channel by a mention, starts no agent or task run, and loses every credential when
//! it is deleted. Owners and admins connect it by OAuth "as agent" or with an agent token. Runs on
//! SQLite, and on Postgres with `ORBIT_TEST_POSTGRES_URL`.

use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{Duration, Instant};

use axum::body::{Body, to_bytes};
use axum::http::{Request, StatusCode, header};
use base64::Engine;
use orbit_platform::{
    AttachmentMutationCoordinator, AuthenticatedUser, Id, LocalBlobStore, ObjectStorage,
    ObjectStorageState, PasswordService, S3Bucket, TestDatabase, TimestampMillis, UploadLimits,
    UploadService, start_fake_s3,
};
use orbit_server::agent::{AgentConfig, AgentState};
use orbit_server::auth_routes::CookieMode;
use orbit_server::chat_routes::{ChatState, chat_router};
use orbit_server::drive::DriveService;
use orbit_server::mcp::{McpState, router as mcp_router};
use orbit_server::oauth::{OAuthState, router as oauth_router};
use orbit_server::repositories::api_tokens::ApiTokenRepository;
use orbit_server::repositories::chat::ChatRepository;
use orbit_server::repositories::identity::{IdentityRepository, SetupRequest};
use orbit_server::repositories::pages::PageRepository;
use orbit_server::repositories::tasks::{CreateTask, TaskRepository};
use orbit_server::task_routes::{TaskState, task_router};
use serde_json::{Value, json};
use sha2::{Digest, Sha256};
use tower::ServiceExt;

const ORIGIN: &str = "https://orbit.test";
const SECRET: &str = "test-agent-secret-0123456789abcdef0123456789";
const CALLBACK: &str = "http://127.0.0.1:6274/callback";
const VERIFIER: &str = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~";

struct Fixture {
    _root: tempfile::TempDir,
    database: TestDatabase,
    identity: Arc<IdentityRepository>,
    tasks: TaskRepository,
    agent: AgentState,
    app: axum::Router,
    workspace_id: Id,
    project_id: Id,
    owner: Member,
    nonce: AtomicU64,
}

#[derive(Clone)]
struct Member {
    id: Id,
    cookie: String,
}

impl Fixture {
    /// Pushes reach local receivers (http, loopback), as with `ORBIT_AGENT_PUSH_ALLOW_LOCAL`.
    async fn new() -> Self {
        Self::build(true).await
    }

    /// Pushes reach https on public addresses only, as in production.
    async fn public_only() -> Self {
        Self::build(false).await
    }

    async fn build(local_push: bool) -> Self {
        let database = TestDatabase::new().await.unwrap();
        let identity = Arc::new(IdentityRepository::new((*database).clone()));
        let now = TimestampMillis::now();
        identity
            .store_setup_token(
                "setup",
                TimestampMillis::from_millis(now.as_millis() + 60_000),
            )
            .await
            .unwrap();
        let setup = identity
            .complete_setup(
                SetupRequest {
                    token: "setup".to_owned(),
                    email: "owner@example.com".to_owned(),
                    display_name: "Owner".to_owned(),
                    password_hash: PasswordService::default()
                        .hash("correct horse battery")
                        .unwrap(),
                    workspace_name: "Orbit".to_owned(),
                    project_name: "General".to_owned(),
                },
                now,
            )
            .await
            .unwrap();
        let root = tempfile::tempdir().unwrap();
        let uploads = UploadService::new(
            (*database).clone(),
            Arc::new(LocalBlobStore::new(root.path().join("attachments"))),
            AttachmentMutationCoordinator::default(),
            UploadLimits::default(),
        );
        let chat = ChatState::new(Arc::clone(&identity), uploads.clone(), CookieMode::secure());
        // Nothing listens on the sidecar's address: external agents do not need it.
        let agent = AgentState::new(
            Some(AgentConfig {
                url: "http://127.0.0.1:9".to_owned(),
                secret: SECRET.to_owned(),
            }),
            chat.clone(),
            Arc::clone(&identity),
            CookieMode::secure(),
            Some([3; 32]),
        )
        .with_local_push(local_push);
        let oauth = OAuthState::new(Arc::clone(&identity), CookieMode::secure(), ORIGIN);
        let tasks = TaskRepository::new((*database).clone());
        let storage = ObjectStorage::default();
        storage.configure(ObjectStorageState {
            bucket: Some(S3Bucket::new(start_fake_s3().await).unwrap()),
            ..Default::default()
        });
        let mcp = mcp_router(
            McpState::new(
                Arc::new(ApiTokenRepository::new((*database).clone())),
                Arc::new(tasks.clone()),
            )
            .with_content(
                Arc::new(PageRepository::new((*database).clone())),
                Arc::new(ChatRepository::new((*database).clone(), uploads)),
            )
            .with_oauth(oauth.clone())
            .with_drive(DriveService::new((*database).clone(), storage))
            .with_file_parser(env!("CARGO_BIN_EXE_orbit"))
            .with_agents(agent.clone()),
            ORIGIN,
        );
        let app = chat_router(chat)
            .merge(task_router(TaskState::new(
                Arc::clone(&identity),
                CookieMode::secure(),
            )))
            .merge(orbit_server::agent::router(agent.clone()))
            .merge(oauth_router(oauth))
            .merge(mcp);
        Self {
            _root: root,
            database,
            identity,
            tasks,
            agent,
            app,
            workspace_id: setup.workspace_id,
            project_id: setup.project_id,
            owner: Member {
                id: setup.user_id,
                cookie: format!("__Host-orbit_session={}", setup.session.token),
            },
            nonce: AtomicU64::new(0),
        }
    }

    async fn add_person(&self, name: &str, role: &str) -> Member {
        let id = Id::new_v7();
        let now = TimestampMillis::now().as_millis();
        let email = format!("{name}@example.com");
        sqlx::query(
            "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) \
             VALUES ($1, $2, $2, $3, 'unused', $4, $4)",
        )
        .bind(id.to_string())
        .bind(&email)
        .bind(name)
        .bind(now)
        .execute(self.database.pool())
        .await
        .unwrap();
        sqlx::query(
            "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, updated_at) \
             VALUES ($1, $2, $3, $4, 0, $5, $5)",
        )
        .bind(Id::new_v7().to_string())
        .bind(self.workspace_id.to_string())
        .bind(id.to_string())
        .bind(role)
        .bind(now)
        .execute(self.database.pool())
        .await
        .unwrap();
        let session = self
            .identity
            .create_session(
                &AuthenticatedUser {
                    id,
                    email,
                    display_name: name.to_owned(),
                },
                TimestampMillis::now(),
            )
            .await
            .unwrap();
        Member {
            id,
            cookie: format!("__Host-orbit_session={}", session.token),
        }
    }

    async fn send_request(&self, request: Request<Body>) -> (StatusCode, Value) {
        let response = self.app.clone().oneshot(request).await.unwrap();
        let status = response.status();
        let bytes = to_bytes(response.into_body(), usize::MAX).await.unwrap();
        (
            status,
            serde_json::from_slice(&bytes).unwrap_or(Value::Null),
        )
    }

    /// A route as `member` (cookie); `path` starts at `/api/v1`.
    async fn call(
        &self,
        member: &Member,
        method: &str,
        path: &str,
        body: Option<Value>,
    ) -> (StatusCode, Value) {
        let builder = Request::builder()
            .method(method)
            .uri(path)
            .header(header::HOST, "orbit.test")
            .header("cookie", &member.cookie);
        let request = match body {
            Some(value) => builder
                .header(header::CONTENT_TYPE, "application/json")
                .body(Body::from(value.to_string())),
            None => builder.body(Body::empty()),
        }
        .unwrap();
        self.send_request(request).await
    }

    /// A workspace route as `member`.
    async fn api(
        &self,
        member: &Member,
        method: &str,
        path: &str,
        body: Option<Value>,
    ) -> (StatusCode, Value) {
        let uri = format!("/api/v1/workspaces/{}{path}", self.workspace_id);
        self.call(member, method, &uri, body).await
    }

    async fn chat(&self, member: &Member, method: &str, path: &str, body: Option<Value>) -> Value {
        let (status, value) = self
            .api(member, method, &format!("/chat{path}"), body)
            .await;
        assert_eq!(status, StatusCode::OK, "{method} {path}: {value}");
        value
    }

    async fn channel(&self, name: &str, kind: &str) -> String {
        self.chat(
            &self.owner,
            "POST",
            "/conversations",
            Some(json!({ "name": name, "kind": kind, "member_ids": [] })),
        )
        .await["result"]["id"]
            .as_str()
            .unwrap()
            .to_owned()
    }

    async fn send(&self, member: &Member, conversation: &str, body: &str) -> String {
        self.reply(member, conversation, body, None).await
    }

    async fn reply(
        &self,
        member: &Member,
        conversation: &str,
        body: &str,
        thread: Option<&str>,
    ) -> String {
        let nonce = format!("n{}", self.nonce.fetch_add(1, Ordering::Relaxed));
        self.chat(
            member,
            "POST",
            &format!("/conversations/{conversation}/messages"),
            Some(json!({ "body": body, "nonce": nonce, "thread_root_id": thread })),
        )
        .await["result"]["id"]
            .as_str()
            .unwrap()
            .to_owned()
    }

    async fn create_external(&self, body: Value) -> Value {
        let (status, agent) = self
            .api(&self.owner, "POST", "/agents/external", Some(body))
            .await;
        assert_eq!(status, StatusCode::OK, "{agent}");
        agent
    }

    async fn token(&self, agent: &Value) -> String {
        let (status, issued) = self
            .api(
                &self.owner,
                "POST",
                &format!("/agents/{}/tokens", agent["id"].as_str().unwrap()),
                Some(json!({ "expires_in_days": 30 })),
            )
            .await;
        assert_eq!(status, StatusCode::OK, "{issued}");
        issued["token"].as_str().unwrap().to_owned()
    }

    /// One JSON-RPC call to `/mcp` with `token`; (status, body).
    async fn rpc(&self, token: &str, method: &str, params: Value) -> (StatusCode, Value) {
        let request = Request::post("/mcp")
            .header(header::HOST, "orbit.test")
            .header(header::AUTHORIZATION, format!("Bearer {token}"))
            .header(header::CONTENT_TYPE, "application/json")
            .header(header::ACCEPT, "application/json, text/event-stream")
            .header("mcp-protocol-version", "2025-11-25")
            .body(Body::from(
                json!({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}).to_string(),
            ))
            .unwrap();
        self.send_request(request).await
    }

    /// A tool call that must reach the tool; its `result` (or `error`).
    async fn tool(&self, token: &str, name: &str, arguments: Value) -> Value {
        let (status, body) = self
            .rpc(
                token,
                "tools/call",
                json!({"name": name, "arguments": arguments}),
            )
            .await;
        assert_eq!(status, StatusCode::OK, "{name}: {body}");
        if body.get("error").is_some() {
            return json!({"isError": true, "protocol": body["error"]});
        }
        body["result"].clone()
    }

    async fn tool_names(&self, token: &str) -> Vec<String> {
        let (status, body) = self.rpc(token, "tools/list", json!({})).await;
        assert_eq!(status, StatusCode::OK, "{body}");
        body["result"]["tools"]
            .as_array()
            .unwrap()
            .iter()
            .map(|tool| tool["name"].as_str().unwrap().to_owned())
            .collect()
    }

    async fn wait(&self, token: &str, timeout: u64, ack: &[&str]) -> Vec<Value> {
        let result = self
            .tool(
                token,
                "wait_for_messages",
                json!({"timeout_seconds": timeout, "ack": ack}),
            )
            .await;
        result["structuredContent"]["events"]
            .as_array()
            .unwrap_or_else(|| panic!("{result}"))
            .clone()
    }

    async fn project(&self, name: &str, key: &str, private: bool) -> Id {
        self.tasks
            .create_project(
                self.workspace_id,
                self.owner.id,
                name.into(),
                key.into(),
                "#ff0000".into(),
                private,
                "test",
                TimestampMillis::now(),
            )
            .await
            .unwrap()
            .id
    }

    async fn task(&self, project: Id, title: &str) -> Id {
        let status: String = sqlx::query_scalar(
            "SELECT id FROM task_statuses WHERE project_id = $1 ORDER BY position LIMIT 1",
        )
        .bind(project.to_string())
        .fetch_one(self.database.pool())
        .await
        .unwrap();
        self.tasks
            .create_task(
                self.workspace_id,
                self.owner.id,
                CreateTask {
                    project_id: project,
                    status_id: status.parse().unwrap(),
                    title: title.into(),
                    description: String::new(),
                    description_json: None,
                    source_url: None,
                    priority: "none".into(),
                    position: None,
                    assignee_ids: vec![],
                    label_ids: vec![],
                    due_start_at: None,
                    due_at: None,
                    parent_task_id: None,
                    milestone_id: None,
                    cycle_id: None,
                    estimate: None,
                },
                "test",
                TimestampMillis::now(),
            )
            .await
            .unwrap()
            .task
            .id
    }

    async fn count(&self, sql: &str, bind: &str) -> i64 {
        sqlx::query_scalar(sqlx::AssertSqlSafe(sql.to_owned()))
            .bind(bind.to_owned())
            .fetch_one(self.database.pool())
            .await
            .unwrap()
    }
}

fn not_available(result: &Value) -> bool {
    result["isError"] == true
}

#[tokio::test]
async fn owners_and_admins_make_external_agents_and_tokens_are_kept_as_hashes() {
    let fixture = Fixture::new().await;
    let member = fixture.add_person("Mia", "member").await;
    let (status, _) = fixture
        .api(
            &member,
            "POST",
            "/agents/external",
            Some(json!({ "name": "Muse" })),
        )
        .await;
    assert_eq!(status, StatusCode::FORBIDDEN);
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "POST",
            "/agents/external",
            Some(json!({ "name": "Muse", "scopes": ["drive:manage"] })),
        )
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY, "unknown scope");

    let agent = fixture.create_external(json!({ "name": "Muse" })).await;
    assert_eq!(agent["kind"], "external");
    assert_eq!(agent["all_channels"], false);
    assert_eq!(
        agent["external"]["scopes"],
        json!(["tasks:read", "chat:read", "chat:write"])
    );
    let id = agent["id"].as_str().unwrap();
    // The internal form cannot change it (no tools, model or "every channel" for it).
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "PATCH",
            &format!("/agents/{id}"),
            Some(json!({ "all_channels": true })),
        )
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);
    let (status, _) = fixture
        .api(
            &member,
            "POST",
            &format!("/agents/{id}/tokens"),
            Some(json!({ "expires_in_days": 90 })),
        )
        .await;
    assert_eq!(status, StatusCode::FORBIDDEN);
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "POST",
            &format!("/agents/{id}/tokens"),
            Some(json!({ "expires_in_days": 7 })),
        )
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);

    let token = fixture.token(&agent).await;
    assert!(token.starts_with("orb_agent_"));
    let stored: Vec<u8> =
        sqlx::query_scalar("SELECT token_hash FROM agent_tokens WHERE agent_id = $1")
            .bind(id)
            .fetch_one(fixture.database.pool())
            .await
            .unwrap();
    assert_eq!(stored, Sha256::digest(token.as_bytes()).to_vec());
    // The token never shows again: the card lists only its prefix, and only to managers.
    let (_, list) = fixture.api(&fixture.owner, "GET", "/agents", None).await;
    let card = &list["agents"][0]["external"];
    assert_eq!(card["tokens"].as_array().unwrap().len(), 1);
    assert!(!list.to_string().contains(&token));
    let (_, list) = fixture.api(&member, "GET", "/agents", None).await;
    assert!(
        list["agents"][0]["external"]["tokens"]
            .as_array()
            .unwrap()
            .is_empty()
    );

    // The agent acts as its bot user.
    let me = fixture.tool(&token, "get_me", json!({})).await;
    assert_eq!(
        me["structuredContent"]["user"]["id"], agent["user_id"],
        "{me}"
    );
    let token_id = card["tokens"][0]["id"].as_str().unwrap();
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "DELETE",
            &format!("/agents/{id}/tokens/{token_id}"),
            None,
        )
        .await;
    assert_eq!(status, StatusCode::NO_CONTENT);
    let (status, _) = fixture.rpc(&token, "tools/list", json!({})).await;
    assert_eq!(status, StatusCode::UNAUTHORIZED, "a revoked token stops");
}

#[tokio::test]
async fn every_tool_family_keeps_to_the_card() {
    let fixture = Fixture::new().await;
    let on_card = fixture.channel("on-card", "public").await;
    let off_card = fixture.channel("off-card", "public").await;
    let secret_project = fixture.project("Secret", "SEC", true).await;
    let other_project = fixture.project("Other", "OTH", false).await;
    let agent = fixture
        .create_external(json!({
            "name": "Muse",
            "channel_ids": [on_card],
            "project_ids": [fixture.project_id, secret_project],
            "scopes": ["chat:read", "chat:write", "tasks:write", "docs:read", "docs:write"],
            "allow_dms": false,
        }))
        .await;
    let token = fixture.token(&agent).await;
    let bot = agent["user_id"].as_str().unwrap();
    let inside = fixture.send(&fixture.owner, &on_card, "hello inside").await;
    let outside = fixture
        .send(&fixture.owner, &off_card, "hello outside")
        .await;

    // Chat: lists and search filter in SQL; an ID outside answers like an unknown one.
    let conversations = fixture.tool(&token, "list_conversations", json!({})).await;
    let ids: Vec<&str> = conversations["structuredContent"]["items"]
        .as_array()
        .unwrap()
        .iter()
        .map(|item| item["id"].as_str().unwrap())
        .collect();
    assert_eq!(ids, vec![on_card.as_str()], "{conversations}");
    let read = fixture
        .tool(&token, "list_messages", json!({"conversation_id": on_card}))
        .await;
    assert!(read.to_string().contains("hello inside"));
    // A message over the chat message limit (Admin → Limits, 20,000 by default) names the limit; 5,000 fit.
    let long = fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": on_card, "text": "x".repeat(20_001)}),
        )
        .await;
    assert!(
        not_available(&long) && long.to_string().contains("at most 20000 characters"),
        "{long}"
    );
    let fits = fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": on_card, "text": "y".repeat(5000)}),
        )
        .await;
    assert!(!not_available(&fits), "{fits}");
    for (name, args) in [
        ("list_messages", json!({"conversation_id": off_card})),
        ("get_thread", json!({"message_id": outside})),
        (
            "search_messages",
            json!({"query": "hello", "conversation_id": off_card}),
        ),
        (
            "send_message",
            json!({"conversation_id": off_card, "text": "hi"}),
        ),
        (
            "set_status",
            json!({"conversation_id": off_card, "state": "working"}),
        ),
    ] {
        let unknown = fixture
            .tool(&token, name, {
                let mut unknown = args.clone();
                for key in ["conversation_id", "message_id"] {
                    if unknown.get(key).is_some() {
                        unknown[key] = json!(Id::new_v7());
                    }
                }
                unknown
            })
            .await;
        let refused = fixture.tool(&token, name, args).await;
        assert!(not_available(&refused), "{name}: {refused}");
        assert_eq!(refused, unknown, "{name}: no existence leak");
    }
    let found = fixture
        .tool(&token, "search_messages", json!({"query": "hello"}))
        .await;
    assert!(found.to_string().contains(&inside));
    assert!(!found.to_string().contains(&outside), "{found}");
    let thread = fixture
        .tool(&token, "get_thread", json!({"message_id": inside}))
        .await;
    assert!(!not_available(&thread), "{thread}");

    // DMs are off on the card: a DM with the bot is neither read nor answered, and makes no input.
    let dm = fixture
        .chat(
            &fixture.owner,
            "POST",
            "/dms",
            Some(json!({ "user_ids": [bot] })),
        )
        .await["result"]["id"]
        .as_str()
        .unwrap()
        .to_owned();
    fixture.send(&fixture.owner, &dm, "a private word").await;
    assert!(not_available(
        &fixture
            .tool(&token, "list_messages", json!({"conversation_id": dm}))
            .await
    ));
    assert!(not_available(
        &fixture
            .tool(
                &token,
                "send_message",
                json!({"conversation_id": dm, "text": "hi"})
            )
            .await
    ));
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_inputs WHERE agent_user_id = $1",
                bot
            )
            .await,
        0
    );

    // Tasks: the card's projects that the bot sees. A private project needs the bot on its list.
    let task = fixture.task(fixture.project_id, "On the card").await;
    let secret = fixture.task(secret_project, "Secret plan").await;
    let other = fixture.task(other_project, "Other work").await;
    let projects = fixture.tool(&token, "list_projects", json!({})).await;
    let names: Vec<&str> = projects["structuredContent"]["items"]
        .as_array()
        .unwrap()
        .iter()
        .map(|item| item["name"].as_str().unwrap())
        .collect();
    assert_eq!(names, vec!["General"]);
    assert!(!not_available(
        &fixture
            .tool(&token, "get_task", json!({"task_id": task}))
            .await
    ));
    for id in [secret, other] {
        let refused = fixture
            .tool(&token, "get_task", json!({"task_id": id}))
            .await;
        let unknown = fixture
            .tool(&token, "get_task", json!({"task_id": Id::new_v7()}))
            .await;
        assert!(not_available(&refused), "{refused}");
        assert_eq!(refused, unknown);
    }
    let listed = fixture.tool(&token, "list_tasks", json!({})).await;
    assert!(listed.to_string().contains("On the card"));
    assert!(!listed.to_string().contains("Secret plan"));
    assert!(!listed.to_string().contains("Other work"));
    // Never deletes a task or makes a project, whatever its scopes.
    // The exact tools of the widest card: a new shared tool stays off agents until this list names
    // it. They are refused as unknown, not only hidden.
    let mut names = fixture.tool_names(&token).await;
    names.sort_unstable();
    let allowed = [
        "create_comment",
        "create_database_row",
        "create_doc",
        "create_task",
        "get_database",
        "get_doc",
        "get_me",
        "get_message_file",
        "get_task",
        "get_thread",
        "list_comments",
        "list_conversations",
        "list_cycles",
        "list_docs",
        "list_labels",
        "list_members",
        "list_messages",
        "list_milestones",
        "list_projects",
        "list_task_statuses",
        "list_tasks",
        "list_time_entries",
        "log_time",
        "query_database",
        "search_docs",
        "search_messages",
        "send_message",
        "set_status",
        "update_database_row",
        "update_doc",
        "update_task",
        "upload_file",
        "wait_for_messages",
    ];
    assert_eq!(names, allowed);
    for hidden in [
        "delete_task",
        "create_project",
        "drive_trash",
        "bulk_update_tasks",
        "reorder_tasks",
        "restore_task",
        "list_task_trash",
        "list_task_activity",
        "list_task_relations",
        "create_task_relation",
        "create_milestone",
        "create_label",
        "update_comment",
        "delete_comment",
        "delete_project",
        "list_notifications",
        "mark_all_notifications_read",
        "list_views",
        "create_view",
        "list_task_attachments",
        "upload_task_attachment",
        "download_task_attachment",
        "list_doc_comments",
        "create_doc_comment",
        "delete_doc",
        "move_doc",
        "restore_doc",
        "list_doc_trash",
        "list_teamspaces",
        "list_doc_versions",
        "duplicate_doc",
        "set_doc_lock",
        "upload_doc_file",
        "download_doc_file",
    ] {
        let (status, body) = fixture
            .rpc(
                &token,
                "tools/call",
                json!({"name": hidden, "arguments": {}}),
            )
            .await;
        assert_eq!(status, StatusCode::OK, "{hidden}");
        assert_eq!(body["error"]["message"], "Unknown tool", "{hidden}: {body}");
    }
    // A large body is for people's uploads only.
    let (status, _) = fixture
        .rpc(
            &token,
            "tools/call",
            json!({"name": "get_me", "arguments": {"pad": "x".repeat(70_000)}}),
        )
        .await;
    assert_eq!(status, StatusCode::PAYLOAD_TOO_LARGE);
    // Its card takes no manage scope.
    for scope in ["tasks:manage", "docs:manage"] {
        let (status, _) = fixture
            .api(
                &fixture.owner,
                "POST",
                "/agents/external",
                Some(json!({"name": "Managed", "scopes": ["tasks:write", scope]})),
            )
            .await;
        assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY, "{scope}");
    }
    assert!(not_available(
        &fixture
            .tool(
                &token,
                "delete_task",
                json!({"task_id": task, "expected_version": 1})
            )
            .await
    ));

    // Docs: global teamspaces and its projects' teamspaces, never another project's.
    let now = TimestampMillis::now().as_millis();
    let (linked, other_space) = (Id::new_v7(), Id::new_v7());
    for (id, name, project, position) in [
        (linked, "General docs", fixture.project_id, 10_i64),
        (other_space, "Elsewhere", other_project, 11),
    ] {
        sqlx::query(
            "INSERT INTO teamspaces (id, workspace_id, name, position, version, created_by, created_at, updated_at, project_id) \
             VALUES ($1, $2, $3, $4, 0, $5, $6, $6, $7)",
        )
        .bind(id.to_string())
        .bind(fixture.workspace_id.to_string())
        .bind(name)
        .bind(position)
        .bind(fixture.owner.id.to_string())
        .bind(now)
        .bind(project.to_string())
        .execute(fixture.database.pool())
        .await
        .unwrap();
    }
    let created = fixture
        .tool(
            &token,
            "create_doc",
            json!({"title": "Plan", "teamspace_id": linked}),
        )
        .await;
    assert!(!not_available(&created), "{created}");
    for refused in [
        json!({"title": "X", "teamspace_id": other_space}),
        json!({"title": "X", "private": true}),
    ] {
        let result = fixture.tool(&token, "create_doc", refused.clone()).await;
        assert!(not_available(&result), "{refused}: {result}");
    }
    let elsewhere_doc = {
        // The owner's doc in the other project's teamspace, made through the page repository.
        let pages = PageRepository::new((*fixture.database).clone());
        pages
            .create_page_with_content(
                fixture.workspace_id,
                fixture.owner.id,
                orbit_server::repositories::pages::CreatePage {
                    kind: orbit_server::repositories::pages::PageKind::Page,
                    parent_id: None,
                    space: orbit_server::repositories::pages::SpaceRequest {
                        teamspace_id: Some(other_space),
                        private: None,
                    },
                    title: "Elsewhere doc".into(),
                    icon: None,
                    position: None,
                },
                &[],
                "test",
                TimestampMillis::now(),
            )
            .await
            .unwrap()
            .id
    };
    let refused = fixture
        .tool(&token, "get_doc", json!({"page_id": elsewhere_doc}))
        .await;
    assert!(not_available(&refused), "{refused}");
    let docs = fixture.tool(&token, "list_docs", json!({})).await;
    assert!(docs.to_string().contains("Plan"));
    assert!(!docs.to_string().contains("Elsewhere doc"), "{docs}");

    // Every write of the agent is in the audit log.
    assert!(
        fixture
            .count(
                "SELECT COUNT(*) FROM audit_events WHERE action = 'external_agent.write' AND actor_id = $1",
                bot,
            )
            .await
            >= 1
    );
}

#[tokio::test]
async fn a_doc_on_the_card_shows_no_titles_or_drive_names_from_outside_it() {
    let fixture = Fixture::new().await;
    let other_project = fixture.project("Other", "OTH", false).await;
    let agent = fixture
        .create_external(json!({
            "name": "Muse",
            "project_ids": [fixture.project_id],
            "scopes": ["docs:read", "docs:write"],
        }))
        .await;
    let token = fixture.token(&agent).await;
    let bot: Id = agent["user_id"].as_str().unwrap().parse().unwrap();
    let now = TimestampMillis::now().as_millis();
    let (linked, other_space) = (Id::new_v7(), Id::new_v7());
    for (id, name, project, position) in [
        (linked, "General docs", fixture.project_id, 10_i64),
        (other_space, "Elsewhere", other_project, 11),
    ] {
        sqlx::query(
            "INSERT INTO teamspaces (id, workspace_id, name, position, version, created_by, created_at, updated_at, project_id) \
             VALUES ($1, $2, $3, $4, 0, $5, $6, $6, $7)",
        )
        .bind(id.to_string())
        .bind(fixture.workspace_id.to_string())
        .bind(name)
        .bind(position)
        .bind(fixture.owner.id.to_string())
        .bind(now)
        .bind(project.to_string())
        .execute(fixture.database.pool())
        .await
        .unwrap();
    }
    // A Drive file of the workspace, which the bot user (a member) can see.
    let (folder, file, blob) = (Id::new_v7(), Id::new_v7(), Id::new_v7());
    sqlx::query(
        "INSERT INTO drive_blobs (id, workspace_id, r2_key, size, mime, status, created_at, updated_at) \
         VALUES ($1, $2, 'drive/salaries', 1, 'text/plain', 'ready', $3, $3)",
    )
    .bind(blob.to_string())
    .bind(fixture.workspace_id.to_string())
    .bind(now)
    .execute(fixture.database.pool())
    .await
    .unwrap();
    for (id, parent, kind, name, blob) in [
        (folder, None, "folder", "HR", None),
        (file, Some(folder), "file", "salaries-2026.xlsx", Some(blob)),
    ] {
        sqlx::query(
            "INSERT INTO drive_nodes (id, workspace_id, parent_id, kind, name, name_lower, blob_id, created_at, \
             updated_at) VALUES ($1, $2, $3, $4, $5, $5, $6, $7, $7)",
        )
        .bind(id.to_string())
        .bind(fixture.workspace_id.to_string())
        .bind(parent.map(|id: Id| id.to_string()))
        .bind(kind)
        .bind(name)
        .bind(blob.map(|id: Id| id.to_string()))
        .bind(now)
        .execute(fixture.database.pool())
        .await
        .unwrap();
    }
    let pages = PageRepository::new((*fixture.database).clone());
    let doc = |space: Id, title: &str, content: Vec<Value>| {
        let pages = &pages;
        let title = title.to_owned();
        async move {
            pages
                .create_page_with_content(
                    fixture.workspace_id,
                    fixture.owner.id,
                    orbit_server::repositories::pages::CreatePage {
                        kind: orbit_server::repositories::pages::PageKind::Page,
                        parent_id: None,
                        space: orbit_server::repositories::pages::SpaceRequest {
                            teamspace_id: Some(space),
                            private: None,
                        },
                        title,
                        icon: None,
                        position: None,
                    },
                    &content,
                    "test",
                    TimestampMillis::now(),
                )
                .await
                .unwrap()
                .id
        }
    };
    let sibling = doc(linked, "Roadmap on the card", Vec::new()).await;
    let secret = doc(other_space, "Layoff plan", Vec::new()).await;
    let link = |id: Id, block: &str| json!({"id": block, "type": "page", "props": {"pageId": id.to_string()}, "content": [], "children": []});
    let shared = doc(
        linked,
        "Shared notes",
        vec![
            link(sibling, "b1"),
            link(secret, "b2"),
            orbit_server::repositories::drive_refs::drive_file_block(fixture.workspace_id, file),
        ],
    )
    .await;

    // The bot user alone would see both titles and the file's name.
    let visible = pages
        .pages(fixture.workspace_id, bot)
        .await
        .unwrap()
        .items
        .into_iter()
        .map(|page| page.title)
        .collect::<Vec<_>>();
    assert!(visible.contains(&"Layoff plan".to_owned()), "{visible:?}");
    let mut conn = fixture.database.pool().acquire().await.unwrap();
    let blocks = pages
        .get_page(fixture.workspace_id, shared, bot)
        .await
        .unwrap()
        .content;
    let refs = orbit_server::repositories::drive_refs::drive_refs(&blocks);
    let states = orbit_server::repositories::drive_refs::resolve_all(&mut conn, bot, &refs)
        .await
        .unwrap();
    assert!(
        states.values().all(|state| matches!(
            state,
            orbit_server::repositories::drive_refs::DriveRefState::Available(_)
        )),
        "{states:?}"
    );
    drop(conn);

    // Through the card: the title on the card, not the one outside, no Drive name.
    let read = fixture
        .tool(&token, "get_doc", json!({"page_id": shared}))
        .await;
    let markdown = read["structuredContent"]["markdown"].as_str().unwrap();
    assert!(markdown.contains("Roadmap on the card"), "{markdown}");
    assert!(markdown.contains(&secret.to_string()), "{markdown}");
    assert!(!markdown.contains("Layoff plan"), "{markdown}");
    assert!(!markdown.contains("salaries"), "{markdown}");
    assert!(!markdown.contains("HR"), "{markdown}");

    // Writing back what it read keeps the link and the file block as they are.
    let version = read["structuredContent"]["version"].clone();
    let updated = fixture
        .tool(
            &token,
            "update_doc",
            json!({"page_id": shared, "expected_version": version, "markdown": format!("{markdown}\n\nOne more line.")}),
        )
        .await;
    assert!(!not_available(&updated), "{updated}");
    let after = pages
        .get_page(fixture.workspace_id, shared, fixture.owner.id)
        .await
        .unwrap()
        .content;
    assert_eq!(
        orbit_server::repositories::drive_refs::drive_refs(&after).len(),
        1,
        "{after:?}"
    );
    assert!(
        after
            .iter()
            .any(|block| block["props"]["pageId"] == secret.to_string())
    );
}

#[tokio::test]
async fn docs_and_drive_keep_to_the_card_and_say_which_permission_is_missing() {
    let fixture = Fixture::new().await;
    let on_card = fixture.channel("on-card", "public").await;
    let off_card = fixture.channel("off-card", "public").await;
    let other_project = fixture.project("Other", "OTH", false).await;
    let agent = fixture
        .create_external(json!({
            "name": "Muse",
            "channel_ids": [on_card],
            "project_ids": [fixture.project_id],
            "scopes": ["docs:read", "drive:read", "drive:write"],
            "allow_dms": false,
        }))
        .await;
    assert_eq!(
        agent["external"]["scopes"],
        json!(["tasks:read", "docs:read", "drive:read", "drive:write"])
    );
    let token = fixture.token(&agent).await;
    let bot = agent["user_id"].as_str().unwrap();
    // A second agent with the default card: chat only.
    let plain = fixture.create_external(json!({ "name": "Plain" })).await;
    let plain_token = fixture.token(&plain).await;

    // Docs: the global teamspace (not linked to a project), its project's teamspace; not another
    // project's teamspace, not a private doc.
    let now = TimestampMillis::now().as_millis();
    let global: String = sqlx::query_scalar(
        "SELECT id FROM teamspaces WHERE workspace_id = $1 ORDER BY position, id LIMIT 1",
    )
    .bind(fixture.workspace_id.to_string())
    .fetch_one(fixture.database.pool())
    .await
    .unwrap();
    let global: Id = global.parse().unwrap();
    let (linked, other_space) = (Id::new_v7(), Id::new_v7());
    for (id, name, project, position) in [
        (linked, "Project docs", fixture.project_id, 10_i64),
        (other_space, "Elsewhere", other_project, 11),
    ] {
        sqlx::query(
            "INSERT INTO teamspaces (id, workspace_id, name, position, version, created_by, created_at, updated_at, project_id) \
             VALUES ($1, $2, $3, $4, 0, $5, $6, $6, $7)",
        )
        .bind(id.to_string())
        .bind(fixture.workspace_id.to_string())
        .bind(name)
        .bind(position)
        .bind(fixture.owner.id.to_string())
        .bind(now)
        .bind(project.to_string())
        .execute(fixture.database.pool())
        .await
        .unwrap();
    }
    let pages = PageRepository::new((*fixture.database).clone());
    let doc = |space: Option<Id>, title: &str| {
        let pages = &pages;
        let title = title.to_owned();
        async move {
            pages
                .create_page_with_content(
                    fixture.workspace_id,
                    fixture.owner.id,
                    orbit_server::repositories::pages::CreatePage {
                        kind: orbit_server::repositories::pages::PageKind::Page,
                        parent_id: None,
                        space: orbit_server::repositories::pages::SpaceRequest {
                            teamspace_id: space,
                            private: space.is_none().then_some(true),
                        },
                        title,
                        icon: None,
                        position: None,
                    },
                    &[],
                    "test",
                    TimestampMillis::now(),
                )
                .await
                .unwrap()
                .id
        }
    };
    let handbook = doc(Some(global), "Handbook plan").await;
    doc(Some(linked), "Roadmap plan").await;
    let layoff = doc(Some(other_space), "Layoff plan").await;
    let diary = doc(None, "Diary plan").await;

    let listed = fixture.tool(&token, "list_docs", json!({})).await;
    let text = listed.to_string();
    assert!(
        text.contains("Handbook plan") && text.contains("Roadmap plan"),
        "{listed}"
    );
    assert!(
        !text.contains("Layoff plan") && !text.contains("Diary plan"),
        "{listed}"
    );
    let found = fixture
        .tool(&token, "search_docs", json!({"query": "plan"}))
        .await;
    let text = found.to_string();
    assert!(
        text.contains("Handbook plan") && text.contains("Roadmap plan"),
        "{found}"
    );
    assert!(
        !text.contains("Layoff plan") && !text.contains("Diary plan"),
        "{found}"
    );
    assert!(!not_available(
        &fixture
            .tool(&token, "get_doc", json!({"page_id": handbook}))
            .await
    ));
    let unknown = fixture
        .tool(&token, "get_doc", json!({"page_id": Id::new_v7()}))
        .await;
    for id in [layoff, diary] {
        let refused = fixture
            .tool(&token, "get_doc", json!({"page_id": id}))
            .await;
        assert!(not_available(&refused), "{refused}");
        assert_eq!(refused, unknown, "no existence leak");
    }

    // Drive: the workspace's files; the chat files of its card's conversations only.
    let uploaded = fixture
        .tool(
            &token,
            "drive_upload_text",
            json!({"name": "notes.txt", "text": "hello from the drive"}),
        )
        .await;
    assert!(!not_available(&uploaded), "{uploaded}");
    let file: String = sqlx::query_scalar("SELECT id FROM drive_nodes WHERE name = 'notes.txt'")
        .fetch_one(fixture.database.pool())
        .await
        .unwrap();
    let dm = fixture
        .chat(
            &fixture.owner,
            "POST",
            "/dms",
            Some(json!({ "user_ids": [bot] })),
        )
        .await["result"]["id"]
        .as_str()
        .unwrap()
        .to_owned();
    let mut chat_folders = Vec::new();
    for (name, conversation) in [
        ("Files of on-card", &on_card),
        ("Files of off-card", &off_card),
        ("Files of the DM", &dm),
    ] {
        let id = Id::new_v7();
        sqlx::query(
            "INSERT INTO drive_nodes (id, workspace_id, parent_id, kind, name, name_lower, created_at, updated_at, \
             chat_conversation_id, chat_root) VALUES ($1, $2, NULL, 'folder', $3, $4, $5, $5, $6, 1)",
        )
        .bind(id.to_string())
        .bind(fixture.workspace_id.to_string())
        .bind(name)
        .bind(name.to_lowercase())
        .bind(now)
        .bind(conversation.as_str())
        .execute(fixture.database.pool())
        .await
        .unwrap();
        chat_folders.push(id);
    }
    let listed = fixture.tool(&token, "drive_list", json!({})).await;
    let text = listed.to_string();
    assert!(
        text.contains("notes.txt") && text.contains("Files of on-card"),
        "{listed}"
    );
    assert!(
        !text.contains("Files of off-card") && !text.contains("Files of the DM"),
        "{listed}"
    );
    let read = fixture
        .tool(&token, "drive_read", json!({"node_id": file}))
        .await;
    assert!(read.to_string().contains("hello from the drive"), "{read}");
    let found = fixture
        .tool(&token, "drive_search", json!({"query": "files of"}))
        .await;
    let text = found.to_string();
    assert!(text.contains("Files of on-card"), "{found}");
    assert!(
        !text.contains("Files of off-card") && !text.contains("Files of the DM"),
        "{found}"
    );
    let unknown = fixture
        .tool(&token, "drive_info", json!({"node_id": Id::new_v7()}))
        .await;
    for id in &chat_folders[1..] {
        let refused = fixture
            .tool(&token, "drive_info", json!({"node_id": id}))
            .await;
        assert!(not_available(&refused), "{refused}");
        assert_eq!(refused, unknown, "no existence leak");
    }
    // It never moves a Drive item to the trash.
    let (_, body) = fixture
        .rpc(
            &token,
            "tools/call",
            json!({"name": "drive_trash", "arguments": {"node_ids": [file]}}),
        )
        .await;
    assert_eq!(body["error"]["message"], "Unknown tool", "{body}");
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM audit_events WHERE action = 'external_agent.write' AND actor_id = $1",
                bot,
            )
            .await,
        1
    );

    // Without the permission on its card, the tool says which one is missing (not an empty list).
    for (name, scope) in [
        ("list_docs", "docs:read"),
        ("search_docs", "docs:read"),
        ("drive_list", "drive:read"),
        ("drive_create_folder", "drive:write"),
    ] {
        let refused = fixture.tool(&plain_token, name, json!({})).await;
        assert!(not_available(&refused), "{name}: {refused}");
        assert!(refused.to_string().contains(scope), "{name}: {refused}");
    }
    let names = fixture.tool_names(&plain_token).await;
    assert!(
        !names
            .iter()
            .any(|name| name.starts_with("drive_") || name.ends_with("_docs")),
        "{names:?}"
    );
}

#[tokio::test]
async fn wait_for_messages_delivers_at_least_once_and_acks_only_its_own() {
    let fixture = Fixture::new().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let other = fixture
        .create_external(json!({ "name": "Echo", "channel_ids": [channel] }))
        .await;
    let (token, other_token) = (fixture.token(&muse).await, fixture.token(&other).await);
    let muse_id = muse["user_id"].as_str().unwrap();

    // Timeout without input: an empty list after about the timeout.
    let started = Instant::now();
    assert!(fixture.wait(&token, 1, &[]).await.is_empty());
    assert!(started.elapsed() >= Duration::from_millis(900));

    let message = fixture
        .send(
            &fixture.owner,
            &channel,
            &format!("<@{muse_id}> summarize this"),
        )
        .await;
    let events = fixture.wait(&token, 0, &[]).await;
    assert_eq!(events.len(), 1, "{events:?}");
    let event = &events[0];
    assert_eq!(event["type"], "app_mention");
    assert_eq!(event["conversation_id"], channel);
    // A mention in a channel is answered in a new thread under it.
    assert_eq!(event["thread_ts"], message);
    assert_eq!(event["author_id"], fixture.owner.id.to_string());
    assert!(event["text"].as_str().unwrap().contains("summarize this"));
    let event_id = event["event_id"].as_str().unwrap().to_owned();

    // Not acknowledged: it comes back. Another agent cannot acknowledge it.
    assert!(fixture.wait(&other_token, 0, &[&event_id]).await.is_empty());
    let again = fixture.wait(&token, 0, &[]).await;
    assert_eq!(again.len(), 1);
    assert_eq!(again[0]["event_id"], event_id.as_str());
    assert_eq!(again[0]["delivery_attempts"], 1);

    // The answer goes in the thread as the bot user; then the ack ends it.
    let sent = fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": channel, "text": "Here is the summary.", "thread_ts": message}),
        )
        .await;
    assert_eq!(sent["structuredContent"]["thread_ts"], message, "{sent}");
    let author: String = sqlx::query_scalar("SELECT author_id FROM chat_messages WHERE id = $1")
        .bind(sent["structuredContent"]["message_id"].as_str().unwrap())
        .fetch_one(fixture.database.pool())
        .await
        .unwrap();
    assert_eq!(author, muse_id);
    assert!(fixture.wait(&token, 0, &[&event_id]).await.is_empty());

    // A waiting call wakes up on a new input, well before its timeout.
    let waiting = {
        let fixture = &fixture;
        let token = token.clone();
        async move {
            let started = Instant::now();
            let events = fixture.wait(&token, 20, &[]).await;
            (events, started.elapsed())
        }
    };
    let post = async {
        tokio::time::sleep(Duration::from_millis(600)).await;
        fixture
            .send(&fixture.owner, &channel, &format!("<@{muse_id}> again"))
            .await
    };
    let ((events, elapsed), _) = tokio::join!(waiting, post);
    assert_eq!(events.len(), 1);
    assert!(elapsed < Duration::from_secs(5), "{elapsed:?}");

    // One open wait per credential: a second call ends the first one, empty.
    let first = async {
        fixture
            .wait(&token, 20, &[events[0]["event_id"].as_str().unwrap()])
            .await
    };
    let second = async {
        tokio::time::sleep(Duration::from_millis(700)).await;
        let started = Instant::now();
        let events = fixture.wait(&token, 1, &[]).await;
        (events, started.elapsed())
    };
    let started = Instant::now();
    let (first, _) = tokio::join!(first, second);
    assert!(first.is_empty());
    assert!(started.elapsed() < Duration::from_secs(5));
}

#[tokio::test]
async fn mentions_outside_the_card_get_a_refusal_and_the_agent_never_joins() {
    let fixture = Fixture::new().await;
    let listed = fixture.channel("listed", "public").await;
    let public = fixture.channel("lobby", "public").await;
    let private = fixture.channel("board", "private").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [listed] }))
        .await;
    let token = fixture.token(&muse).await;
    let bot = muse["user_id"].as_str().unwrap();
    for channel in [&public, &private] {
        fixture
            .send(&fixture.owner, channel, &format!("<@{bot}> look here"))
            .await;
        assert_eq!(
            fixture
                .count(
                    &format!(
                        "SELECT COUNT(*) FROM chat_members WHERE conversation_id = '{channel}' AND user_id = $1"
                    ),
                    bot,
                )
                .await,
            0,
            "never joins by a mention"
        );
    }
    // Nothing reaches the agent; after the sidecar's grace time, the agent's own poll answers in
    // the author's DM.
    sqlx::query("UPDATE agent_inputs SET created_at = created_at - 10000 WHERE agent_user_id = $1")
        .bind(bot)
        .execute(fixture.database.pool())
        .await
        .unwrap();
    assert!(fixture.wait(&token, 0, &[]).await.is_empty());
    let refusals: Vec<String> = sqlx::query_scalar(
        "SELECT m.body FROM chat_messages m JOIN chat_conversations c ON c.id = m.conversation_id \
         WHERE c.kind = 'dm' AND m.author_id = $1",
    )
    .bind(bot)
    .fetch_all(fixture.database.pool())
    .await
    .unwrap();
    assert_eq!(refusals.len(), 2, "{refusals:?}");
    assert!(refusals[0].contains("#listed"));
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_inputs WHERE agent_user_id = $1 AND acked_at IS NULL",
                bot,
            )
            .await,
        0
    );

    // A guest's mention, even in a listed channel, never reaches it.
    let guest = fixture.add_person("Gus", "guest").await;
    sqlx::query(
        "INSERT INTO chat_members (conversation_id, user_id, workspace_id, notify, joined_at, read_count) \
         VALUES ($1, $2, $3, 'all', 0, 0)",
    )
    .bind(&listed)
    .bind(guest.id.to_string())
    .bind(fixture.workspace_id.to_string())
    .execute(fixture.database.pool())
    .await
    .unwrap();
    fixture
        .send(&guest, &listed, &format!("<@{bot}> do my work"))
        .await;
    assert!(fixture.wait(&token, 0, &[]).await.is_empty());
}

#[tokio::test]
async fn the_agents_messages_and_task_writes_start_nothing() {
    let fixture = Fixture::new().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({
            "name": "Muse",
            "channel_ids": [channel],
            "project_ids": [fixture.project_id],
            "scopes": ["chat:write", "tasks:write"],
        }))
        .await;
    let echo = fixture
        .create_external(json!({ "name": "Echo", "channel_ids": [channel], "project_ids": [fixture.project_id] }))
        .await;
    let token = fixture.token(&muse).await;
    let echo_id = echo["user_id"].as_str().unwrap();
    let muse_id = muse["user_id"].as_str().unwrap();
    let sent = fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": channel, "text": format!("<@{echo_id}> and <@{muse_id}> ping")}),
        )
        .await;
    assert!(!not_available(&sent), "{sent}");
    assert!(not_available(
        &fixture
            .tool(
                &token,
                "send_message",
                json!({"conversation_id": channel, "text": "<!channel> all"})
            )
            .await
    ));
    let task = fixture.task(fixture.project_id, "Shared").await;
    let view = fixture
        .tool(&token, "get_task", json!({"task_id": task}))
        .await;
    let updated = fixture
        .tool(
            &token,
            "update_task",
            json!({"task_id": task, "expected_version": view["structuredContent"]["version"], "assignee_ids": [echo_id]}),
        )
        .await;
    assert!(!not_available(&updated), "{updated}");
    fixture
        .tool(
            &token,
            "create_comment",
            json!({"task_id": task, "body": format!("<@{echo_id}> over to you")}),
        )
        .await;
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_inputs WHERE workspace_id = $1",
                &fixture.workspace_id.to_string()
            )
            .await,
        0
    );
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_task_runs WHERE workspace_id = $1",
                &fixture.workspace_id.to_string()
            )
            .await,
        0
    );
}

#[tokio::test]
async fn deleting_the_agent_revokes_its_tokens_grants_and_inputs() {
    let fixture = Fixture::new().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let token = fixture.token(&muse).await;
    let bot = muse["user_id"].as_str().unwrap();
    let id = muse["id"].as_str().unwrap();
    fixture
        .send(&fixture.owner, &channel, &format!("<@{bot}> pending work"))
        .await;
    let (status, _) = fixture
        .api(&fixture.owner, "DELETE", &format!("/agents/{id}"), None)
        .await;
    assert_eq!(status, StatusCode::NO_CONTENT);
    let (status, _) = fixture.rpc(&token, "tools/list", json!({})).await;
    assert_eq!(status, StatusCode::UNAUTHORIZED);
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_tokens WHERE agent_id = $1 AND revoked_at IS NULL",
                id
            )
            .await,
        0
    );
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_inputs WHERE agent_user_id = $1 AND acked_at IS NULL",
                bot,
            )
            .await,
        0
    );
}

/// The authorization code of a consent request, approved with `body` by `member`.
async fn consent_code(
    fixture: &Fixture,
    member: &Member,
    client: &str,
    body: Value,
) -> (StatusCode, Value) {
    let challenge =
        base64::engine::general_purpose::URL_SAFE_NO_PAD.encode(Sha256::digest(VERIFIER));
    let query = url::form_urlencoded::Serializer::new(String::new())
        .extend_pairs([
            ("client_id", client),
            ("response_type", "code"),
            ("redirect_uri", CALLBACK),
            ("code_challenge", challenge.as_str()),
            ("code_challenge_method", "S256"),
            ("state", "s"),
            ("resource", "https://orbit.test/mcp"),
        ])
        .finish();
    let response = fixture
        .app
        .clone()
        .oneshot(
            Request::get(format!("/oauth/authorize?{query}"))
                .body(Body::empty())
                .unwrap(),
        )
        .await
        .unwrap();
    let location = url::Url::parse(response.headers()[header::LOCATION].to_str().unwrap()).unwrap();
    let request = location
        .query_pairs()
        .find(|(key, _)| key == "request")
        .unwrap()
        .1
        .to_string();
    let (status, consent) = fixture
        .call(
            member,
            "GET",
            &format!("/api/v1/oauth/consent/{request}"),
            None,
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{consent}");
    let mut body = body;
    body["csrf_token"] = consent["csrf_token"].clone();
    body["approved"] = json!(true);
    let (status, approved) = fixture
        .call(
            member,
            "POST",
            &format!("/api/v1/oauth/consent/{request}"),
            Some(body),
        )
        .await;
    (status, json!({"consent": consent, "approved": approved}))
}

#[tokio::test]
async fn owners_connect_a_client_as_the_agent_and_members_cannot() {
    let fixture = Fixture::new().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let agent_id = muse["id"].as_str().unwrap();
    let (status, registered) = fixture
        .send_request(
            Request::post("/oauth/register")
                .header(header::CONTENT_TYPE, "application/json")
                .body(Body::from(json!({"client_name": "Claude Code", "redirect_uris": [CALLBACK], "token_endpoint_auth_method": "none"}).to_string()))
                .unwrap(),
        )
        .await;
    assert_eq!(status, StatusCode::CREATED, "{registered}");
    let client = registered["client_id"].as_str().unwrap();

    // A member sees no agent to connect as, and cannot approve one.
    let member = fixture.add_person("Mia", "member").await;
    let (status, result) =
        consent_code(&fixture, &member, client, json!({"agent_id": agent_id})).await;
    assert_eq!(result["consent"]["agents"], json!([]));
    assert_eq!(status, StatusCode::BAD_REQUEST, "{result}");

    let (status, result) = consent_code(
        &fixture,
        &fixture.owner,
        client,
        json!({"agent_id": agent_id}),
    )
    .await;
    assert_eq!(status, StatusCode::OK, "{result}");
    assert_eq!(result["consent"]["agents"][0]["name"], "Muse");
    assert_eq!(result["consent"]["agents"][0]["channels"], json!(["ops"]));
    let callback = url::Url::parse(result["approved"]["redirect_uri"].as_str().unwrap()).unwrap();
    let code = callback
        .query_pairs()
        .find(|(key, _)| key == "code")
        .unwrap()
        .1
        .to_string();
    let form = url::form_urlencoded::Serializer::new(String::new())
        .extend_pairs([
            ("grant_type", "authorization_code"),
            ("client_id", client),
            ("code", code.as_str()),
            ("redirect_uri", CALLBACK),
            ("code_verifier", VERIFIER),
            ("resource", "https://orbit.test/mcp"),
        ])
        .finish();
    let (status, issued) = fixture
        .send_request(
            Request::post("/oauth/token")
                .header(header::CONTENT_TYPE, "application/x-www-form-urlencoded")
                .body(Body::from(form))
                .unwrap(),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{issued}");
    let access = issued["access_token"].as_str().unwrap();
    let me = fixture.tool(access, "get_me", json!({})).await;
    assert_eq!(me["structuredContent"]["user"]["id"], muse["user_id"]);
    let grant: (String, Option<String>) =
        sqlx::query_as("SELECT user_id, approved_by FROM oauth_grants WHERE agent_profile_id = $1")
            .bind(agent_id)
            .fetch_one(fixture.database.pool())
            .await
            .unwrap();
    assert_eq!(grant.0, muse["user_id"].as_str().unwrap());
    assert_eq!(grant.1, Some(fixture.owner.id.to_string()));

    // The card is the limit, read on each request: without chat:write, no send_message.
    assert!(
        fixture
            .tool_names(access)
            .await
            .iter()
            .any(|name| name == "send_message")
    );
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "PATCH",
            &format!("/agents/{agent_id}/external"),
            Some(json!({ "scopes": ["chat:read"] })),
        )
        .await;
    assert_eq!(status, StatusCode::OK);
    assert!(
        !fixture
            .tool_names(access)
            .await
            .iter()
            .any(|name| name == "send_message")
    );

    // Deleting the agent ends the connection.
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "DELETE",
            &format!("/agents/{agent_id}"),
            None,
        )
        .await;
    assert_eq!(status, StatusCode::NO_CONTENT);
    let (status, _) = fixture.rpc(access, "tools/list", json!({})).await;
    assert_eq!(status, StatusCode::UNAUTHORIZED);
    let revoked: Option<i64> =
        sqlx::query_scalar("SELECT revoked_at FROM oauth_grants WHERE agent_profile_id = $1")
            .bind(agent_id)
            .fetch_one(fixture.database.pool())
            .await
            .unwrap();
    assert!(revoked.is_some());
}

// ---------------------------------------------------------------------------------------------
// Push (phase 2)

/// A local receiver of pushes that checks the signature as an integration must: `v0=` and the
/// hex HMAC-SHA256 of `v0:{ts}:{body}`, a timestamp within 5 minutes. `/events` answers `status`;
/// `/redirect` answers 302 to `/events`.
struct Receiver {
    url: String,
    status: Arc<std::sync::atomic::AtomicU16>,
    hits: Arc<std::sync::Mutex<Vec<(axum::http::HeaderMap, String)>>>,
}

impl Receiver {
    async fn start() -> Self {
        use axum::response::IntoResponse;
        let status = Arc::new(std::sync::atomic::AtomicU16::new(200));
        let hits = Arc::new(std::sync::Mutex::new(Vec::new()));
        let (answer, log) = (Arc::clone(&status), Arc::clone(&hits));
        let app = axum::Router::new()
            .route(
                "/events",
                axum::routing::post(move |headers: axum::http::HeaderMap, body: String| {
                    let (answer, log) = (Arc::clone(&answer), Arc::clone(&log));
                    async move {
                        log.lock().unwrap().push((headers, body));
                        StatusCode::from_u16(answer.load(Ordering::SeqCst)).unwrap()
                    }
                }),
            )
            .route(
                "/redirect",
                axum::routing::post(|| async {
                    (StatusCode::FOUND, [(header::LOCATION, "/events")]).into_response()
                }),
            );
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let port = listener.local_addr().unwrap().port();
        tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
        Self {
            url: format!("http://127.0.0.1:{port}"),
            status,
            hits,
        }
    }

    fn count(&self) -> usize {
        self.hits.lock().unwrap().len()
    }

    /// The body of push `index`, after its signature was checked with `secret`.
    fn verified(&self, index: usize, secret: &str) -> Value {
        use hmac::{Hmac, Mac};
        let (headers, body) = self.hits.lock().unwrap()[index].clone();
        let header = |name: &str| headers.get(name).unwrap().to_str().unwrap().to_owned();
        let timestamp = header("x-orbit-request-timestamp");
        let age = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap()
            .as_secs()
            .abs_diff(timestamp.parse().unwrap());
        assert!(age < 300, "the timestamp is fresh");
        let mut mac = Hmac::<Sha256>::new_from_slice(secret.as_bytes()).unwrap();
        mac.update(format!("v0:{timestamp}:{body}").as_bytes());
        let expected: String = mac
            .finalize()
            .into_bytes()
            .iter()
            .map(|byte| format!("{byte:02x}"))
            .collect();
        assert_eq!(header("x-orbit-signature"), format!("v0={expected}"));
        assert_eq!(header("x-slack-signature"), format!("v0={expected}"));
        assert_eq!(header("x-slack-request-timestamp"), timestamp);
        serde_json::from_str(&body).unwrap()
    }

    /// The body of push `index`, after its LogicPair signature was checked with `secret`: hex
    /// HMAC-SHA256 of `JSON.stringify([ts, "POST", path, idempotencyKey])` and the body, a
    /// timestamp in milliseconds within 5 minutes.
    fn verified_logicpair(&self, index: usize, secret: &str, path: &str) -> Value {
        use hmac::{Hmac, Mac};
        let (headers, body) = self.hits.lock().unwrap()[index].clone();
        let header = |name: &str| headers.get(name).unwrap().to_str().unwrap().to_owned();
        let timestamp = header("x-lp-timestamp");
        let key = header("idempotency-key");
        let age = TimestampMillis::now()
            .as_millis()
            .abs_diff(timestamp.parse().unwrap());
        assert!(age < 300_000, "the timestamp is fresh");
        let mut mac = Hmac::<Sha256>::new_from_slice(secret.as_bytes()).unwrap();
        mac.update(json!([timestamp, "POST", path, key]).to_string().as_bytes());
        mac.update(body.as_bytes());
        let expected: String = mac
            .finalize()
            .into_bytes()
            .iter()
            .map(|byte| format!("{byte:02x}"))
            .collect();
        assert_eq!(header("x-lp-signature"), expected);
        assert!(headers.get("x-orbit-signature").is_none());
        let event: Value = serde_json::from_str(&body).unwrap();
        assert_eq!(event["event_id"], key, "the event is the idempotency key");
        event
    }
}

impl Fixture {
    async fn set_push(&self, member: &Member, agent: &Value, url: &str) -> (StatusCode, Value) {
        self.api(
            member,
            "PATCH",
            &format!("/agents/{}/external", agent["id"].as_str().unwrap()),
            Some(json!({ "push_url": url })),
        )
        .await
    }

    async fn push_secret(
        &self,
        member: &Member,
        agent: &Value,
        rotate: bool,
    ) -> (StatusCode, Value) {
        let path = format!("/agents/{}/push-secret", agent["id"].as_str().unwrap());
        if rotate {
            self.api(member, "POST", &format!("{path}/rotate"), None)
                .await
        } else {
            self.api(member, "GET", &path, None).await
        }
    }

    async fn push_round(&self) -> usize {
        orbit_server::agent::external_push::run_round(&self.agent)
            .await
            .unwrap()
    }

    /// The external card of the workspace's first agent, as `member` sees it.
    async fn card(&self, member: &Member) -> Value {
        let (_, list) = self.api(member, "GET", "/agents", None).await;
        list["agents"][0]["external"].clone()
    }

    async fn input(&self, message: &str) -> (i64, Option<i64>, Option<i64>, Option<i64>) {
        let row: (i64, Option<i64>, Option<i64>, Option<i64>) = sqlx::query_as(
            "SELECT push_attempts, push_next_at, delivered_at, acked_at FROM agent_inputs WHERE message_id = $1",
        )
        .bind(message)
        .fetch_one(self.database.pool())
        .await
        .unwrap();
        row
    }

    /// As if the next try's time had come.
    async fn make_due(&self, message: &str) {
        sqlx::query("UPDATE agent_inputs SET push_next_at = 1 WHERE message_id = $1 AND push_next_at IS NOT NULL")
            .bind(message)
            .execute(self.database.pool())
            .await
            .unwrap();
    }
}

#[tokio::test]
async fn push_urls_are_https_on_public_addresses_and_checked_again_on_each_send() {
    let fixture = Fixture::public_only().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    for url in [
        "http://agent.example.com/events",
        "https://127.0.0.1/events",
        "https://10.1.2.3/events",
        "https://169.254.169.254/latest",
        "https://[::1]/events",
        "https://[::ffff:127.0.0.1]/events",
        "https://[fe80::1]/events",
        "https://localhost/events",
        "https://printer.local/events",
        "ftp://agent.example.com/events",
    ] {
        let (status, _) = fixture.set_push(&fixture.owner, &muse, url).await;
        assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY, "{url}");
    }
    let (status, saved) = fixture
        .set_push(&fixture.owner, &muse, "https://agent.example.com/events")
        .await;
    assert_eq!(status, StatusCode::OK, "{saved}");
    assert_eq!(
        saved["external"]["push_url"],
        "https://agent.example.com/events"
    );

    // A name that resolves to a local address when Orbit sends (DNS rebinding), and a local IP
    // written behind the card's back: refused at send time, nothing reaches the receiver.
    let receiver = Receiver::start().await;
    let port = receiver.url.rsplit(':').next().unwrap().to_owned();
    let muse_id = muse["user_id"].as_str().unwrap();
    for (url, error) in [
        (format!("https://localhost:{port}/events"), "unreachable"),
        (
            format!("https://127.0.0.1:{port}/events"),
            "blocked_address",
        ),
        (format!("http://127.0.0.1:{port}/events"), "blocked_address"),
    ] {
        sqlx::query("UPDATE agent_profiles SET push_url = $1 WHERE id = $2")
            .bind(&url)
            .bind(muse["id"].as_str().unwrap())
            .execute(fixture.database.pool())
            .await
            .unwrap();
        let message = fixture
            .send(&fixture.owner, &channel, &format!("<@{muse_id}> hi"))
            .await;
        assert_eq!(fixture.push_round().await, 0, "{url}");
        let card = fixture.card(&fixture.owner).await;
        assert_eq!(card["deliveries"][0]["error"], error, "{url}: {card}");
        assert_eq!(card["deliveries"][0]["status"], Value::Null);
        assert_eq!(fixture.input(&message).await.0, 1, "one try counted");
    }
    assert_eq!(receiver.count(), 0);
}

#[tokio::test]
async fn pushes_are_signed_retried_and_then_left_for_pull() {
    let fixture = Fixture::new().await;
    let receiver = Receiver::start().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let muse_id = muse["user_id"].as_str().unwrap();
    let token = fixture.token(&muse).await;
    // An input from before the Push URL is not pushed: it waits for pull.
    let before = fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> early"))
        .await;
    tokio::time::sleep(Duration::from_millis(5)).await;
    let (status, _) = fixture
        .set_push(&fixture.owner, &muse, &format!("{}/events", receiver.url))
        .await;
    assert_eq!(status, StatusCode::OK);
    let (status, revealed) = fixture.push_secret(&fixture.owner, &muse, false).await;
    assert_eq!(status, StatusCode::OK);
    let secret = revealed["signing_secret"].as_str().unwrap().to_owned();
    let stored: Vec<u8> =
        sqlx::query_scalar("SELECT push_secret FROM agent_profiles WHERE id = $1")
            .bind(muse["id"].as_str().unwrap())
            .fetch_one(fixture.database.pool())
            .await
            .unwrap();
    assert!(
        !String::from_utf8_lossy(&stored).contains(&secret),
        "sealed, not plain"
    );

    // Delivered at once: signed, the webhook event shape, acknowledged.
    let message = fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> summarize"))
        .await;
    assert_eq!(fixture.push_round().await, 1);
    assert_eq!(receiver.count(), 1, "only the input after the URL");
    let event = receiver.verified(0, &secret);
    assert_eq!(event["type"], "event_callback");
    assert_eq!(event["api_app_id"], muse["id"]);
    assert_eq!(event["event_id"], format!("Ev{message}"));
    assert_eq!(event["event"]["type"], "app_mention");
    assert_eq!(event["event"]["channel"], channel);
    assert_eq!(event["event"]["thread_ts"], message);
    let (attempts, next, delivered, acked) = fixture.input(&message).await;
    assert_eq!((attempts, next), (1, None));
    assert!(delivered.is_some() && acked.is_some());
    assert_eq!(fixture.card(&fixture.owner).await["push_state"], "ok");
    // Pull still has the early one, and not the pushed one.
    let pulled = fixture.wait(&token, 0, &[]).await;
    assert_eq!(pulled.len(), 1);
    assert_eq!(pulled[0]["event_id"], format!("Ev{before}"));

    // Rotate: the next push is signed with the new secret.
    let (_, rotated) = fixture.push_secret(&fixture.owner, &muse, true).await;
    let new_secret = rotated["signing_secret"].as_str().unwrap().to_owned();
    assert_ne!(new_secret, secret);
    fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> again"))
        .await;
    assert_eq!(fixture.push_round().await, 1);
    receiver.verified(1, &new_secret);

    // The receiver fails: tries after 10 s, 60 s and 5 min, then "push failing".
    receiver.status.store(500, Ordering::SeqCst);
    let failing = fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> fail"))
        .await;
    let started = TimestampMillis::now().as_millis();
    assert_eq!(fixture.push_round().await, 0);
    let (attempts, next, delivered, acked) = fixture.input(&failing).await;
    assert_eq!(attempts, 1);
    let next = next.unwrap();
    assert!(
        next >= started + 10_000 && next < started + 15_000,
        "{next}"
    );
    assert!(delivered.is_none() && acked.is_none());
    assert_eq!(fixture.card(&fixture.owner).await["push_state"], "retrying");
    // Not due yet: no send.
    fixture.push_round().await;
    assert_eq!(receiver.count(), 3);
    for (attempt, delay) in [(2, 60_000), (3, 300_000)] {
        fixture.make_due(&failing).await;
        let now = TimestampMillis::now().as_millis();
        fixture.push_round().await;
        let (attempts, next, _, _) = fixture.input(&failing).await;
        assert_eq!(attempts, attempt);
        assert!(next.unwrap() >= now + delay, "try {attempt}");
    }
    fixture.make_due(&failing).await;
    fixture.push_round().await;
    let (attempts, next, delivered, acked) = fixture.input(&failing).await;
    assert_eq!((attempts, next, delivered, acked), (4, None, None, None));
    assert_eq!(receiver.count(), 6, "1 + 3 retries");
    let card = fixture.card(&fixture.owner).await;
    assert_eq!(card["push_state"], "failing");
    let tries: Vec<(i64, Value)> = card["deliveries"]
        .as_array()
        .unwrap()
        .iter()
        .map(|delivery| {
            (
                delivery["attempt"].as_i64().unwrap(),
                delivery["status"].clone(),
            )
        })
        .collect();
    assert_eq!(
        &tries[..4],
        &[
            (4, json!(500)),
            (3, json!(500)),
            (2, json!(500)),
            (1, json!(500))
        ]
    );
    // No more tries; pull gets it.
    fixture.make_due(&failing).await;
    fixture.push_round().await;
    assert_eq!(receiver.count(), 6);
    let pulled = fixture.wait(&token, 0, &[&format!("Ev{before}")]).await;
    assert_eq!(pulled.len(), 1);
    assert_eq!(pulled[0]["event_id"], format!("Ev{failing}"));

    // A redirect is not followed: it is a failed try.
    receiver.status.store(200, Ordering::SeqCst);
    fixture
        .set_push(&fixture.owner, &muse, &format!("{}/redirect", receiver.url))
        .await;
    fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> moved"))
        .await;
    assert_eq!(fixture.push_round().await, 0);
    assert_eq!(receiver.count(), 6, "the redirect target got nothing");
    let card = fixture.card(&fixture.owner).await;
    assert_eq!(card["deliveries"][0]["status"], 302);
    assert_eq!(card["push_state"], "retrying");

    // Delete: the URL and secret go.
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "DELETE",
            &format!("/agents/{}", muse["id"].as_str().unwrap()),
            None,
        )
        .await;
    assert_eq!(status, StatusCode::NO_CONTENT);
    let cleared: (Option<String>, Option<Vec<u8>>) =
        sqlx::query_as("SELECT push_url, push_secret FROM agent_profiles WHERE id = $1")
            .bind(muse["id"].as_str().unwrap())
            .fetch_one(fixture.database.pool())
            .await
            .unwrap();
    assert_eq!(cleared, (None, None));
}

#[tokio::test]
async fn logicpair_pushes_use_its_secret_and_leave_the_input_for_pull() {
    let fixture = Fixture::new().await;
    let receiver = Receiver::start().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let muse_id = muse["user_id"].as_str().unwrap();
    let token = fixture.token(&muse).await;
    let path = format!("/agents/{}/external", muse["id"].as_str().unwrap());
    let url = format!("{}/events", receiver.url);
    let secret = "lp_0123456789abcdef0123456789abcdef";

    // LogicPair signs with the secret it made: turning it on needs that secret.
    for body in [
        json!({ "push_url": url, "push_format": "logicpair" }),
        json!({ "push_url": url, "push_format": "logicpair", "push_secret": "short" }),
        json!({ "push_url": url, "push_format": "logicpair", "push_secret": "has a space in it ok" }),
        json!({ "push_url": url, "push_format": "zapier", "push_secret": secret }),
    ] {
        let (status, _) = fixture
            .api(&fixture.owner, "PATCH", &path, Some(body.clone()))
            .await;
        assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY, "{body}");
    }
    let (status, saved) = fixture
        .api(
            &fixture.owner,
            "PATCH",
            &path,
            Some(json!({ "push_url": url, "push_format": "logicpair", "push_secret": format!(" {secret} ") })),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{saved}");
    assert_eq!(saved["external"]["push_format"], "logicpair");
    // Saving the card again keeps the secret.
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "PATCH",
            &path,
            Some(json!({ "name": "Muse", "push_format": "logicpair", "push_secret": "" })),
        )
        .await;
    assert_eq!(status, StatusCode::OK);

    // Signed for LogicPair; a 2xx starts the routine but does not acknowledge the input.
    let message = fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> summarize"))
        .await;
    assert_eq!(fixture.push_round().await, 1);
    let event = receiver.verified_logicpair(0, secret, "/events");
    assert_eq!(event["event_id"], format!("Ev{message}"));
    let (attempts, next, delivered, acked) = fixture.input(&message).await;
    assert_eq!((attempts, next), (1, None));
    assert!(delivered.is_some() && acked.is_none());
    assert_eq!(fixture.card(&fixture.owner).await["push_state"], "ok");
    // Not pushed again; the routine pulls it and acknowledges it.
    fixture.push_round().await;
    assert_eq!(receiver.count(), 1);
    let pulled = fixture.wait(&token, 0, &[]).await;
    assert_eq!(pulled.len(), 1);
    assert_eq!(pulled[0]["event_id"], format!("Ev{message}"));
    assert!(
        fixture
            .wait(&token, 0, &[&format!("Ev{message}")])
            .await
            .is_empty()
    );
    assert!(fixture.input(&message).await.3.is_some());

    // Back to Orbit's signature: Orbit's secret is revealed and used again.
    let (status, saved) = fixture
        .api(
            &fixture.owner,
            "PATCH",
            &path,
            Some(json!({ "push_format": "orbit" })),
        )
        .await;
    assert_eq!(status, StatusCode::OK);
    assert_eq!(saved["external"]["push_format"], "orbit");
    let (_, revealed) = fixture.push_secret(&fixture.owner, &muse, true).await;
    fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> again"))
        .await;
    assert_eq!(fixture.push_round().await, 1);
    receiver.verified(1, revealed["signing_secret"].as_str().unwrap());
}

#[tokio::test]
async fn only_owners_and_admins_see_and_change_push() {
    let fixture = Fixture::new().await;
    let receiver = Receiver::start().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let member = fixture.add_person("Mia", "member").await;
    let admin = fixture.add_person("Ada", "admin").await;
    let url = format!("{}/events", receiver.url);
    assert_eq!(
        fixture.set_push(&member, &muse, &url).await.0,
        StatusCode::FORBIDDEN
    );
    assert_eq!(
        fixture.push_secret(&member, &muse, false).await.0,
        StatusCode::FORBIDDEN
    );
    assert_eq!(
        fixture.push_secret(&member, &muse, true).await.0,
        StatusCode::FORBIDDEN
    );
    assert_eq!(
        fixture.set_push(&admin, &muse, &url).await.0,
        StatusCode::OK
    );
    let (status, secret) = fixture.push_secret(&admin, &muse, false).await;
    assert_eq!(status, StatusCode::OK);
    let secret = secret["signing_secret"].as_str().unwrap().to_owned();
    fixture
        .send(
            &fixture.owner,
            &channel,
            &format!("<@{}> hi", muse["user_id"].as_str().unwrap()),
        )
        .await;
    assert_eq!(fixture.push_round().await, 1);
    // Members see neither the URL nor the tries; the secret is never in the card.
    let card = fixture.card(&member).await;
    assert_eq!(card["push_url"], Value::Null);
    assert_eq!(card["push_state"], Value::Null);
    assert!(card["deliveries"].as_array().unwrap().is_empty());
    let card = fixture.card(&admin).await;
    assert_eq!(card["push_url"], url.as_str());
    assert_eq!(card["deliveries"].as_array().unwrap().len(), 1);
    let (_, list) = fixture.api(&admin, "GET", "/agents", None).await;
    assert!(!list.to_string().contains(&secret));

    // Another workspace's owner, and agents that are not this workspace's external ones: not found.
    let outsider = Id::new_v7();
    let now = TimestampMillis::now().as_millis();
    sqlx::query(
        "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) \
         VALUES ($1, 'out@example.com', 'out@example.com', 'Out', 'unused', $2, $2)",
    )
    .bind(outsider.to_string())
    .bind(now)
    .execute(fixture.database.pool())
    .await
    .unwrap();
    let session = fixture
        .identity
        .create_session(
            &AuthenticatedUser {
                id: outsider,
                email: "out@example.com".into(),
                display_name: "Out".into(),
            },
            TimestampMillis::now(),
        )
        .await
        .unwrap();
    let outsider = Member {
        id: outsider,
        cookie: format!("__Host-orbit_session={}", session.token),
    };
    let (status, _) = fixture.push_secret(&outsider, &muse, false).await;
    assert!(
        matches!(status, StatusCode::FORBIDDEN | StatusCode::NOT_FOUND),
        "{status}"
    );
    let internal = fixture
        .api(
            &fixture.owner,
            "POST",
            "/agents",
            Some(json!({ "name": "Writer" })),
        )
        .await
        .1;
    for id in [
        internal["id"].as_str().unwrap().to_owned(),
        Id::new_v7().to_string(),
    ] {
        let (status, _) = fixture
            .api(
                &fixture.owner,
                "GET",
                &format!("/agents/{id}/push-secret"),
                None,
            )
            .await;
        assert_eq!(status, StatusCode::NOT_FOUND, "{id}");
    }
}

#[tokio::test]
async fn thread_replies_reach_the_external_agent_that_answered_without_a_mention() {
    let fixture = Fixture::new().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let token = fixture.token(&muse).await;
    let member = fixture.add_person("Mia", "member").await;
    fixture
        .chat(
            &member,
            "POST",
            &format!("/conversations/{channel}/join"),
            None,
        )
        .await;
    let root = fixture
        .send(
            &fixture.owner,
            &channel,
            &format!("<@{}> plan the launch", muse["user_id"].as_str().unwrap()),
        )
        .await;
    let event = fixture.wait(&token, 0, &[]).await.remove(0);
    // Before the agent answered, a plain reply is not for it.
    fixture
        .reply(&member, &channel, "any news?", Some(&root))
        .await;
    assert!(
        fixture
            .wait(&token, 0, &[event["event_id"].as_str().unwrap()])
            .await
            .is_empty()
    );
    fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": channel, "text": "On it.", "thread_ts": root}),
        )
        .await;
    // After it answered: every member's reply in that thread reaches it, as `message`.
    let reply = fixture
        .reply(&member, &channel, "add the budget too", Some(&root))
        .await;
    let events = fixture.wait(&token, 0, &[]).await;
    assert_eq!(events.len(), 1, "{events:?}");
    assert_eq!(events[0]["event_id"], format!("Ev{reply}"));
    assert_eq!(events[0]["type"], "message");
    assert_eq!(events[0]["thread_ts"], root);
    // Another thread in the channel is not for it.
    let other = fixture.send(&fixture.owner, &channel, "unrelated").await;
    fixture
        .reply(&member, &channel, "reply", Some(&other))
        .await;
    assert!(
        fixture
            .wait(&token, 0, &[&format!("Ev{reply}")])
            .await
            .is_empty()
    );
}

#[tokio::test]
async fn send_message_takes_a_display_only_card_and_refuses_actions() {
    let fixture = Fixture::new().await;
    let channel = fixture.channel("sales", "public").await;
    let other = fixture.channel("elsewhere", "public").await;
    let muse = fixture
        .create_external(
            json!({ "name": "Muse", "channel_ids": [channel], "scopes": ["chat:write"] }),
        )
        .await;
    let token = fixture.token(&muse).await;
    let card = |elements: Value| {
        json!([{ "type": "ui", "version": 1, "title": "Daily sales",
            "spec": { "root": "card", "elements": elements } }])
    };
    let table = card(json!({
        "card": { "type": "Card", "props": { "title": "Daily sales" }, "children": ["note", "table"] },
        "note": { "type": "Text", "props": { "text": "**3** stores" } },
        "table": { "type": "Table", "props": {
            "columns": [{ "key": "store", "label": "Store" }, { "key": "total", "label": "Total", "align": "right" }],
            "rows": [{ "store": "North", "total": 1200 }] } },
    }));
    let chart = card(json!({
        "card": { "type": "Stack", "children": ["chart"] },
        "chart": { "type": "Chart", "props": { "kind": "bar", "series": [{ "name": "Total", "points": [{ "x": "Mon", "y": 3 }] }] } },
    }));
    for blocks in [table, chart] {
        let sent = fixture
            .tool(
                &token,
                "send_message",
                json!({"conversation_id": channel, "text": "Daily sales", "blocks": blocks}),
            )
            .await;
        assert!(!not_available(&sent), "{sent}");
        let stored: String = sqlx::query_scalar("SELECT blocks FROM chat_messages WHERE id = $1")
            .bind(sent["structuredContent"]["message_id"].as_str().unwrap())
            .fetch_one(fixture.database.pool())
            .await
            .unwrap();
        let stored: Value = serde_json::from_str(&stored).unwrap();
        assert_eq!(stored[0]["type"], "ui");
        assert_eq!(stored[0]["block_id"], "ui0");
        assert_eq!(stored[0]["spec"], blocks[0]["spec"]);
    }

    // Nothing that acts, nothing live, one ui card only, and only where the agent may post.
    let button = card(json!({
        "card": { "type": "Card", "children": ["go"] },
        "go": { "type": "Button", "props": { "label": "Go", "action": "reply" } },
    }));
    let form = card(
        json!({ "card": { "type": "Form", "props": { "fields": [{ "name": "a", "label": "A", "kind": "text" }] } } }),
    );
    let tasks = card(json!({ "card": { "type": "TaskList", "props": { "tasks": [] } } }));
    let mut live = card(json!({ "card": { "type": "Text", "props": { "text": "hi" } } }));
    live[0]["live"] = json!(true);
    let text_card = json!({ "type": "ui", "version": 1, "title": "A", "spec": { "root": "t", "elements": { "t": { "type": "Text", "props": { "text": "hi" } } } } });
    let refused = [
        (button, "must be Card, Stack, Details, Text, Table or Chart"),
        (form, "must be Card, Stack, Details, Text, Table or Chart"),
        (tasks, "must be Card, Stack, Details, Text, Table or Chart"),
        (live, "live: must be false"),
        (json!([text_card, text_card]), "one card"),
        (
            json!([{ "type": "section", "text": { "type": "mrkdwn", "text": "hi" } }]),
            "must be a ui block",
        ),
        (
            card(
                json!({ "card": { "type": "Text", "props": { "text": "hi", "href": "https://x.test" } } }),
            ),
            "no prop `href`",
        ),
    ];
    for (blocks, problem) in refused {
        let result = fixture
            .tool(
                &token,
                "send_message",
                json!({"conversation_id": channel, "text": "Daily sales", "blocks": blocks}),
            )
            .await;
        assert!(not_available(&result), "{blocks}");
        assert!(result.to_string().contains(problem), "{problem}: {result}");
    }
    let card_only = fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": channel, "blocks": card(json!({ "card": { "type": "Text", "props": { "text": "hi" } } }))}),
        )
        .await;
    assert!(
        not_available(&card_only),
        "text stays required: {card_only}"
    );
    let outside = fixture
        .tool(
            &token,
            "send_message",
            json!({"conversation_id": other, "text": "Daily sales", "blocks": card(json!({ "card": { "type": "Text", "props": { "text": "hi" } } }))}),
        )
        .await;
    assert!(not_available(&outside), "{outside}");
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM chat_messages WHERE blocks IS NOT NULL AND author_id = $1",
                muse["user_id"].as_str().unwrap()
            )
            .await,
        2
    );
}

// ---------------------------------------------------------------------------------------------
// Presence: agents show as online unless they cannot answer

impl Fixture {
    /// The agents that show as online in the live socket's first frame.
    async fn online_agents(&self) -> Vec<String> {
        orbit_server::agent::presence::online_agents(&self.database, self.workspace_id)
            .await
            .unwrap()
            .iter()
            .map(ToString::to_string)
            .collect()
    }

    async fn health(&self, agent_user_id: &str, error: Option<&str>) {
        let request = Request::post("/api/internal/agent/health")
            .header(header::HOST, "orbit.test")
            .header(header::AUTHORIZATION, format!("Bearer {SECRET}"))
            .header(header::CONTENT_TYPE, "application/json")
            .body(Body::from(
                json!({ "agent_user_id": agent_user_id, "error": error }).to_string(),
            ))
            .unwrap();
        let (status, body) = self.send_request(request).await;
        assert_eq!(status, StatusCode::OK, "{body}");
    }
}

/// The `presence` frames of one agent that a member's connection got so far.
fn presence_frames(attached: &mut orbit_server::live::Attached, user_id: &str) -> Vec<String> {
    let mut seen = Vec::new();
    while let Ok(frame) = attached.frames.try_recv() {
        let frame: Value = serde_json::from_str(&frame.text).unwrap();
        if frame["topic"] == "presence" && frame["event"]["user_id"] == user_id {
            seen.push(frame["event"]["status"].as_str().unwrap().to_owned());
        }
    }
    seen
}

#[tokio::test]
async fn an_external_agent_is_offline_without_a_credential_or_when_its_push_fails() {
    let fixture = Fixture::new().await;
    let receiver = Receiver::start().await;
    let channel = fixture.channel("ops", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [channel] }))
        .await;
    let muse_id = muse["user_id"].as_str().unwrap().to_owned();
    let hub = orbit_server::live::LiveHub::of(&fixture.database);
    let mut owner = hub.connect(
        fixture.workspace_id,
        fixture.owner.id,
        false,
        Default::default(),
    );

    // Not connected yet: no token, no OAuth connection.
    assert!(!fixture.online_agents().await.contains(&muse_id));
    let (status, issued) = fixture
        .api(
            &fixture.owner,
            "POST",
            &format!("/agents/{}/tokens", muse["id"].as_str().unwrap()),
            Some(json!({ "expires_in_days": 30 })),
        )
        .await;
    assert_eq!(status, StatusCode::OK);
    assert!(fixture.online_agents().await.contains(&muse_id));
    assert_eq!(presence_frames(&mut owner, &muse_id), ["online"]);

    // A push that fails takes it offline; the next one that is delivered brings it back.
    fixture
        .set_push(&fixture.owner, &muse, &format!("{}/events", receiver.url))
        .await;
    receiver.status.store(500, Ordering::SeqCst);
    let message = fixture
        .send(&fixture.owner, &channel, &format!("<@{muse_id}> hello"))
        .await;
    fixture.push_round().await;
    assert!(!fixture.online_agents().await.contains(&muse_id));
    assert_eq!(presence_frames(&mut owner, &muse_id), ["offline"]);
    // Another failure changes nothing that members see.
    fixture.make_due(&message).await;
    fixture.push_round().await;
    assert!(presence_frames(&mut owner, &muse_id).is_empty());
    receiver.status.store(200, Ordering::SeqCst);
    fixture.make_due(&message).await;
    assert_eq!(fixture.push_round().await, 1);
    assert!(fixture.online_agents().await.contains(&muse_id));
    assert_eq!(presence_frames(&mut owner, &muse_id), ["online"]);

    // Its only token revoked: offline.
    let (status, _) = fixture
        .api(
            &fixture.owner,
            "DELETE",
            &format!(
                "/agents/{}/tokens/{}",
                muse["id"].as_str().unwrap(),
                issued["id"].as_str().unwrap()
            ),
            None,
        )
        .await;
    assert_eq!(status, StatusCode::NO_CONTENT);
    assert!(!fixture.online_agents().await.contains(&muse_id));
    assert_eq!(presence_frames(&mut owner, &muse_id), ["offline"]);
}

#[tokio::test]
async fn an_internal_agent_is_offline_after_a_usage_limit_until_a_run_succeeds() {
    let fixture = Fixture::new().await;
    let (status, helper) = fixture
        .api(
            &fixture.owner,
            "POST",
            "/agents",
            Some(json!({ "name": "Helper", "tools": ["read_page"], "all_channels": true })),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{helper}");
    let helper_id = helper["user_id"].as_str().unwrap().to_owned();
    let hub = orbit_server::live::LiveHub::of(&fixture.database);
    let mut owner = hub.connect(
        fixture.workspace_id,
        fixture.owner.id,
        false,
        Default::default(),
    );
    assert!(fixture.online_agents().await.contains(&helper_id));

    // Another failure (a stopped run) changes nothing.
    fixture
        .health(&helper_id, Some("aborted: the run was stopped"))
        .await;
    assert!(fixture.online_agents().await.contains(&helper_id));
    assert!(presence_frames(&mut owner, &helper_id).is_empty());

    fixture
        .health(
            &helper_id,
            Some("error: You have hit your ChatGPT usage limit (plus plan). Try again in ~30 min."),
        )
        .await;
    assert!(!fixture.online_agents().await.contains(&helper_id));
    assert_eq!(presence_frames(&mut owner, &helper_id), ["offline"]);

    // The limit's reset time passed: online at the next connection, also before a run.
    sqlx::query("UPDATE agent_usage_limits SET resets_at = 1 WHERE agent_user_id = $1")
        .bind(&helper_id)
        .execute(fixture.database.pool())
        .await
        .unwrap();
    assert!(fixture.online_agents().await.contains(&helper_id));

    fixture.health(&helper_id, Some("insufficient_quota")).await;
    assert!(!fixture.online_agents().await.contains(&helper_id));
    assert_eq!(presence_frames(&mut owner, &helper_id), ["offline"]);
    fixture.health(&helper_id, None).await;
    assert!(fixture.online_agents().await.contains(&helper_id));
    assert_eq!(presence_frames(&mut owner, &helper_id), ["online"]);
    // A success when it was online sends nothing.
    fixture.health(&helper_id, None).await;
    assert!(presence_frames(&mut owner, &helper_id).is_empty());

    // Past its model tokens for this month: offline too.
    sqlx::query(
        "INSERT INTO agent_sandbox_settings (agent_user_id, workspace_id, model_tokens_month, updated_at) \
         VALUES ($1, $2, 0, 0)",
    )
    .bind(&helper_id)
    .bind(fixture.workspace_id.to_string())
    .execute(fixture.database.pool())
    .await
    .unwrap();
    assert!(!fixture.online_agents().await.contains(&helper_id));
}

const PNG: &[u8] = b"\x89\x50\x4e\x47\x0d\x0a\x1a\x0a\x00\x00\x00\x0d\x49\x48\x44\x52\x00\x00\x00\x01\x00\x00\x00\x01\x08\x04\x00\x00\x00\xb5\x1c\x0c\x02\x00\x00\x00\x0b\x49\x44\x41\x54\x78\xda\x63\x64\xf8\x0f\x00\x01\x05\x01\x01\x27\x18\xe3\x66\x00\x00\x00\x00\x49\x45\x4e\x44\xae\x42\x60\x82";

/// One multipart field `file`.
fn multipart(name: &str, bytes: &[u8]) -> (String, Vec<u8>) {
    let boundary = "orbit-test-boundary";
    let mut body = format!(
        "--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n\r\n"
    )
    .into_bytes();
    body.extend_from_slice(bytes);
    body.extend_from_slice(format!("\r\n--{boundary}--\r\n").as_bytes());
    (format!("multipart/form-data; boundary={boundary}"), body)
}

impl Fixture {
    /// A person's chat upload; its file id.
    async fn person_upload(&self, member: &Member, name: &str, bytes: &[u8]) -> String {
        let (content_type, body) = multipart(name, bytes);
        let request = Request::post(format!(
            "/api/v1/workspaces/{}/chat/files",
            self.workspace_id
        ))
        .header(header::HOST, "orbit.test")
        .header(header::COOKIE, &member.cookie)
        .header(header::CONTENT_TYPE, content_type)
        .body(Body::from(body))
        .unwrap();
        let (status, file) = self.send_request(request).await;
        assert_eq!(status, StatusCode::CREATED, "{file}");
        file["id"].as_str().unwrap().to_owned()
    }

    /// A message with files from a person; its id.
    async fn send_files(
        &self,
        member: &Member,
        conversation: &str,
        body: &str,
        files: &[&str],
    ) -> String {
        let nonce = format!("n{}", self.nonce.fetch_add(1, Ordering::Relaxed));
        self.chat(
            member,
            "POST",
            &format!("/conversations/{conversation}/messages"),
            Some(json!({ "body": body, "nonce": nonce, "file_ids": files })),
        )
        .await["result"]["id"]
            .as_str()
            .unwrap()
            .to_owned()
    }

    /// `POST /mcp/files` with an agent token: (status, body).
    async fn agent_upload(&self, token: &str, name: &str, bytes: &[u8]) -> (StatusCode, Value) {
        let (content_type, body) = multipart(name, bytes);
        let request = Request::post("/mcp/files")
            .header(header::HOST, "orbit.test")
            .header(header::AUTHORIZATION, format!("Bearer {token}"))
            .header(header::CONTENT_TYPE, content_type)
            .body(Body::from(body))
            .unwrap();
        self.send_request(request).await
    }

    /// `GET /mcp/files/{id}` with a token: (status, bytes).
    async fn agent_download(&self, token: &str, file: &str) -> (StatusCode, Vec<u8>) {
        let request = Request::get(format!("/mcp/files/{file}"))
            .header(header::HOST, "orbit.test")
            .header(header::AUTHORIZATION, format!("Bearer {token}"))
            .body(Body::empty())
            .unwrap();
        let response = self.app.clone().oneshot(request).await.unwrap();
        let status = response.status();
        let bytes = to_bytes(response.into_body(), usize::MAX).await.unwrap();
        (status, bytes.to_vec())
    }
}

#[tokio::test]
async fn agent_files_go_both_ways_within_the_card() {
    let fixture = Fixture::new().await;
    let on_card = fixture.channel("on-card", "public").await;
    let off_card = fixture.channel("off-card", "public").await;
    let muse = fixture
        .create_external(json!({ "name": "Muse", "channel_ids": [on_card] }))
        .await;
    let echo = fixture
        .create_external(json!({ "name": "Echo", "channel_ids": [off_card] }))
        .await;
    let (token, echo_token) = (fixture.token(&muse).await, fixture.token(&echo).await);
    let bot = muse["user_id"].as_str().unwrap();
    let names = fixture.tool_names(&token).await;
    assert!(names.iter().any(|name| name == "upload_file"), "{names:?}");
    assert!(
        names.iter().any(|name| name == "get_message_file"),
        "{names:?}"
    );

    // A person sends the agent an image in a DM: the event lists it, and the agent sees it.
    let dm = fixture
        .chat(
            &fixture.owner,
            "POST",
            "/dms",
            Some(json!({ "user_ids": [bot] })),
        )
        .await["result"]["id"]
        .as_str()
        .unwrap()
        .to_owned();
    let image = fixture.person_upload(&fixture.owner, "plan.png", PNG).await;
    fixture
        .send_files(&fixture.owner, &dm, "look at this", &[&image])
        .await;
    let events = fixture.wait(&token, 0, &[]).await;
    assert_eq!(events.len(), 1, "{events:?}");
    assert_eq!(
        events[0]["files"],
        json!([{ "file_id": image, "name": "plan.png", "mime_type": "image/png", "size_bytes": PNG.len() }])
    );
    let got = fixture
        .tool(&token, "get_message_file", json!({ "file_id": image }))
        .await;
    assert!(!not_available(&got), "{got}");
    let shown = got["content"]
        .as_array()
        .unwrap()
        .iter()
        .find(|part| part["type"] == "image")
        .unwrap_or_else(|| panic!("{got}"));
    assert_eq!(shown["mimeType"], "image/png");
    assert_eq!(
        base64::engine::general_purpose::STANDARD
            .decode(shown["data"].as_str().unwrap())
            .unwrap(),
        PNG
    );
    assert_eq!(
        fixture.agent_download(&token, &image).await,
        (StatusCode::OK, PNG.to_vec())
    );

    // Not the agent's to read: another agent (the DM is not on its card), a file in a channel off the card,
    // an upload that waits for its message, and a person's credential on the agent route.
    let off = fixture.person_upload(&fixture.owner, "off.png", PNG).await;
    fixture
        .send_files(&fixture.owner, &off_card, "elsewhere", &[&off])
        .await;
    let staged = fixture
        .person_upload(&fixture.owner, "draft.png", PNG)
        .await;
    for (who, file) in [(&echo_token, &image), (&token, &off), (&token, &staged)] {
        assert!(not_available(
            &fixture
                .tool(who, "get_message_file", json!({ "file_id": file }))
                .await
        ));
        assert_eq!(
            fixture.agent_download(who, file).await.0,
            StatusCode::NOT_FOUND
        );
    }
    assert_eq!(
        fixture.agent_download(&echo_token, &off).await.0,
        StatusCode::OK,
        "Echo's card has the channel"
    );

    // The agent sends files: one inline (upload_file), one with the multipart route.
    let inline = fixture
        .tool(
            &token,
            "upload_file",
            json!({
                "name": "chart.png",
                "content_base64": base64::engine::general_purpose::STANDARD.encode(PNG),
            }),
        )
        .await;
    let inline = inline["structuredContent"]["file_id"]
        .as_str()
        .unwrap_or_else(|| panic!("{inline}"))
        .to_owned();
    let (status, posted) = fixture.agent_upload(&token, "report.png", PNG).await;
    assert_eq!(status, StatusCode::CREATED, "{posted}");
    let posted = posted["file_id"].as_str().unwrap().to_owned();
    let sent = fixture
        .tool(
            &token,
            "send_message",
            json!({ "conversation_id": dm, "text": "", "file_ids": [inline, posted] }),
        )
        .await;
    assert!(!not_available(&sent), "{sent}");
    let message = sent["structuredContent"]["message_id"].as_str().unwrap();
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM chat_message_files WHERE message_id = $1",
                message
            )
            .await,
        2
    );
    // The owner opens them as any chat file.
    let (status, listed) = fixture
        .api(
            &fixture.owner,
            "GET",
            &format!("/chat/conversations/{dm}/files"),
            None,
        )
        .await;
    assert_eq!(status, StatusCode::OK);
    assert!(listed.to_string().contains("chart.png"), "{listed}");

    // A sent file, another credential's upload, a person's upload, and a conversation off the card are refused.
    let echo_file = fixture.agent_upload(&echo_token, "echo.png", PNG).await.1["file_id"]
        .as_str()
        .unwrap()
        .to_owned();
    let refused = [
        (dm.as_str(), inline.as_str()),
        (dm.as_str(), echo_file.as_str()),
        (dm.as_str(), staged.as_str()),
    ];
    for (conversation, file) in refused {
        let answer = fixture
            .tool(
                &token,
                "send_message",
                json!({ "conversation_id": conversation, "text": "x", "file_ids": [file] }),
            )
            .await;
        assert!(not_available(&answer), "{file}: {answer}");
    }
    let (_, fresh) = fixture.agent_upload(&token, "fresh.png", PNG).await;
    let answer = fixture
        .tool(
            &token,
            "send_message",
            json!({ "conversation_id": off_card, "text": "x", "file_ids": [fresh["file_id"]] }),
        )
        .await;
    assert!(not_available(&answer), "{answer}");

    // Without chat:write, no upload at all; a person's token is no agent.
    let reader = fixture
        .create_external(
            json!({ "name": "Reader", "channel_ids": [on_card], "scopes": ["chat:read"] }),
        )
        .await;
    let reader_token = fixture.token(&reader).await;
    assert!(
        !fixture
            .tool_names(&reader_token)
            .await
            .iter()
            .any(|name| name == "upload_file")
    );
    assert_eq!(
        fixture.agent_upload(&reader_token, "x.png", PNG).await.0,
        StatusCode::FORBIDDEN
    );
    assert_eq!(
        fixture
            .agent_upload("orb_agent_not-a-token", "x.png", PNG)
            .await
            .0,
        StatusCode::UNAUTHORIZED
    );
}

#[tokio::test]
async fn a_private_external_agent_gets_events_only_from_people_on_its_list() {
    let fixture = Fixture::new().await;
    let mia = fixture.add_person("Mia", "member").await;
    let channel = fixture.channel("ops", "public").await;
    fixture
        .chat(
            &mia,
            "POST",
            &format!("/conversations/{channel}/join"),
            None,
        )
        .await;
    // Created as "Only selected people" without a list: its creator alone.
    let shmulik = fixture
        .create_external(
            json!({ "name": "Shmulik", "channel_ids": [channel], "selected_users_only": true }),
        )
        .await;
    assert_eq!(shmulik["selected_users_only"], true);
    assert_eq!(shmulik["user_ids"], json!([fixture.owner.id.to_string()]));
    let token = fixture.token(&shmulik).await;
    let bot = shmulik["user_id"].as_str().unwrap();

    // Mia's mention and DM: no event, no input row (so no push either).
    fixture
        .send(&mia, &channel, &format!("<@{bot}> summarize this"))
        .await;
    let (status, _) = fixture
        .api(
            &mia,
            "POST",
            "/chat/dms",
            Some(json!({ "user_ids": [bot] })),
        )
        .await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    assert!(fixture.wait(&token, 0, &[]).await.is_empty());
    assert_eq!(
        fixture
            .count(
                "SELECT COUNT(*) FROM agent_inputs WHERE agent_user_id = $1",
                bot
            )
            .await,
        0
    );

    // Once she is on the list, her mention is an event.
    let (status, saved) = fixture
        .api(
            &fixture.owner,
            "PATCH",
            &format!("/agents/{}/external", shmulik["id"].as_str().unwrap()),
            Some(json!({ "user_ids": [fixture.owner.id.to_string(), mia.id.to_string()] })),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{saved}");
    fixture
        .send(&mia, &channel, &format!("<@{bot}> now?"))
        .await;
    let events = fixture.wait(&token, 0, &[]).await;
    assert_eq!(events.len(), 1, "{events:?}");
    assert_eq!(events[0]["author_id"], mia.id.to_string());
}
