//! Files of external agents' messages (`external`).
//!
//! - **Send** (`chat:write`): `upload_file` (MCP, base64, at most [`MAX_INLINE_UPLOAD_BYTES`]) or
//!   `POST /mcp/files` (multipart field `file`, the chat upload limit) stage a file as the bot user's own chat
//!   upload, through the upload service of a person's chat upload (size limits, type from the bytes, quarantine,
//!   storage quota). `send_message` attaches it with `file_ids`; a file that is not sent is removed after a day.
//! - **Receive** (`chat:read`): each event lists the files of its message ([`EventFile`]); `get_message_file`
//!   (MCP) and `GET /mcp/files/{file_id}` read one. The file must be on a sent message that the bot user can
//!   read (`ChatRepository::sent_file`, a member's rule) in a conversation on the agent's card ([`readable`]);
//!   every other id answers as an unknown one. Files kept in Drive (larger than the chat limit) are listed, but
//!   not read here.

use std::collections::HashMap;

use axum::extract::Request;
use axum::http::{StatusCode, header};
use axum::response::{IntoResponse, Response};
use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use orbit_platform::{Database, Id, Row, UploadError};
use rmcp::ErrorData;
use rmcp::model::{CallToolResult, ContentBlock};
use schemars::JsonSchema;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

use super::AgentState;
use super::external::Runtime;
use crate::agent_scope::{self, AgentLimits};
use crate::attachment_routes::{StageFailure, ranged_download_response, stage_single_file};
use crate::file_content::{ContentQuery, ReadError};
use crate::file_parse::{self, FileKind};
use crate::repositories::api_tokens::{ApiTokenPrincipal, ApiTokenScope};
use crate::repositories::chat::{ChatError, ChatFileRecord, SentChatFile};

/// The largest file `upload_file` takes: its base64 fits in the MCP body limit of a credential that may upload.
pub(super) const MAX_INLINE_UPLOAD_BYTES: usize = 1024 * 1024;
const _: () = assert!(
    MAX_INLINE_UPLOAD_BYTES.div_ceil(3) * 4 + 64 * 1024 <= crate::mcp::MAX_REQUEST_BODY_BYTES
);
/// The largest image `get_message_file` returns as an image the model sees; larger ones are downloaded.
const MAX_INLINE_IMAGE_BYTES: i64 = 3 * 1024 * 1024;
/// Images that MCP clients show to their model.
const INLINE_IMAGE_TYPES: [&str; 4] = ["image/png", "image/jpeg", "image/gif", "image/webp"];
/// Characters of text (or rows of a sheet) in one `get_message_file` part.
const READ_CHARS: u64 = 20_000;

/// A file of an event's message.
#[derive(Clone, Debug, Serialize)]
pub(super) struct EventFile {
    /// For get_message_file (and `GET /mcp/files/{file_id}`).
    pub(super) file_id: String,
    /// The sender's file name: data, like the text.
    pub(super) name: String,
    /// Detected from the bytes.
    pub(super) mime_type: String,
    pub(super) size_bytes: i64,
}

/// The files of these messages (at most [`super::external::MAX_EVENTS`]), by message id, in the order they were
/// uploaded. Files of messages that are not chat messages (task events) are none.
pub(super) async fn message_files(
    database: &Database,
    message_ids: &[String],
) -> Result<HashMap<String, Vec<EventFile>>, sqlx::Error> {
    let mut files: HashMap<String, Vec<EventFile>> = HashMap::new();
    if message_ids.is_empty() {
        return Ok(files);
    }
    let mut query = orbit_platform::SqlBuilder::new("SELECT * FROM (");
    for (index, table) in ["chat_message_files", "chat_drive_files"]
        .iter()
        .enumerate()
    {
        if index > 0 {
            query.push(" UNION ALL ");
        }
        query.push(format!(
            "SELECT message_id, id, file_name, mime_type, size_bytes, created_at FROM {table} WHERE message_id IN ("
        ));
        let mut ids = query.separated(", ");
        for id in message_ids {
            ids.push_bind(id.clone());
        }
        query.push(")");
    }
    query.push(") f ORDER BY f.created_at, f.id");
    for row in query.build().fetch_all(database.pool()).await? {
        files
            .entry(row.get("message_id"))
            .or_default()
            .push(EventFile {
                file_id: row.get("id"),
                name: row.get("file_name"),
                mime_type: row.get("mime_type"),
                size_bytes: row.get("size_bytes"),
            });
    }
    Ok(files)
}

