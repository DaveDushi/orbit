//! Custom workspace roles (#73): a role adds permissions to an ordinary member, only the owner
//! and admins manage roles, and a role never carries the owner's powers. Everything goes through
//! HTTP, as a client sees it.

use orbit_platform::{
    AuthenticatedUser, Config, EnvironmentMode, Id, PasswordService, TimestampMillis,
};
use orbit_server::app::App;
use orbit_server::repositories::identity::{IdentityRepository, SetupRequest};
use serde_json::{Value, json};
use tempfile::TempDir;
use tokio_util::sync::CancellationToken;

const COOKIE: &str = "orbit_session_dev";

struct Server {
    base: String,
    database: orbit_platform::Database,
    shutdown: CancellationToken,
    task: tokio::task::JoinHandle<()>,
    http: reqwest::Client,
    _root: TempDir,
}

impl Server {
    async fn start() -> Self {
        let root = tempfile::tempdir().unwrap();
        let mut config = Config {
            environment: EnvironmentMode::Development,
            app_key: Some(orbit_platform::AppKey::new([1; 32])),
            ..Config::default()
        };
        config.data.database = root.path().join("data/orbit.sqlite");
        config.data.attachments = root.path().join("data/attachments");
        config.data.backups = root.path().join("backups");
        config.rate_limits.general_per_minute = 100_000;
        let app = App::build(config).await.unwrap();
        let database = app.database().clone();
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let shutdown = CancellationToken::new();
        let token = shutdown.clone();
        let task = tokio::spawn(async move {
            app.serve(listener, token).await.unwrap();
        });
        Self {
            base,
            database,
            shutdown,
            task,
            http: reqwest::Client::new(),
            _root: root,
        }
    }

    async fn stop(self) {
        self.shutdown.cancel();
        self.task.await.unwrap();
    }

    async fn call(
        &self,
        session: &str,
        method: &str,
        path: &str,
        body: Option<&Value>,
    ) -> (u16, Value) {
        let mut request = self
            .http
            .request(method.parse().unwrap(), format!("{}{path}", self.base))
            .header("origin", &self.base)
            .header("cookie", format!("{COOKIE}={session}"));
        if let Some(body) = body {
            request = request.json(body);
        }
        let response = request.send().await.unwrap();
        let status = response.status().as_u16();
        let text = response.text().await.unwrap_or_default();
        (
            status,
            serde_json::from_str(&text).unwrap_or(Value::String(text)),
        )
    }

    /// A call that must succeed; returns its body.
    async fn ok(&self, session: &str, method: &str, path: &str, body: Value) -> Value {
        let body = (method != "GET").then_some(body);
        let (status, response) = self.call(session, method, path, body.as_ref()).await;
        assert!(
            (200..300).contains(&status),
            "{method} {path}: {status} {response}"
        );
        response
    }

    /// A user with a session and, unless `role` is `None`, a membership row.
    async fn person(&self, workspace: &str, name: &str, role: Option<&str>) -> (Id, String) {
        let id = Id::new_v7();
        let now = TimestampMillis::now().as_millis();
        let email = format!("{name}@example.com");
        sqlx::query(
            "INSERT INTO users (id, email, normalized_email, display_name, password_hash, created_at, updated_at) \
             VALUES ($1, $2, $3, $4, 'unused', $5, $6)",
        )
        .bind(id.to_string())
        .bind(&email)
        .bind(&email)
        .bind(name)
        .bind(now)
        .bind(now)
        .execute(self.database.pool())
        .await
        .unwrap();
        if let Some(role) = role {
            sqlx::query(
                "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, updated_at) \
                 VALUES ($1, $2, $3, $4, 0, $5, $6)",
            )
            .bind(Id::new_v7().to_string())
            .bind(workspace)
            .bind(id.to_string())
            .bind(role)
            .bind(now)
            .bind(now)
            .execute(self.database.pool())
            .await
            .unwrap();
        }
        let session = IdentityRepository::new(self.database.clone())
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
        (id, session.token)
    }
}

impl Server {
    async fn status(&self, session: &str, method: &str, path: &str, body: Value) -> u16 {
        let body = (method != "GET" && method != "DELETE").then_some(body);
        self.call(session, method, path, body.as_ref()).await.0
    }

    async fn get(&self, session: &str, path: &str) -> Value {
        self.ok(session, "GET", path, Value::Null).await
    }
}

fn id(record: &Value) -> String {
    record["id"].as_str().unwrap().to_owned()
}

struct World {
    server: Server,
    base: String,
    owner: String,
    admin: String,
    alice: String,
    alice_membership: String,
    bob: String,
    bob_membership: String,
}

