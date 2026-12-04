//! Time logged on tasks (port of upstream #95): read a task's time and log time.
use rmcp::ErrorData;
use rmcp::model::{CallToolRequestParams, Tool};
use schemars::JsonSchema;
use serde::Deserialize;
use serde_json::{Value, json};

use super::{arguments, definition, parse_id, write_definition};
use crate::repositories::api_tokens::ApiTokenScope;
use crate::repositories::time_entries::{NewTimeEntry, TimeEntryChanges};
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

#[derive(Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct UpdateTimeEntryArgs {
    /// An entry id from list_time_entries.
    entry_id: String,
    /// The entry's version as read; the edit fails when it changed since.
    expected_version: Option<u64>,
    /// Whole minutes, 1 to 1440.
    minutes: Option<u32>,
    /// The day of the work, YYYY-MM-DD.
    worked_on: Option<String>,
    /// What was done, as Markdown.
    note: Option<String>,
    billable: Option<bool>,
    /// Gives the entry to another member, from list_members; needs time.manage.
    user_id: Option<String>,
}

#[derive(Deserialize, JsonSchema)]
#[serde(deny_unknown_fields)]
struct DeleteTimeEntryArgs {
    /// An entry id from list_time_entries.
    entry_id: String,
}

pub(super) fn scope(name: &str) -> Option<ApiTokenScope> {
    match name {
        "list_time_entries" => Some(ApiTokenScope::TasksRead),
        "log_time" | "update_time_entry" => Some(ApiTokenScope::TasksWrite),
        // as other deletes in this fork
        "delete_time_entry" => Some(ApiTokenScope::TasksManage),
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
            "Log time spent on a live task in an approved project: minutes (1 to 1440), the day worked (today by default) and a Markdown note on what was done. user_id logs the time for another member and needs the time.manage permission. The project must show the workspace's time_tracking field (list_task_fields with project_id); else add it with set_project_task_fields.",
            false,
        ),
        write_definition::<UpdateTimeEntryArgs>(
            "update_time_entry",
            "Change a time entry (an id from list_time_entries): your own, or any entry with the time.manage permission. A missing field keeps its value; expected_version makes the edit fail when the entry changed since you read it.",
            false,
        ),
        write_definition::<DeleteTimeEntryArgs>(
            "delete_time_entry",
            "Delete a time entry (an id from list_time_entries): your own, or any entry with the time.manage permission. This cannot be undone. Needs the tasks:manage permission.",
            true,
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
        "update_time_entry" => {
            let run = async {
                let a: UpdateTimeEntryArgs = arguments(request)?;
                let changes = TimeEntryChanges {
                    user_id: a.user_id.as_deref().map(parse_id).transpose()?,
                    minutes: a.minutes,
                    worked_on: a.worked_on,
                    note: a.note,
                    billable: a.billable,
                };
                Ok(api
                    .update_time_entry(parse_id(&a.entry_id)?, changes, a.expected_version)
                    .await
                    .map(|entry| json!(entry)))
            };
            run.await
        }
        "delete_time_entry" => {
            let run = async {
                let a: DeleteTimeEntryArgs = arguments(request)?;
                Ok(api
                    .delete_time_entry(parse_id(&a.entry_id)?)
                    .await
                    .map(|()| json!({"deleted": true})))
            };
            run.await
        }
        _ => return None,
    };
    Some(result)
}