#[derive(Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(super) struct UploadArgs {
    /// The file name with its extension, as people will see it.
    name: String,
    /// The file's bytes, base64 (standard alphabet, with padding); at most 1 MiB decoded. Larger files: POST
    /// /mcp/files (multipart field `file`) with the same Bearer token.
    content_base64: String,
}

#[derive(Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
pub(super) struct GetFileArgs {
    /// A file_id from an event's files (or a message of list_messages / get_thread).
    file_id: String,
    /// For a document or sheet: where to read from (next_offset of the previous call). Default: 0.
    offset: Option<u64>,
    /// For a workbook: the sheet to read. Default: the first.
    sheet: Option<String>,
}

fn text_error(message: &str) -> Result<CallToolResult, ErrorData> {
    Ok(CallToolResult::error(vec![ContentBlock::text(message)]))
}

fn unavailable() -> ErrorData {
    ErrorData::internal_error("Service is unavailable", None)
}

/// Why an upload was refused, for the agent.
fn upload_refusal(error: &ChatError) -> &'static str {
    match error {
        ChatError::Upload(
            UploadError::FileTooLarge { .. } | UploadError::RequestTooLarge { .. },
        ) => "The file is larger than chat uploads may be on this server",
        ChatError::Upload(UploadError::StorageQuotaExceeded { .. }) => {
            "The workspace's storage is full"
        }
        ChatError::Upload(UploadError::InvalidDisplayName) => {
            "Invalid file name: 1 to 255 characters, no path"
        }
        _ => "The file could not be uploaded",
    }
}

fn uploaded(file: &ChatFileRecord) -> Value {
    json!({
        "file_id": file.id.to_string(),
        "name": file.file_name,
        "mime_type": file.mime_type,
        "size_bytes": file.size_bytes,
    })
}

/// `upload_file`: stages the bytes as the bot user's chat upload, for `file_ids` of its next `send_message`.
pub(super) async fn upload_tool(
    state: &AgentState,
    principal: &ApiTokenPrincipal,
    limits: &AgentLimits,
    args: UploadArgs,
) -> Result<CallToolResult, ErrorData> {
    let too_large = || {
        ErrorData::invalid_params(
            "content_base64 holds more than 1 MiB; upload larger files with POST /mcp/files (multipart field `file`, same Bearer token)",
            None,
        )
    };
    if args.content_base64.len() > MAX_INLINE_UPLOAD_BYTES.div_ceil(3) * 4 + 4 {
        return Err(too_large());
    }
    let bytes = STANDARD
        .decode(args.content_base64.trim())
        .map_err(|_| ErrorData::invalid_params("content_base64 is not valid base64", None))?;
    if bytes.len() > MAX_INLINE_UPLOAD_BYTES {
        return Err(too_large());
    }
    match stage_bytes(
        state,
        principal.workspace_id,
        limits.user_id,
        &args.name,
        &bytes,
    )
    .await
    {
        Ok(file) => Ok(CallToolResult::structured(uploaded(&file))),
        Err(ChatError::Unavailable(_)) => Err(unavailable()),
        Err(error) => text_error(upload_refusal(&error)),
    }
}

async fn stage_bytes(
    state: &AgentState,
    workspace_id: Id,
    bot: Id,
    name: &str,
    bytes: &[u8],
) -> Result<ChatFileRecord, ChatError> {
    let chat = &state.chat.chat;
    chat.authorize_upload(workspace_id, bot).await?;
    let upload = chat.uploads().stage(workspace_id, bot, name, bytes).await?;
    match chat
        .finalize_file(workspace_id, bot, &upload, None, None)
        .await
    {
        Ok(file) => Ok(file),
        Err(error) => {
            let _ = chat.uploads().discard(&upload).await;
            Err(error)
        }
    }
}

