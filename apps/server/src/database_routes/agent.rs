//! A database by names, for the built-in agent's tools (`apps/agent`): the schema, filtered rows,
//! and rows written with property and option names, as the MCP tools and the public API take them
//! (`repositories::databases::agent`). The agent acts as its driver, so access is the driver's.

use axum::Json;
use axum::extract::{Extension, Path, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use orbit_platform::{Id, RequestId, TimestampMillis};
use serde::Deserialize;
use serde_json::{Map, Value};
use utoipa::ToSchema;

use super::{DatabaseState, database_problem, scope};
use crate::repositories::databases::{
    AgentDatabase, AgentQuery, AgentRow, AgentRowPage, DatabaseRepository, NewRow, RowPlacement,
};
use crate::task_routes::{ApiError, ApiJson, bounded, request_id_value, validation};

/// At most this many values per write, as in the public API.
const MAX_AGENT_VALUES: usize = 50;

#[derive(Deserialize, ToSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct AgentQueryBody {
    /// A view filter: an AND/OR group whose rules name properties and options by name or id.
    #[schema(value_type = Option<Object>)]
    filter: Option<Value>,
    /// `[{property_id, direction}]`, with property names or ids.
    #[schema(value_type = Option<Object>)]
    sorts: Option<Value>,
    view_id: Option<String>,
    /// 1 to 100, default 50.
    limit: Option<usize>,
    cursor: Option<String>,
    /// An IANA zone for relative dates and computed values; default UTC.
    tz: Option<String>,
}

#[derive(Deserialize, ToSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct AgentRowBody {
    #[serde(default)]
    title: String,
    /// Values by property name or id, with option names, member emails or `"me"`.
    #[serde(default)]
    #[schema(value_type = Object)]
    values: Map<String, Value>,
    template_id: Option<String>,
}

#[derive(Deserialize, ToSchema)]
#[serde(deny_unknown_fields)]
pub(crate) struct AgentValuesBody {
    /// Values by property name or id; `null` clears one.
    #[schema(value_type = Object)]
    values: Map<String, Value>,
}

