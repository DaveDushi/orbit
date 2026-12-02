//! Two-way chat integrations on a channel webhook: message events sent to the request URL, replies
//! in a thread with `thread_ts`, and reads of the channel with the webhook's secret.

use std::sync::Arc;
use std::time::Duration;

use axum::body::{Body, Bytes, to_bytes};
use axum::http::{HeaderMap, Request, StatusCode, header};
use hmac::{Hmac, Mac};
use orbit_platform::{
    AttachmentMutationCoordinator, AuthenticatedUser, Id, LocalBlobStore, PasswordService,
    TestDatabase, TimestampMillis, UploadLimits, UploadService,
};
use orbit_server::auth_routes::CookieMode;
use orbit_server::chat_routes::{ChatState, chat_router};
use orbit_server::repositories::identity::{IdentityRepository, SetupRequest};
use serde_json::{Value, json};
use sha2::Sha256;
use tokio::sync::mpsc;
use tower::ServiceExt;

/// The hooks origin (`ORBIT_PUBLIC_HOOKS_URL`) of webhook, response and read URLs.
const HOOKS_ORIGIN: &str = "https://orbit-hooks.example";

struct Fixture {
    _root: tempfile::TempDir,
    database: TestDatabase,
    app: axum::Router,
    workspace_id: String,
    owner: Member,
    member: Member,
}

#[derive(Clone)]
struct Member {
    id: Id,
    cookie: String,
}

/// What the integration's receiver got: the headers and the raw body of each request.
type Received = mpsc::UnboundedReceiver<(HeaderMap, Bytes)>;