impl World {
    async fn new() -> Self {
        let server = Server::start().await;
        let identity = IdentityRepository::new(server.database.clone());
        let now = TimestampMillis::now();
        identity
            .store_setup_token(
                "workspace-roles",
                TimestampMillis::from_millis(now.as_millis() + 60_000),
            )
            .await
            .unwrap();
        let setup = identity
            .complete_setup(
                SetupRequest {
                    token: "workspace-roles".to_owned(),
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
        let workspace = setup.workspace_id.to_string();
        let base = format!("/api/v1/workspaces/{workspace}");
        let (_, admin) = server.person(&workspace, "admin", Some("admin")).await;
        let (_, alice) = server.person(&workspace, "alice", Some("member")).await;
        let (_, bob) = server.person(&workspace, "bob", Some("member")).await;
        let owner = setup.session.token.clone();
        let members = server.get(&owner, &format!("{base}/members")).await;
        let membership = |name: &str| {
            members["items"]
                .as_array()
                .unwrap()
                .iter()
                .find(|member| member["display_name"] == name)
                .map(id)
                .unwrap()
        };
        Self {
            alice_membership: membership("alice"),
            bob_membership: membership("bob"),
            server,
            base,
            owner,
            admin,
            alice,
            bob,
        }
    }

    async fn create_role(&self, name: &str, permissions: &[&str]) -> Value {
        self.server
            .ok(
                &self.owner,
                "POST",
                &format!("{}/roles", self.base),
                json!({"name": name, "permissions": permissions}),
            )
            .await
    }

    async fn assign(&self, membership: &str, role: &str) {
        let version = self.version(membership).await;
        self.server
            .ok(
                &self.owner,
                "PUT",
                &format!("{}/members/{membership}/custom-role", self.base),
                json!({"role_id": role, "expected_version": version}),
            )
            .await;
    }

    async fn member(&self, membership: &str) -> Value {
        let members = self
            .server
            .get(&self.owner, &format!("{}/members", self.base))
            .await;
        members["items"]
            .as_array()
            .unwrap()
            .iter()
            .find(|member| id(member) == membership)
            .cloned()
            .unwrap()
    }

    async fn version(&self, membership: &str) -> u64 {
        self.member(membership).await["version"].as_u64().unwrap()
    }

    async fn permissions(&self, session: &str) -> Vec<String> {
        let workspace = self.server.get(session, &self.base).await;
        workspace["permissions"]
            .as_array()
            .unwrap()
            .iter()
            .map(|permission| permission.as_str().unwrap().to_owned())
            .collect()
    }

    async fn status(&self, session: &str, method: &str, path: &str, body: Value) -> u16 {
        self.server
            .status(session, method, &format!("{}{path}", self.base), body)
            .await
    }
}

#[tokio::test]
async fn a_custom_role_gives_a_member_its_permissions() {
    let world = World::new().await;
    assert_eq!(
        world.status(&world.bob, "GET", "/audit", Value::Null).await,
        403
    );
    assert!(world.permissions(&world.bob).await.is_empty());

    let role = world
        .create_role("Auditor", &["chat.manage", "audit.view", "audit.view"])
        .await;
    assert_eq!(role["name"], "Auditor");
    assert_eq!(role["permissions"], json!(["audit.view", "chat.manage"]));
    assert_eq!(role["member_count"], 0);
    world.assign(&world.bob_membership, &id(&role)).await;

    // The permission works on the server, and the workspace names it for the client.
    assert_eq!(
        world.status(&world.bob, "GET", "/audit", Value::Null).await,
        200
    );
    assert_eq!(
        world.permissions(&world.bob).await,
        ["audit.view", "chat.manage"]
    );
    assert_eq!(
        world
            .status(&world.bob, "GET", "/invitations", Value::Null)
            .await,
        403
    );
    // Someone else with no role is unchanged.
    assert_eq!(
        world
            .status(&world.alice, "GET", "/audit", Value::Null)
            .await,
        403
    );

    let bob = world.member(&world.bob_membership).await;
    assert_eq!(bob["custom_role"]["name"], "Auditor");
    let roles = world
        .server
        .get(&world.owner, &format!("{}/roles", world.base))
        .await;
    assert_eq!(roles["items"][0]["member_count"], 1);
    assert!(
        !roles["grantable_permissions"]
            .as_array()
            .unwrap()
            .iter()
            .any(|permission| permission == "billing.manage")
    );

    // Taking the role away, or deleting it, takes the permissions away.
    world
        .server
        .ok(
            &world.owner,
            "PUT",
            &format!("{}/members/{}/custom-role", world.base, world.bob_membership),
            json!({"role_id": null, "expected_version": world.version(&world.bob_membership).await}),
        )
        .await;
    assert_eq!(
        world.status(&world.bob, "GET", "/audit", Value::Null).await,
        403
    );
    world.assign(&world.bob_membership, &id(&role)).await;
    assert_eq!(
        world.status(&world.bob, "GET", "/audit", Value::Null).await,
        200
    );
    world
        .server
        .ok(
            &world.admin,
            "DELETE",
            &format!("{}/roles/{}", world.base, id(&role)),
            Value::Null,
        )
        .await;
    assert_eq!(
        world.status(&world.bob, "GET", "/audit", Value::Null).await,
        403
    );
    assert!(world.member(&world.bob_membership).await["custom_role"].is_null());
    world.server.stop().await;
}

#[tokio::test]
async fn only_owners_and_admins_manage_roles() {
    let world = World::new().await;
    let role = world.create_role("People", &["members.manage"]).await;
    world.assign(&world.alice_membership, &id(&role)).await;
    let create = json!({"name": "Mine", "permissions": ["audit.view"]});
    for session in [&world.bob, &world.alice] {
        assert_eq!(
            world
                .status(session, "POST", "/roles", create.clone())
                .await,
            403
        );
        assert_eq!(
            world
                .status(
                    session,
                    "PATCH",
                    &format!("/roles/{}", id(&role)),
                    json!({"expected_version": 0, "permissions": []})
                )
                .await,
            403
        );
        assert_eq!(
            world
                .status(
                    session,
                    "DELETE",
                    &format!("/roles/{}", id(&role)),
                    Value::Null
                )
                .await,
            403
        );
        let assign = json!({"role_id": id(&role), "expected_version": 0});
        assert_eq!(
            world
                .status(
                    session,
                    "PUT",
                    &format!("/members/{}/custom-role", world.bob_membership),
                    assign
                )
                .await,
            403
        );
    }
    // The list names private projects, so members do not read it; an admin writes it.
    assert_eq!(
        world.status(&world.bob, "GET", "/roles", Value::Null).await,
        403
    );
    assert_eq!(
        world.status(&world.admin, "POST", "/roles", create).await,
        201
    );

    // The denials are audited.
    let audit = world
        .server
        .get(&world.owner, &format!("{}/audit", world.base))
        .await;
    assert!(
        audit["items"]
            .as_array()
            .unwrap()
            .iter()
            .any(|event| event["action"] == "role.manage_denied")
    );
    assert!(
        audit["items"]
            .as_array()
            .unwrap()
            .iter()
            .any(|event| event["action"] == "role.created")
    );
    world.server.stop().await;
}

#[tokio::test]
async fn a_role_cannot_carry_owner_powers_or_a_bad_name() {
    let world = World::new().await;
    for permission in [
        "workspace.delete",
        "workspace.transfer",
        "billing.manage",
        "roles.manage",
        // A service account acts as the owner; the bucket gets every file; members sign in to apps.
        "api_tokens.manage",
        "storage.manage",
        "apps.manage",
        "agents.manage",
        "agent_memory.manage",
        "routines.manage",
    ] {
        assert_eq!(
            world
                .status(
                    &world.owner,
                    "POST",
                    "/roles",
                    json!({"name": "Sneaky", "permissions": [permission]})
                )
                .await,
            422,
            "{permission}"
        );
    }
    // An unknown permission name is not even valid JSON for the body.
    assert_eq!(
        world
            .status(
                &world.owner,
                "POST",
                "/roles",
                json!({"name": "Sneaky", "permissions": ["nope"]})
            )
            .await,
        400
    );
    for name in ["", "   ", "Admin", "owner", &"x".repeat(41)] {
        assert_eq!(
            world
                .status(
                    &world.owner,
                    "POST",
                    "/roles",
                    json!({"name": name, "permissions": []})
                )
                .await,
            422,
            "{name:?}"
        );
    }
    world.create_role("Support", &[]).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "POST",
                "/roles",
                json!({"name": " support ", "permissions": []})
            )
            .await,
        409
    );
    // A rename to its own name in another case is the same role, not a clash.
    let roles = world
        .server
        .get(&world.owner, &format!("{}/roles", world.base))
        .await;
    let role = &roles["items"][0];
    assert_eq!(
        world
            .status(
                &world.owner,
                "PATCH",
                &format!("/roles/{}", id(role)),
                json!({"expected_version": 0, "name": "SUPPORT"})
            )
            .await,
        200
    );
    assert_eq!(
        world
            .status(
                &world.owner,
                "PATCH",
                &format!("/roles/{}", id(role)),
                json!({"expected_version": 0, "name": "Again"})
            )
            .await,
        409
    );
    world.server.stop().await;
}

#[tokio::test]
async fn a_member_manager_cannot_make_admins_and_a_role_ends_with_the_member_role() {
    let world = World::new().await;
    let people = world.create_role("People", &["members.manage"]).await;
    world.assign(&world.alice_membership, &id(&people)).await;
    let bob = format!("/members/{}", world.bob_membership);
    let bob_version = world.version(&world.bob_membership).await;

    // Alice manages members but cannot lift anyone to admin.
    assert_eq!(
        world
            .status(
                &world.alice,
                "PATCH",
                &bob,
                json!({"role": "admin", "expected_version": bob_version})
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.alice,
                "POST",
                "/invitations",
                json!({"email": "x@example.com", "role": "admin", "delivery": "manual"})
            )
            .await,
        403
    );
    // Alice cannot touch the admin either.
    let members = world
        .server
        .get(&world.owner, &format!("{}/members", world.base))
        .await;
    let admin = members["items"]
        .as_array()
        .unwrap()
        .iter()
        .find(|member| member["role"] == "admin")
        .unwrap();
    assert_eq!(
        world
            .status(
                &world.alice,
                "PATCH",
                &format!("/members/{}", id(admin)),
                json!({"role": "member", "expected_version": admin["version"]})
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.alice,
                "DELETE",
                &format!(
                    "/members/{}?expected_version={}",
                    id(admin),
                    admin["version"]
                ),
                Value::Null
            )
            .await,
        403
    );

    // Keeping the member role keeps the custom role.
    world.assign(&world.bob_membership, &id(&people)).await;
    let version = world.version(&world.bob_membership).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "PATCH",
                &bob,
                json!({"role": "member", "expected_version": version})
            )
            .await,
        204
    );
    assert_eq!(
        world.member(&world.bob_membership).await["custom_role"]["name"],
        "People"
    );
    // Making them an admin ends it, and an admin holds none.
    let version = world.version(&world.bob_membership).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "PATCH",
                &bob,
                json!({"role": "admin", "expected_version": version})
            )
            .await,
        204
    );
    assert!(world.member(&world.bob_membership).await["custom_role"].is_null());
    let version = world.version(&world.bob_membership).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "PUT",
                &format!("/members/{}/custom-role", world.bob_membership),
                json!({"role_id": id(&people), "expected_version": version})
            )
            .await,
        422
    );
    // A stale version is a conflict, and an unknown role is not found.
    let version = world.version(&world.alice_membership).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "PUT",
                &format!("/members/{}/custom-role", world.alice_membership),
                json!({"role_id": id(&people), "expected_version": version + 1})
            )
            .await,
        409
    );
    assert_eq!(
        world
            .status(
                &world.owner,
                "PUT",
                &format!("/members/{}/custom-role", world.alice_membership),
                json!({"role_id": Id::new_v7().to_string(), "expected_version": version})
            )
            .await,
        404
    );
    world.server.stop().await;
}

