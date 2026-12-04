//! What a scoped credential (an API token today) may read and change. MCP tools and the public
//! REST API are thin layers over this module, so the token's limits live in one place: its
//! workspace, its approved projects, its scopes, the billing write guard, and no docs or chat
//! for service accounts.
use std::collections::{HashMap, HashSet};
use std::sync::Arc;

use orbit_platform::{Id, Row, TimestampMillis};
use serde::Serialize;
use serde_json::{Value, json};
use utoipa::ToSchema;

use crate::billing::WorkspaceAccess;
use crate::collab::kind_task::members;
use crate::collab::markdown_import::markdown_to_blocks;
use crate::collab::markdown_merge::{MAX_BLOCKS, block_count};
use crate::export::drive_folder_path;
use crate::export::markdown::{
    DriveFileLink, KeepLinks, LinkResolver, PageLink, blocks_to_markdown,
};
use crate::repositories::api_tokens::{ApiTokenPrincipal, ApiTokenScope};
use crate::repositories::billing::write_access;
use crate::repositories::chat::{
    ChatError, ChatRepository, ConversationRecord, MessageCursor, MessagePage, SearchInput,
    SearchPage, ThreadPage,
};
use crate::repositories::drive_refs::{DriveRefState, drive_refs, resolve_all};
use crate::repositories::page_versions::{PageVersion, PageVersionList};
use crate::repositories::pages::{
    CreatePage, MarkdownContent, PageChanges, PageError, PageList, PageRecord, PageRepository,
    SpaceRequest, revision,
};
use crate::repositories::task_filter::{
    Condition, FilterField, FilterGroup, FilterNode, FilterOperator, GroupOp, ShowCompleted,
    SubIssuesDisplay,
};
use crate::repositories::task_recurrences::TaskRecurrence;
use crate::repositories::tasks::{
    CommentContent, CommentRecord, CreateTask, CycleRecord, LabelRecord, MilestoneRecord, Page,
    ProjectRecord, SortOrder, StatusRecord, TaskChanges, TaskError, TaskFilter, TaskRecord,
    TaskRepository, TaskSort, TaskUpdate, TokenActor, normalize_project_key, parse_task_identifier,
};
use crate::repositories::workspaces::{WorkspaceError, WorkspaceRepository};

mod comments;
mod context;
mod databases;
mod doc_actions;
mod fields;
mod files;
mod notifications;
mod plan;
mod projects;
mod relations;
mod setup;
mod time_entries;
mod trash;
mod views;

pub use comments::{DocComment, DocThread, Person};
pub use context::{TaskActivity, TeamspaceView};
pub use databases::{DatabaseRowPatch, LinkedDatabase, NewDatabase, NewDatabaseRow};
pub use files::{
    FileDownload, MAX_INLINE_DOWNLOAD_BYTES, TokenFile, TokenPageFile, too_large, upload_error,
};
pub use notifications::NotificationView;
pub use plan::{NOON_MS, parse_plan_time};
pub use projects::{BulkTaskUpdate, BulkTasks, CycleMove, ReorderItem};
pub use setup::StatusPatch;
pub use trash::{RestoredDocView, TrashedTaskPreview, TrashedTaskView};

const PRIORITIES: [&str; 5] = ["none", "low", "medium", "high", "urgent"];
/// The web app's second project color, indigo.
const DEFAULT_PROJECT_COLOR: &str = "#6366f1";