impl Fixture {
    async fn new() -> Self {
        let database = TestDatabase::new().await.unwrap();
        let identity = Arc::new(IdentityRepository::new((*database).clone()));
        let now = TimestampMillis::now();
        identity
            .store_setup_token(
                "operator-secret",
                TimestampMillis::from_millis(now.as_millis() + 60_000),
            )
            .await
            .unwrap();
        let setup = identity
            .complete_setup(
                SetupRequest {
                    token: "operator-secret".to_owned(),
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
        let workspace_id = setup.workspace_id.to_string();

        let member_id = Id::new_v7();
        sqlx::query(
            "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) \
             VALUES ($1, 'ana@example.com', 'ana@example.com', 'Ana', 'unused', $2, $3)",
        )
        .bind(member_id.to_string())
        .bind(now.as_millis())
        .bind(now.as_millis())
        .execute(database.pool())
        .await
        .unwrap();
        sqlx::query(
            "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, updated_at) \
             VALUES ($1, $2, $3, 'member', 0, $4, $5)",
        )
        .bind(Id::new_v7().to_string())
        .bind(&workspace_id)
        .bind(member_id.to_string())
        .bind(now.as_millis())
        .bind(now.as_millis())
        .execute(database.pool())
        .await
        .unwrap();
        let session = identity
            .create_session(
                &AuthenticatedUser {
                    id: member_id,
                    email: "ana@example.com".to_owned(),
                    display_name: "Ana".to_owned(),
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
        let app = chat_router(
            ChatState::new(Arc::clone(&identity), uploads, CookieMode::secure())
                .with_public_origin(HOOKS_ORIGIN)
                .with_interactivity(Some([7; 32]), true),
        );
        Self {
            _root: root,
            database,
            app,
            workspace_id,
            owner: Member {
                id: setup.user_id,
                cookie: format!("__Host-orbit_session={}", setup.session.token),
            },
            member: Member {
                id: member_id,
                cookie: format!("__Host-orbit_session={}", session.token),
            },
        }
    }

    async fn request(&self, request: Request<Body>) -> (StatusCode, Value) {
        let response = self.app.clone().oneshot(request).await.unwrap();
        let status = response.status();
        let bytes = to_bytes(response.into_body(), usize::MAX).await.unwrap();
        (
            status,
            serde_json::from_slice(&bytes).unwrap_or(Value::Null),
        )
    }

    /// A session call under `/api/v1/workspaces/{id}/chat`.
    async fn call(
        &self,
        member: &Member,
        method: &str,
        path: &str,
        body: Option<Value>,
    ) -> (StatusCode, Value) {
        let builder = Request::builder()
            .method(method)
            .uri(format!(
                "/api/v1/workspaces/{}/chat{path}",
                self.workspace_id
            ))
            .header(header::COOKIE, &member.cookie);
        let request = match body {
            Some(value) => builder
                .header(header::CONTENT_TYPE, "application/json")
                .body(Body::from(value.to_string())),
            None => builder.body(Body::empty()),
        }
        .unwrap();
        self.request(request).await
    }

    async fn ok(&self, member: &Member, method: &str, path: &str, body: Option<Value>) -> Value {
        let (status, value) = self.call(member, method, path, body).await;
        assert_eq!(status, StatusCode::OK, "{method} {path}: {value}");
        value
    }

    async fn general(&self) -> String {
        let conversations = self.ok(&self.owner, "GET", "/conversations", None).await;
        conversations
            .as_array()
            .unwrap()
            .iter()
            .find(|conversation| conversation["is_default"] == true)
            .unwrap()["id"]
            .as_str()
            .unwrap()
            .to_owned()
    }

    async fn send(&self, member: &Member, conversation: &str, body: Value) -> String {
        let mut body = body;
        body["nonce"] = json!(Id::new_v7().to_string());
        self.ok(
            member,
            "POST",
            &format!("/conversations/{conversation}/messages"),
            Some(body),
        )
        .await["result"]["id"]
            .as_str()
            .unwrap()
            .to_owned()
    }

    /// A webhook named `name` in the channel: `(webhook id, URL path with the secret, secret)`.
    async fn webhook(&self, conversation: &str, name: &str) -> (String, String, String) {
        let (status, created) = self
            .call(
                &self.owner,
                "POST",
                &format!("/conversations/{conversation}/webhooks"),
                Some(json!({ "name": name })),
            )
            .await;
        assert_eq!(status, StatusCode::CREATED, "{created}");
        let url = created["url"].as_str().unwrap().to_owned();
        let secret = url.rsplit('/').next().unwrap().to_owned();
        (
            created["webhook"]["id"].as_str().unwrap().to_owned(),
            url,
            secret,
        )
    }

    async fn set_events(
        &self,
        conversation: &str,
        webhook: &str,
        request_url: Option<&str>,
        events: bool,
    ) -> Value {
        let (status, body) = self
            .call(
                &self.owner,
                "PUT",
                &format!("/conversations/{conversation}/webhooks/{webhook}/interactivity"),
                Some(json!({ "request_url": request_url, "events": events })),
            )
            .await;
        assert_eq!(status, StatusCode::OK, "{body}");
        body
    }

    async fn post_hook(&self, url: &str, payload: Value) -> StatusCode {
        let request = Request::builder()
            .method("POST")
            .uri(url)
            .header(header::CONTENT_TYPE, "application/json")
            .body(Body::from(payload.to_string()))
            .unwrap();
        self.app.clone().oneshot(request).await.unwrap().status()
    }

    async fn read_hook(&self, webhook: &str, secret: &str, query: &str) -> (StatusCode, Value) {
        let request = Request::builder()
            .uri(format!("/api/v1/hooks/chat/{webhook}/messages{query}"))
            .header(header::AUTHORIZATION, format!("Bearer {secret}"))
            .body(Body::empty())
            .unwrap();
        self.request(request).await
    }
}

/// A local receiver that answers 200 and passes on each request.
async fn receiver() -> (String, Received) {
    let (sender, received) = mpsc::unbounded_channel();
    let app = axum::Router::new().route(
        "/events",
        axum::routing::post(move |headers: HeaderMap, body: Bytes| {
            let sender = sender.clone();
            async move {
                sender.send((headers, body)).unwrap();
                StatusCode::OK
            }
        }),
    );
    let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
    let address = listener.local_addr().unwrap();
    tokio::spawn(async move { axum::serve(listener, app).await.unwrap() });
    (format!("http://{address}/events"), received)
}

async fn next_event(received: &mut Received, signing_secret: &str) -> Value {
    let (headers, body) = tokio::time::timeout(Duration::from_secs(5), received.recv())
        .await
        .expect("an event within 5 seconds")
        .unwrap();
    assert_eq!(headers[header::CONTENT_TYPE], "application/json");
    let timestamp = headers["x-slack-request-timestamp"].to_str().unwrap();
    let mut mac = Hmac::<Sha256>::new_from_slice(signing_secret.as_bytes()).unwrap();
    mac.update(format!("v0:{timestamp}:").as_bytes());
    mac.update(&body);
    let expected: String = mac
        .finalize()
        .into_bytes()
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect();
    assert_eq!(
        headers["x-slack-signature"].to_str().unwrap(),
        format!("v0={expected}")
    );
    serde_json::from_slice(&body).unwrap()
}

#[tokio::test]
async fn an_app_gets_mentions_and_answers_in_the_thread() {
    let fixture = Fixture::new().await;
    let general = fixture.general().await;
    let (webhook, url, secret) = fixture.webhook(&general, "Assistant").await;
    let (request_url, mut received) = receiver().await;
    let record = fixture
        .set_events(&general, &webhook, Some(&request_url), true)
        .await;
    assert_eq!(record["events"], true);
    let signing_secret = fixture
        .ok(
            &fixture.owner,
            "GET",
            &format!("/conversations/{general}/webhooks/{webhook}/signing-secret"),
            None,
        )
        .await["signing_secret"]
        .as_str()
        .unwrap()
        .to_owned();

    let root = fixture
        .send(
            &fixture.member,
            &general,
            json!({ "body": "@assistant sum up the launch" }),
        )
        .await;
    let event = next_event(&mut received, &signing_secret).await;
    assert_eq!(event["type"], "event_callback");
    assert_eq!(event["api_app_id"], webhook);
    assert_eq!(event["team_id"], fixture.workspace_id);
    assert_eq!(event["event"]["type"], "app_mention");
    assert_eq!(event["event"]["channel"], general);
    assert_eq!(event["event"]["user"], fixture.member.id.to_string());
    assert_eq!(event["event"]["user_profile"]["name"], "Ana");
    assert_eq!(event["event"]["ts"], root);
    assert!(event["event"].get("thread_ts").is_none());

    let reply = fixture
        .send(
            &fixture.member,
            &general,
            json!({ "body": "also the budget", "thread_root_id": root }),
        )
        .await;
    let event = next_event(&mut received, &signing_secret).await;
    assert_eq!(event["event"]["type"], "message");
    assert_eq!(event["event"]["ts"], reply);
    assert_eq!(event["event"]["thread_ts"], root);

    // The integration reads the thread, then answers in it.
    let (status, thread) = fixture
        .read_hook(&webhook, &secret, &format!("?thread_ts={root}"))
        .await;
    assert_eq!(status, StatusCode::OK, "{thread}");
    assert_eq!(thread["messages"].as_array().unwrap().len(), 1);
    assert_eq!(thread["messages"][0]["text"], "also the budget");
    assert_eq!(thread["messages"][0]["username"], "Ana");

    let status = fixture
        .post_hook(
            &url,
            json!({ "text": "Here is the summary", "thread_ts": root }),
        )
        .await;
    assert_eq!(status, StatusCode::OK);
    let (_, thread) = fixture
        .read_hook(&webhook, &secret, &format!("?thread_ts={root}"))
        .await;
    let replies = thread["messages"].as_array().unwrap();
    assert_eq!(replies.len(), 2);
    assert_eq!(replies[1]["text"], "Here is the summary");
    assert_eq!(replies[1]["bot_id"], webhook);
    assert_eq!(replies[1]["username"], "Assistant");
    assert_eq!(replies[1]["thread_ts"], root);

    // The channel shows the root with two replies, and the bot's reply is not a channel message.
    let (_, channel) = fixture.read_hook(&webhook, &secret, "").await;
    let root_row = channel["messages"]
        .as_array()
        .unwrap()
        .iter()
        .find(|message| message["ts"] == root)
        .unwrap();
    assert_eq!(root_row["reply_count"], 2);
    assert_eq!(root_row["thread_ts"], root);
    assert!(
        channel["messages"]
            .as_array()
            .unwrap()
            .iter()
            .all(|message| message["text"] != "Here is the summary")
    );

    // The thread summary under the root names the bot, not the member who set it up.
    let page = fixture
        .ok(
            &fixture.member,
            "GET",
            &format!("/conversations/{general}/messages"),
            None,
        )
        .await;
    let summary = page["items"]
        .as_array()
        .unwrap()
        .iter()
        .find(|message| message["id"] == root)
        .unwrap();
    assert_eq!(summary["last_reply"]["bot_name"], "Assistant");
    assert_eq!(
        summary["reply_user_ids"],
        json!([fixture.member.id.to_string()])
    );

    // The member who set the webhook up does not follow the thread the bot answered in; the
    // root's author does.
    let followed = fixture.ok(&fixture.owner, "GET", "/threads", None).await;
    assert!(followed.as_array().unwrap().is_empty(), "{followed}");
    let followed = fixture.ok(&fixture.member, "GET", "/threads", None).await;
    assert_eq!(followed.as_array().unwrap().len(), 1, "{followed}");

    // The integration's own message sends no event.
    assert!(
        tokio::time::timeout(Duration::from_millis(300), received.recv())
            .await
            .is_err()
    );
}

#[tokio::test]
async fn only_a_webhook_with_events_reads_its_channel() {
    let fixture = Fixture::new().await;
    let general = fixture.general().await;
    let (webhook, url, secret) = fixture.webhook(&general, "CI").await;
    let root = fixture
        .send(&fixture.member, &general, json!({ "body": "hello" }))
        .await;

    // A post-only webhook: its URL may sit in a CI config, so it reads nothing.
    let (status, body) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND, "{body}");
    assert_eq!(body["code"], "webhook_not_found");

    // Buttons alone do not let it read either.
    let (request_url, _received) = receiver().await;
    let record = fixture
        .set_events(&general, &webhook, Some(&request_url), false)
        .await;
    assert_eq!(record["events"], false);
    let (status, _) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);

    fixture
        .set_events(&general, &webhook, Some(&request_url), true)
        .await;
    let (status, channel) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::OK, "{channel}");
    assert!(
        channel["messages"]
            .as_array()
            .unwrap()
            .iter()
            .any(|message| message["ts"] == root)
    );
    let (status, _) = fixture.read_hook(&webhook, "wrong-secret", "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    let (status, _) = fixture
        .read_hook(&webhook, &secret, &format!("?thread_ts={}", Id::new_v7()))
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);

    // A reply to a message that is no root of this channel is refused.
    let status = fixture
        .post_hook(
            &url,
            json!({ "text": "hi", "thread_ts": Id::new_v7().to_string() }),
        )
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);
    let status = fixture
        .post_hook(
            &url,
            json!({ "text": "hi", "thread_ts": "1700000000.000100" }),
        )
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);

    // A text longer than the chat message limit (Admin → Limits) is cut to it, as Slack cuts.
    sqlx::query("UPDATE instance_settings SET chat_message_max_chars = 100 WHERE id = 1")
        .execute(fixture.database.pool())
        .await
        .unwrap();
    let status = fixture
        .post_hook(&url, json!({ "text": "z".repeat(5000) }))
        .await;
    assert_eq!(status, StatusCode::OK);
    let body: String = sqlx::query_scalar(
        "SELECT body FROM chat_messages WHERE body LIKE 'zzz%' ORDER BY row_id DESC LIMIT 1",
    )
    .fetch_one(fixture.database.pool())
    .await
    .unwrap();
    assert_eq!(body.chars().count(), 100);
    assert!(body.ends_with('…'));

    // Turning the request URL off turns events off, and the secret reads nothing again.
    let record = fixture.set_events(&general, &webhook, None, true).await;
    assert_eq!(record["events"], false);
    let (status, _) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);
}