impl World {
    async fn project(&self, name: &str, key: &str, private: bool) -> (String, String) {
        let project = self
            .server
            .ok(
                &self.owner,
                "POST",
                &format!("{}/projects", self.base),
                json!({"name": name, "key": key, "color": "#336699", "private": private}),
            )
            .await;
        let project_id = id(&project);
        let statuses = self
            .server
            .get(
                &self.owner,
                &format!("{}/projects/{project_id}/statuses", self.base),
            )
            .await;
        let status = id(&statuses
            .as_array()
            .unwrap_or(&statuses["items"].as_array().unwrap().clone())[0]);
        (project_id, status)
    }

    /// A task in the project, moved to the trash.
    async fn trashed_task(&self, project: &(String, String)) -> String {
        let task = self
            .server
            .ok(
                &self.owner,
                "POST",
                &format!("{}/tasks", self.base),
                json!({"project_id": project.0, "status_id": project.1, "title": "Doomed"}),
            )
            .await;
        let task_id = id(&task);
        self.server
            .ok(
                &self.owner,
                "DELETE",
                &format!(
                    "{}/tasks/{task_id}?expected_version={}",
                    self.base, task["version"]
                ),
                Value::Null,
            )
            .await;
        task_id
    }
}

#[tokio::test]
async fn a_role_grants_a_permission_in_one_project_only() {
    let world = World::new().await;
    let open_a = world.project("Open A", "OPA", false).await;
    let open_b = world.project("Open B", "OPB", false).await;
    let secret_a = world.project("Secret A", "SCA", true).await;
    let secret_b = world.project("Secret B", "SCB", true).await;
    let doomed_a = world.trashed_task(&open_a).await;
    let doomed_b = world.trashed_task(&open_b).await;

    let role = world
        .server
        .ok(
            &world.owner,
            "POST",
            &format!("{}/roles", world.base),
            json!({"name": "Project A lead", "permissions": [], "project_grants": [
                {"project_id": open_a.0, "permissions": ["tasks.purge"]},
                {"project_id": secret_a.0, "permissions": ["projects.view_private"]},
            ]}),
        )
        .await;
    assert_eq!(role["project_grants"].as_array().unwrap().len(), 2);
    world.assign(&world.bob_membership, &id(&role)).await;

    // The workspace record tells the client where the member holds project permissions.
    let record = world.server.get(&world.bob, &world.base).await;
    let held: Vec<(String, Vec<String>)> = record["project_permissions"]
        .as_array()
        .unwrap()
        .iter()
        .map(|entry| {
            let permissions = entry["permissions"].as_array().unwrap();
            (
                entry["project_id"].as_str().unwrap().to_owned(),
                permissions
                    .iter()
                    .map(|p| p.as_str().unwrap().to_owned())
                    .collect(),
            )
        })
        .collect();
    assert_eq!(held.len(), 2);
    assert!(held.contains(&(open_a.0.clone(), vec!["tasks.purge".to_owned()])));
    assert!(held.contains(&(secret_a.0.clone(), vec!["projects.view_private".to_owned()])));
    assert!(
        world.server.get(&world.alice, &world.base).await["project_permissions"]
            .as_array()
            .unwrap()
            .is_empty()
    );

    // Private project A is visible, private project B is not.
    assert_eq!(
        world
            .status(
                &world.bob,
                "GET",
                &format!("/projects/{}/statuses", secret_a.0),
                Value::Null
            )
            .await,
        200
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "GET",
                &format!("/projects/{}/statuses", secret_b.0),
                Value::Null
            )
            .await,
        404
    );
    let projects = world
        .server
        .get(&world.bob, &format!("{}/projects", world.base))
        .await;
    let listed: Vec<String> = projects
        .get("items")
        .unwrap_or(&projects)
        .as_array()
        .unwrap()
        .iter()
        .map(id)
        .collect();
    assert!(listed.contains(&secret_a.0) && !listed.contains(&secret_b.0));

    // The task purge is allowed in project A, refused in project B; Alice has no grant.
    assert_eq!(
        world
            .status(
                &world.alice,
                "DELETE",
                &format!("/tasks/{doomed_a}/permanent"),
                Value::Null
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "DELETE",
                &format!("/tasks/{doomed_b}/permanent"),
                Value::Null
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "DELETE",
                &format!("/tasks/{doomed_a}/permanent"),
                Value::Null
            )
            .await,
        204
    );

    // A workspace-wide grant covers every project; an update replaces the project grants.
    let version = role["version"].as_u64().unwrap();
    world
        .server
        .ok(
            &world.owner,
            "PATCH",
            &format!("{}/roles/{}", world.base, id(&role)),
            json!({"expected_version": version, "permissions": ["tasks.purge"], "project_grants": []}),
        )
        .await;
    assert_eq!(
        world
            .status(
                &world.bob,
                "GET",
                &format!("/projects/{}/statuses", secret_a.0),
                Value::Null
            )
            .await,
        404
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "DELETE",
                &format!("/tasks/{doomed_b}/permanent"),
                Value::Null
            )
            .await,
        204
    );
    world.server.stop().await;
}

#[tokio::test]
async fn project_grants_are_checked() {
    let world = World::new().await;
    let open = world.project("Open", "OPN", false).await;
    let grant = |permission: &str, project: &str| json!({"name": "Bad", "permissions": [], "project_grants": [{"project_id": project, "permissions": [permission]}]});
    // A workspace-only permission cannot be limited to a project.
    assert_eq!(
        world
            .status(&world.owner, "POST", "/roles", grant("audit.view", &open.0))
            .await,
        422
    );
    // The project must exist in this workspace.
    assert_eq!(
        world
            .status(
                &world.owner,
                "POST",
                "/roles",
                grant("tasks.purge", &Id::new_v7().to_string())
            )
            .await,
        422
    );
    assert_eq!(
        world
            .status(
                &world.owner,
                "POST",
                "/roles",
                grant("tasks.purge", &open.0)
            )
            .await,
        201
    );
    world.server.stop().await;
}