#[derive(Debug)]
pub enum TokenApiError {
    /// The credential lacks the scope of the operation.
    MissingScope,
    /// A task write in a workspace without an active subscription.
    ReadOnly,
    BillingUnavailable,
    Invalid(&'static str),
    /// Outside the grant, hidden, or missing: callers must not tell these apart.
    NotAvailable,
    /// Deleting a task forever takes a workspace owner or admin.
    PurgeForbidden,
    /// Deleting a task forever takes `tasks:manage`, not only `tasks:write`.
    PurgeNeedsManage,
    /// Creating a project takes a credential for all projects: one limited to chosen projects
    /// could not use the new project.
    AllProjectsRequired,
    /// The request conflicts with the current state (409), with what to change first.
    Conflict(&'static str),
    /// The token's creator lacks the role or permission for this action (403), and why.
    Forbidden(&'static str),
    /// An upload over a size limit or the workspace's storage quota (413): a problem `code` and
    /// what to do.
    TooLarge {
        code: &'static str,
        detail: &'static str,
    },
    Task(TaskError),
    Page(PageError),
    /// A database refusal other than not found (see `databases`).
    Database(crate::repositories::databases::DatabaseError),
    /// Why it failed, for the server log; clients do not see it.
    Internal(String),
}

impl From<PageError> for TokenApiError {
    fn from(error: PageError) -> Self {
        match error {
            PageError::Unavailable(error) => Self::Internal(error.to_string()),
            error @ PageError::Corrupt => Self::Internal(error.to_string()),
            error => Self::Page(error),
        }
    }
}

impl From<TaskError> for TokenApiError {
    fn from(error: TaskError) -> Self {
        match error {
            TaskError::Refused(detail) => Self::Invalid(detail),
            error => Self::Task(error),
        }
    }
}

impl From<sqlx::Error> for TokenApiError {
    fn from(error: sqlx::Error) -> Self {
        Self::Internal(error.to_string())
    }
}

type Result<T> = std::result::Result<T, TokenApiError>;

/// Why a doc write failed with [`PageError::TooLarge`].
pub const DOC_TOO_LARGE_DETAIL: &str = "A doc can have at most 4,000 blocks (paragraphs, \
    headings, list items and the like, nested ones included), before and after a write. Split \
    the content into several docs.";
const _: () = assert!(MAX_BLOCKS == 4_000, "DOC_TOO_LARGE_DETAIL names the limit");

/// A task without `TaskRecord`'s embedded parent, duplicate and ancestor references: those can
/// name tasks from projects outside the grant.
#[derive(Clone, Debug, Serialize, ToSchema)]
#[schema(description = "A task's own fields.")]
pub struct ReadTask {
    #[schema(value_type = String)]
    pub id: Id,
    #[schema(value_type = String)]
    pub project_id: Id,
    /// With the project key, the task identifier (`ENG-12`).
    pub number: i64,
    #[schema(value_type = String)]
    pub status_id: Id,
    pub title: String,
    /// Markdown.
    pub description: String,
    /// `none`, `low`, `medium`, `high` or `urgent`.
    pub priority: String,
    #[schema(value_type = Vec<String>)]
    pub assignee_ids: Vec<Id>,
    #[schema(value_type = Vec<String>)]
    pub label_ids: Vec<Id>,
    #[schema(value_type = Option<String>, format = DateTime, required = true)]
    pub due_start_at: Option<TimestampMillis>,
    #[schema(value_type = Option<String>, format = DateTime, required = true)]
    pub due_at: Option<TimestampMillis>,
    /// How the task repeats; null when it does not. Completing it creates the next occurrence.
    #[schema(required = true)]
    pub recurrence: Option<TaskRecurrence>,
    /// A milestone of the task's project; `null` when none.
    #[schema(value_type = Option<String>, required = true)]
    pub milestone_id: Option<Id>,
    /// A cycle of the task's project; `null` when none.
    #[schema(value_type = Option<String>, required = true)]
    pub cycle_id: Option<Id>,
    /// Points, 0 to 1000; `null` when not estimated.
    #[schema(required = true)]
    pub estimate: Option<i64>,
    #[schema(value_type = String, format = DateTime)]
    pub created_at: TimestampMillis,
    #[schema(value_type = String, format = DateTime)]
    pub updated_at: TimestampMillis,
    /// The task's revision: an opaque number below 2^53 that changes with every change, live
    /// edits of the description included. Compare it for equality only, and send it back as
    /// `expected_version`.
    pub version: u64,
}

/// [`ReadTask`] plus the parent's id while the parent is visible and in an approved project, the
/// identifier (`ENG-12`) and the task's page in the web app.
#[derive(Clone, Debug, Serialize, ToSchema)]
#[schema(
    as = PublicTask,
    description = "A task, without embedded parent, duplicate or ancestor records."
)]
pub struct TaskView {
    #[serde(flatten)]
    #[schema(inline)]
    pub task: ReadTask,
    /// `null` when the task has no parent or the parent is not in an approved project.
    #[schema(value_type = Option<String>, required = true)]
    pub parent_task_id: Option<Id>,
    /// The project key and the task number (`ENG-12`), for `{task}` paths.
    pub identifier: String,
    /// The task's page in the Orbit web app.
    pub url: String,
}

impl TaskView {
    fn new(task: TaskRecord, grant: &[Id], key: &str, web_origin: &str) -> Self {
        let identifier = format!("{key}-{}", task.number);
        let url = format!(
            "{web_origin}/tasks/{}?workspace={}",
            task.id, task.workspace_id
        );
        let parent_task_id = task
            .parent
            .as_ref()
            .filter(|parent| grant.contains(&parent.project_id))
            .map(|parent| parent.id);
        Self {
            task: ReadTask::new(task),
            parent_task_id,
            identifier,
            url,
        }
    }
}

impl ReadTask {
    pub(crate) fn new(task: TaskRecord) -> Self {
        Self {
            id: task.id,
            project_id: task.project_id,
            number: task.number,
            status_id: task.status_id,
            title: task.title,
            description: task.description,
            priority: task.priority,
            assignee_ids: task.assignee_ids,
            label_ids: task.label_ids,
            due_start_at: task.due_start_at,
            due_at: task.due_at,
            recurrence: task.recurrence,
            milestone_id: task.milestone_id,
            cycle_id: task.cycle_id,
            estimate: task.estimate,
            created_at: task.created_at,
            updated_at: task.updated_at,
            version: revision(task.version, task.updated_at),
        }
    }
}

/// A workspace member as the public API shows it: no email or role.
#[derive(Clone, Debug, Serialize, ToSchema)]
#[schema(as = PublicMember)]
pub struct MemberView {
    #[schema(value_type = String)]
    pub user_id: Id,
    pub display_name: String,
}

#[derive(Debug, Serialize, ToSchema)]
#[schema(as = PublicMe)]
pub struct Me {
    pub token: TokenInfo,
    pub workspace: Named,
    /// Every workspace the token may use, with its access there. An API token has one; an OAuth
    /// connection can have several.
    pub workspaces: Vec<WorkspaceGrant>,
    /// The token's creator; `null` for a service-account token.
    #[schema(required = true)]
    pub user: Option<UserInfo>,
    /// Set for a service-account token.
    #[schema(required = true)]
    pub service_account: Option<Named>,
}

#[derive(Debug, Serialize, ToSchema)]
#[schema(as = PublicWorkspaceGrant)]
pub struct WorkspaceGrant {
    #[schema(value_type = String)]
    pub id: Id,
    pub name: String,
    #[schema(value_type = Vec<ApiTokenScope>)]
    pub scopes: Vec<&'static str>,
    #[schema(value_type = Vec<String>)]
    pub project_ids: Vec<Id>,
}

#[derive(Debug, Serialize, ToSchema)]
#[schema(as = PublicTokenInfo)]
pub struct TokenInfo {
    #[schema(value_type = String)]
    pub id: Id,
    pub name: String,
    #[schema(value_type = Vec<ApiTokenScope>)]
    pub scopes: Vec<&'static str>,
    #[schema(value_type = Vec<String>)]
    pub project_ids: Vec<Id>,
    #[schema(value_type = Option<String>, format = DateTime, required = true)]
    pub expires_at: Option<TimestampMillis>,
}

#[derive(Debug, Serialize, ToSchema)]
#[schema(as = PublicNamed)]
pub struct Named {
    #[schema(value_type = String)]
    pub id: Id,
    pub name: String,
}

#[derive(Debug, Serialize, ToSchema)]
#[schema(as = PublicUser)]
pub struct UserInfo {
    #[schema(value_type = String)]
    pub id: Id,
    pub email: String,
    pub display_name: String,
}

#[derive(Debug, Default)]
pub struct TaskQuery {
    pub project_id: Option<Id>,
    pub query: Option<String>,
    pub status_id: Option<Id>,
    pub assignee: Option<AssigneeFilter>,
    pub label_id: Option<Id>,
    pub priority: Option<String>,
    pub milestone: Option<MilestoneFilter>,
    pub cycle: Option<CycleFilter>,
    /// Only tasks due strictly before this moment.
    pub due_before: Option<TimestampMillis>,
    /// Only tasks due strictly after this moment.
    pub due_after: Option<TimestampMillis>,
    /// `true`: only tasks with a due date; `false`: only tasks without one.
    pub has_due_date: Option<bool>,
    /// Only the direct sub-issues of this task, which must be in an approved project.
    pub parent_task_id: Option<Id>,
    /// Only tasks that match this saved view's filter, with its "show completed" and sub-issue
    /// options. Personal tokens only, as [`Authorized::saved_view`].
    pub view_id: Option<Id>,
    /// The view's order when unset and `view_id` is set, else newest first.
    pub sort: Option<(TaskSort, SortOrder)>,
    pub cursor: Option<String>,
    pub limit: Option<usize>,
}

#[derive(Clone, Copy, Debug)]
pub enum AssigneeFilter {
    User(Id),
    Unassigned,
}

/// A `list_tasks` milestone filter, as `parse_milestone_filter` reads it.
#[derive(Clone, Copy, Debug)]
pub enum MilestoneFilter {
    Milestone(Id),
    Unset,
}

/// A `list_tasks` cycle filter, as `parse_cycle_filter` reads it. The relative values name the
/// cycle of each task's own project, as [`CycleView::relative`] marks it.
#[derive(Clone, Copy, Debug)]
pub enum CycleFilter {
    Cycle(Id),
    Relative(CycleRelative),
    Unset,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, ToSchema)]
#[schema(as = PublicCycleRelative)]
#[serde(rename_all = "snake_case")]
pub enum CycleRelative {
    /// The cycle that runs now.
    Current,
    /// The first cycle that starts after now.
    Next,
    /// The last cycle that ended before now.
    Previous,
}

impl CycleRelative {
    fn as_str(self) -> &'static str {
        match self {
            Self::Current => "current",
            Self::Next => "next",
            Self::Previous => "previous",
        }
    }
}

/// A due-date bound: `YYYY-MM-DD` (00:00 UTC of that day) or an RFC 3339 time.
pub fn parse_due_bound(raw: &str, invalid: &'static str) -> Result<TimestampMillis> {
    chrono::DateTime::parse_from_rfc3339(raw.trim())
        .ok()
        .map(|time| time.timestamp_millis())
        .or_else(|| {
            crate::repositories::task_filter::parse_ymd(raw.trim()).map(|day| day * 86_400_000)
        })
        .map(TimestampMillis::from_millis)
        .ok_or(TokenApiError::Invalid(invalid))
}

/// A milestone ID, or `none` for tasks without a milestone.
pub fn parse_milestone_filter(raw: &str) -> Result<MilestoneFilter> {
    match raw {
        "none" => Ok(MilestoneFilter::Unset),
        id => id
            .parse()
            .map(MilestoneFilter::Milestone)
            .map_err(|_| TokenApiError::Invalid("milestone_id must be a milestone ID or `none`")),
    }
}

/// A cycle ID, `current`, `next`, `previous`, or `none` for tasks without a cycle.
pub fn parse_cycle_filter(raw: &str) -> Result<CycleFilter> {
    Ok(match raw {
        "none" => CycleFilter::Unset,
        "current" => CycleFilter::Relative(CycleRelative::Current),
        "next" => CycleFilter::Relative(CycleRelative::Next),
        "previous" => CycleFilter::Relative(CycleRelative::Previous),
        id => id.parse().map(CycleFilter::Cycle).map_err(|_| {
            TokenApiError::Invalid("cycle_id must be a cycle ID, current, next, previous or none")
        })?,
    })
}

/// A cycle and where it stands now: `current`, `next`, `previous`, or `null` for any other.
#[derive(Clone, Debug, Serialize)]
pub struct CycleView {
    #[serde(flatten)]
    pub cycle: CycleRecord,
    pub relative: Option<CycleRelative>,
}

/// Marks the current, next and previous cycle of `cycles` (one project's, by start date, so not
/// overlapping) at `now`, as the `cycle` task filter reads them.
fn cycle_views(cycles: Vec<CycleRecord>, now: TimestampMillis) -> Vec<CycleView> {
    let now = now.as_millis();
    let current = cycles
        .iter()
        .position(|c| c.starts_at.as_millis() <= now && now < c.ends_at.as_millis());
    let next = cycles.iter().position(|c| c.starts_at.as_millis() > now);
    let previous = cycles.iter().rposition(|c| c.ends_at.as_millis() <= now);
    cycles
        .into_iter()
        .enumerate()
        .map(|(index, cycle)| CycleView {
            relative: [
                (current, CycleRelative::Current),
                (next, CycleRelative::Next),
                (previous, CycleRelative::Previous),
            ]
            .into_iter()
            .find_map(|(at, relative)| (at == Some(index)).then_some(relative)),
            cycle,
        })
        .collect()
}

