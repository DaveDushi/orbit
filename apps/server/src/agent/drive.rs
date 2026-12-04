//! Orbit Drive for the team agent: `POST /api/v1/workspaces/{id}/agent-tools/drive`, for agent
//! sessions of the driver of a running thread only (as `/agent-tools/call`). It runs the Drive tools
//! of MCP clients (`crate::mcp_drive`) as the driver, so every Drive permission of that person
//! applies. Agent sessions cannot reach the normal Drive routes (`super::scope`): this route is
//! the agent's only way into Drive.
//!
//! Two actions run only after the driver answered "yes" in the thread (`super::integrations::approve`,
//! one approval for one run of exactly these arguments): `drive_trash` (a list of files and folders, one
//! approval for the whole list, restorable for 30 days) and `drive_share` (a public link without a password).
//! The audit log keeps who approved them. `drive_trash` runs the web's own move to the trash
//! (`DriveRepository::trash`, a folder with everything in it) for each item, as the driver.
//! There is no tool to delete forever, empty the trash, restore, or turn off a link.
//!
//! Four tools are for the agent's media sandbox only (`apps/agent/src/media.ts`), and the model never sees their URLs:
//! `drive_fetch` signs a 5-minute download URL of a file the driver can see, and `drive_upload_begin`,
//! `drive_upload_complete` and `drive_upload_cancel` save a result as a new file. A save never replaces a file.

use axum::extract::{Extension, Path, State};
use axum::http::{HeaderMap, Uri};
use axum::routing::post;
use axum::{Json, Router};
use orbit_platform::{Database, Id, RequestId, TimestampMillis};
use serde::Deserialize;
use serde_json::{Map, Value, json};

use super::AgentState;
use super::integrations::{
    Approval, Approves, canonical, driver, hash, require_running, unavailable,
};
use super::jobs::approve_in_job;
use crate::audit::{self, AuditOutcome};
use crate::drive::{DOWNLOAD_URL_LIFETIME, DriveService, StartUpload};
use crate::mcp_drive::{self, Outcome};
use crate::repositories::drive::{
    DriveError, DriveNode, DriveNodeDetail, DriveNodeKind, OnConflict,
};
use crate::repositories::drive_shares::DriveShareRepository;
use crate::task_routes::ApiError;

type RequestIdExtension = Option<Extension<RequestId>>;

/// Tools that run without an approval: they read, or change what the driver asked for.
const TOOLS: [&str; 8] = [
    "drive_list",
    "drive_search",
    "drive_info",
    "drive_read",
    "drive_create_folder",
    "drive_upload_text",
    "drive_move",
    "drive_rename",
];

/// The sandbox tools ([`media`]).
/// The Drive tools that change nothing: the only ones a dry run (a routine's test run) runs.
const READ_TOOLS: [&str; 5] = [
    "drive_list",
    "drive_search",
    "drive_info",
    "drive_read",
    "drive_fetch",
];

const MEDIA_TOOLS: [&str; 4] = [
    "drive_fetch",
    "drive_upload_begin",
    "drive_upload_complete",
    "drive_upload_cancel",
];

/// The largest file the agent copies into its sandbox or saves from it.
pub const MAX_MEDIA_BYTES: i64 = 1024 * 1024 * 1024;

/// The Drive service, the file parser and the public origin of share links.
#[derive(Clone)]
pub(crate) struct AgentDrive {
    pub(crate) service: crate::drive::DriveService,
    pub(crate) reader: crate::file_content::FileReader,
    pub(crate) public_origin: String,
}