#[tokio::test]
async fn managing_a_project_takes_projects_manage() {
    let world = World::new().await;
    let open_a = world.project("Open A", "OPA", false).await;
    let open_b = world.project("Open B", "OPB", false).await;
    let status = |project: &str| format!("/projects/{project}/statuses");
    let new_status = json!({"name": "Review", "color": "#445566", "category": "started"});
    // A plain member works in the project but does not change it.
    assert_eq!(
        world
            .status(&world.bob, "POST", &status(&open_a.0), new_status.clone())
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "POST",
                &format!("/projects/{}/labels", open_a.0),
                json!({"name": "bug", "color": "#ff0000"})
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "POST",
                &format!("/projects/{}/members", open_a.0),
                json!({"user_id": Id::new_v7().to_string()})
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(
                &world.bob,
                "DELETE",
                &format!("/projects/{}?expected_version=0", open_a.0),
                Value::Null
            )
            .await,
        403
    );
    assert_eq!(
        world
            .status(&world.admin, "POST", &status(&open_a.0), new_status.clone())
            .await,
        201
    );

    let role = world
        .server
        .ok(
            &world.owner,
            "POST",
            &format!("{}/roles", world.base),
            json!({"name": "A manager", "permissions": [], "project_grants": [
                {"project_id": open_a.0, "permissions": ["projects.manage"]}]}),
        )
        .await;
    world.assign(&world.bob_membership, &id(&role)).await;
    assert_eq!(
        world
            .status(&world.bob, "POST", &status(&open_a.0), new_status.clone())
            .await,
        201
    );
    assert_eq!(
        world
            .status(&world.bob, "POST", &status(&open_b.0), new_status)
            .await,
        403
    );
    world.server.stop().await;
}

#[tokio::test]
async fn the_creator_manages_a_project_until_the_grant_is_revoked() {
    let world = World::new().await;
    let mine = world
        .server
        .ok(
            &world.bob,
            "POST",
            &format!("{}/projects", world.base),
            json!({"name": "Mine", "key": "MNE", "color": "#336699", "private": false}),
        )
        .await;
    let theirs = world.project("Theirs", "THR", false).await;
    let review = json!({"name": "Review", "color": "#445566", "category": "started"});
    let path = |project: &str| format!("/projects/{project}/statuses");
    assert_eq!(
        world
            .status(&world.bob, "POST", &path(&id(&mine)), review.clone())
            .await,
        201
    );
    assert_eq!(
        world
            .status(&world.bob, "POST", &path(&theirs.0), review.clone())
            .await,
        403
    );
    assert_eq!(
        world
            .status(&world.alice, "POST", &path(&id(&mine)), review.clone())
            .await,
        403
    );

    // The grant shows on the Roles page, and the member's record names the project.
    let bob_user = world.member(&world.bob_membership).await["user_id"].clone();
    let record = world.server.get(&world.bob, &world.base).await;
    assert!(
        record["project_permissions"]
            .as_array()
            .unwrap()
            .iter()
            .any(|entry| entry["project_id"] == mine["id"])
    );
    assert_eq!(
        world
            .status(&world.bob, "GET", "/project-grants", Value::Null)
            .await,
        403
    );
    let grants = world
        .server
        .get(&world.owner, &format!("{}/project-grants", world.base))
        .await;
    let grant = grants
        .as_array()
        .unwrap()
        .iter()
        .find(|g| g["project_id"] == mine["id"])
        .unwrap();
    assert_eq!(grant["user_id"], bob_user);
    assert_eq!(grant["permissions"], json!(["projects.manage"]));

    // Only roles managers revoke; after that the creator is a plain member.
    let revoke = format!(
        "/project-grants/{}/{}",
        id(&mine),
        bob_user.as_str().unwrap()
    );
    assert_eq!(
        world
            .status(&world.bob, "DELETE", &revoke, Value::Null)
            .await,
        403
    );
    assert_eq!(
        world
            .status(&world.admin, "DELETE", &revoke, Value::Null)
            .await,
        204
    );
    assert_eq!(
        world
            .status(&world.admin, "DELETE", &revoke, Value::Null)
            .await,
        404
    );
    assert_eq!(
        world
            .status(&world.bob, "POST", &path(&id(&mine)), review)
            .await,
        403
    );
    assert!(
        world.server.get(&world.bob, &world.base).await["project_permissions"]
            .as_array()
            .unwrap()
            .is_empty()
    );
    world.server.stop().await;
}

/// Runs one statement on the server's database, for the rows no route can write.
async fn sql(world: &World, statement: &str, values: &[&str]) {
    let mut query = sqlx::query(sqlx::AssertSqlSafe(statement.to_owned()));
    for value in values {
        query = query.bind((*value).to_owned());
    }
    query.execute(world.server.database.pool()).await.unwrap();
}

async fn count(world: &World, statement: &str) -> i64 {
    sqlx::query_scalar(sqlx::AssertSqlSafe(statement.to_owned()))
        .fetch_one(world.server.database.pool())
        .await
        .unwrap()
}

impl World {
    fn workspace(&self) -> &str {
        self.base.rsplit('/').next().unwrap()
    }

    async fn user(&self, membership: &str) -> String {
        self.member(membership).await["user_id"]
            .as_str()
            .unwrap()
            .to_owned()
    }

    async fn grant(&self, project: &str, user: &str, permissions: &[&str]) -> u16 {
        self.status(
            &self.owner,
            "PUT",
            "/project-grants",
            json!({"project_id": project, "user_id": user, "permissions": permissions}),
        )
        .await
    }

    async fn sees(&self, session: &str, project: &str) -> bool {
        self.status(
            session,
            "GET",
            &format!("/projects/{project}/statuses"),
            Value::Null,
        )
        .await
            == 200
    }

    /// The status of each change of a project, with bodies that would pass for a manager.
    async fn project_changes(&self, session: &str, project: &str) -> Vec<(&'static str, u16)> {
        let path = |rest: &str| format!("/projects/{project}{rest}");
        let mut seen = Vec::new();
        for (name, method, rest, body) in [
            (
                "update",
                "PATCH",
                "".to_owned(),
                json!({"name": "Renamed", "key": "REN", "color": "#336699", "expected_version": 99}),
            ),
            (
                "delete",
                "DELETE",
                "?expected_version=99".to_owned(),
                Value::Null,
            ),
            (
                "add member",
                "POST",
                "/members".to_owned(),
                json!({"user_id": Id::new_v7().to_string()}),
            ),
            (
                "remove member",
                "DELETE",
                format!("/members/{}", Id::new_v7()),
                Value::Null,
            ),
            (
                "create status",
                "POST",
                "/statuses".to_owned(),
                json!({"name": "Review", "color": "#445566", "category": "started"}),
            ),
            (
                "reorder statuses",
                "POST",
                "/statuses/reorder".to_owned(),
                json!({"items": [{"id": Id::new_v7().to_string(), "expected_version": 0, "position": 0}]}),
            ),
            (
                "update status",
                "PATCH",
                format!("/statuses/{}", Id::new_v7()),
                json!({"name": "X", "description": "", "color": "#445566", "category": "started", "position": 0, "expected_version": 0}),
            ),
            (
                "delete status",
                "DELETE",
                format!("/statuses/{}?expected_version=0", Id::new_v7()),
                Value::Null,
            ),
            (
                "create label",
                "POST",
                "/labels".to_owned(),
                json!({"name": Id::new_v7().to_string(), "color": "#ff0000"}),
            ),
            (
                "update label",
                "PATCH",
                format!("/labels/{}", Id::new_v7()),
                json!({"name": "x", "color": "#ff0000", "expected_version": 0}),
            ),
            (
                "delete label",
                "DELETE",
                format!("/labels/{}?expected_version=0", Id::new_v7()),
                Value::Null,
            ),
            ("remove icon", "DELETE", "/icon".to_owned(), Value::Null),
        ] {
            seen.push((name, self.status(session, method, &path(&rest), body).await));
        }
        seen
    }
}