/// The database's properties (with option names), views and templates, without rows.
#[utoipa::path(get, path = "/api/v1/workspaces/{workspace_id}/databases/{database_id}/schema", params(("workspace_id" = String, Path), ("database_id" = String, Path)), responses((status = 200, body = AgentDatabase)))]
pub(crate) async fn database_schema(
    State(state): State<DatabaseState>,
    Path((workspace, database)): Path<(String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
) -> Result<Json<AgentDatabase>, ApiError> {
    let request = request_id.as_ref();
    let instance = format!("/api/v1/workspaces/{workspace}/databases/{database}/schema");
    let (workspace_id, database_id, actor_id) =
        scope(&state, &headers, &workspace, &database, &instance, request).await?;
    state
        .databases
        .agent_database(workspace_id, database_id, actor_id, "")
        .await
        .map(Json)
        .map_err(|error| database_problem(error, instance, request))
}

/// Rows that match a filter, sorted, a page at a time, with values by property name.
#[utoipa::path(post, path = "/api/v1/workspaces/{workspace_id}/databases/{database_id}/query", params(("workspace_id" = String, Path), ("database_id" = String, Path)), request_body = AgentQueryBody, responses((status = 200, body = AgentRowPage)))]
pub(crate) async fn query_database_rows(
    State(state): State<DatabaseState>,
    Path((workspace, database)): Path<(String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
    ApiJson(body): ApiJson<AgentQueryBody>,
) -> Result<Json<AgentRowPage>, ApiError> {
    let request = request_id.as_ref();
    let instance = format!("/api/v1/workspaces/{workspace}/databases/{database}/query");
    let (workspace_id, database_id, actor_id) =
        scope(&state, &headers, &workspace, &database, &instance, request).await?;
    if body
        .cursor
        .as_ref()
        .is_some_and(|cursor| cursor.len() > 200)
    {
        return Err(validation("cursor", &instance, request));
    }
    let view_id = body
        .view_id
        .map(|id| {
            id.parse()
                .map_err(|_| validation("view_id", &instance, request))
        })
        .transpose()?;
    let query = AgentQuery {
        filter: body.filter,
        sorts: body.sorts,
        view_id,
        limit: body.limit,
        cursor: body.cursor,
        tz: body.tz,
    };
    state
        .databases
        .agent_query(workspace_id, database_id, actor_id, query, "")
        .await
        .map(Json)
        .map_err(|error| database_problem(error, instance, request))
}

/// Adds a row (last in the manual order), with values by property name, or from a template.
#[utoipa::path(post, path = "/api/v1/workspaces/{workspace_id}/databases/{database_id}/agent-rows", params(("workspace_id" = String, Path), ("database_id" = String, Path)), request_body = AgentRowBody, responses((status = 201, body = AgentRow)))]
pub(crate) async fn create_agent_row(
    State(state): State<DatabaseState>,
    Path((workspace, database)): Path<(String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
    ApiJson(body): ApiJson<AgentRowBody>,
) -> Result<Response, ApiError> {
    let request = request_id.as_ref();
    let instance = format!("/api/v1/workspaces/{workspace}/databases/{database}/agent-rows");
    let (workspace_id, database_id, actor_id) =
        scope(&state, &headers, &workspace, &database, &instance, request).await?;
    if body.values.len() > MAX_AGENT_VALUES {
        return Err(validation("values", &instance, request));
    }
    let title = bounded(body.title, 500, 2000, "title", &instance, request)?;
    let template_id: Option<Id> = body
        .template_id
        .map(|id| {
            id.parse()
                .map_err(|_| validation("template_id", &instance, request))
        })
        .transpose()?;
    let databases = &state.databases;
    let problem = |error| database_problem(error, instance.clone(), request);
    let values = databases
        .agent_values(workspace_id, database_id, actor_id, &body.values)
        .await
        .map_err(problem)?;
    let ids: Vec<Id> = values.iter().map(|(id, _)| *id).collect();
    let named = |error| DatabaseRepository::agent_value_error(error, &body.values, &ids);
    let row = NewRow {
        title,
        icon: None,
        values,
        placement: RowPlacement::Last,
    };
    let request_id = request_id_value(request);
    let now = TimestampMillis::now();
    let created = match template_id {
        Some(template_id) => databases
            .create_row_from_template(
                workspace_id,
                database_id,
                actor_id,
                row,
                template_id,
                None,
                &request_id,
                now,
            )
            .await
            .map_err(named),
        None => databases
            .create_row(workspace_id, database_id, actor_id, row, &request_id, now)
            .await
            .map_err(named),
    }
    .map_err(problem)?;
    let row = databases
        .agent_row(workspace_id, database_id, created.id, actor_id, "")
        .await
        .map_err(problem)?;
    Ok((StatusCode::CREATED, Json(row)).into_response())
}

/// Writes values by property name (the last write wins, as in the web app).
#[utoipa::path(patch, path = "/api/v1/workspaces/{workspace_id}/databases/{database_id}/agent-rows/{row_id}", params(("workspace_id" = String, Path), ("database_id" = String, Path), ("row_id" = String, Path)), request_body = AgentValuesBody, responses((status = 200, body = AgentRow)))]
pub(crate) async fn update_agent_row(
    State(state): State<DatabaseState>,
    Path((workspace, database, row)): Path<(String, String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
    ApiJson(body): ApiJson<AgentValuesBody>,
) -> Result<Json<AgentRow>, ApiError> {
    let request = request_id.as_ref();
    let instance = format!("/api/v1/workspaces/{workspace}/databases/{database}/agent-rows/{row}");
    let (workspace_id, database_id, actor_id) =
        scope(&state, &headers, &workspace, &database, &instance, request).await?;
    let row_id: Id = row
        .parse()
        .map_err(|_| validation("row_id", &instance, request))?;
    if body.values.is_empty() || body.values.len() > MAX_AGENT_VALUES {
        return Err(validation("values", &instance, request));
    }
    let databases = &state.databases;
    let problem = |error| database_problem(error, instance.clone(), request);
    // A row of this database that the driver can read, before any write.
    databases
        .agent_row(workspace_id, database_id, row_id, actor_id, "")
        .await
        .map_err(problem)?;
    let values = databases
        .agent_values(workspace_id, database_id, actor_id, &body.values)
        .await
        .map_err(problem)?;
    let ids: Vec<Id> = values.iter().map(|(id, _)| *id).collect();
    databases
        .update_values(
            workspace_id,
            database_id,
            row_id,
            actor_id,
            values,
            &request_id_value(request),
            TimestampMillis::now(),
        )
        .await
        .map_err(|error| DatabaseRepository::agent_value_error(error, &body.values, &ids))
        .map_err(problem)?;
    databases
        .agent_row(workspace_id, database_id, row_id, actor_id, "")
        .await
        .map(Json)
        .map_err(problem)
}