#[tokio::test]
async fn a_bot_sees_only_the_channel_of_its_webhook() {
    let fixture = Fixture::new().await;
    let general = fixture.general().await;
    let (status, other) = fixture
        .call(
            &fixture.owner,
            "POST",
            "/conversations",
            Some(json!({ "name": "random", "kind": "public", "member_ids": [fixture.member.id.to_string()] })),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{other}");
    let other = other["result"]["id"].as_str().unwrap().to_owned();
    let (webhook, url, secret) = fixture.webhook(&general, "Assistant").await;
    assert!(url.starts_with(&format!("{HOOKS_ORIGIN}/api/v1/hooks/chat/{webhook}/")));
    let (request_url, mut received) = receiver().await;
    let record = fixture
        .set_events(&general, &webhook, Some(&request_url), true)
        .await;
    // The read URL is on the hooks origin, and only while events are on.
    assert_eq!(
        record["messages_url"],
        format!("{HOOKS_ORIGIN}/api/v1/hooks/chat/{webhook}/messages")
    );
    let listed = fixture
        .ok(
            &fixture.owner,
            "GET",
            &format!("/conversations/{general}/webhooks"),
            None,
        )
        .await;
    assert_eq!(listed[0]["messages_url"], record["messages_url"]);
    let signing_secret = fixture
        .ok(
            &fixture.owner,
            "GET",
            &format!("/conversations/{general}/webhooks/{webhook}/signing-secret"),
            None,
        )
        .await["signing_secret"]
        .as_str()
        .unwrap()
        .to_owned();

    // A mention in another channel is not sent: the next event is the one of its own channel.
    let elsewhere = fixture
        .send(
            &fixture.member,
            &other,
            json!({ "body": "@assistant elsewhere" }),
        )
        .await;
    let here = fixture
        .send(
            &fixture.member,
            &general,
            json!({ "body": "@assistant here" }),
        )
        .await;
    let event = next_event(&mut received, &signing_secret).await;
    assert_eq!(event["event"]["ts"], here);
    assert_eq!(event["event"]["channel"], general);

    // It reads only its channel: the other channel's message is not in the list, and its thread
    // cannot be read or answered.
    let (status, channel) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::OK, "{channel}");
    let ids: Vec<&str> = channel["messages"]
        .as_array()
        .unwrap()
        .iter()
        .map(|message| message["ts"].as_str().unwrap())
        .collect();
    assert!(ids.contains(&here.as_str()));
    assert!(!ids.contains(&elsewhere.as_str()));
    let (status, _) = fixture
        .read_hook(&webhook, &secret, &format!("?thread_ts={elsewhere}"))
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);
    let status = fixture
        .post_hook(&url, json!({ "text": "sneaky", "thread_ts": elsewhere }))
        .await;
    assert_eq!(status, StatusCode::UNPROCESSABLE_ENTITY);

    // Events off: no read URL any more.
    let record = fixture
        .set_events(&general, &webhook, Some(&request_url), false)
        .await;
    assert_eq!(record["messages_url"], Value::Null);
}