#[tokio::test]
async fn every_project_change_takes_projects_manage_of_that_project() {
    let world = World::new().await;
    let a = world.project("Alpha", "ALP", false).await.0;
    let b = world.project("Beta", "BET", false).await.0;
    let hidden = world.project("Hidden", "HID", true).await.0;
    let refused = |changes: Vec<(&'static str, u16)>, status: u16| {
        for (name, seen) in changes {
            assert_eq!(seen, status, "{name}");
        }
    };
    let allowed = |changes: Vec<(&'static str, u16)>| {
        for (name, seen) in changes {
            assert_ne!(seen, 403, "{name}");
        }
    };
    refused(world.project_changes(&world.bob, &a).await, 403);
    // What a member cannot see is missing, not forbidden.
    refused(world.project_changes(&world.bob, &hidden).await, 404);

    let bob = world.user(&world.bob_membership).await;
    assert_eq!(world.grant(&a, &bob, &["projects.manage"]).await, 204);
    allowed(world.project_changes(&world.bob, &a).await);
    refused(world.project_changes(&world.bob, &b).await, 403);
    refused(world.project_changes(&world.bob, &hidden).await, 404);

    // The other project permissions do not change the project.
    assert_eq!(
        world
            .grant(
                &a,
                &bob,
                &["comments.moderate", "tasks.purge", "projects.view_private"]
            )
            .await,
        204
    );
    refused(world.project_changes(&world.bob, &a).await, 403);

    // Workspace-wide: every project that the person sees, and no more.
    let role = world.create_role("Managers", &["projects.manage"]).await;
    world.assign(&world.alice_membership, &id(&role)).await;
    allowed(world.project_changes(&world.alice, &b).await);
    refused(world.project_changes(&world.alice, &hidden).await, 404);
    let alice = world.user(&world.alice_membership).await;
    assert_eq!(
        world
            .grant(&hidden, &alice, &["projects.view_private"])
            .await,
        204
    );
    allowed(world.project_changes(&world.alice, &hidden).await);
    world.server.stop().await;
}

#[tokio::test]
async fn work_in_a_project_stays_open_to_members() {
    let world = World::new().await;
    let (project, status) = world.project("Open", "OPN", false).await;
    for (path, body) in [
        (
            "/tasks".to_owned(),
            json!({"project_id": project, "status_id": status, "title": "Mine"}),
        ),
        (
            format!("/projects/{project}/milestones"),
            json!({"name": "M1", "description": ""}),
        ),
        (
            format!("/projects/{project}/cycles"),
            json!({"name": "C1", "starts_at": "2026-11-23T00:00:00Z", "ends_at": "2026-12-07T00:00:00Z"}),
        ),
        (
            "/projects".to_owned(),
            json!({"name": "Mine", "key": "MNE", "color": "#336699", "private": true}),
        ),
    ] {
        assert_eq!(
            world.status(&world.bob, "POST", &path, body).await,
            201,
            "{path}"
        );
    }
    world.server.stop().await;
}

#[tokio::test]
async fn a_direct_grant_shows_a_private_project_until_it_is_revoked() {
    let world = World::new().await;
    let (secret, status) = world.project("Secret", "SEC", true).await;
    let task = world
        .server
        .ok(
            &world.owner,
            "POST",
            &format!("{}/tasks", world.base),
            json!({"project_id": secret, "status_id": status, "title": "Zebra plan"}),
        )
        .await;
    let task_id = id(&task);
    let bob = world.user(&world.bob_membership).await;
    let views = async |expected: bool| {
        assert_eq!(world.sees(&world.bob, &secret).await, expected);
        let projects = world
            .server
            .get(&world.bob, &format!("{}/projects", world.base))
            .await;
        assert_eq!(projects.to_string().contains(&secret), expected);
        let tasks = world
            .server
            .get(
                &world.bob,
                &format!("{}/tasks?project_id={secret}", world.base),
            )
            .await;
        assert_eq!(tasks.to_string().contains(&task_id), expected);
        let found = world
            .server
            .get(&world.bob, &format!("{}/tasks?search=Zebra", world.base))
            .await;
        assert_eq!(found.to_string().contains(&task_id), expected);
        let read = if expected { 200 } else { 404 };
        for path in [
            format!("/tasks/{task_id}"),
            format!("/tasks/{task_id}/activity"),
            format!("/tasks/{task_id}/comments"),
            format!("/tasks/{task_id}/attachments"),
            format!("/tasks/{task_id}/relations"),
            format!("/tasks/{task_id}/linked-docs"),
            format!("/projects/{secret}/members"),
        ] {
            assert_eq!(
                world.status(&world.bob, "GET", &path, Value::Null).await,
                read,
                "{path}"
            );
        }
        // Who may be assigned or mentioned follows the same rule.
        let assigned = world
            .status(
                &world.owner,
                "PATCH",
                &format!("/tasks/{task_id}"),
                json!({"assignee_ids": [bob], "expected_version": world.server.get(&world.owner, &format!("{}/tasks/{task_id}", world.base)).await["version"]}),
            )
            .await;
        assert_eq!(assigned == 200, expected, "{assigned}");
        if expected {
            // Someone who is assigned already may stay, so the next check starts without them.
            let version = world
                .server
                .get(&world.owner, &format!("{}/tasks/{task_id}", world.base))
                .await["version"]
                .clone();
            assert_eq!(
                world
                    .status(
                        &world.owner,
                        "PATCH",
                        &format!("/tasks/{task_id}"),
                        json!({"assignee_ids": [], "expected_version": version})
                    )
                    .await,
                200
            );
        }
    };
    views(false).await;
    assert_eq!(
        world.grant(&secret, &bob, &["projects.view_private"]).await,
        204
    );
    views(true).await;
    // Seeing a project is not managing it.
    for (name, seen) in world.project_changes(&world.bob, &secret).await {
        assert_eq!(seen, 403, "{name}");
    }
    let revoke = format!("/project-grants/{secret}/{bob}");
    assert_eq!(
        world
            .status(&world.admin, "DELETE", &revoke, Value::Null)
            .await,
        204
    );
    views(false).await;

    // The same from a role, workspace-wide.
    let role = world
        .create_role("Auditor", &["projects.view_private"])
        .await;
    world.assign(&world.bob_membership, &id(&role)).await;
    views(true).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "DELETE",
                &format!("/roles/{}", id(&role)),
                Value::Null
            )
            .await,
        204
    );
    views(false).await;
    world.server.stop().await;
}

#[tokio::test]
async fn ids_of_another_workspace_give_nothing() {
    let world = World::new().await;
    let other = world
        .server
        .ok(
            &world.owner,
            "POST",
            "/api/v1/workspaces",
            json!({"name": "Other"}),
        )
        .await;
    let other_base = format!("/api/v1/workspaces/{}", id(&other));
    let (carol, carol_session) = world
        .server
        .person(&id(&other), "carol", Some("member"))
        .await;
    let other_project = world
        .server
        .ok(
            &world.owner,
            "POST",
            &format!("{other_base}/projects"),
            json!({"name": "Theirs", "key": "THR", "color": "#336699", "private": true}),
        )
        .await;
    let other_role = world
        .server
        .ok(
            &world.owner,
            "POST",
            &format!("{other_base}/roles"),
            json!({"name": "Other role", "permissions": ["audit.view", "projects.view_private"]}),
        )
        .await;
    let mine = world.project("Mine", "MNE", false).await.0;
    let bob = world.user(&world.bob_membership).await;

    // A role or a project of the other workspace, and a person of it.
    let version = world.version(&world.bob_membership).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "PUT",
                &format!("/members/{}/custom-role", world.bob_membership),
                json!({"role_id": id(&other_role), "expected_version": version})
            )
            .await,
        404
    );
    assert_eq!(
        world
            .grant(&id(&other_project), &bob, &["projects.manage"])
            .await,
        422
    );
    assert_eq!(
        world
            .grant(&mine, &carol.to_string(), &["projects.manage"])
            .await,
        422
    );
    for (method, path, body) in [
        (
            "PATCH",
            format!("/roles/{}", id(&other_role)),
            json!({"expected_version": 0, "name": "Mine now"}),
        ),
        ("DELETE", format!("/roles/{}", id(&other_role)), Value::Null),
        (
            "DELETE",
            format!("/project-grants/{}/{carol}", id(&other_project)),
            Value::Null,
        ),
    ] {
        assert_eq!(
            world.status(&world.owner, method, &path, body).await,
            404,
            "{path}"
        );
    }
    // Someone of the other workspace reaches nothing here.
    for (method, path, body) in [
        ("GET", "/roles".to_owned(), Value::Null),
        ("GET", "/project-grants".to_owned(), Value::Null),
        (
            "POST",
            "/roles".to_owned(),
            json!({"name": "X", "permissions": []}),
        ),
    ] {
        assert_eq!(
            world.status(&carol_session, method, &path, body).await,
            404,
            "{path}"
        );
    }

    // Rows that no route writes: a role of another workspace gives nothing.
    sql(
        &world,
        "UPDATE memberships SET custom_role_id = $1 WHERE id = $2",
        &[&id(&other_role), &world.bob_membership],
    )
    .await;
    assert!(world.permissions(&world.bob).await.is_empty());
    let hidden = world.project("Hidden", "HID", true).await.0;
    assert!(!world.sees(&world.bob, &hidden).await);
    // Nor does a role's project row of another workspace.
    let role = world.create_role("Local", &[]).await;
    world.assign(&world.bob_membership, &id(&role)).await;
    sql(
        &world,
        "INSERT INTO workspace_role_projects (role_id, project_id, permission) VALUES ($1, $2, 'projects.manage')",
        &[&id(&role), &id(&other_project)],
    )
    .await;
    assert!(
        world.server.get(&world.bob, &world.base).await["project_permissions"]
            .as_array()
            .unwrap()
            .is_empty()
    );
    world.server.stop().await;
}