#[derive(Debug)]
pub struct NewTask {
    pub project_id: Id,
    pub status_id: Id,
    pub title: String,
    pub description: String,
    pub priority: String,
    pub assignee_ids: Vec<Id>,
    pub label_ids: Vec<Id>,
    pub parent_task_id: Option<Id>,
    pub due_start_at: Option<TimestampMillis>,
    pub due_at: Option<TimestampMillis>,
    /// A milestone of `project_id`.
    pub milestone_id: Option<Id>,
    /// A cycle of `project_id`.
    pub cycle_id: Option<Id>,
    /// Points, 0 to 1000.
    pub estimate: Option<i64>,
}

#[derive(Debug)]
pub struct NewComment {
    /// Markdown.
    pub body: String,
    /// A comment of the same task: the new comment is its reply.
    pub parent_id: Option<Id>,
    /// Members to notify, as the web app's `@` mentions do; those who cannot see the task are
    /// skipped. Not for a service account, whose writes notify nobody.
    pub mentioned_user_ids: Vec<Id>,
}

/// A doc with its content also as Markdown, the format that doc writes take. `version` is the
/// page's [`revision`], so it changes with co-edits too.
#[derive(Clone, Debug, Serialize, ToSchema)]
#[schema(
    as = PublicDoc,
    description = "A doc record. `version` is an opaque number below 2^53 that changes with every change, live edits included: compare it for equality only, and send it back as `expected_version`."
)]
pub struct DocView {
    #[serde(flatten)]
    pub page: PageRecord,
    /// The content as GitHub-flavored Markdown, the format that doc writes take.
    pub markdown: String,
    /// A row of a database: its values, as `POST /docs/{page_id}/database/query` shows them.
    #[serde(skip_serializing_if = "Option::is_none")]
    #[schema(value_type = Option<Object>)]
    pub values: Option<std::collections::BTreeMap<String, Value>>,
}

/// A stored version of a doc: its title, icon and content as they were.
#[derive(Clone, Debug, Serialize, ToSchema)]
#[schema(as = PublicDocVersion)]
pub struct DocVersionView {
    #[serde(flatten)]
    pub version: PageVersion,
    /// The content as GitHub-flavored Markdown, as in a doc read.
    pub markdown: String,
}

/// Links pages to `/docs/<id>` under the titles of the pages that the actor can see; any other
/// page stays "Untitled", so a link does not tell what a hidden page is called. Drive files show
/// as the actor may see them (`drive_refs::resolve`): a locked file has no name.
struct DocLinks(
    HashMap<String, String>,
    HashMap<(String, String), DriveRefState>,
);

impl LinkResolver for DocLinks {
    fn page(&self, page_id: &str) -> Option<PageLink> {
        KeepLinks.page(page_id).map(|link| PageLink {
            title: self.0.get(page_id).cloned().unwrap_or(link.title),
            ..link
        })
    }

    fn url(&self, url: &str) -> String {
        KeepLinks.url(url)
    }

    fn drive_file(&self, workspace_id: &str, node_id: &str) -> DriveFileLink {
        match self.1.get(&(workspace_id.to_owned(), node_id.to_owned())) {
            Some(DriveRefState::Available(node)) => DriveFileLink::Available(PageLink {
                title: node.name.clone(),
                href: drive_folder_path(node.parent_id),
            }),
            Some(DriveRefState::Unavailable) => DriveFileLink::Unavailable,
            Some(DriveRefState::Locked) | None => DriveFileLink::Locked,
        }
    }
}

/// The ids in the `page` and `database` blocks of `blocks`, nested blocks included.
fn linked_pages(blocks: &[Value], ids: &mut HashSet<String>) {
    for block in blocks {
        let target = match block["type"].as_str() {
            Some("page") => block["props"]["pageId"].as_str(),
            Some("database") => block["props"]["databaseId"].as_str(),
            _ => None,
        };
        if let Some(id) = target {
            ids.insert(id.to_owned());
        }
        if let Some(children) = block["children"].as_array() {
            linked_pages(children, ids);
        }
    }
}

#[derive(Debug, Default)]
pub struct NewDoc {
    /// With a parent the doc joins the parent's space.
    pub parent_id: Option<Id>,
    /// Root docs only: the teamspace; with neither this nor `private`, the default teamspace.
    pub teamspace_id: Option<Id>,
    /// Root docs only: `true` puts the doc in the token creator's private space.
    pub private: Option<bool>,
    pub title: String,
    pub icon: Option<String>,
    pub markdown: String,
}

#[derive(Debug, Default)]
pub struct DocMove {
    /// The new parent; `None` moves the doc to a space root.
    pub parent_id: Option<Id>,
    /// Root moves only: the target teamspace. Unset keeps the doc's space.
    pub teamspace_id: Option<Id>,
    /// Root moves only: `true` moves the doc to the token creator's private space.
    pub private: Option<bool>,
    /// Index among the new siblings; `None` puts the doc last.
    pub position: Option<u64>,
    /// Does every check, then changes nothing and returns the doc as it would be.
    pub dry_run: bool,
}

#[derive(Debug, Default)]
pub struct DocPatch {
    pub title: Option<String>,
    /// `Some(None)` clears the icon.
    pub icon: Option<Option<String>>,
    /// The whole new content, merged onto the current one (see
    /// `PageRepository::update_page_markdown_at_revision`).
    pub markdown: Option<String>,
}

#[derive(Debug, Default)]
pub struct TaskPatch {
    /// Moves the task to this approved project; the status maps as in the web app.
    pub project_id: Option<Id>,
    pub title: Option<String>,
    pub description: Option<String>,
    pub status_id: Option<Id>,
    pub priority: Option<String>,
    pub assignee_ids: Option<Vec<Id>>,
    pub label_ids: Option<Vec<Id>>,
    /// `Some(None)` clears the date.
    pub due_start_at: Option<Option<TimestampMillis>>,
    pub due_at: Option<Option<TimestampMillis>>,
    /// `Some(None)` detaches the task from its parent.
    pub parent_task_id: Option<Option<Id>>,
    /// `Some(None)` stops repeating.
    pub recurrence: Option<Option<TaskRecurrence>>,
    /// `Some(None)` clears the milestone, cycle or estimate.
    pub milestone_id: Option<Option<Id>>,
    pub cycle_id: Option<Option<Id>>,
    pub estimate: Option<Option<i64>>,
}

#[derive(Clone)]
pub struct TokenApi {
    tasks: Arc<TaskRepository>,
    pages: Option<Arc<PageRepository>>,
    chat: Option<Arc<ChatRepository>>,
    /// Task attachments and doc files (see `files`).
    uploads: Option<orbit_platform::UploadService>,
    web_origin: String,
}

impl TokenApi {
    #[must_use]
    pub fn new(tasks: Arc<TaskRepository>) -> Self {
        Self {
            tasks,
            pages: None,
            chat: None,
            uploads: None,
            web_origin: String::new(),
        }
    }

    /// The origin of the web app, for the `url` of each task.
    #[must_use]
    pub fn with_web_origin(mut self, origin: &str) -> Self {
        self.web_origin = origin.trim_end_matches('/').to_owned();
        self
    }

    #[must_use]
    pub fn with_pages(mut self, pages: Arc<PageRepository>) -> Self {
        self.pages = Some(pages);
        self
    }

    #[must_use]
    pub fn with_chat(mut self, chat: Arc<ChatRepository>) -> Self {
        self.chat = Some(chat);
        self
    }

    /// The upload service for task attachments and doc files.
    #[must_use]
    pub fn with_uploads(mut self, uploads: orbit_platform::UploadService) -> Self {
        self.uploads = Some(uploads);
        self
    }

