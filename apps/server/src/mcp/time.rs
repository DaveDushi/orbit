//! Time logged on tasks (port of upstream #95): read a task's time and log time.
use rmcp::ErrorData;
use rmcp::model::{CallToolRequestParams, Tool};
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::{Value, json};

use super::{arguments, definition, parse_id, write_definition};
use crate::repositories::api_tokens::ApiTokenScope;
use crate::repositories::time_entries::NewTimeEntry;
use crate::token_api::{Authorized, TokenApiError};

#[derive(Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct TimeEntriesArgs {
    /// Task id, or its identifier such as ENG-12.
    task_id: String,
}

#[derive(Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct LogTimeArgs {
    /// Task id, or its identifier such as ENG-12.
    task_id: String,
    /// Whole minutes, 1 to 1440 (1h 30m is 90).
    minutes: u32,
    /// The day of the work, YYYY-MM-DD. Default: today in the member's timezone.
    worked_on: Option<String>,
    /// What was done, as Markdown.
    note: Option<String>,
    billable: Option<bool>,
    /// The member who did the work, from list_members. Default: you. Logging for someone else
    /// needs the time.manage permission.
    user_id: Option<String>,
}

pub(super) fn scope(name: &str) -> Option<ApiTokenScope> {
    match name {
        "list_time_entries" => Some(ApiTokenScope::TasksRead),
        "log_time" => Some(ApiTokenScope::TasksWrite),
        _ => None,
    }
}

pub(super) fn tools() -> Vec<Tool> {
    vec![
        definition::<TimeEntriesArgs>(
            "list_time_entries",
            "List the time logged on a live task in an approved project, by day worked: user_id, minutes, worked_on (YYYY-MM-DD), note, billable. total_minutes is the task's own time; sub_issues_minutes is the time of its live sub-issues in approved projects.",
        ),
        write_definition::<LogTimeArgs>(
            "log_time",
            "Log time spent on a live task in an approved project: minutes (1 to 1440), the day worked (today by default) and a Markdown note on what was done. user_id logs the time for another member and needs the time.manage permission.",
            false,
        ),
    ]
}

pub(super) async fn call(
    api: &Authorized<'_>,
    request: &CallToolRequestParams,
) -> Option<Result<Result<Value, TokenApiError>, ErrorData>> {
    let result = match request.name.as_ref() {
        "list_time_entries" => {
            let run = async {
                let a: TimeEntriesArgs = arguments(request)?;
                Ok(api
                    .time_entries(&a.task_id)
                    .await
                    .map(|entries| json!(entries)))
            };
            run.await
        }
        "log_time" => {
            let run = async {
                let a: LogTimeArgs = arguments(request)?;
                let user_id = a.user_id.as_deref().map(parse_id).transpose()?;
                let entry = NewTimeEntry {
                    user_id,
                    minutes: a.minutes,
                    worked_on: a.worked_on,
                    note: a.note.unwrap_or_default(),
                    billable: a.billable.unwrap_or(false),
                };
                Ok(api
                    .log_time(&a.task_id, entry)
                    .await
                    .map(|entry| json!(entry)))
            };
            run.await
        }
        _ => return None,
    };
    Some(result)
}