pub fn router(state: AgentState) -> Router {
    Router::new()
        .route(
            "/api/v1/workspaces/{workspace_id}/agent-tools/drive",
            post(call),
        )
        .with_state(state)
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct CallBody {
    tool: String,
    #[serde(default)]
    arguments: Map<String, Value>,
    /// The thread of the run: approvals belong to it.
    conversation_id: String,
    root_message_id: Option<String>,
    /// A write of a job's script: it runs without a new "yes" inside that job (`super::jobs`).
    #[serde(default)]
    job: Option<super::jobs::JobRef>,
}

/// A Drive write, as a job is checked against it: only its tool counts.
fn drive_call(tool: &str) -> super::jobs::JobCall<'_> {
    super::jobs::JobCall {
        tool,
        method: None,
        path: None,
        query: false,
        body: None,
    }
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct FetchArgs {
    node_id: String,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct UploadArgs {
    parent_id: Option<String>,
    name: String,
    size: i64,
    mime: Option<String>,
    /// `fail` (default) or `rename`; never `replace`.
    #[serde(default)]
    on_conflict: OnConflict,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct UploadIdArgs {
    upload_id: String,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct TrashArgs {
    node_ids: Vec<String>,
}

/// The most files and folders one `drive_trash` call (one approval) moves.
const MAX_TRASH: usize = 50;

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct ShareArgs {
    node_id: String,
    /// 1 to 365; absent: the link works until someone turns it off.
    expires_in_days: Option<i64>,
}

fn answer(outcome: Outcome) -> Json<Value> {
    Json(match outcome {
        Outcome::Data(label, value) => json!({ "status": "ok", "label": label, "result": value }),
        Outcome::Failed(detail) => json!({ "status": "failed", "detail": detail }),
        // The sidecar's code mode gets text only: the facts, and the agent looks at the image with view_image.
        Outcome::Image(value, _, _) => {
            json!({ "status": "ok", "label": "drive:file", "result": value })
        }
    })
}

fn refused(detail: &str) -> Json<Value> {
    Json(json!({ "status": "refused", "detail": detail }))
}

/// The item as the driver reads it in the approval question: kind and path.
fn about(detail: &DriveNodeDetail) -> (&'static str, String) {
    let path = detail
        .path
        .iter()
        .map(|crumb| crumb.name.as_str())
        .chain([detail.node.name.as_str()])
        .collect::<Vec<_>>()
        .join("/");
    match detail.node.kind {
        DriveNodeKind::Folder => ("folder", path),
        DriveNodeKind::File => ("file", path),
    }
}

/// The exact public link, as the driver approves it.
fn describe_share(detail: &DriveNodeDetail, expires_in_days: Option<i64>) -> String {
    let (kind, path) = about(detail);
    let everything = if kind == "folder" {
        ", with everything in it,"
    } else {
        ""
    };
    let until = expires_in_days.map_or_else(
        || "until someone turns the link off".to_owned(),
        |days| format!("for {days} days"),
    );
    format!(
        "Orbit Drive: make a public link to the {kind} \"{path}\" (id {}). Anyone with the link can open it{everything} without signing in, {until}.",
        detail.node.id
    )
}

// An axum handler: each extractor is one argument.
#[allow(clippy::too_many_arguments)]
async fn call(
    State(state): State<AgentState>,
    Path(workspace_id): Path<String>,
    headers: HeaderMap,
    uri: Uri,
    request_id: RequestIdExtension,
    custom: Option<Extension<super::profiles::AgentTools>>,
    dry: Option<Extension<super::scope::DryRun>>,
    Json(body): Json<CallBody>,
) -> Result<Json<Value>, ApiError> {
    let (user, workspace_id, _role) =
        driver(&state, &headers, &workspace_id, &uri, &request_id).await?;
    // A custom agent runs only the Drive tools it has.
    if let Some(Extension(super::profiles::AgentTools(tools))) = &custom
        && !super::profiles::drive_tool_allowed(tools, &body.tool)
    {
        return Ok(refused(
            "This agent's tools do not include this Drive action.",
        ));
    }
    let database = state.database();
    let thread = (
        body.conversation_id.as_str(),
        body.root_message_id.as_deref(),
    );
    require_running(database, (workspace_id, user), thread, &uri, &request_id).await?;
    let Some(drive) = &state.drive else {
        return Ok(refused("Drive is not available on this server."));
    };
    let tool = body.tool.as_str();
    // A test run reads Drive, and only says what it would change.
    if dry.is_some() && !READ_TOOLS.contains(&tool) {
        return Ok(Json(json!({
            "status": "dry_run",
            "action": format!("Drive: {tool} {}", Value::Object(body.arguments.clone())),
        })));
    }
    // `replace` would move the old file to the trash, which needs an approval.
    if tool == "drive_upload_text" && body.arguments.get("on_conflict") == Some(&json!("replace")) {
        return Ok(refused(
            "A text file cannot replace a file; use another name or on_conflict rename.",
        ));
    }
    if MEDIA_TOOLS.contains(&tool) {
        return Ok(media(&drive.service, (workspace_id, user), tool, &body.arguments).await);
    }
    if TOOLS.contains(&tool) {
        return Ok(
            match mcp_drive::run(
                &drive.service,
                &drive.reader,
                (workspace_id, user),
                tool,
                &body.arguments,
            )
            .await
            {
                Ok(outcome) => answer(outcome),
                Err(error) => refused(&error.message),
            },
        );
    }
    if tool == "drive_trash" {
        return trash(
            drive,
            database,
            (workspace_id, user),
            &body,
            &uri,
            &request_id,
        )
        .await;
    }
    if tool != "drive_share" {
        return Ok(refused("Unknown Drive tool."));
    }
    let raw = Value::Object(body.arguments.clone());
    let (node, expires_in_days) = match serde_json::from_value::<ShareArgs>(raw.clone()) {
        Ok(args)
            if args
                .expires_in_days
                .is_none_or(|days| (1..=365).contains(&days)) =>
        {
            (args.node_id, args.expires_in_days)
        }
        _ => {
            return Ok(refused(
                "Give node_id, and expires_in_days from 1 to 365 or none.",
            ));
        }
    };
    let Ok(node_id) = node.parse::<Id>() else {
        return Ok(answer(DriveError::NotFound.into()));
    };
    // Only what the driver can see is described, so nobody is asked about an item they cannot reach.
    let detail = match drive
        .service
        .repository()
        .node(workspace_id, user, node_id)
        .await
    {
        Ok(detail) => detail,
        Err(error) => return Ok(answer(error.into())),
    };
    if state.app_key.is_none() {
        return Ok(refused(
            "Public links are off on this server (it has no app key).",
        ));
    }
    let workspace = workspace_id.to_string();
    let approval = approve_in_job(
        database,
        body.job.as_ref(),
        Approves::Drive(&workspace),
        user,
        thread,
        drive_call(tool),
        &hash(&canonical(&raw)),
    )
    .await
    .map_err(unavailable(&uri, &request_id))?;
    let approval = match approval {
        Ok(approval) => approval,
        Err(detail) => return Ok(refused(&detail)),
    };
    let approval_id = match approval {
        Approval::Needed { id, expires_at } => {
            return Ok(Json(json!({
                "status": "approval_required",
                "approval_id": id,
                "action": describe_share(&detail, expires_in_days),
                "expires_at": expires_at,
            })));
        }
        Approval::Granted { id } => id,
    };
    let request = request_id
        .as_ref()
        .map_or("agent-drive", |Extension(id)| id.as_str());
    let now = TimestampMillis::now();
    let (token, token_hash) = crate::drive_share_routes::new_token();
    let expires_at = expires_in_days
        .map(|days| TimestampMillis::from_millis(now.as_millis() + days * 24 * 60 * 60 * 1_000));
    let outcome = match DriveShareRepository::new(database.clone())
        .create(
            workspace_id,
            user,
            node_id,
            &token_hash,
            expires_at,
            None,
            request,
            now,
        )
        .await
    {
        Ok(share) => Outcome::Data(
            "drive:share".to_owned(),
            json!({
                "url": format!("{}/s/{token}", drive.public_origin.trim_end_matches('/')),
                "share_id": share.id,
                "expires_at": share.expires_at,
            }),
        ),
        Err(error) => error.into(),
    };
    record(
        database,
        (workspace_id, user, node_id),
        &outcome,
        request,
        json!({
            "tool": tool,
            "approval_id": approval_id,
            "approved_by": user.to_string(),
            "conversation_id": body.conversation_id,
            "root_message_id": body.root_message_id,
        }),
    )
    .await;
    Ok(answer(outcome))
}

/// One item of a `drive_trash` call as the driver sees it now.
struct TrashItem {
    detail: DriveNodeDetail,
    /// Live files inside a folder at any depth (the web's count of the folder's files); 0 for a file.
    files: i64,
    /// Inside a folder of the same list: it goes to the trash with that folder.
    inside: bool,
}

impl TrashItem {
    fn line(&self) -> String {
        let (kind, path) = about(&self.detail);
        let along = match (self.detail.node.kind, self.files) {
            (DriveNodeKind::File, _) => String::new(),
            (DriveNodeKind::Folder, 0) => ", no files in it".to_owned(),
            (DriveNodeKind::Folder, 1) => ", with the 1 file in it".to_owned(),
            (DriveNodeKind::Folder, n) => format!(", with the {n} files in it"),
        };
        let inside = if self.inside {
            " (inside a folder above)"
        } else {
            ""
        };
        format!(
            "- {kind} \"{path}\"{along}{inside} (id {})",
            self.detail.node.id
        )
    }

    fn view(&self) -> Value {
        let (kind, path) = about(&self.detail);
        json!({ "kind": kind, "id": self.detail.node.id, "path": path, "files": self.files })
    }
}

/// `drive_trash`: the listed files and folders to the trash after one yes for the whole list. Every id must be an
/// item the driver can see now, or nothing is asked and nothing moves.
async fn trash(
    drive: &AgentDrive,
    database: &Database,
    (workspace_id, user): (Id, Id),
    body: &CallBody,
    uri: &Uri,
    request_id: &RequestIdExtension,
) -> Result<Json<Value>, ApiError> {
    let raw = Value::Object(body.arguments.clone());
    let Ok(args) = serde_json::from_value::<TrashArgs>(raw.clone()) else {
        return Ok(refused(
            "Give only node_ids (a list of Drive file and folder ids).",
        ));
    };
    let mut ids = Vec::with_capacity(args.node_ids.len());
    for text in &args.node_ids {
        match text.trim().parse::<Id>() {
            Ok(id) if !ids.contains(&id) => ids.push(id),
            _ => return Ok(refused("Give valid Drive ids, each one once.")),
        }
    }
    if ids.is_empty() || ids.len() > MAX_TRASH {
        return Ok(refused(
            "Give from 1 to 50 Drive files and folders in one call.",
        ));
    }
    let repository = drive.service.repository();
    // Only what the driver can see is described, so nobody is asked about an item they cannot reach.
    let mut items = Vec::with_capacity(ids.len());
    let mut missing = Vec::new();
    for &id in &ids {
        let found = match repository.node(workspace_id, user, id).await {
            Ok(detail) if detail.node.kind == DriveNodeKind::Folder => repository
                .files_below_count(workspace_id, user, id)
                .await
                .map(|files| (detail, files)),
            Ok(detail) => Ok((detail, 0)),
            Err(error) => Err(error),
        };
        match found {
            Ok((detail, files)) => items.push(TrashItem {
                inside: detail.path.iter().any(|crumb| ids.contains(&crumb.id)),
                detail,
                files,
            }),
            Err(DriveError::Database(error)) => return Err(unavailable(uri, request_id)(error)),
            Err(_) => missing.push(id.to_string()),
        }
    }
    if !missing.is_empty() {
        return Ok(Json(json!({
            "status": "failed",
            "detail": format!(
                "Not found, or the driver cannot see it: {}. Nothing was moved and nobody was asked.",
                missing.join(", ")
            ),
        })));
    }
    let workspace = workspace_id.to_string();
    let thread = (
        body.conversation_id.as_str(),
        body.root_message_id.as_deref(),
    );
    let approval = match approve_in_job(
        database,
        body.job.as_ref(),
        Approves::Drive(&workspace),
        user,
        thread,
        drive_call("drive_trash"),
        &hash(&canonical(&raw)),
    )
    .await
    .map_err(unavailable(uri, request_id))?
    {
        Ok(approval) => approval,
        Err(detail) => return Ok(refused(&detail)),
    };
    let approval_id = match approval {
        Approval::Needed { id, expires_at } => {
            let lines = items
                .iter()
                .map(TrashItem::line)
                .collect::<Vec<_>>()
                .join("\n");
            return Ok(Json(json!({
                "status": "approval_required",
                "approval_id": id,
                "action": format!(
                    "Orbit Drive: move {} to the trash:\n{lines}\nMembers can restore them from the Drive trash for 30 days.",
                    if items.len() == 1 { "this item".to_owned() } else { format!("these {} items", items.len()) },
                ),
                "expires_at": expires_at,
            })));
        }
        Approval::Granted { id } => id,
    };
    let request = request_id
        .as_ref()
        .map_or("agent-drive", |Extension(id)| id.as_str());
    let metadata = json!({
        "tool": "drive_trash",
        "approval_id": approval_id,
        "approved_by": user.to_string(),
        "conversation_id": body.conversation_id,
        "root_message_id": body.root_message_id,
    });
    let mut trashed = Vec::new();
    let mut failed = Vec::new();
    // Folders first: an item inside a listed folder goes to the trash with it.
    items.sort_by_key(|item| item.inside);
    for item in &mut items {
        let id = item.detail.node.id;
        let outcome = if item.inside {
            match repository.node(workspace_id, user, id).await {
                Ok(_) => {
                    repository
                        .trash(workspace_id, user, id, TimestampMillis::now())
                        .await
                }
                Err(DriveError::NotFound) => Ok(()),
                Err(error) => Err(error),
            }
        } else {
            if item.detail.node.kind == DriveNodeKind::Folder
                && let Ok(files) = repository.files_below_count(workspace_id, user, id).await
            {
                item.files = files;
            }
            // The same move to the trash as the web's Delete.
            repository
                .trash(workspace_id, user, id, TimestampMillis::now())
                .await
        };
        let outcome = match outcome {
            Ok(()) => {
                trashed.push(item.view());
                Outcome::Data("drive:trash".to_owned(), Value::Null)
            }
            Err(error) => {
                let mut view = item.view();
                view["error"] = json!(mcp_drive::drive_failure(&error));
                failed.push(view);
                error.into()
            }
        };
        record(
            database,
            (workspace_id, user, id),
            &outcome,
            request,
            metadata.clone(),
        )
        .await;
    }
    Ok(Json(json!({
        "status": "ok",
        "label": "drive:trash",
        "result": {
            "trashed": trashed,
            "failed": failed,
            "restore": "Members restore them from the Drive trash for 30 days.",
        },
    })))
}

/// What the sandbox needs of a file: never member ids.
fn file_view(node: &DriveNode) -> Value {
    json!({ "id": node.id, "name": node.name, "size": node.size, "mime": node.mime, "parent_id": node.parent_id })
}

/// The sandbox tools, as the driver: only files that the driver can see go in, and results come out only as new
/// files.
async fn media(
    drive: &DriveService,
    (workspace_id, user): (Id, Id),
    tool: &str,
    arguments: &Map<String, Value>,
) -> Json<Value> {
    let raw = Value::Object(arguments.clone());
    let ok = |label: &str, value: Value| answer(Outcome::Data(label.to_owned(), value));
    match tool {
        "drive_fetch" => {
            let Ok(args) = serde_json::from_value::<FetchArgs>(raw) else {
                return refused("Give only node_id.");
            };
            let Ok(node_id) = args.node_id.parse::<Id>() else {
                return answer(DriveError::NotFound.into());
            };
            let detail = match drive.repository().node(workspace_id, user, node_id).await {
                Ok(detail) => detail,
                Err(error) => return answer(error.into()),
            };
            if detail.node.kind != DriveNodeKind::File {
                return answer(DriveError::NotAFolder.into());
            }
            if detail.node.size.unwrap_or(0) > MAX_MEDIA_BYTES {
                return refused("The file is larger than 1 GiB.");
            }
            match drive
                .download_urls(workspace_id, user, &[node_id], true)
                .await
            {
                Ok(urls) => match urls.into_iter().next() {
                    Some((_, url)) => ok(
                        "drive:fetch",
                        json!({
                            "file": file_view(&detail.node),
                            "url": url,
                            "expires_in_seconds": DOWNLOAD_URL_LIFETIME.as_secs(),
                        }),
                    ),
                    None => answer(DriveError::NotFound.into()),
                },
                Err(error) => answer(error.into()),
            }
        }
        "drive_upload_begin" => {
            let Ok(args) = serde_json::from_value::<UploadArgs>(raw) else {
                return refused("Give name, size, and optionally parent_id, mime and on_conflict.");
            };
            if args.on_conflict == OnConflict::Replace {
                return refused(
                    "A saved file never replaces a file; use on_conflict fail or rename.",
                );
            }
            if !(0..=MAX_MEDIA_BYTES).contains(&args.size) {
                return refused("The file is larger than 1 GiB.");
            }
            let parent_id = match args.parent_id.as_deref().map(str::parse::<Id>).transpose() {
                Ok(parent_id) => parent_id,
                Err(_) => return answer(DriveError::NotFound.into()),
            };
            let mime = args
                .mime
                .map(|mime| mime.trim().to_ascii_lowercase())
                .filter(|mime| crate::drive_routes::valid_mime(mime))
                .unwrap_or_else(|| "application/octet-stream".to_owned());
            let started = match drive
                .start_upload(
                    workspace_id,
                    user,
                    StartUpload {
                        parent_id,
                        name: args.name,
                        size: args.size,
                        mime,
                        on_conflict: args.on_conflict,
                    },
                    TimestampMillis::now(),
                )
                .await
            {
                Ok(started) => started,
                Err(error) => return answer(error.into()),
            };
            let upload = started.upload;
            let numbers = (1..=u32::try_from(upload.part_count()).unwrap_or(0)).collect::<Vec<_>>();
            let parts = if upload.multipart() {
                match drive
                    .part_urls(workspace_id, user, upload.id, &numbers)
                    .await
                {
                    Ok(parts) => parts,
                    Err(error) => {
                        let _ = drive
                            .cancel_upload(workspace_id, user, upload.id, TimestampMillis::now())
                            .await;
                        return answer(error.into());
                    }
                }
            } else {
                Vec::new()
            };
            ok(
                "drive:upload",
                json!({
                    "upload_id": upload.id,
                    "url": started.url,
                    "part_size": upload.part_size,
                    "parts": parts.into_iter().map(|(number, url)| json!({ "number": number, "url": url })).collect::<Vec<_>>(),
                }),
            )
        }
        _ => {
            let Ok(args) = serde_json::from_value::<UploadIdArgs>(raw) else {
                return refused("Give only upload_id.");
            };
            let Ok(upload_id) = args.upload_id.parse::<Id>() else {
                return answer(DriveError::NotFound.into());
            };
            let now = TimestampMillis::now();
            if tool == "drive_upload_cancel" {
                return match drive
                    .cancel_upload(workspace_id, user, upload_id, now)
                    .await
                {
                    Ok(()) => ok("drive:upload", json!({ "cancelled": upload_id })),
                    Err(error) => answer(error.into()),
                };
            }
            match drive
                .complete_upload(workspace_id, user, upload_id, now)
                .await
            {
                Ok(node) => ok("drive:upload", json!({ "created": file_view(&node) })),
                Err(error) => answer(error.into()),
            }
        }
    }
}

/// The audit line of an approved action: what ran, and the approval of whom.
async fn record(
    database: &Database,
    (workspace_id, user, node_id): (Id, Id, Id),
    outcome: &Outcome,
    request: &str,
    mut metadata: Value,
) {
    if let Outcome::Failed(detail) = outcome {
        metadata["error"] = json!(detail);
    }
    let result = async {
        let mut tx = database.immediate_transaction().await?;
        audit::record(
            &mut tx,
            workspace_id,
            Some(user),
            "agent_drive.approved_action",
            if matches!(outcome, Outcome::Data(..)) {
                AuditOutcome::Success
            } else {
                AuditOutcome::Failure
            },
            "drive_node",
            Some(node_id),
            request,
            metadata,
            TimestampMillis::now(),
        )
        .await?;
        tx.commit().await
    }
    .await;
    if let Err(error) = result {
        tracing::warn!(%error, "agent drive audit");
    }
}