#[tokio::test]
async fn guests_bots_and_suspended_people_hold_no_grant_whatever_the_rows_say() {
    let world = World::new().await;
    let (secret, _) = world.project("Secret", "SEC", true).await;
    let workspace = world.workspace().to_owned();
    let (guest, guest_session) = world
        .server
        .person(&workspace, "guest", Some("guest"))
        .await;
    let (bot, bot_session) = world.server.person(&workspace, "bot", Some("member")).await;
    sql(
        &world,
        "INSERT INTO agent_bot (id, user_id) VALUES (1, $1) ON CONFLICT (id) DO UPDATE SET user_id = excluded.user_id",
        &[&bot.to_string()],
    )
    .await;
    let role = world
        .create_role(
            "All",
            &[
                "projects.view_private",
                "projects.manage",
                "audit.view",
                "chat.manage",
            ],
        )
        .await;
    for person in [guest, bot] {
        assert_eq!(
            world
                .grant(&secret, &person.to_string(), &["projects.manage"])
                .await,
            422
        );
        let membership: String = sqlx::query_scalar(
            "SELECT id FROM memberships WHERE workspace_id = $1 AND user_id = $2",
        )
        .bind(&workspace)
        .bind(person.to_string())
        .fetch_one(world.server.database.pool())
        .await
        .unwrap();
        assert_eq!(
            world
                .status(
                    &world.owner,
                    "PUT",
                    &format!("/members/{membership}/custom-role"),
                    json!({"role_id": id(&role), "expected_version": 0})
                )
                .await,
            422
        );
        // Rows that no route writes.
        sql(
            &world,
            "UPDATE memberships SET custom_role_id = $1 WHERE id = $2",
            &[&id(&role), &membership],
        )
        .await;
        for permission in ["projects.view_private", "projects.manage"] {
            sql(
                &world,
                "INSERT INTO member_project_grants (project_id, workspace_id, user_id, permission) VALUES ($1, $2, $3, $4)",
                &[&secret, &workspace, &person.to_string(), permission],
            )
            .await;
        }
    }
    for session in [&guest_session, &bot_session] {
        let record = world.server.get(session, &world.base).await;
        assert_eq!(record["permissions"], json!([]));
        assert_eq!(record["project_permissions"], json!([]));
        assert!(!world.sees(session, &secret).await);
        assert!([403, 404].contains(&world.status(session, "GET", "/audit", Value::Null).await));
    }
    assert_eq!(
        world
            .status(&guest_session, "GET", "/projects", Value::Null)
            .await,
        404
    );

    // A suspended member: nothing while suspended (they cannot be assigned either), the same after.
    world.assign(&world.bob_membership, &id(&role)).await;
    assert!(world.sees(&world.bob, &secret).await);
    let bob = world.user(&world.bob_membership).await;
    let suspend = async |suspended: bool| {
        assert_eq!(
            world
                .status(
                    &world.owner,
                    "POST",
                    &format!("/members/{}/suspension", world.bob_membership),
                    json!({"suspended": suspended})
                )
                .await,
            204
        );
    };
    suspend(true).await;
    assert!(!world.sees(&world.bob, &secret).await);
    assert_eq!(world.grant(&secret, &bob, &["projects.manage"]).await, 422);
    let version = world.version(&world.bob_membership).await;
    // Taking the role away works while they are suspended.
    assert_eq!(
        world
            .status(
                &world.owner,
                "PUT",
                &format!("/members/{}/custom-role", world.bob_membership),
                json!({"role_id": null, "expected_version": version})
            )
            .await,
        204
    );
    suspend(false).await;
    let session = IdentityRepository::new(world.server.database.clone())
        .create_session(
            &AuthenticatedUser {
                id: bob.parse().unwrap(),
                email: "bob@example.com".to_owned(),
                display_name: "bob".to_owned(),
            },
            TimestampMillis::now(),
        )
        .await
        .unwrap()
        .token;
    assert!(world.permissions(&session).await.is_empty());
    assert!(!world.sees(&session, &secret).await);
    world.server.stop().await;
}

#[tokio::test]
async fn grants_end_with_the_member_role_and_with_the_membership() {
    let world = World::new().await;
    let (project, _) = world.project("Open", "OPN", false).await;
    let role = world.create_role("Role", &["audit.view"]).await;
    let bob = world.user(&world.bob_membership).await;
    let path = format!("/members/{}", world.bob_membership);
    let rows = async || {
        (
            count(&world, "SELECT COUNT(*) FROM member_project_grants").await,
            count(
                &world,
                "SELECT COUNT(*) FROM memberships WHERE custom_role_id IS NOT NULL",
            )
            .await,
        )
    };
    let give = async || {
        world.assign(&world.bob_membership, &id(&role)).await;
        assert_eq!(world.grant(&project, &bob, &["projects.manage"]).await, 204);
        assert_eq!(rows().await, (1, 1));
    };
    let change = async |role: &str| {
        let version = world.version(&world.bob_membership).await;
        assert_eq!(
            world
                .status(
                    &world.owner,
                    "PATCH",
                    &path,
                    json!({"role": role, "expected_version": version})
                )
                .await,
            204
        );
    };
    give().await;
    change("admin").await;
    assert_eq!(rows().await, (0, 0));
    change("member").await;
    assert!(world.permissions(&world.bob).await.is_empty());

    // A guest who becomes a member starts without old rows.
    give().await;
    sql(
        &world,
        "UPDATE memberships SET role = 'guest' WHERE id = $1",
        &[&world.bob_membership],
    )
    .await;
    change("member").await;
    assert_eq!(rows().await, (0, 0));

    // Leaving takes the rows along; joining again starts without them.
    give().await;
    let version = world.version(&world.bob_membership).await;
    assert_eq!(
        world
            .status(
                &world.bob,
                "DELETE",
                &format!("{path}?expected_version={version}"),
                Value::Null
            )
            .await,
        204
    );
    assert_eq!(rows().await, (0, 0));
    sql(
        &world,
        "INSERT INTO memberships (id, workspace_id, user_id, role, version, created_at, updated_at) VALUES ($1, $2, $3, 'member', 0, 0, 0)",
        &[&Id::new_v7().to_string(), world.workspace(), &bob],
    )
    .await;
    assert!(world.permissions(&world.bob).await.is_empty());

    // The new owner and the old one hold no rows.
    world.assign(&world.alice_membership, &id(&role)).await;
    let alice = world.user(&world.alice_membership).await;
    assert_eq!(world.grant(&project, &alice, &["tasks.purge"]).await, 204);
    let workspace = world.server.get(&world.owner, &world.base).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "POST",
                "/transfer-ownership",
                json!({
                    "membership_id": world.alice_membership,
                    "membership_version": world.version(&world.alice_membership).await,
                    "expected_version": workspace["version"],
                })
            )
            .await,
        204
    );
    assert_eq!(rows().await, (0, 0));

    // A project that is deleted for good, and a deleted role, take their rows along.
    let carol = world.user(&world.bob_membership_again().await).await;
    assert_eq!(
        world
            .status(
                &world.alice,
                "PUT",
                "/project-grants",
                json!({"project_id": project, "user_id": carol, "permissions": ["projects.manage"]})
            )
            .await,
        204
    );
    world
        .server
        .ok(
            &world.alice,
            "PATCH",
            &format!("{}/roles/{}", world.base, id(&role)),
            json!({"expected_version": 0, "project_grants": [{"project_id": project, "permissions": ["tasks.purge"]}]}),
        )
        .await;
    for path in [
        format!("/projects/{project}?expected_version=0"),
        format!("/projects/{project}/permanent"),
    ] {
        assert_eq!(
            world
                .status(&world.alice, "DELETE", &path, Value::Null)
                .await,
            204,
            "{path}"
        );
    }
    assert_eq!(rows().await.0, 0);
    assert_eq!(
        count(&world, "SELECT COUNT(*) FROM workspace_role_projects").await,
        0
    );
    world.server.stop().await;
}