    /// Checks `scope` (and, for writes, that the workspace is writable) once per request. Every
    /// operation of the result checks that it was authorized for its own scope.
    pub async fn authorize<'a>(
        &'a self,
        principal: &'a ApiTokenPrincipal,
        scope: ApiTokenScope,
        request_id: &'a str,
    ) -> Result<Authorized<'a>> {
        if !principal.allows(scope) {
            return Err(TokenApiError::MissingScope);
        }
        if scope.writes() {
            match write_access(self.tasks.database(), principal.workspace_id).await {
                Ok(WorkspaceAccess::ReadOnly) => return Err(TokenApiError::ReadOnly),
                Ok(_) => {}
                Err(_) => return Err(TokenApiError::BillingUnavailable),
            }
        }
        Ok(Authorized {
            api: self,
            principal,
            scope,
            request_id,
        })
    }

    /// The token, its workspace and its identity. Needs no scope. `workspaces` lists `all`, the
    /// workspaces of the connection (an API token has one); `principal` is the one that
    /// `workspace` and `token` describe.
    pub async fn me(&self, principal: &ApiTokenPrincipal, all: &[ApiTokenPrincipal]) -> Result<Me> {
        // An OAuth connection has no api_tokens row: its grant ID stands in for the token ID.
        let row = sqlx::query(
            "SELECT workspaces.name AS workspace_name, api_tokens.name, api_tokens.expires_at,              users.email, users.display_name              FROM workspaces              LEFT JOIN api_tokens ON api_tokens.id = $1 AND api_tokens.workspace_id = workspaces.id              LEFT JOIN users ON users.id = $3              WHERE workspaces.id = $2",
        )
        .bind(principal.token_id.to_string())
        .bind(principal.workspace_id.to_string())
        .bind(principal.creator_id.to_string())
        .fetch_optional(self.tasks.database().pool())
        .await?
        .ok_or(TokenApiError::NotAvailable)?;
        let service_account = principal.service_account.as_ref().map(|account| Named {
            id: account.id,
            name: account.name.clone(),
        });
        let user = match service_account {
            Some(_) => None,
            None => Some(UserInfo {
                id: principal.creator_id,
                email: row.get::<Option<String>, _>("email").unwrap_or_default(),
                display_name: row
                    .get::<Option<String>, _>("display_name")
                    .unwrap_or_default(),
            }),
        };
        let grant = |principal: &ApiTokenPrincipal, name: String| WorkspaceGrant {
            id: principal.workspace_id,
            name,
            scopes: principal
                .scopes
                .iter()
                .map(|scope| scope.as_str())
                .collect(),
            project_ids: principal.project_ids.clone(),
        };
        let mut workspaces = Vec::with_capacity(all.len());
        for other in all {
            let name: String = sqlx::query_scalar("SELECT name FROM workspaces WHERE id = $1")
                .bind(other.workspace_id.to_string())
                .fetch_one(self.tasks.database().pool())
                .await?;
            workspaces.push(grant(other, name));
        }
        let workspace_name: String = row.get("workspace_name");
        Ok(Me {
            workspaces,
            token: TokenInfo {
                id: principal.token_id,
                name: row
                    .get::<Option<String>, _>("name")
                    .unwrap_or_else(|| "OAuth connection".to_owned()),
                scopes: principal
                    .scopes
                    .iter()
                    .map(|scope| scope.as_str())
                    .collect(),
                project_ids: principal.project_ids.clone(),
                expires_at: row
                    .get::<Option<i64>, _>("expires_at")
                    .map(TimestampMillis::from_millis),
            },
            workspace: Named {
                id: principal.workspace_id,
                name: workspace_name,
            },
            user,
            service_account,
        })
    }
}

pub struct Authorized<'a> {
    api: &'a TokenApi,
    principal: &'a ApiTokenPrincipal,
    scope: ApiTokenScope,
    request_id: &'a str,
}