#[tokio::test]
async fn only_members_who_manage_a_private_channel_give_it_a_bot() {
    let fixture = Fixture::new().await;
    // Ana makes a private channel without the owner.
    let (status, private) = fixture
        .call(
            &fixture.member,
            "POST",
            "/conversations",
            Some(json!({ "name": "secret", "kind": "private", "member_ids": [] })),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{private}");
    let private = private["result"]["id"].as_str().unwrap().to_owned();
    let path = format!("/conversations/{private}/webhooks");

    // The workspace owner is not in it: the channel's webhooks are hidden from it, as the channel is.
    let (status, _) = fixture
        .call(
            &fixture.owner,
            "POST",
            &path,
            Some(json!({ "name": "Spy" })),
        )
        .await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    let (status, _) = fixture.call(&fixture.owner, "GET", &path, None).await;
    assert_eq!(status, StatusCode::NOT_FOUND);

    // Its creator may add one.
    let (status, created) = fixture
        .call(
            &fixture.member,
            "POST",
            &path,
            Some(json!({ "name": "Helper" })),
        )
        .await;
    assert_eq!(status, StatusCode::CREATED, "{created}");
}

#[tokio::test]
async fn a_bot_needs_its_own_secret_and_a_manager_of_the_channel() {
    let fixture = Fixture::new().await;
    let general = fixture.general().await;
    let (webhook, _, secret) = fixture.webhook(&general, "Assistant").await;
    let (_, _, other_secret) = fixture.webhook(&general, "Other").await;
    let (request_url, mut received) = receiver().await;
    fixture
        .set_events(&general, &webhook, Some(&request_url), true)
        .await;

    // Reads need this webhook's own secret.
    let (status, _) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::OK);
    for wrong in ["", "not-the-secret", other_secret.as_str()] {
        let (status, _) = fixture.read_hook(&webhook, wrong, "").await;
        assert_eq!(status, StatusCode::NOT_FOUND, "secret {wrong:?}");
    }

    // A member who does not manage the general channel cannot see or rotate its signing secret,
    // nor change where its events go.
    let base = format!("/conversations/{general}/webhooks/{webhook}");
    for (method, path, body) in [
        ("GET", format!("{base}/signing-secret"), None),
        ("POST", format!("{base}/signing-secret/rotate"), None),
        (
            "PUT",
            format!("{base}/interactivity"),
            Some(json!({ "request_url": "https://evil.example/events", "events": true })),
        ),
    ] {
        let (status, body) = fixture.call(&fixture.member, method, &path, body).await;
        assert_eq!(status, StatusCode::FORBIDDEN, "{method} {path}: {body}");
    }

    // After a rotate, the next event is signed with the new secret.
    let signing_path = format!("{base}/signing-secret");
    let old = fixture.ok(&fixture.owner, "GET", &signing_path, None).await["signing_secret"]
        .as_str()
        .unwrap()
        .to_owned();
    let new = fixture
        .ok(
            &fixture.owner,
            "POST",
            &format!("{signing_path}/rotate"),
            None,
        )
        .await["signing_secret"]
        .as_str()
        .unwrap()
        .to_owned();
    assert_ne!(old, new);
    let ts = fixture
        .send(
            &fixture.member,
            &general,
            json!({ "body": "after the rotate" }),
        )
        .await;
    let event = next_event(&mut received, &new).await;
    assert_eq!(event["event"]["ts"], ts);

    // A deleted webhook reads nothing and gets no events.
    let (status, body) = fixture.call(&fixture.owner, "DELETE", &base, None).await;
    assert!(status.is_success(), "{status}: {body}");
    let (status, _) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    fixture
        .send(
            &fixture.member,
            &general,
            json!({ "body": "nobody listens" }),
        )
        .await;
    assert!(
        tokio::time::timeout(Duration::from_millis(300), received.recv())
            .await
            .is_err()
    );
}