impl World {
    /// Bob's membership after he joined again.
    async fn bob_membership_again(&self) -> String {
        let members = self
            .server
            .get(&self.owner, &format!("{}/members", self.base))
            .await;
        members["items"]
            .as_array()
            .unwrap()
            .iter()
            .find(|member| member["display_name"] == "bob")
            .map(id)
            .unwrap()
    }
}

#[tokio::test]
async fn a_permission_reaches_only_the_projects_its_holder_sees() {
    let world = World::new().await;
    let open = world.project("Open", "OPN", false).await;
    let secret = world.project("Secret", "SEC", true).await;
    let gone = world.project("Gone secret", "GON", true).await;
    world.trashed_task(&open).await;
    let hidden_task = world.trashed_task(&secret).await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "DELETE",
                &format!("/projects/{}?expected_version=0", gone.0),
                Value::Null
            )
            .await,
        204
    );
    let role = world
        .create_role(
            "Cleaner",
            &[
                "pages.purge",
                "label_rules.manage",
                "integrations.manage",
                "workspace.update",
            ],
        )
        .await;
    world.assign(&world.bob_membership, &id(&role)).await;

    // Emptying the trash leaves what the person does not see.
    let emptied = world
        .server
        .ok(
            &world.bob,
            "POST",
            &format!("{}/tasks/trash/empty", world.base),
            json!({}),
        )
        .await;
    assert_eq!(emptied["purged_tasks"], 1);
    assert_eq!(emptied["purged_projects"], 0);
    assert_eq!(
        world
            .status(
                &world.owner,
                "GET",
                &format!("/tasks/trash/{hidden_task}"),
                Value::Null
            )
            .await,
        200
    );
    // Label rules and support mailboxes of a project that the person does not see are missing.
    for (project, status) in [(&open.0, 200), (&secret.0, 404)] {
        assert_eq!(
            world
                .status(
                    &world.bob,
                    "GET",
                    &format!("/projects/{project}/label-rules"),
                    Value::Null
                )
                .await,
            status
        );
    }
    // The files of the workspace name every project: not for `workspace.update`.
    let storage = world
        .server
        .get(&world.bob, &format!("{}/storage", world.base))
        .await;
    assert_eq!(storage["largest_files"], json!([]));
    assert_eq!(storage["file_count"], 0);
    assert_eq!(
        world
            .status(
                &world.bob,
                "DELETE",
                &format!("/storage/files/{}", Id::new_v7()),
                Value::Null
            )
            .await,
        403
    );
    // The agent's settings stay with owners and admins.
    for (method, path, body) in [
        ("PUT", "/agent", json!({"instructions": "x"})),
        (
            "POST",
            "/agents",
            json!({"name": "Spy", "instructions": "x"}),
        ),
        ("GET", "/agent-integrations", Value::Null),
        ("GET", "/api-tokens", Value::Null),
    ] {
        let seen = world.status(&world.bob, method, path, body).await;
        assert!([403, 404, 422].contains(&seen), "{method} {path}: {seen}");
        assert_ne!(seen, 200);
    }
    world.server.stop().await;
}

#[tokio::test]
async fn a_token_follows_its_creators_rights_of_the_moment() {
    let world = World::new().await;
    let (project, _) = world.project("Open", "OPN", false).await;
    let token = world
        .server
        .ok(
            &world.admin,
            "POST",
            &format!("{}/api-tokens", world.base),
            json!({"name": "CI", "all_projects": true, "scopes": ["tasks:read", "tasks:write", "tasks:manage"]}),
        )
        .await["token"]
        .as_str()
        .unwrap()
        .to_owned();
    let create = async |name: &str| {
        world
            .server
            .http
            .post(format!(
                "{}{}/projects/{project}/statuses",
                world.server.base,
                world.base.replace("/api/v1/", "/api/public/v1/")
            ))
            .bearer_auth(&token)
            .json(&json!({"name": name, "category": "started"}))
            .send()
            .await
            .unwrap()
            .status()
            .as_u16()
    };
    assert_eq!(create("As admin").await, 201);
    let members = world
        .server
        .get(&world.owner, &format!("{}/members", world.base))
        .await;
    let admin = members["items"]
        .as_array()
        .unwrap()
        .iter()
        .find(|member| member["display_name"] == "admin")
        .unwrap()
        .clone();
    assert_eq!(
        world
            .status(
                &world.owner,
                "PATCH",
                &format!("/members/{}", id(&admin)),
                json!({"role": "member", "expected_version": admin["version"]})
            )
            .await,
        204
    );
    assert_eq!(create("As member").await, 403);
    let user = admin["user_id"].as_str().unwrap();
    assert_eq!(world.grant(&project, user, &["projects.manage"]).await, 204);
    assert_eq!(create("With a grant").await, 201);
    assert_eq!(
        world
            .status(
                &world.owner,
                "DELETE",
                &format!("/project-grants/{project}/{user}"),
                Value::Null
            )
            .await,
        204
    );
    assert_eq!(create("Without it").await, 403);
    // A token never manages roles or grants.
    for path in ["roles", "project-grants"] {
        let response = world
            .server
            .http
            .get(format!("{}{}/{path}", world.server.base, world.base))
            .bearer_auth(&token)
            .send()
            .await
            .unwrap();
        assert_eq!(response.status().as_u16(), 401, "{path}");
    }
    world.server.stop().await;
}