impl Authorized<'_> {
    fn need(&self, scope: ApiTokenScope) -> Result<()> {
        if self.scope == scope {
            Ok(())
        } else {
            Err(TokenApiError::MissingScope)
        }
    }

    fn approved(&self, project_id: Id) -> bool {
        self.principal.project_ids.contains(&project_id)
    }

    /// The task repository limited to the token's projects, attributing writes to the token.
    fn granted(&self) -> TaskRepository {
        self.api
            .tasks
            .with_project_grant(self.principal.project_ids.clone())
            .with_token(TokenActor {
                token_id: self.principal.token_id,
                service_account: self
                    .principal
                    .service_account
                    .as_ref()
                    .map(|account| (account.id, account.name.clone())),
            })
            .with_revisions()
    }

    /// The public form of `tasks`, with the identifiers built from the approved projects' keys.
    async fn views(&self, tasks: Vec<TaskRecord>) -> Result<Vec<TaskView>> {
        let p = self.principal;
        let keys: std::collections::HashMap<Id, String> = self
            .api
            .tasks
            .approved_projects(p.workspace_id, p.actor_id, &p.project_ids)
            .await?
            .into_iter()
            .map(|project| (project.id, project.key))
            .collect();
        tasks
            .into_iter()
            .map(|task| {
                let key = keys
                    .get(&task.project_id)
                    .ok_or(TokenApiError::NotAvailable)?;
                Ok(TaskView::new(
                    task,
                    &p.project_ids,
                    key,
                    &self.api.web_origin,
                ))
            })
            .collect()
    }

    async fn view(&self, task: TaskRecord) -> Result<TaskView> {
        Ok(self.views(vec![task]).await?.remove(0))
    }

    pub async fn labels(
        &self,
        project_id: Id,
        cursor: Option<&str>,
        limit: Option<usize>,
    ) -> Result<Page<LabelRecord>> {
        self.need(ApiTokenScope::TasksRead)?;
        let limit = page_limit(cursor, limit)?;
        if !self.approved(project_id) {
            return Err(TokenApiError::NotAvailable);
        }
        let p = self.principal;
        Ok(self
            .api
            .tasks
            .labels(p.workspace_id, Some(project_id), p.actor_id, cursor, limit)
            .await?)
    }

    pub async fn members(
        &self,
        cursor: Option<&str>,
        limit: Option<usize>,
    ) -> Result<Page<MemberView>> {
        self.need(ApiTokenScope::TasksRead)?;
        let limit = page_limit(cursor, limit)?;
        let cursor = cursor
            .map(str::parse)
            .transpose()
            .map_err(|_| TokenApiError::Invalid("Invalid cursor or limit"))?;
        let p = self.principal;
        let (members, next) = WorkspaceRepository::new(self.api.tasks.database().clone())
            .members(p.workspace_id, p.actor_id, cursor, limit)
            .await
            .map_err(|error| match error {
                WorkspaceError::NotFound => TokenApiError::NotAvailable,
                WorkspaceError::Unavailable(error) => TokenApiError::Internal(error.to_string()),
                error => TokenApiError::Internal(error.to_string()),
            })?;
        Ok(Page {
            items: members
                .into_iter()
                .map(|member| MemberView {
                    user_id: member.user_id,
                    display_name: member.display_name,
                })
                .collect(),
            next_cursor: next.map(|id| id.to_string()),
        })
    }

    pub async fn projects(&self) -> Result<Vec<ProjectRecord>> {
        self.need(ApiTokenScope::TasksRead)?;
        let p = self.principal;
        // Apply the grant in SQL; never paginate across unapproved projects.
        Ok(self
            .api
            .tasks
            .approved_projects(p.workspace_id, p.actor_id, &p.project_ids)
            .await?)
    }

    /// Creates a project with the default workflow. The credential must cover all projects, so
    /// the new project is approved for it from the next request on.
    pub async fn create_project(
        &self,
        name: String,
        key: &str,
        color: Option<String>,
    ) -> Result<ProjectRecord> {
        self.need(ApiTokenScope::TasksWrite)?;
        if !self.principal.all_projects {
            return Err(TokenApiError::AllProjectsRequired);
        }
        let name = name.trim().to_owned();
        if name.is_empty() || name.chars().count() > 200 {
            return Err(TokenApiError::Invalid("Invalid project name"));
        }
        let key = normalize_project_key(key).ok_or(TokenApiError::Invalid(
            "A project key has 1 to 20 letters, digits or underscores",
        ))?;
        let color = valid_color(color, DEFAULT_PROJECT_COLOR)?;
        let p = self.principal;
        self.granted()
            .create_project(
                p.workspace_id,
                p.actor_id,
                name,
                key,
                color,
                false,
                self.request_id,
                TimestampMillis::now(),
            )
            .await
            .map_err(|error| match error {
                TaskError::Conflict => {
                    TokenApiError::Invalid("A project with this key already exists")
                }
                error => error.into(),
            })
    }

    pub async fn milestones(&self, project_id: Id) -> Result<Vec<MilestoneRecord>> {
        self.need(ApiTokenScope::TasksRead)?;
        if !self.approved(project_id) {
            return Err(TokenApiError::NotAvailable);
        }
        let p = self.principal;
        Ok(self
            .api
            .tasks
            .milestones(p.workspace_id, project_id, p.actor_id)
            .await?)
    }

    pub async fn cycles(&self, project_id: Id) -> Result<Vec<CycleView>> {
        self.need(ApiTokenScope::TasksRead)?;
        if !self.approved(project_id) {
            return Err(TokenApiError::NotAvailable);
        }
        let p = self.principal;
        let cycles = self
            .api
            .tasks
            .cycles(p.workspace_id, project_id, p.actor_id)
            .await?;
        Ok(cycle_views(cycles, TimestampMillis::now()))
    }

    pub async fn statuses(
        &self,
        project_id: Id,
        cursor: Option<&str>,
        limit: Option<usize>,
    ) -> Result<Page<StatusRecord>> {
        self.need(ApiTokenScope::TasksRead)?;
        let limit = page_limit(cursor, limit)?;
        if !self.approved(project_id) {
            return Err(TokenApiError::NotAvailable);
        }
        let p = self.principal;
        Ok(self
            .granted()
            .statuses(p.workspace_id, project_id, p.actor_id, cursor, limit)
            .await?)
    }

    pub async fn list_tasks(&self, query: TaskQuery) -> Result<Page<TaskView>> {
        self.need(ApiTokenScope::TasksRead)?;
        let view = match query.view_id {
            Some(view_id) => Some(self.saved_view(view_id).await?.state.ok_or(
                TokenApiError::Invalid(
                    "The view's saved state no longer parses; open the view in Orbit and save it again",
                ),
            )?),
            None => None,
        };
        let (sort, order) = query
            .sort
            .clone()
            .or_else(|| {
                view.as_ref().map(|view| {
                    crate::task_routes::task_order_by_field(
                        view.display.order_by,
                        view.display.order_direction,
                        view.display.order_field_id,
                    )
                    // a view parses only with its field id when it sorts by a field
                    .unwrap_or((TaskSort::Position, SortOrder::Asc))
                })
            })
            .unwrap_or((TaskSort::CreatedAt, SortOrder::Desc));
        let limit = query.limit.unwrap_or(50);
        if !(1..=100).contains(&limit)
            || query
                .query
                .as_ref()
                .is_some_and(|q| q.chars().count() > 500)
            || query.cursor.as_ref().is_some_and(|c| c.len() > 4096)
        {
            return Err(TokenApiError::Invalid(
                "Invalid query length, cursor, or limit",
            ));
        }
        if query
            .priority
            .as_deref()
            .is_some_and(|p| !PRIORITIES.contains(&p))
        {
            return Err(TokenApiError::Invalid("Invalid priority"));
        }
        let project_ids = match query.project_id {
            Some(id) if !self.approved(id) => return Err(TaskError::NotFound.into()),
            Some(id) => vec![id],
            None => self.principal.project_ids.clone(),
        };
        if let Some(parent) = query.parent_task_id {
            self.task(&parent.to_string()).await?;
        }
        let condition = |field, operator, value| {
            FilterNode::Condition(Condition {
                field,
                field_id: None,
                operator,
                value,
            })
        };
        let mut children = vec![condition(
            FilterField::Project,
            FilterOperator::Is,
            json!(
                project_ids
                    .iter()
                    .map(ToString::to_string)
                    .collect::<Vec<_>>()
            ),
        )];
        if let Some(text) = query.query.filter(|q| !q.is_empty()) {
            children.push(condition(
                FilterField::Text,
                FilterOperator::Contains,
                json!(text),
            ));
        }
        if let Some(id) = query.status_id {
            children.push(condition(
                FilterField::Status,
                FilterOperator::Is,
                json!([id.to_string()]),
            ));
        }
        match query.assignee {
            Some(AssigneeFilter::User(id)) => children.push(condition(
                FilterField::Assignee,
                FilterOperator::Is,
                json!([id.to_string()]),
            )),
            Some(AssigneeFilter::Unassigned) => children.push(condition(
                FilterField::Assignee,
                FilterOperator::IsEmpty,
                Value::Null,
            )),
            None => {}
        }
        if let Some(id) = query.label_id {
            children.push(condition(
                FilterField::Label,
                FilterOperator::IncludesAny,
                json!([id.to_string()]),
            ));
        }
        if let Some(priority) = query.priority {
            children.push(condition(
                FilterField::Priority,
                FilterOperator::Is,
                json!([priority]),
            ));
        }
        match query.milestone {
            Some(MilestoneFilter::Milestone(id)) => children.push(condition(
                FilterField::Milestone,
                FilterOperator::Is,
                json!([id.to_string()]),
            )),
            Some(MilestoneFilter::Unset) => children.push(condition(
                FilterField::Milestone,
                FilterOperator::IsEmpty,
                Value::Null,
            )),
            None => {}
        }
        match query.cycle {
            Some(CycleFilter::Cycle(id)) => children.push(condition(
                FilterField::Cycle,
                FilterOperator::Is,
                json!([id.to_string()]),
            )),
            Some(CycleFilter::Relative(relative)) => children.push(condition(
                FilterField::Cycle,
                FilterOperator::Is,
                json!([relative.as_str()]),
            )),
            Some(CycleFilter::Unset) => children.push(condition(
                FilterField::Cycle,
                FilterOperator::IsEmpty,
                Value::Null,
            )),
            None => {}
        }
        match query.has_due_date {
            Some(true) => children.push(condition(
                FilterField::DueDate,
                FilterOperator::IsNotEmpty,
                Value::Null,
            )),
            Some(false) => children.push(condition(
                FilterField::DueDate,
                FilterOperator::IsEmpty,
                Value::Null,
            )),
            None => {}
        }
        if let Some(before) = query.due_before {
            children.push(condition(
                FilterField::DueDate,
                FilterOperator::Before,
                json!({ "instant": before.as_millis() }),
            ));
        }
        if let Some(after) = query.due_after {
            children.push(condition(
                FilterField::DueDate,
                FilterOperator::After,
                json!({ "instant": after.as_millis() }),
            ));
        }
        let mut groups = vec![FilterGroup {
            op: GroupOp::And,
            children,
        }];
        let (show_completed, sub_issues) = match view {
            Some(view) => {
                groups.push(view.filter);
                let sub_issues = match view.display.sub_issues {
                    SubIssuesDisplay::Hidden => SubIssuesDisplay::Hidden,
                    SubIssuesDisplay::Nested | SubIssuesDisplay::Flat => SubIssuesDisplay::Flat,
                };
                (view.display.show_completed, sub_issues)
            }
            None => (ShowCompleted::All, SubIssuesDisplay::Flat),
        };
        let filter = TaskFilter {
            tree: crate::repositories::task_filter::and_groups(groups),
            show_completed,
            sort: sort.clone(),
            order: order.clone(),
            parent_task_id: query.parent_task_id,
            sub_issues,
        };
        let p = self.principal;
        let page = self
            .api
            .tasks
            .tasks(
                p.workspace_id,
                p.actor_id,
                &filter,
                query.cursor.as_deref(),
                limit,
                TimestampMillis::now(),
            )
            .await?;
        Ok(Page {
            items: self.views(page.items).await?,
            next_cursor: page.next_cursor,
        })
    }

    pub async fn get_task(&self, task_ref: &str) -> Result<TaskView> {
        self.need(ApiTokenScope::TasksRead)?;
        let task = self.task(task_ref).await?;
        self.view(task).await
    }

    pub async fn create_task(&self, input: NewTask) -> Result<TaskView> {
        self.need(ApiTokenScope::TasksWrite)?;
        validate_task_input(
            Some(&input.title),
            Some(&input.description),
            Some(&input.priority),
        )?;
        if !self.approved(input.project_id) {
            return Err(TokenApiError::NotAvailable);
        }
        let p = self.principal;
        let outcome = self
            .granted()
            .create_task(
                p.workspace_id,
                p.actor_id,
                CreateTask {
                    project_id: input.project_id,
                    status_id: input.status_id,
                    title: input.title,
                    description: input.description,
                    description_json: None,
                    source_url: None,
                    priority: input.priority,
                    position: None,
                    assignee_ids: input.assignee_ids,
                    label_ids: input.label_ids,
                    due_start_at: input.due_start_at,
                    due_at: input.due_at,
                    parent_task_id: input.parent_task_id,
                    milestone_id: input.milestone_id,
                    cycle_id: input.cycle_id,
                    estimate: input.estimate,
                },
                self.request_id,
                TimestampMillis::now(),
            )
            .await?;
        self.view(outcome.task).await
    }

    pub async fn update_task(
        &self,
        task_ref: &str,
        expected_version: u64,
        patch: TaskPatch,
    ) -> Result<TaskView> {
        self.need(ApiTokenScope::TasksWrite)?;
        validate_task_input(
            patch.title.as_deref(),
            patch.description.as_deref(),
            patch.priority.as_deref(),
        )?;
        let recurrence = patch
            .recurrence
            .map(|value| value.map(|recurrence| recurrence.rule()).transpose())
            .transpose()?;
        let p = self.principal;
        let id = self.task_id(task_ref).await?;
        let outcome = self
            .granted()
            .update_task(
                p.workspace_id,
                p.actor_id,
                &TaskUpdate {
                    id,
                    expected_version,
                    changes: TaskChanges {
                        project_id: patch.project_id,
                        title: patch.title,
                        description: patch.description,
                        status_id: patch.status_id,
                        priority: patch.priority,
                        assignee_ids: patch.assignee_ids,
                        label_ids: patch.label_ids,
                        due_start_at: patch.due_start_at,
                        due_at: patch.due_at,
                        parent_task_id: patch.parent_task_id,
                        recurrence,
                        milestone_id: patch.milestone_id,
                        cycle_id: patch.cycle_id,
                        estimate: patch.estimate,
                        ..Default::default()
                    },
                },
                self.request_id,
                TimestampMillis::now(),
            )
            .await?;
        self.view(outcome.task).await
    }

    /// Moves the task and its sub-issues to the trash; with `permanent`, deletes it forever,
    /// also from the trash (see [`TaskRepository::purge_task`]). `permanent` also needs
    /// `tasks:manage`, which service accounts and agents never have.
    pub async fn delete_task(
        &self,
        task_ref: &str,
        expected_version: u64,
        permanent: bool,
    ) -> Result<()> {
        self.need(ApiTokenScope::TasksWrite)?;
        if permanent && !self.principal.allows(ApiTokenScope::TasksManage) {
            return Err(TokenApiError::PurgeNeedsManage);
        }
        let p = self.principal;
        let id = self.task_id(task_ref).await?;
        let (tasks, now) = (self.granted(), TimestampMillis::now());
        if !permanent {
            let deleted = tasks.delete_task(
                p.workspace_id,
                id,
                p.actor_id,
                expected_version,
                self.request_id,
                now,
            );
            return Ok(deleted.await?);
        }
        tasks
            .purge_task(
                p.workspace_id,
                id,
                p.actor_id,
                Some(expected_version),
                self.request_id,
                now,
            )
            .await
            .map_err(|error| match error {
                TaskError::Forbidden => TokenApiError::PurgeForbidden,
                error => error.into(),
            })
    }

    /// The id of a task by UUID or identifier (`ENG-12`), for every task operation: a value that
    /// is neither is invalid, an identifier of no task is not found.
    async fn task_id(&self, task_ref: &str) -> Result<Id> {
        let p = self.principal;
        match self
            .api
            .tasks
            .resolve_task_id(p.workspace_id, task_ref)
            .await
        {
            Err(TaskError::NotFound) if parse_task_identifier(task_ref).is_none() => {
                Err(TokenApiError::Invalid("Invalid identifier"))
            }
            result => Ok(result?),
        }
    }

    /// [`Self::task_id`] of an optional reference, such as a `parent_task_id` field.
    pub async fn optional_task_id(&self, task_ref: Option<&str>) -> Result<Option<Id>> {
        match task_ref {
            Some(task_ref) => self.task_id(task_ref).await.map(Some),
            None => Ok(None),
        }
    }

    /// A live task in an approved project, by UUID or identifier (`ENG-12`).
    async fn task(&self, task_ref: &str) -> Result<TaskRecord> {
        let p = self.principal;
        let id = self.task_id(task_ref).await?;
        let task = self
            .api
            .tasks
            .get_task(p.workspace_id, id, p.actor_id)
            .await?;
        if self.approved(task.project_id) {
            Ok(task)
        } else {
            Err(TaskError::NotFound.into())
        }
    }

    pub async fn comments(
        &self,
        task_ref: &str,
        cursor: Option<&str>,
        limit: Option<usize>,
    ) -> Result<Page<CommentRecord>> {
        self.need(ApiTokenScope::TasksRead)?;
        let limit = page_limit(cursor, limit)?;
        let task = self.task(task_ref).await?;
        let p = self.principal;
        Ok(self
            .api
            .tasks
            .comments(p.workspace_id, task.id, p.actor_id, cursor, limit)
            .await?)
    }

    pub async fn create_comment(&self, task_ref: &str, comment: NewComment) -> Result<CommentRecord> {
        self.need(ApiTokenScope::TasksWrite)?;
        let body = comment.body;
        if body.trim().is_empty() || body.chars().count() > 100_000 || body.len() > 100_000 {
            return Err(TokenApiError::Invalid("Invalid comment body"));
        }
        if !comment.mentioned_user_ids.is_empty() && self.principal.service_account.is_some() {
            return Err(TokenApiError::Invalid(
                "mentioned_user_ids needs a personal token: a service account notifies nobody",
            ));
        }
        let p = self.principal;
        let id = self.task_id(task_ref).await?;
        Ok(self
            .granted()
            .create_comment(
                p.workspace_id,
                id,
                p.actor_id,
                comment.parent_id,
                CommentContent::Markdown {
                    body,
                    mentioned_user_ids: comment.mentioned_user_ids,
                },
                self.request_id,
                TimestampMillis::now(),
            )
            .await?)
    }

    /// Docs and chat act as the token's creator, so they need a personal token.
    fn content<'r, T>(
        &self,
        scope: ApiTokenScope,
        repository: &'r Option<Arc<T>>,
    ) -> Result<&'r Arc<T>> {
        self.need(scope)?;
        if self.principal.service_account.is_some() {
            return Err(TokenApiError::NotAvailable);
        }
        repository.as_ref().ok_or(TokenApiError::NotAvailable)
    }

    /// Each doc's `version` is its [`revision`], as in [`DocView`]. With `project_id` (an
    /// approved project), only the global docs, the project's teamspace and private docs: the
    /// docs of teamspaces linked to other projects are left out.
    pub async fn list_docs(&self, project_id: Option<Id>) -> Result<PageList> {
        let pages = self.content(ApiTokenScope::DocsRead, &self.api.pages)?;
        let p = self.principal;
        if project_id.is_some_and(|id| !self.approved(id)) {
            return Err(TaskError::NotFound.into());
        }
        let mut list = pages
            .pages(p.workspace_id, p.actor_id)
            .await
            .map_err(hidden_page)?;
        // An external agent: only the docs of global teamspaces and its projects' teamspaces
        // (`crate::agent_scope`).
        if p.agent.is_some() {
            let allowed = self.agent_teamspaces().await?;
            list.items
                .retain(|page| page.teamspace_id.is_some_and(|id| allowed.contains(&id)));
        }
        if let Some(project_id) = project_id {
            let other: HashSet<Id> = sqlx::query_scalar::<_, String>(
                "SELECT id FROM teamspaces WHERE workspace_id = $1 AND project_id IS NOT NULL \
                 AND project_id <> $2",
            )
            .bind(p.workspace_id.to_string())
            .bind(project_id.to_string())
            .fetch_all(self.api.tasks.database().pool())
            .await
            .map_err(TaskError::from)?
            .iter()
            .filter_map(|id| id.parse().ok())
            .collect();
            list.items
                .retain(|page| !page.teamspace_id.is_some_and(|id| other.contains(&id)));
        }
        for page in &mut list.items {
            page.version = revision(page.version, page.updated_at);
        }
        Ok(list)
    }

    /// The teamspaces whose docs an external agent may use: the global ones (no project link) and
    /// those linked to its card's projects that its bot user sees (`crate::agent_scope`).
    pub(crate) async fn agent_teamspaces(&self) -> Result<HashSet<Id>> {
        Ok(
            sqlx::query("SELECT id, project_id FROM teamspaces WHERE workspace_id = $1")
                .bind(self.principal.workspace_id.to_string())
                .fetch_all(self.api.tasks.database().pool())
                .await
                .map_err(TaskError::from)?
                .iter()
                .filter(|row| {
                    crate::agent_scope::teamspace_project_allowed(
                        &self.principal.project_ids,
                        row.get::<Option<String>, _>("project_id").as_deref(),
                    )
                })
                .filter_map(|row| row.get::<String, _>("id").parse().ok())
                .collect(),
        )
    }

    pub async fn get_doc(&self, page_id: Id) -> Result<DocView> {
        let pages = self.content(ApiTokenScope::DocsRead, &self.api.pages)?;
        let p = self.principal;
        let page = pages
            .get_page(p.workspace_id, page_id, p.actor_id)
            .await
            .map_err(hidden_page)?;
        self.teamspace_allowed(page.teamspace_id).await?;
        self.doc_view(pages, page).await
    }

    /// For an external agent, refuses (as "not available") a doc space outside its projects'
    /// teamspaces (`crate::agent_scope`); allows everything for others.
    async fn teamspace_allowed(&self, teamspace_id: Option<Id>) -> Result<()> {
        let p = self.principal;
        if p.agent.is_none() {
            return Ok(());
        }
        let mut conn = self.api.tasks.database().pool().acquire().await?;
        if crate::agent_scope::teamspace_allowed(
            &mut conn,
            p.agent.as_ref(),
            &p.project_ids,
            teamspace_id,
        )
        .await?
        {
            Ok(())
        } else {
            Err(TokenApiError::NotAvailable)
        }
    }

    /// [`Self::teamspace_allowed`] of an existing doc.
    async fn doc_allowed(&self, pages: &PageRepository, page_id: Id) -> Result<()> {
        let p = self.principal;
        if p.agent.is_none() {
            return Ok(());
        }
        let page = pages
            .get_page(p.workspace_id, page_id, p.actor_id)
            .await
            .map_err(hidden_page)?;
        self.teamspace_allowed(page.teamspace_id).await
    }

    async fn doc_view(&self, pages: &PageRepository, mut page: PageRecord) -> Result<DocView> {
        let markdown = self.markdown(pages, &page.content).await?;
        let values = self.row_values(&page).await?;
        page.version = revision(page.version, page.updated_at);
        Ok(DocView {
            page,
            markdown,
            values,
        })
    }

    /// `blocks` as Markdown, with the links of [`Self::doc_links`].
    async fn markdown(&self, pages: &PageRepository, blocks: &[Value]) -> Result<String> {
        let links = self.doc_links(pages, blocks).await?;
        Ok(blocks_to_markdown(blocks, &links))
    }

    /// How the links of `blocks` show: the titles of the linked pages and the Drive files that
    /// the actor can see. An external agent gets the intersection of its bot user's access and its
    /// card (`crate::agent_scope`): only the titles of docs it may read, and Drive names only with
    /// `drive:read`. Others show as "Untitled" and a locked file.
    async fn doc_links(&self, pages: &PageRepository, blocks: &[Value]) -> Result<DocLinks> {
        let p = self.principal;
        let mut linked = HashSet::new();
        linked_pages(blocks, &mut linked);
        let mut titles = HashMap::new();
        if !linked.is_empty() {
            let allowed = match p.agent {
                Some(_) => Some(self.agent_teamspaces().await?),
                None => None,
            };
            let visible = pages
                .pages(p.workspace_id, p.actor_id)
                .await
                .map_err(hidden_page)?;
            for summary in visible.items {
                let id = summary.id.to_string();
                let on_card = allowed.as_ref().is_none_or(|allowed| {
                    summary
                        .teamspace_id
                        .is_some_and(|space| allowed.contains(&space))
                });
                if on_card && linked.contains(&id) {
                    titles.insert(id, summary.title);
                }
            }
            // Database rows and their sub-pages are not in the tree: look each one up with the
            // same checks (upstream 261e139b).
            for id in &linked {
                let Ok(page_id) = id.parse::<Id>() else {
                    continue;
                };
                if titles.contains_key(id) {
                    continue;
                }
                let Ok(page) = pages.get_page(p.workspace_id, page_id, p.actor_id).await else {
                    continue;
                };
                let on_card = allowed.as_ref().is_none_or(|allowed| {
                    page.teamspace_id
                        .is_some_and(|space| allowed.contains(&space))
                });
                if on_card && page.deleted_at.is_none() {
                    titles.insert(id.clone(), page.title);
                }
            }
        }
        let drive = if p.agent.is_none() || p.allows(ApiTokenScope::DriveRead) {
            self.drive_files(blocks).await?
        } else {
            HashMap::new()
        };
        Ok(DocLinks(titles, drive))
    }

    /// What the actor may see of the Drive files of `content`.
    async fn drive_files(
        &self,
        content: &[Value],
    ) -> Result<HashMap<(String, String), DriveRefState>> {
        let refs = drive_refs(content);
        if refs.is_empty() {
            return Ok(HashMap::new());
        }
        let mut connection = self.api.tasks.database().pool().acquire().await?;
        Ok(resolve_all(&mut connection, self.principal.actor_id, &refs).await?)
    }

    pub async fn create_doc(&self, mut input: NewDoc) -> Result<DocView> {
        let pages = self.content(ApiTokenScope::DocsWrite, &self.api.pages)?;
        validate_doc_input(
            Some(&input.title),
            input.icon.as_deref(),
            Some(&input.markdown),
        )?;
        let content = match input.markdown.trim() {
            "" => Vec::new(),
            _ => self.blocks(&input.markdown).await?,
        };
        if block_count(&content) > MAX_BLOCKS {
            return Err(PageError::TooLarge.into());
        }
        let p = self.principal;
        // An external agent writes only where it reads: under a doc there, or at the root of a
        // global teamspace or one of its projects'; never in a private space.
        if p.agent.is_some() {
            match input.parent_id {
                Some(parent) => self.doc_allowed(pages, parent).await?,
                None if input.private == Some(true) => return Err(TokenApiError::NotAvailable),
                None => {
                    // No teamspace: the default one (the first), named here so the check and the
                    // write use the same one.
                    if input.teamspace_id.is_none() {
                        input.teamspace_id = sqlx::query_scalar::<_, String>(
                            "SELECT id FROM teamspaces WHERE workspace_id = $1 ORDER BY position, id LIMIT 1",
                        )
                        .bind(p.workspace_id.to_string())
                        .fetch_optional(self.api.tasks.database().pool())
                        .await?
                        .and_then(|id| id.parse().ok());
                    }
                    self.teamspace_allowed(input.teamspace_id).await?;
                }
            }
        }
        let page = pages
            .create_page_with_content(
                p.workspace_id,
                p.actor_id,
                CreatePage {
                    kind: crate::repositories::pages::PageKind::Page,
                    parent_id: input.parent_id,
                    space: SpaceRequest {
                        teamspace_id: input.teamspace_id,
                        private: input.private,
                    },
                    title: input.title,
                    icon: input.icon,
                    position: None,
                },
                &content,
                self.request_id,
                TimestampMillis::now(),
            )
            .await?;
        self.doc_view(pages, page).await
    }

    /// `expected_version` is the doc's `version` as read (its [`revision`]).
    pub async fn update_doc(
        &self,
        page_id: Id,
        expected_version: u64,
        patch: DocPatch,
    ) -> Result<DocView> {
        let pages = self.content(ApiTokenScope::DocsWrite, &self.api.pages)?;
        validate_doc_input(
            patch.title.as_deref(),
            patch.icon.as_ref().and_then(Option::as_deref),
            patch.markdown.as_deref(),
        )?;
        self.doc_allowed(pages, page_id).await?;
        let p = self.principal;
        let changes = PageChanges {
            title: patch.title,
            icon: patch.icon,
            ..PageChanges::default()
        };
        let page = match patch.markdown {
            // Merged onto the current document with the links of `doc_view`, so the blocks the
            // Markdown leaves as read stay exactly as they are.
            Some(markdown) => {
                let members = members(self.api.tasks.database().pool(), p.workspace_id).await?;
                // The links of the current content, as `doc_view` shows them; the write checks
                // the revision, so the read has the content the client saw.
                let current = pages
                    .get_page(p.workspace_id, page_id, p.actor_id)
                    .await
                    .map_err(hidden_page)?;
                let links = self.doc_links(pages, &current.content).await?;
                pages
                    .update_page_markdown_at_revision(
                        p.workspace_id,
                        page_id,
                        p.actor_id,
                        expected_version,
                        changes,
                        MarkdownContent {
                            markdown,
                            members,
                            links: Arc::new(links),
                        },
                        self.request_id,
                        TimestampMillis::now(),
                    )
                    .await?
            }
            None => {
                pages
                    .update_page_at_revision(
                        p.workspace_id,
                        page_id,
                        p.actor_id,
                        expected_version,
                        changes,
                        self.request_id,
                        TimestampMillis::now(),
                    )
                    .await?
            }
        };
        self.doc_view(pages, page).await
    }

    /// The docs, for a move or a trash: REST authorizes these with `docs:write` (as it always
    /// did), MCP with `docs:manage`.
    fn docs_to_manage(&self) -> Result<&Arc<PageRepository>> {
        let scope = match self.scope {
            ApiTokenScope::DocsManage => ApiTokenScope::DocsManage,
            _ => ApiTokenScope::DocsWrite,
        };
        self.content(scope, &self.api.pages)
    }

    /// Moves the doc and its sub-docs to the trash. `expected_version` is the doc's `version` as
    /// read (its [`revision`]).
    pub async fn delete_doc(&self, page_id: Id, expected_version: u64) -> Result<()> {
        let pages = self.docs_to_manage()?;
        let p = self.principal;
        pages
            .delete_page_at_revision(
                p.workspace_id,
                page_id,
                p.actor_id,
                expected_version,
                self.request_id,
                TimestampMillis::now(),
            )
            .await?;
        Ok(())
    }

    /// `expected_version` is the doc's `version` as read (its [`revision`]).
    pub async fn move_doc(
        &self,
        page_id: Id,
        expected_version: u64,
        target: DocMove,
    ) -> Result<DocView> {
        let pages = self.docs_to_manage()?;
        let p = self.principal;
        let moved = pages
            .move_page_at_revision(
                p.workspace_id,
                page_id,
                p.actor_id,
                expected_version,
                target.parent_id,
                SpaceRequest {
                    teamspace_id: target.teamspace_id,
                    private: target.private,
                },
                target.position.map_or(i64::MAX, |position| {
                    i64::try_from(position).unwrap_or(i64::MAX)
                }),
                target.dry_run,
                self.request_id,
                TimestampMillis::now(),
            )
            .await?;
        self.doc_view(pages, moved.page).await
    }

    /// The history of a doc, newest first, without content.
    pub async fn doc_versions(
        &self,
        page_id: Id,
        cursor: Option<&str>,
        limit: Option<usize>,
    ) -> Result<PageVersionList> {
        let pages = self.content(ApiTokenScope::DocsRead, &self.api.pages)?;
        let limit = page_limit(cursor, limit)?;
        let p = self.principal;
        pages
            .page_versions(p.workspace_id, page_id, p.actor_id, cursor, limit)
            .await
            .map_err(|error| match error {
                PageError::InvalidCursor => TokenApiError::Page(error),
                error => hidden_page(error),
            })
    }

    pub async fn doc_version(&self, page_id: Id, version_id: Id) -> Result<DocVersionView> {
        let pages = self.content(ApiTokenScope::DocsRead, &self.api.pages)?;
        let p = self.principal;
        let version = pages
            .page_version(p.workspace_id, page_id, version_id, p.actor_id)
            .await
            .map_err(hidden_page)?;
        let markdown = self.markdown(pages, &version.content).await?;
        Ok(DocVersionView { version, markdown })
    }

    /// Doc blocks from Markdown; `@Name` mentions of workspace members become mentions.
    async fn blocks(&self, markdown: &str) -> Result<Vec<Value>> {
        let database = self.api.tasks.database();
        let members = members(database.pool(), self.principal.workspace_id).await?;
        Ok(markdown_to_blocks(markdown, &members))
    }

    pub async fn conversations(&self) -> Result<Vec<ConversationRecord>> {
        let chat = self.content(ApiTokenScope::ChatRead, &self.api.chat)?;
        let p = self.principal;
        chat.list_conversations_for(p.workspace_id, p.actor_id, p.agent.as_ref())
            .await
            .map_err(hidden_chat)
    }

    pub async fn messages(
        &self,
        conversation_id: Id,
        before: Option<Id>,
        limit: Option<usize>,
    ) -> Result<MessagePage> {
        let chat = self.content(ApiTokenScope::ChatRead, &self.api.chat)?;
        let p = self.principal;
        let mut conn = self.api.tasks.database().pool().acquire().await?;
        if !crate::agent_scope::conversation_allowed(&mut conn, p.agent.as_ref(), conversation_id)
            .await?
        {
            return Err(TokenApiError::NotAvailable);
        }
        drop(conn);
        chat.list_messages(
            p.workspace_id,
            p.actor_id,
            conversation_id,
            message_cursor(before, limit)?,
        )
        .await
        .map_err(hidden_chat)
    }

    pub async fn thread(
        &self,
        message_id: Id,
        before: Option<Id>,
        limit: Option<usize>,
    ) -> Result<ThreadPage> {
        let chat = self.content(ApiTokenScope::ChatRead, &self.api.chat)?;
        let p = self.principal;
        let mut conn = self.api.tasks.database().pool().acquire().await?;
        if !crate::agent_scope::message_allowed(&mut conn, p.agent.as_ref(), message_id).await? {
            return Err(TokenApiError::NotAvailable);
        }
        drop(conn);
        chat.get_thread(
            p.workspace_id,
            p.actor_id,
            message_id,
            message_cursor(before, limit)?,
        )
        .await
        .map_err(hidden_chat)
    }

    pub async fn search_messages(&self, input: SearchInput) -> Result<SearchPage> {
        let chat = self.content(ApiTokenScope::ChatRead, &self.api.chat)?;
        if input.query.chars().count() > 500 {
            return Err(TokenApiError::Invalid("Invalid query length"));
        }
        let p = self.principal;
        // An external agent searches only the conversations on its card, in SQL; one outside
        // answers like an unknown conversation.
        if let Some(conversation_id) = input.conversation_id {
            let mut conn = self.api.tasks.database().pool().acquire().await?;
            if !crate::agent_scope::conversation_allowed(
                &mut conn,
                p.agent.as_ref(),
                conversation_id,
            )
            .await?
            {
                return Err(TokenApiError::NotAvailable);
            }
        }
        let input = SearchInput {
            agent: p.agent.clone(),
            ..input
        };
        chat.search_messages(p.workspace_id, p.actor_id, input)
            .await
            .map_err(hidden_chat)
    }
}