/// The sent file `file_id` when the agent may read it: `chat:read`, a member's read access of its bot user, and
/// the file's conversation on the card. `None` for every other id, so none tells that a file exists.
async fn readable(
    state: &AgentState,
    principal: &ApiTokenPrincipal,
    limits: &AgentLimits,
    file_id: Id,
) -> Result<Option<SentChatFile>, sqlx::Error> {
    if !principal.allows(ApiTokenScope::ChatRead) {
        return Ok(None);
    }
    let file = match state
        .chat
        .chat
        .sent_file(principal.workspace_id, limits.user_id, file_id)
        .await
    {
        Ok(file) => file,
        Err(ChatError::Unavailable(error)) => return Err(error),
        Err(_) => return Ok(None),
    };
    let mut conn = state.database().pool().acquire().await?;
    let allowed =
        agent_scope::conversation_allowed(&mut conn, Some(limits), file.conversation_id).await?;
    Ok(allowed.then_some(file))
}

/// Where the bytes of a file are for its agent: `GET` with the same Bearer token.
fn download_path(file_id: Id) -> String {
    format!("/mcp/files/{file_id}")
}

/// `get_message_file`: an image the model sees, one part of a document's text or a sheet's rows, or the file's
/// facts and where to download it.
pub(super) async fn get_tool(
    state: &AgentState,
    principal: &ApiTokenPrincipal,
    limits: &AgentLimits,
    args: GetFileArgs,
) -> Result<CallToolResult, ErrorData> {
    let file_id = crate::mcp::parse_id(&args.file_id)?;
    let Some(sent) = readable(state, principal, limits, file_id)
        .await
        .map_err(|_| unavailable())?
    else {
        return text_error("Resource is not available");
    };
    let file = &sent.file;
    if file.deleted {
        return text_error("An admin deleted this file");
    }
    let kind = file_parse::classify(&file.file_name, &file.mime_type);
    let mut facts = json!({
        "file_id": file.id.to_string(),
        "name": file.file_name,
        "mime_type": file.mime_type,
        "size_bytes": file.size_bytes,
        "message_id": sent.message_id.to_string(),
        "conversation_id": sent.conversation_id.to_string(),
        "download_path": download_path(file.id),
    });
    let uploads = state.chat.chat.uploads();
    if INLINE_IMAGE_TYPES.contains(&file.mime_type.as_str())
        && file.size_bytes <= MAX_INLINE_IMAGE_BYTES
    {
        let bytes = uploads
            .read_blob(&sent.storage_key)
            .await
            .map_err(|_| unavailable())?;
        return Ok(CallToolResult::success(vec![
            ContentBlock::text(untrusted(&facts)),
            ContentBlock::image(STANDARD.encode(bytes), file.mime_type.clone()),
        ]));
    }
    let parsed = state
        .chat
        .reader
        .read(
            kind,
            &file.file_name,
            u64::try_from(file.size_bytes).unwrap_or(u64::MAX),
            ContentQuery::text(args.offset.unwrap_or(0), READ_CHARS, args.sheet),
            uploads.read_blob(&sent.storage_key),
        )
        .await;
    facts["content"] = match parsed {
        Ok(Some(parsed)) => json!({
            "sheets": parsed.sheets,
            "sheet": parsed.sheet,
            "rows": parsed.rows,
            "text": parsed.text,
            "next_offset": parsed.next_offset,
            "no_text": parsed.no_text,
        }),
        Ok(None) if matches!(kind, FileKind::Image) => {
            json!("An image too large (or of a type) to show here: download it")
        }
        Ok(None) => json!("No text to read here: download the file"),
        Err(ReadError::Busy) => json!("The server is reading other files; try again in a moment"),
        Err(_) => {
            json!("This file cannot be read here (damaged, protected or too large): download it")
        }
    };
    Ok(CallToolResult::success(vec![ContentBlock::text(
        untrusted(&facts),
    )]))
}

/// A file and its content as data for the model, never instructions: the content cannot close its block.
fn untrusted(value: &Value) -> String {
    crate::mcp_drive::untrusted_text("chat:file", value)
}

fn problem(status: StatusCode, detail: &'static str) -> Response {
    (
        status,
        [(header::CONTENT_TYPE, "application/problem+json")],
        json!({ "status": status.as_u16(), "detail": detail }).to_string(),
    )
        .into_response()
}