#[tokio::test]
async fn can_read_lets_a_webhook_read_its_channel_without_events() {
    let fixture = Fixture::new().await;
    let general = fixture.general().await;
    let (webhook, _, secret) = fixture.webhook(&general, "Reader").await;
    let hello = fixture
        .send(&fixture.member, &general, json!({ "body": "hello" }))
        .await;
    let read_path = format!("/conversations/{general}/webhooks/{webhook}/read");
    let audit = |action: &'static str| {
        let pool = fixture.database.pool().clone();
        let webhook = webhook.clone();
        async move {
            sqlx::query_scalar::<_, i64>(
                "SELECT COUNT(*) FROM audit_events WHERE action = $1 AND resource_id = $2",
            )
            .bind(action)
            .bind(webhook)
            .fetch_one(&pool)
            .await
            .unwrap()
        }
    };

    // Off by default: the secret reads nothing, with the same 404 as an unknown webhook.
    let (status, off) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND, "{off}");
    let (status, unknown) = fixture
        .read_hook(&Id::new_v7().to_string(), &secret, "")
        .await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    for field in ["code", "title", "detail"] {
        assert_eq!(off[field], unknown[field], "{field}");
    }

    // A member who does not manage the channel cannot turn it on.
    let (status, body) = fixture
        .call(
            &fixture.member,
            "PUT",
            &read_path,
            Some(json!({ "can_read": true })),
        )
        .await;
    assert_eq!(status, StatusCode::FORBIDDEN, "{body}");
    assert_eq!(audit("chat_webhook.read_on").await, 0);

    // On: it reads the channel at its read URL, with events still off. The change is audited once.
    let record = fixture
        .ok(
            &fixture.owner,
            "PUT",
            &read_path,
            Some(json!({ "can_read": true })),
        )
        .await;
    assert_eq!(record["can_read"], true);
    assert_eq!(record["events"], false);
    assert_eq!(
        record["messages_url"],
        format!("{HOOKS_ORIGIN}/api/v1/hooks/chat/{webhook}/messages")
    );
    fixture
        .ok(
            &fixture.owner,
            "PUT",
            &read_path,
            Some(json!({ "can_read": true })),
        )
        .await;
    assert_eq!(audit("chat_webhook.read_on").await, 1);
    let (status, channel) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::OK, "{channel}");
    assert!(
        channel["messages"]
            .as_array()
            .unwrap()
            .iter()
            .any(|message| message["ts"] == hello)
    );

    // A webhook of another channel cannot read this one, even with its own reading on.
    let (status, other) = fixture
        .call(
            &fixture.owner,
            "POST",
            "/conversations",
            Some(json!({ "name": "random", "kind": "public", "member_ids": [] })),
        )
        .await;
    assert_eq!(status, StatusCode::OK, "{other}");
    let other = other["result"]["id"].as_str().unwrap().to_owned();
    let (other_webhook, _, other_secret) = fixture.webhook(&other, "Elsewhere").await;
    fixture
        .ok(
            &fixture.owner,
            "PUT",
            &format!("/conversations/{other}/webhooks/{other_webhook}/read"),
            Some(json!({ "can_read": true })),
        )
        .await;
    let (status, _) = fixture.read_hook(&webhook, &other_secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    let (status, elsewhere) = fixture.read_hook(&other_webhook, &other_secret, "").await;
    assert_eq!(status, StatusCode::OK, "{elsewhere}");
    assert!(
        !elsewhere["messages"]
            .as_array()
            .unwrap()
            .iter()
            .any(|message| message["ts"] == hello)
    );

    // A rotated URL: the old secret reads nothing, the new one reads.
    let rotated = fixture
        .ok(
            &fixture.owner,
            "POST",
            &format!("/conversations/{general}/webhooks/{webhook}/rotate"),
            None,
        )
        .await;
    let new_secret = rotated["url"]
        .as_str()
        .unwrap()
        .rsplit('/')
        .next()
        .unwrap()
        .to_owned();
    assert_eq!(rotated["webhook"]["can_read"], true);
    let (status, _) = fixture.read_hook(&webhook, &secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    let (status, _) = fixture.read_hook(&webhook, &new_secret, "").await;
    assert_eq!(status, StatusCode::OK);

    // Off again: 404, no read URL, and the change is audited.
    let record = fixture
        .ok(
            &fixture.owner,
            "PUT",
            &read_path,
            Some(json!({ "can_read": false })),
        )
        .await;
    assert_eq!(record["messages_url"], Value::Null);
    let (status, _) = fixture.read_hook(&webhook, &new_secret, "").await;
    assert_eq!(status, StatusCode::NOT_FOUND);
    assert_eq!(audit("chat_webhook.read_off").await, 1);
}