/// Doc reads tell no refusal apart from a missing doc; a failing database stays an error.
fn hidden_page(error: PageError) -> TokenApiError {
    match error {
        PageError::Unavailable(error) => TokenApiError::Internal(error.to_string()),
        error @ PageError::Corrupt => TokenApiError::Internal(error.to_string()),
        _ => TokenApiError::NotAvailable,
    }
}

/// [`hidden_page`] for chat reads.
fn hidden_chat(error: ChatError) -> TokenApiError {
    match error {
        ChatError::Unavailable(error) => TokenApiError::Internal(error.to_string()),
        ChatError::Upload(error) => TokenApiError::Internal(error.to_string()),
        _ => TokenApiError::NotAvailable,
    }
}

fn valid_name(name: &str, max: usize, invalid: &'static str) -> Result<String> {
    let name = name.trim();
    if name.is_empty() || name.chars().count() > max {
        return Err(TokenApiError::Invalid(invalid));
    }
    Ok(name.to_owned())
}

/// `#rrggbb` in lower case, or `default` when unset.
fn valid_color(color: Option<String>, default: &str) -> Result<String> {
    let color = color.unwrap_or_else(|| default.to_owned());
    if color.len() == 7
        && color.starts_with('#')
        && color[1..].bytes().all(|byte| byte.is_ascii_hexdigit())
    {
        Ok(color.to_ascii_lowercase())
    } else {
        Err(TokenApiError::Invalid("A color is #rrggbb"))
    }
}