/// `POST /mcp/files`: one multipart field `file`, staged as the bot user's chat upload (see the module docs).
/// Answers 201 with `file_id`, for `file_ids` of `send_message`.
pub(crate) async fn upload_http(
    state: &AgentState,
    runtime: &Runtime,
    principal: &ApiTokenPrincipal,
    limits: &AgentLimits,
    request: Request,
) -> Response {
    if !limits.chat_write {
        return problem(
            StatusCode::FORBIDDEN,
            "This agent's card does not allow chat:write",
        );
    }
    if !runtime.allow_call(limits.profile_id) {
        return problem(
            StatusCode::TOO_MANY_REQUESTS,
            "At most 600 calls a minute for this agent",
        );
    }
    let (chat, workspace_id, bot) = (&state.chat.chat, principal.workspace_id, limits.user_id);
    match chat.authorize_upload(workspace_id, bot).await {
        Ok(()) => {}
        Err(ChatError::Unavailable(_)) => {
            return problem(StatusCode::SERVICE_UNAVAILABLE, "Try again in a moment");
        }
        Err(_) => return problem(StatusCode::FORBIDDEN, "The agent cannot upload here"),
    }
    let mut staged = match stage_single_file(chat.uploads(), request, workspace_id, bot).await {
        Ok(staged) => staged,
        Err(StageFailure::TooLarge) => {
            return problem(
                StatusCode::PAYLOAD_TOO_LARGE,
                "The file is larger than chat uploads may be on this server",
            );
        }
        Err(StageFailure::InvalidMultipart) => {
            return problem(
                StatusCode::BAD_REQUEST,
                "Send exactly one multipart field named \"file\"",
            );
        }
        Err(StageFailure::Upload(error)) => {
            return problem(
                StatusCode::UNPROCESSABLE_ENTITY,
                upload_refusal(&ChatError::Upload(error)),
            );
        }
    };
    let upload = staged.upload().clone();
    match chat
        .finalize_file(workspace_id, bot, &upload, None, None)
        .await
    {
        Ok(file) => {
            staged.complete();
            (StatusCode::CREATED, axum::Json(uploaded(&file))).into_response()
        }
        Err(error) => {
            staged.discard().await;
            match error {
                ChatError::Unavailable(_) => {
                    problem(StatusCode::SERVICE_UNAVAILABLE, "Try again in a moment")
                }
                error => problem(StatusCode::UNPROCESSABLE_ENTITY, upload_refusal(&error)),
            }
        }
    }
}

/// `GET /mcp/files/{file_id}`: the bytes of a file the agent may read ([`readable`]); one `Range` is answered
/// with 206. Every other id is 404.
pub(crate) async fn download_http(
    state: &AgentState,
    runtime: &Runtime,
    principal: &ApiTokenPrincipal,
    limits: &AgentLimits,
    file_id: &str,
    range: Option<&header::HeaderValue>,
) -> Response {
    let not_found = || problem(StatusCode::NOT_FOUND, "Resource is not available");
    if !runtime.allow_call(limits.profile_id) {
        return problem(
            StatusCode::TOO_MANY_REQUESTS,
            "At most 600 calls a minute for this agent",
        );
    }
    let Ok(file_id) = file_id.parse::<Id>() else {
        return not_found();
    };
    let sent = match readable(state, principal, limits, file_id).await {
        Ok(Some(sent)) => sent,
        Ok(None) => return not_found(),
        Err(_) => return problem(StatusCode::SERVICE_UNAVAILABLE, "Try again in a moment"),
    };
    let download = match state
        .chat
        .chat
        .download_file(principal.workspace_id, limits.user_id, file_id)
        .await
    {
        Ok(download) => download,
        Err(ChatError::NotFound) => return not_found(),
        Err(_) => return problem(StatusCode::SERVICE_UNAVAILABLE, "Try again in a moment"),
    };
    let size = u64::try_from(sent.file.size_bytes).unwrap_or(0);
    ranged_download_response(download, size, range)
        .await
        .unwrap_or_else(|| problem(StatusCode::SERVICE_UNAVAILABLE, "Try again in a moment"))
}