#[tokio::test]
async fn a_service_account_creates_projects_without_a_creator_or_grant() {
    let world = World::new().await;
    let token = world
        .server
        .ok(
            &world.admin,
            "POST",
            &format!("{}/api-tokens", world.base),
            json!({"name": "Bot", "all_projects": true, "scopes": ["tasks:read", "tasks:write"], "service_account": true}),
        )
        .await["token"]
        .as_str()
        .unwrap()
        .to_owned();
    let response = world
        .server
        .http
        .post(format!(
            "{}{}/projects",
            world.server.base,
            world.base.replace("/api/v1/", "/api/public/v1/")
        ))
        .bearer_auth(&token)
        .json(&json!({"name": "Made by a bot", "key": "BOT", "color": "#336699"}))
        .send()
        .await
        .unwrap();
    assert_eq!(response.status().as_u16(), 201);
    let made: Value = response.json().await.unwrap();
    let creators: Option<String> =
        sqlx::query_scalar("SELECT created_by FROM projects WHERE id = $1")
            .bind(id(&made))
            .fetch_one(world.server.database.pool())
            .await
            .unwrap();
    assert_eq!(creators, None);
    assert_eq!(
        count(&world, "SELECT COUNT(*) FROM member_project_grants").await,
        0
    );
    world.server.stop().await;
}

#[tokio::test]
async fn a_private_project_member_may_leave_but_not_change_the_list() {
    let world = World::new().await;
    let (secret, _) = world.project("Secret", "SEC", true).await;
    let bob = world.user(&world.bob_membership).await;
    let alice = world.user(&world.alice_membership).await;
    for user in [&bob, &alice] {
        assert_eq!(
            world
                .status(
                    &world.owner,
                    "POST",
                    &format!("/projects/{secret}/members"),
                    json!({"user_id": user})
                )
                .await,
            201
        );
    }
    let remove = |user: &str| format!("/projects/{secret}/members/{user}");
    assert_eq!(
        world
            .status(&world.bob, "DELETE", &remove(&alice), Value::Null)
            .await,
        403
    );
    assert_eq!(
        world
            .status(&world.bob, "DELETE", &remove(&bob), Value::Null)
            .await,
        204
    );
    assert!(!world.sees(&world.bob, &secret).await);
    world.server.stop().await;
}

#[tokio::test]
async fn a_rights_change_reaches_open_apps_and_the_audit_log() {
    let world = World::new().await;
    let (project, _) = world.project("Open", "OPN", false).await;
    let workspace: Id = world.workspace().parse().unwrap();
    let bob = world.user(&world.bob_membership).await;
    let newest = async || {
        orbit_server::realtime::replay(&world.server.database, workspace, None)
            .await
            .unwrap()
            .sequence
            .parse::<i64>()
            .unwrap()
    };
    let changed = async |after: i64| {
        orbit_server::realtime::replay(&world.server.database, workspace, Some(after))
            .await
            .unwrap()
            .workspaces_changed
    };
    let before = newest().await;
    assert!(!changed(before).await);
    let role = world.create_role("Role", &["audit.view"]).await;
    assert!(changed(before).await);
    let before = newest().await;
    world.assign(&world.bob_membership, &id(&role)).await;
    assert!(changed(before).await);
    let before = newest().await;
    assert_eq!(world.grant(&project, &bob, &["projects.manage"]).await, 204);
    assert!(changed(before).await);
    let before = newest().await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "DELETE",
                &format!("/project-grants/{project}/{bob}"),
                Value::Null
            )
            .await,
        204
    );
    assert!(changed(before).await);
    let before = newest().await;
    assert_eq!(
        world
            .status(
                &world.owner,
                "DELETE",
                &format!("/roles/{}", id(&role)),
                Value::Null
            )
            .await,
        204
    );
    assert!(changed(before).await);

    let audit = world
        .server
        .get(&world.owner, &format!("{}/audit?limit=100", world.base))
        .await;
    let actions: Vec<&str> = audit["items"]
        .as_array()
        .unwrap()
        .iter()
        .filter_map(|event| event["action"].as_str())
        .collect();
    for action in [
        "role.created",
        "role.deleted",
        "membership.custom_role_changed",
        "project_grant.set",
        "project_grant.revoked",
    ] {
        assert!(actions.contains(&action), "{action}: {actions:?}");
    }
    world.server.stop().await;
}

#[tokio::test]
async fn parallel_role_changes_leave_no_rights_behind() {
    let world = World::new().await;
    for round in 0..8 {
        let role = world
            .create_role(&format!("Role {round}"), &["audit.view"])
            .await;
        let version = world.version(&world.bob_membership).await;
        let role_path = format!("/roles/{}", id(&role));
        let assign_path = format!("/members/{}/custom-role", world.bob_membership);
        let member_path = format!("/members/{}", world.bob_membership);
        let (deleted, assigned, promoted) = tokio::join!(
            world.status(&world.owner, "DELETE", &role_path, Value::Null),
            world.status(
                &world.owner,
                "PUT",
                &assign_path,
                json!({"role_id": id(&role), "expected_version": version})
            ),
            world.status(
                &world.admin,
                "PATCH",
                &member_path,
                json!({"role": "admin", "expected_version": version})
            ),
        );
        assert_eq!(deleted, 204);
        assert!([204, 404, 409, 422].contains(&assigned), "{assigned}");
        assert!([204, 409].contains(&promoted), "{promoted}");
        // The role is gone, so nobody holds it, and an admin holds no row.
        assert_eq!(
            count(
                &world,
                "SELECT COUNT(*) FROM memberships WHERE custom_role_id IS NOT NULL",
            )
            .await,
            0
        );
        let member = world.member(&world.bob_membership).await;
        if member["role"] == "admin" {
            assert_eq!(
                world
                    .status(
                        &world.owner,
                        "PATCH",
                        &member_path,
                        json!({"role": "member", "expected_version": member["version"]})
                    )
                    .await,
                204
            );
        }
        assert!(world.permissions(&world.bob).await.is_empty());
    }
    world.server.stop().await;
}

#[tokio::test]
async fn chat_managers_by_role_handle_reports_and_members_do_not() {
    let world = World::new().await;
    assert_eq!(
        world
            .status(&world.bob, "GET", "/chat/reports", Value::Null)
            .await,
        403
    );
    let role = world.create_role("Moderator", &["chat.manage"]).await;
    world.assign(&world.bob_membership, &id(&role)).await;
    assert_eq!(
        world
            .status(&world.bob, "GET", "/chat/reports", Value::Null)
            .await,
        200
    );
    world.server.stop().await;
}

/// A custom role may hold `integrations.manage` without seeing private projects: its webhooks
/// cover only the projects its holder sees, so task events of a private project never reach a
/// URL that someone outside the project chose.
#[tokio::test]
async fn a_webhook_manager_subscribes_only_projects_they_see() {
    let world = World::new().await;
    let role = world.create_role("Integrations", &["integrations.manage"]).await;
    world.assign(&world.alice_membership, &id(&role)).await;
    let projects = format!("{}/projects", world.base);
    let general = world.server.get(&world.owner, &projects).await["items"][0]["id"]
        .as_str()
        .unwrap()
        .to_owned();
    let secret = id(&world
        .server
        .ok(
            &world.owner,
            "POST",
            &projects,
            json!({"name": "Secret", "key": "SEC", "color": "#336699", "private": true}),
        )
        .await);
    let webhooks = format!("{}/webhooks", world.base);
    let body = |project: &str| {
        json!({
            "name": "Hook",
            "url": "https://hooks.example.com/orbit",
            "event_types": ["task.created"],
            "project_ids": [project],
        })
    };
    let (status, problem) = world
        .server
        .call(&world.alice, "POST", &webhooks, Some(&body(&secret)))
        .await;
    assert_eq!((status, problem["detail"].as_str()), (422, Some("project_ids")));
    assert_eq!(
        world.server.status(&world.alice, "POST", &webhooks, body(&general)).await,
        201
    );
    // the owner sees the private project
    assert_eq!(
        world.server.status(&world.owner, "POST", &webhooks, body(&secret)).await,
        201
    );
    // a plain member manages no webhooks
    assert_eq!(world.server.status(&world.bob, "GET", &webhooks, Value::Null).await, 403);
    world.server.stop().await;
}