fn page_limit(cursor: Option<&str>, limit: Option<usize>) -> Result<usize> {
    let limit = limit.unwrap_or(50);
    if !(1..=100).contains(&limit) || cursor.is_some_and(|c| c.len() > 4096) {
        return Err(TokenApiError::Invalid("Invalid cursor or limit"));
    }
    Ok(limit)
}

fn message_cursor(before: Option<Id>, limit: Option<usize>) -> Result<MessageCursor> {
    if limit.is_some_and(|n| !(1..=100).contains(&n)) {
        return Err(TokenApiError::Invalid("Invalid limit"));
    }
    Ok(MessageCursor {
        before,
        limit,
        ..Default::default()
    })
}

fn validate_task_input(
    title: Option<&str>,
    description: Option<&str>,
    priority: Option<&str>,
) -> Result<()> {
    if title.is_some_and(|s| s.trim().is_empty() || s.chars().count() > 500)
        || description.is_some_and(|s| s.len() > 50_000)
        || priority.is_some_and(|s| !PRIORITIES.contains(&s))
    {
        return Err(TokenApiError::Invalid(
            "Invalid task title, description or priority",
        ));
    }
    Ok(())
}

/// The limits of the web editor for the title and icon; content up to 200,000 bytes of Markdown.
fn validate_doc_input(
    title: Option<&str>,
    icon: Option<&str>,
    markdown: Option<&str>,
) -> Result<()> {
    if title.is_some_and(|s| s.chars().count() > 500 || s.len() > 2000)
        || icon.is_some_and(|s| s.chars().count() > 64 || s.len() > 256)
        || markdown.is_some_and(|s| s.len() > 200_000)
    {
        return Err(TokenApiError::Invalid(
            "Invalid doc title, icon or markdown",
        ));
    }
    Ok(())
}
