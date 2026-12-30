# Feature behavior

## Persistence status

Milestone one persists setup, login and recovery, sessions, workspaces, memberships, invitations, projects, statuses, labels, tasks, comments, attachments, trash, and audit records. Those flows use the generated `/api/v1` client and never substitute mock records after an error.

Docs pages persist too (tree, content, trash, search; see Docs below).

Chat persists too (channels, direct messages, threads, files, search; see Chat below).

Home, Profile and webhooks still use isolated frontend seed data. Their routes show a `Mock data` badge in every build. Customer email is the helpdesk in Tasks (Support email below). Orbit Mail (upstream's mail client) is on as a trial; see Mail (trial) below.

## Global shell

- First sidebar groups Workspace, Personal, and Manage navigation.
- It collapses to a 56px icon rail; state persists in `orbit:sidebar_collapsed`.
- Search opens the command palette. `Cmd/Ctrl+K` toggles it.
- User menu provides Account settings and a link to Account settings → Appearance (`/profile/appearance`).
- Mobile uses a bottom dock and a full navigation drawer. With mail on, Mail takes Drive's place in the dock (web
  `MobileDock` and the iPhone `Dock`); Drive stays in the drawer.
- Topbar breadcrumbs are route-derived in `Topbar.tsx`.
- Ask bar (`features/askDonna`, desktop widths only, members with the agent on and their ChatGPT connected; losing the connection closes the panel): an "Ask <agent>…" box at the bottom center of every page but Chat; Enter sends to the person's DM with the agent and opens a 400px right panel (`ConversationView` of that DM, lazy chunk) beside the page; Esc/× closes it, the bar opens it again with the same conversation (`panelState.ts`), "Open in Chat" goes to the DM. The bar sets `--ask-bar-space` on the content column and the main scroll areas end with that room (`ask-bar-room` utility in `index.css`); the chevron collapses it to a round button (`orbit:ask_bar_collapsed:<user>`); it hides while a part that uses the page bottom calls `useAskBarCover` (mail composer dock, task selection bar, Drive uploads) or the focus is in another text field (`askBarState.ts`); Mod+J (`ask.open`) shows and focuses it. Tasks, Docs and Drive publish their open task/page/folder (`usePublishPageItem`), sent as `page_context` with each message (`pageContextFor`); see `docs/agent.md`.
- Appearance (port of Coolify's Profile → Appearance, `lib/theme.tsx`): one layout: the contextual sidebar (settings areas, the Tasks area, the docs, chat and drive lists in the sidebar, Back), with the custom theme on the sidebar, its menus (`MenuSurfaceContext`) and ⌘K (the Classic layout, `orbit:layout`, was removed on 2026-11-18; `ThemeProvider` deletes the old key). Color theme Light/System/Dark (default dark, `localStorage.theme`), the custom theme (`lib/customTheme.ts`, `CustomThemeDialog`; replaces Light/System/Dark while set: `ThemeProvider` puts `customThemeVariables` on `<html>` and picks `.dark` from the message colour; picking a base theme clears it; the app sidebar uses `appSidebarTheme`, which puts `.dark` or `.light` on the sidebar so its `dark:` styles follow the sidebar colour), Navigation style Default/Floating (`orbit:nav-style`, `[data-floating]` on `<html>`, `floating:` variant, desktop only) and Style 3D/Flat (`orbit:style`, `[data-flat]`, `flat:` variant on buttons and sidebar items), Per app colours (Custom → Per app: own colours for Docs, Chat and Tasks, Notion/Slack/Linear presets; `setOpenPage` in `AppShell`), Font (`orbit:font`, `[data-font]` sets `--font-ui`, which `--font-sans` reads; Noto Sans default, Geist, Inter, IBM Plex Sans, System, Literata, Mono = Geist Mono; self-hosted `@fontsource-variable/*`, the browser downloads a face only when text uses it) and Text size Small/Compact/Default/Large/Extra large (`orbit:text-size`, `[data-text-size]` sets the root font size to 87.5/93.75/100/112.5/125%, so every rem size, text and spacing, follows; px sizes do not). The iPhone app has the same choices and values, saved on the device (`orbit.font`, `orbit.textSize`); neither is synced to the server. `index.html` applies all of them before first paint. Coolify's Page width and Chart times are not ported.

## Home

`features/home/pages/HomePage.tsx`, cards in `components/HomeCards.tsx`, pure list edits in `layout.ts`, data in `api.ts`.

- Greets the current user; members also see "N tasks due this week · N unread notifications".
- Customizable cards, one layout per user stored on the server (`home_layouts`, `GET`/`PUT /api/v1/workspaces/{id}/home-layout`), shared with the iPhone app. Cards: My tasks, Due soon, Overdue (the caller's open tasks via `POST /tasks/query`), Unread in Inbox, Activity (latest notifications), Unread chat, Recently updated docs, Recent Drive files (Drive search of the last 30 days, sorted by time), Ask Donna (sends through the shell's Ask bar via `AskDonnaContext`; on narrow screens it points to Chat), Routines and Apps (the apps the caller may open, from `GET /apps`, with each app's host; a tap opens the app like the sidebar or the iPhone drawer). Each card loads its own data with the existing APIs and their checks; a card has a row count (3–20, default 7).
- The server owns the catalog (`repositories/workspaces/home_layout.rs`) and filters unknown, repeated and not-allowed cards on read and save; `available` tells the web what the picker may offer. Guests get the chat cards only (`Actor::can_use_home_card`) and may open Home (`guestMayOpen`); cards a guest may not use, saved from a workspace where the person is a member, stay in the saved list. Default: Overdue, Due soon, Inbox, Recent docs, Unread chat.
- Customize (header button): an "Add card" menu, per-card row count, move up/down buttons, remove, and native HTML5 drag to reorder (drop on a card takes its place). Every change saves at once (optimistic, rolls back with a toast on error). While customizing, card rows are `inert`.
- Columns and start page (upstream 5de2f9fe, fork adaptation: kept in the same `home_layouts` row as `column_count` and `start_page`, not upstream's `user_home_layouts` / `auth/home-layout`): while customizing, a settings box sets `Columns` (1 or 2, web only; narrow screens always 1) and `Open Orbit on` (home, tasks, docs, chat, mail, inbox → `/activity`). `Only on this device` keeps a device's own choice (web `localStorage` `orbit:start-page`, iPhone secure storage `orbit.startPage`). The move happens once per load and only when the app opens on Home: web `features/home/startPage.ts` (AppShell marks any other first page), iPhone `hooks/start-page.ts` (the tabs layout covers Home until it has moved). Guests have no start page. A save without `columns`/`start_page` (older iPhone builds) keeps them.
- iPhone (`apps/mobile/src/app/(tabs)/index.tsx`, cards in `components/home/HomeCards.tsx`, pure logic in `data/home.ts`, queries in `hooks/home.ts`): the same layout and cards. Customize is the pencil: an Add card sheet, a rows sheet, up/down and remove (no drag). Saves go one at a time and only the newest waiting list is sent (`latestSaver`), so quick taps reach the server in order; a failure reloads the saved list. The layout reloads when Home gets focus. Cards the phone does not know, and Ask Donna while the person cannot ask the agent (ChatGPT not connected), are hidden but keep their place in the saved list; the Ask Donna card opens the Ask bar's sheet. Guests have Home in their dock and drawer.
- The Home topbar contains search, theme, and settings actions only; the global New menu is intentionally omitted.

## Tasks

Core files: `TasksPage.tsx`, `components/TaskList.tsx`, `components/TaskBoard.tsx`, `components/TaskDetail.tsx`, `ProjectSettingsPage.tsx`.

- Sidebar projects: color square (or the project's icon image), project name, hover settings gear.
- Project icon (Project settings → General → Icon, web and iPhone; those who hold `projects.manage` for the project;
  everyone who sees the project reads it; never guests): `PUT/DELETE/GET /projects/{id}/icon` (multipart `file`,
  PNG/JPEG/WebP by magic bytes, ≤512 KiB, SVG refused; the apps crop to a 256 px square). Table `project_icons` → a
  metered attachment blob of the workspace, in every blob-reference list (as the workspace logo; largest files kind
  `project_icon`); remove, replace, project purge and workspace purge free the file. `GET` follows the project's
  visibility (404 otherwise); `ProjectRecord.icon_url` is a versioned URL. Agent sessions cannot write it
  (`agent/scope.rs`), and API tokens and MCP have no icon route. `ProjectMark` (web `components/common`, mobile `ui`)
  shows it in place of the color dot: sidebar/drawer, Tasks header and project menu, rows, board, task page, pickers,
  menus, filters, groups, docs teamspaces, chat task cards and the mobile task trash. Timeline bars keep the color.
- Sidebar project order is per member (`project_positions`, migration 20261113100200, `GET`/`PUT /project-order`): drag a project row or press Alt+Arrow on it (web), long-press → Move up / Move down in the mobile drawer (not ported to this fork's mobile app yet). Projects not placed yet follow by name; the API project list stays by name.
- The task-list title is a project picker: All tasks or any project can be selected without opening the project rail.
- List and Kanban layouts share filtering and sorting.
- Sorting: manual, priority, created, updated, title.
- Board cards support cross-status and within-column drag placement with a visible placeholder.
- Inline status and priority changes avoid opening task detail.
- Multi-select displays a bottom bulk toolbar for status, priority, assignee, and labels.
- New task creates an empty record and opens task detail with title autofocus; no creation modal.
- Task detail supports title, description, status, priority, assignees, labels, project, due date, activity, comments, replies, and attachments.
- Rich text (migration 0052): the description and comments use the Docs BlockNote editor in a `task` profile
  (`PageEditor` `profile="task"`: no page blocks, no comments; slash menu with Callout and Mermaid; @mentions).
  `tasks.description_json` / `task_comments.body_json` hold the blocks; `description` / `body` keep a markdown copy
  (search, MCP, GitHub, API clients that send markdown, which the server converts: `collab/markdown_import.rs`).
  NULL JSON is a row written before rich text; it is converted (and stored) when first opened or edited. A task created
  with markdown (API, MCP) is converted at once, so its mentions notify. Task lists
  leave `description_json` out (null); `GET /tasks/{id}` and write responses carry it.
- The description is co-edited live like a docs page (`GET /tasks/{id}/collab`, `task_collab_docs` /
  `task_collab_updates`, the same hub keyed by `DocKey { Page | Task }`): cursors, presence avatars, a read-only
  preview until the first sync. Edits project into the task without a version bump; REST and GitHub writes replace the
  live document. A GitHub-linked task is locked. Newly mentioned members get `description_mentioned` (again after 10
  minutes, not while a mention is removed and added back).
- Files pasted, dropped or picked into the description or a comment become image/file blocks; they are task
  attachments with `inline = 1`, left out of the attachment list (which shows only older attachments). Images and files
  pasted into a task's description or comments from another task or a docs page are copied into the task (download,
  inline upload, the block points at the copy), so they stay when the source goes to the trash. The new task dialog has
  no task to upload to: images of other tasks stay as links, docs page images are dropped. Images and files picked there (/image, /file) stay
  in the browser as `blob:` URLs and upload as inline attachments once the task exists. The server accepts any task
  attachment URL of the workspace (API writes). Comments mount their editors only near the screen (the markdown copy
  shows until then), and reply fields when first used. The new task
  dialog keeps file chips and appends the files to the description after create.
- Comments: Cmd/Ctrl+Enter sends; edits use the same editor (Cmd/Ctrl+Enter saves, Esc cancels; Save on an emptied
  comment asks to delete it; an unchanged Save sends nothing); the server reads mentions from the mention nodes and
  notifies only newly mentioned members on edit.
- GitHub comment sync (migration 0100, `github_comments.rs` + `repositories/github_comments.rs`, `docs/github.md`):
  `issue_comment` webhooks of a linked, unpaused issue or pull request become notes of the GitHub service account with
  `github_author_login`/`github_author_avatar_url` (not editable in Orbit; a moderator delete is Orbit-only). A note
  written in Orbit queues a `github.comment` job in its transaction (concurrency 1 on all servers) that reconciles the
  GitHub comment (POST/PATCH/DELETE with the App installation token). Echoes are skipped by the App's bot login or
  `performed_via_github_app` and by the stored `github_comment_id`. Debug builds honour `ORBIT_DEV_GITHUB_API_URL`.
  Their notifications have no `actor_user_id` but `actor_github_login` (`NotificationActor::Github`), so no member
  is skipped as the actor; the inbox and push show "login (GitHub)".
- Followers (migration 0090, `task_followers`, `repositories/task_followers.rs`): the creator (a person, not a service
  account), assignees, comment authors and @mentioned members follow a task; the Followers field of the task side panel
  (web and mobile) lists them and has Follow / Unfollow (`GET …/tasks/{id}/followers`, `PUT`/`DELETE …/followers/me`).
  A new comment notifies the other followers (`task_commented`; a member it @mentions gets only `comment_mentioned`),
  and a chosen status (not one a project move picks) notifies them (`task_status_changed`; a member assigned in the
  same change gets only `task_assigned`). Never the actor; service-account writes notify nobody; Donna comments as the
  driver, so the other followers are notified. Guests cannot follow, and followers who are no longer active members
  are neither listed nor notified. The push preference is `followed_tasks`. No email.
- Projects, workflows, labels, tasks, comments, and task attachments persist in SQLite.
- Labels belong to one project (Project settings → Labels); a task takes only its project's labels. Moving a task keeps the labels whose name the target project also has. Views across projects merge same-named labels: label filters store the label key (the name) and the server matches it case-insensitively in every project (an id saved before migration 0051 stands for its name and becomes a key when the filter is edited); group-by-label, filter pickers and bulk label menus show one entry per name. Views across projects show no labels of trashed projects.
- Label rules (Project settings → Rules, owners and admins: `label_rules.manage`; migration 0099): "if a task has label X, assign person Y". Every label a task gets goes through `repositories::label_rules::insert_task_label` (create, update, bulk, project move, API tokens, MCP, the agent, GitHub sync, Discord), so the rules run in one place. A rule also runs at once for the open tasks (status category unstarted or started, not deleted) that already have its label when it is created or turned on, when a name map entry moves or is removed, and when the owner switch is turned on (`apply_to_labeled_tasks`); a backup item restore does not run them (the task keeps the assignees it had). Rules only add assignees, skip people already assigned and people who cannot be assigned (not a member, guest, suspended), and never fail the task write. Each assignment notifies like a normal one (from the person who added the label) and writes a `task.assigned_by_rule` event without an actor: the activity reads "Assigned by rule: label → person". The owner switch (off by default) makes `owner:<name>` assign the one member whose handle (email before `@`), name, or name with dashes for spaces is `<name>`, without regard to case; a rule of an `owner:` label is that name's map entry ("Owner names" under the switch: a member picker for each unmatched name, and the mapped names to change or remove): it wins over the handle match even when it is off or the switch is off, and the name no longer counts as unmatched; without a rule the label falls back to the handle match. The card lists the `owner:` names that match nobody (or several members). The agent has `list_label_rules` and `create_label_rule`.
- Writes include the observed record version. Stale writes restore the server record and expose a conflict prompt.
- Bulk and reorder requests are one atomic request of at most 100 items. Empty unchanged choices are local no-ops.
- Task and project trash have server-backed restore flows and 30-day retention. The trash page has a search box and
  read-only previews (`/tasks-trash/task/:id`, `/tasks-trash/project/:id`; `GET tasks/trash/{id}`, `projects/trash/{id}`
  and `projects/trash/{id}/tasks`) with who trashed the item (from the audit log), when, and when it is purged. Owners and
  admins (`can_purge_task`) delete forever (`DELETE tasks/{id}/permanent`, `projects/{id}/permanent`) or empty the trash
  (`POST tasks/trash/empty`); a project is purged 200 tasks per write transaction. The iPhone trash lists, restores and purges (no preview yet: `.ai/iphone-audit.md`).
- Recurring tasks (migration 20261113100000, `task_recurrences`; `repositories/task_recurrences.rs`): a rule per series
  (daily/weekly/monthly/yearly, interval, weekdays for weekly rules from the due date, base `due` or `completion`),
  anchored on the due date in the time zone of the member who set it. Completing an occurrence creates the next one in
  the same write transaction (`spawn_next_in_tx`, after the sub-issue automation, on every write path); its
  `recurrence_next_id` makes it spawn only once, also when reopened and completed again. `recurrence` on `PATCH tasks/{id}`,
  MCP `update_task` and Donna's `update_task`; web: the Repeat field under Due date in the task panel. The next occurrence copies the assignees who still see the
  project, the labels and the followers.

### Sub-issues

Core files: `server/internal/tasks/core_subissues.go` (parent checks, tree walks, auto-close), `features/views/taskTree.ts`,
`components/TreeGutter.tsx`, `components/TaskSubIssues.tsx`, `useParentActions.ts`, `views/nestDrop.ts` + `useNestDrop.ts`.

- `tasks.parent_task_id` (migration 0034): unlimited depth, parent may be in another project of the same workspace. Self-parent
  or a cycle → 422 `parent_cycle`; missing/trashed parent → 422 `parent_invalid`.
- Task JSON: `parent`, `sub_issue_count`, `sub_issue_closed_count` (closed = completed, cancelled, duplicate); `ancestors` on
  GET one; `trashed_descendant_count` in trash.
- Display `sub_issues`: nested (default, list only) / flat / hidden. Nested subtrees stay in their root's group; a match
  whose parent is filtered out shows as a root with a "Parent ›" prefix. Filters: Parent (task or "No parent"), Sub-issues.
- Drag onto the middle of a row or card nests it (toast + Undo); in nested mode an edge drop makes a sibling (beside a root
  row = detach). BulkBar has Set parent… / Remove parent.
- Per-project automations, default on: close the parent when every sub-issue is closed and one is completed; close open
  sub-issues when the parent closes (same category). They run in the write transaction for PATCH, bulk, delete and GitHub
  sync; PATCH/bulk responses carry `auto_closed` for the toasts.
- Deleting a task trashes its subtree; restoring it restores what was trashed with it. A task restored alone under a trashed
  parent comes back top-level.

### Milestones, cycles and estimates

Core files: server `repositories/tasks/milestones.rs`, `repositories/tasks/cycles.rs` (migrations `20261113100600`,
`20261113100700`, upstream `20261111122213` and `20261112175306`); web `ProjectMilestonesCard.tsx`, `ProjectCyclesCard.tsx`, `PlanningPickers.tsx`, `planningLib.ts`,
`timeline/`; mobile `tasks/settings/[projectId].tsx`.

- Both belong to one project. A task has at most one milestone (`milestone_id`) and one cycle (`cycle_id`), independent of
  each other and of sub-issues: a milestone is the "what" (a workstream; it spans cycles), a cycle the "when".
- Milestone: name, description, `target_at`, order; "Late" when the target passed and a task is open. Cycle: number,
  optional name, `[starts_at, ends_at)` in epoch ms (the client picks days in its local time zone); overlapping cycles of a
  project → 409 `cycle_overlap`.
- Progress (`plan_progress_sql`): live tasks without cancelled and duplicate ones, each sub-issue counted as its own
  task; done = `completed` category; points sum the estimates (0-1000).
- "Move unfinished tasks to next cycle" (409 `no_next_cycle`) moves open tasks to the first later cycle and writes a
  `task_cycle_carryovers` row per task; the old cycle's `carried_over_count` keeps them, so a past cycle does not look
  done. There is no cycle close state and no "back to backlog" policy (bulk-clear the cycle instead).
- Moving a task to another project keeps the milestone only when that project has one with the same name, and always
  clears the cycle. Recurrence keeps the milestone and estimate, not the cycle.

### Linked docs

- "Add doc" (task detail, beside Add relation and Add sub-issue; also on mobile) links Docs pages to a task
  (`task_doc_links`, migration 20261114000100; `repositories/task_doc_links.rs`). The task's "Docs" list and the page's
  "Linked tasks" (under its title) show only what the reader sees: pages in a teamspace or their own private space,
  live tasks in projects they see. Any non-guest member who sees both may link or unlink; guests reach neither side.
- Link and unlink are `task.doc_linked` / `task.doc_unlinked` audit events on the task with only the page id; the
  task activity adds `page_title` for readers who see the page. A trashed page or task hides the link until restore;
  a hard delete of either side removes it (FK cascade).
- Routes: `GET/POST /tasks/{id}/linked-docs`, `DELETE /tasks/{id}/linked-docs/{page_id}`,
  `GET /pages/{id}/linked-tasks`. Donna: `link_doc_to_task`, `unlink_doc_from_task`, `linked_docs` in `get_task`,
  `linked_tasks` in `read_page`. Not in the public API or MCP (they list task relations, not doc links; `list_task_activity` shows a linked doc only with docs access) and not in the
  workspace export.

### Linked Drive items

- "Link from Drive" (task detail, beside Add doc; picker = `DriveFilePicker` with search, folders and "Link this
  folder"; mobile `DriveChoices`) and "Link to task…" (Drive item menu and the one-item selection bar's "Tasks";
  web `TaskLinksDialog`, mobile `TaskLinksSheet`, both with the item's "Linked to N tasks") link Drive files and
  folders to tasks (`task_drive_links`, migration 20261218081805; `tasks/fork_drive_links.go`, `drive.ReachOf`). A
  link, not a copy: renames and moves in Drive keep it. At most 100 per task.
- Rules: everyone who sees the task sees its links (`GET /tasks/{id}/drive-links`); the Drive item itself (size, type,
  preview, open) only when the reader sees it in Drive (chat folders: the conversation's readers), else name + kind
  with `accessible: false` → greyed "No access", no open, no preview. Linking needs the task (seen = editable for
  members) and a live item the linker sees in Drive (else 422 `node_id`, same for unknown or foreign ids). Unlinking
  needs only the task. An item in the Drive trash (or below a trashed folder) is hidden until restore; deleted forever
  removes the link (FK cascade). `GET /drive/nodes/{id}/linked-tasks` lists the tasks in the reader's project scope,
  404 unless the reader sees the live item. Guests reach nothing.
- Activity: `task.drive_linked` / `task.drive_unlinked` with node id and kind only; `drive_name` is added for readers
  who see the item ("David linked Pricing.xlsx", else "linked a Drive file").
- Task view: the "Drive" section (a file opens in `DriveViewer`, a folder opens in Drive; "Open in Drive" goes to
  its folder). iPhone: same section (file → system preview), picker and Drive row menu.
- Donna: `list_task_drive_items`, `link_drive_item_to_task`, `unlink_drive_item_from_task`; `get_task` includes
  `linked_drive_items`. Not in MCP and not in the workspace export.

### Custom task fields (#87)

Core files: server `repositories/tasks/fields.rs`, `task_field_routes.rs` (migration `20261204084600`); shared
`packages/api/src/taskFields.ts`; web `settings/pages/TaskFieldsPage.tsx`, `ProjectFieldsCard.tsx`,
`TaskFieldProperties.tsx`, `TaskFieldForm.tsx`; mobile `components/tasks/TaskFields.tsx`.

- The workspace has one field gallery (`task_fields`, Settings → Task fields, `/task-fields`). Kinds: text, number,
  date (`YYYY-MM-DD`), select, multi_select, checkbox, url, time_tracking; names are unique without case; the kind
  never changes. At most one time_tracking field per workspace (partial unique index; a second is a 422).
  Every member but a guest creates fields; the creator, owners and admins (`workspace.update`) change and delete them.
- A project shows a list of gallery fields in order (`project_task_fields`, project settings → Fields, `PUT
  /projects/{id}/fields`, needs `projects.manage`). A value can be set only for a field that the task's project shows.
- One JSON value per task and field (`task_field_values`), checked against the kind; `null`, empty text, `false` and
  `[]` clear it. Values stay when a task moves to a project without the field or the field leaves the project; a
  removed select option drops from values on read. Each change writes `task.field_changed` (activity: "changed X").
- Views: every `TaskRecord` carries `field_values` (one batch query per list page). `display.custom_fields` (ids)
  shows fields on rows and cards; `order_by: custom_field` + `display.order_field_id` sorts (no value last both ways;
  select by option order; checkbox unchecked first ascending; cursor = has value, DB sort key, id). Filters:
  `{ field: custom_field, field_id, operator, value }` with operators per kind (`task_filter::custom_operators`,
  `less_than`/`greater_than` for numbers); the stored value counts even where the project does not show the field;
  removed options and deleted fields count as no value. SQL compares the canonical `value_json` (option ids exact or
  `LIKE '%"id"%'`, dates as quoted `"YYYY-MM-DD"`, numbers by `CAST … AS DOUBLE PRECISION`); only text extraction
  branches per backend. Mobile: filters, values on list rows and the Display sheet (grouping, ordering incl. fields, shown fields;
  `data/task-display.ts`, `components/tasks/DisplaySheet.tsx`).
- Token API (`tasks:read`/`tasks:write`, `token_api/fields.rs`): gallery, project fields, task values. A project-limited
  token lists the whole gallery (`project_count` counts only its projects) and may create fields, but renaming, option
  changes and deletes need an all-projects token. MCP (`mcp/fields.rs`): `list_task_fields`, `get_task_field_values`,
  `set_task_field_value`, `create_task_field`, `set_project_task_fields`; no field update/delete (they change values
  in every project).
- Mobile: values in task detail, Settings → Task fields (`settings/task-fields.tsx`), project settings Fields section.
- Built-in properties (Settings → Task fields, "Built-in properties" card): owners and admins (`workspace.update`) turn
  off milestone, cycle and estimate for the workspace (`PUT /workspaces/{id}/task-properties` `{ hidden }`, migration
  `20261204084601`, column `workspaces.hidden_task_properties` JSON array, audit `workspace.task_properties_updated`;
  `WorkspaceRecord.hidden_task_properties`, absent when empty). UI only: tasks keep their values and the API still
  reads and writes them. Shared helper `packages/api/src/taskProperties.ts`. Off hides the property in task detail, the
  new task dialog, row chips, Display options (shown property, grouping, ordering, milestone timeline), filter pickers,
  context menu, command palette, board/list estimate totals, the timeline planning lane and the project settings
  pages; saved display and filter state that names it reads as unset (`pageDisplay`, `shownFilter`; mobile
  `shownViewState`). Mobile: the same card, task detail, new task, filters, ordering, project settings cards.
- Workspace export: `workspace.json` has `task_fields` (gallery with option ids) and each project's `fields` (ids
  in order); each task file has `field_values` (`{field_id, value}` as stored, removed options left out). The fork has
  no Orbit or Asana import, so upstream's import parts are not ported.
- Not yet: grouping by a field; timers.

### Time tracking (#95)

Core files: server `repositories/time_entries.rs`, the time_tracking kind in `repositories/tasks/fields.rs`; shared
`packages/api/src/duration.ts`; web `TimeEntryDialog.tsx`, `TaskFieldProperties.tsx`, `timeLib.ts`; mobile
`components/tasks/TimeTracking.tsx`, `data/time.ts`.

- Time entries (`task_time_entries`) belong to one person: minutes (1 to 1440), a work day, a note, billable. Everyone
  logs, edits and deletes their own; `time.manage` covers other members' time.
- Time tracking is the workspace's time_tracking field: a project takes new entries (REST, app routes, MCP `log_time`,
  `/spend` in the comment composer) only while it shows that field, else a 422 "Time tracking is off in this
  project…". Listing, editing and deleting existing entries stay allowed.
- The field stores no values: `field_values` carries `{field_id, value: <own minutes>}` for each task with entries
  (one grouped query in `values_by_task`), also where the project does not show the field. Setting a value is refused;
  filters and sorts leave it out (`custom_field_specs`). Clients show the total, "+Xh sub-issues" and Log time at the
  field's place among the task's properties; `task.logTime` (Shift+T) and `/spend` work only while it is on (else
  `/spend` posts as text). Time entry cards in the feed always show.
- The dev seed turns the field on in its project.
- Migration `20261204084602_time_tracking_backfill` gives each workspace with logged time the field ("Logged time"
  when the name is taken) and shows it in each project with logged time, for time logged before the field existed.

### Project workflows

- Statuses are per-project entities, not a fixed enum.
- Each status has category, name, description, color, and order.
- Categories are Unstarted, Started, Completed, Cancelled.
- Project settings can add, edit, delete, and reorder statuses inside a category.
- General project settings use a local draft and bottom unsaved-changes bar.
- Access (#37, migration 20261113100100): a project is Workspace (every non-guest member) or Private (members listed in `project_members`, plus workspace owners and admins, who are not listed). Project settings → Access switches it and adds or removes people (`projects.manage`; a listed member may remove themselves; creating or making it private lists the actor). `projects.view_private` (custom role, or a direct grant) shows private projects without being listed. The rule is `Policy::can_see_project`; `repositories/project_access.rs` is its only SQL form (`ProjectScope`, `user_sees_project_sql`). An unseen project and everything in it (tasks, comments, labels, statuses, files, relations, parent/duplicate data, inbox, push, collab, API tokens, OAuth/MCP grants) answers like a missing one. Assigning someone who cannot see the project is 422; web and mobile assignee and mention pickers offer only people who see it. Private projects show a lock (sidebar/drawer, pickers). Known gaps: the `blocked` flag and activity metadata can still reflect a private related task; existing assignees keep their assignment after losing access.

## Docs

Core files: `features/docs/pages/DocsPage.tsx`, `pages/PageTrashPane.tsx`, `components/DocTree.tsx`, `components/DocEditor.tsx`,
`editor/PageEditor.tsx` (BlockNote), `api/pages.ts` + `api/teamspaces.ts` + `api/favorites.ts` (query hooks), `autosave.ts`,
`pageTree.ts` (pure tree and space helpers).

Pages persist in SQLite through `/api/v1/workspaces/{id}/pages`, teamspaces through `/api/v1/workspaces/{id}/teamspaces`,
favorites through `/pages/favorites` (list), `/pages/{page_id}/favorite` (PUT/DELETE) and `/pages/favorites/{page_id}/move`.

- Spaces: every page lives in a teamspace or in the caller's Private space (a page's space is its root's; sub-pages follow).
  Every member sees and edits all teamspaces; private pages are visible only to their owner (tree, search, trash, links).
  Each workspace starts with a default teamspace "General"; new root pages go there unless created in another space.
  The default is derived: the first teamspace by position (with several teamspaces its header shows a small "Default"
  label with a tooltip), so moving another teamspace to the top makes it the default.
- Project docs (#64): a teamspace can hold the docs of one project (`teamspaces.project_id`, `PATCH /teamspaces/{id}`
  `{ project_id }`, `null` = global docs; a project has at most one teamspace: 409 `project_has_teamspace`; a project
  the member does not see or a trashed one: 422 `project_not_found`). Project settings → "Docs" card picks the teamspace,
  creates one named after the project, or opens its first page. The docs sidebar shows the project (color dot + name)
  after the teamspace name, only for projects the member sees. MCP `list_docs` and `GET /docs` take `project_id` to list
  only the global docs, that project's docs and private docs (a filter, not a permission). A deleted project leaves a
  global teamspace (`ON DELETE SET NULL`). Workspace export/import does not carry the link.
- Sidebar: 48px "Documents" header (its "+" creates a page in the default teamspace), a "Teamspaces" label with "+" (create
  dialog), one collapsible section per teamspace (hover "+" adds a page there; "…" menu: Rename inline, Change icon (emoji
  picker anchored to the header; "Remove" returns to the default people glyph), Move up / Move down, Delete teamspace for
  owners/admins only — refused with a toast while it has pages or is the last one), then the Private section (lock, hover "+").
  Empty sections show "No pages inside". Collapsed sections persist per workspace in localStorage.
- Teamspace order: drag a teamspace header before/after another one (primary line indicator, the dragged header stays
  mounted and faded; the drag carries `application/x-orbit-teamspace`, so page rows and the Private/Favorites headers ignore
  it, and page drags onto a header still move the page into that space). `POST /teamspaces/{id}/move`
  `{ expected_version, position }` → the renumbered list (any member, audited `teamspace.moved`, only the moved teamspace's
  version changes). Optimistic with rollback and an error toast.
- Auto-reveal: whenever the active page changes (navigation, search, links, favorites, imports) the sidebar opens the
  collapsed section of its space and its collapsed ancestor rows (it never closes anything), then scrolls its row into view
  (`block: 'nearest'`). Collapsing while staying on the page sticks; Favorites rows keep their own expansion.
- Favorites (Notion-style): per user and workspace, nobody else sees them, not audited. A "Favorites" section (star label) sits
  above Teamspaces and is hidden while empty; it lists favorite pages in the user's order as normal rows (icon, title, expandable
  sub-pages with their own expand state, active highlight); the pages stay in their own space too. Toggle with the star button in
  the page header (filled when favorited, `aria-pressed`), "Add to / Remove from favorites" in the page "…" menu and every row "…"
  menu, or by dropping a page from another section onto the Favorites header. Dragging a favorite reorders the favorites only
  (the page never moves); drops between Favorites and other sections do nothing. Only live pages the user can see are listed:
  a trashed favorite drops out and comes back on restore; a page moved into someone else's private space disappears for others.
  Add/remove/reorder are optimistic with rollback and an error toast.

- Routes: `/docs` opens the first root page of the default teamspace, else the first private page, else the first page of
  another teamspace, on desktop (phones show the page list first); no pages → "Create your first page" (default teamspace).
  `/docs/:pageId` opens a page; a trashed or unknown id shows "Page not found" with a link back. `/docs/trash` is the page trash.
- Page tree: create (root or child), "Move to trash" with confirmation (the whole subtree goes), HTML5 drag and drop
  before/inside/after mapped to `move` with `parent_id` + sibling index (root siblings are per space). Drops can cross spaces:
  onto/under a page the space follows the parent; next to a root page or onto a section header/empty row the page goes to that
  space (`teamspace_id` or `private: true`), taking its subtree along, with a "Moved to …" toast. The tree updates
  optimistically (space included for the whole subtree) and rolls back on error.
- Duplicate (row "…" menu and page header menu: "Duplicate", plus "Duplicate with sub-pages" when the page has children):
  `POST /pages/{page_id}/duplicate` `{ include_children }` → 201 `Page` (the new root). "<title> (copy)" ("Untitled (copy)"),
  same space and parent, placed right after the original; copies icon, cover, content and, with sub-pages, the live subtree
  in order. Files are shared: new `page_files` rows for the same blobs (no byte copy), and page-file URLs (image/file blocks,
  cover), `page` block `pageId`s and `/docs/<id>` links that point inside the copied pages are rewritten to the copies;
  links elsewhere stay. Any member who can see the page; each copy is audited `page.duplicated`. The open editor is flushed
  first; on success the copy opens with a toast. (`features/docs/pageActions.ts` context from DocsPage.)
- Import (page header "…" → Import, web only): `.docx` (mammoth, browser build), Markdown, HTML or `.txt` becomes blocks
  in the browser (`@orbit/editor/importFile` → `PageEditorHandle.importDocument`, BlockNote's HTML/Markdown parsers), so
  it syncs like typing. Embedded PNG/JPEG/GIF/WebP data images upload as page files first; others are dropped. It
  replaces a lone empty paragraph, else appends; an empty title takes the file name. 25 MB cap.
- Direction and alignment: `textDirectionExtension` (`@orbit/editor/textDirection`, web + mobile) puts `dir="auto"`
  on each text block (not code) that holds an RTL letter, so RTL blocks align right with no stored prop. Updates diff
  the old and new doc (Yjs replaces the whole doc per remote edit): a full `DecorationSet.create` is quadratic. The web toolbar
  adds a justify button. Not taken from upstream af12e7d9: the in-page `.docx` file-block preview (`FilePreview.tsx`,
  `mediaFiles.ts`; the fork never had those file-block previews): the fork's file viewer already shows `.docx` as the
  server's PDF preview. Import also refuses a `.docx` that unpacks past 100 MB and a result over 1 MB of Yjs update.
- Export (page header "…" → Export: "Markdown", "Markdown with sub-pages" only when the page has children, "PDF"):
  `GET /pages/{page_id}/export?format=markdown&children=false|true` → `application/zip` (`Content-Disposition` with an
  ASCII `filename` and an RFC 5987 `filename*`, `no-store`). Access = the page's (another member's private page, trashed or
  unknown → 404 `page_not_found`); with children only the live sub-pages the caller can see (a trashed sub-page drops its
  subtree). Open documents are flushed first. Limits: 500 pages (413 `export_too_many_pages`) and 200 MiB uncompressed
  (413 `export_too_large`); the archive is written to an anonymous temp file on a blocking thread and streamed.
  Layout (Notion-like): `<Title>.md`; sub-pages in the folder `<Title>/` next to it; a page's files (only those its
  content or cover references) in `<Title>/assets/`. Names: separators/reserved characters → `-`, control characters,
  leading/trailing dots and Windows device names handled, 80-character stems, "Untitled" when empty, unique per folder
  ignoring case (" (2)"), `assets` reserved in sub-page folders. Each `.md` has front matter (`title`, `icon`,
  `exported_at`), `# Title`, the cover as an image, then the body. Links: `page` blocks and `/docs/<id>` links to exported
  pages → relative `.md` paths, page files of exported pages → relative asset paths (all percent-encoded); other visible
  pages and files → absolute URLs on the configured public origin; pages the caller cannot see → "*Missing page*" (no
  title leak); external links unchanged. Converter (`server/internal/collab/doc/export_markdown.go`, BlockNote JSON → GFM,
  deterministic): headings 1-6 (toggle headings too), paragraphs, bulleted/numbered (with `start`)/check lists and toggle
  lists with nesting, quotes, code fences with language (longer fences when the code has backticks), dividers, GFM tables
  (first row as header, `\|` escaped, colspans padded, newlines `<br>`), images `![name](path)` + italic caption, files
  as links, callouts as `> 💡 text` blockquotes with their children, bold/italic/strike/code/`<u>` underline, links, hard
  breaks (`\`), Markdown punctuation escaped; colors and alignment dropped. Goldens: `server/internal/collab/doc/testdata/`
  (`UPDATE_EXPORT_GOLDENS=1`). Web: `features/docs/pageExport.ts` (SDK blob download with progress/success/error toasts;
  413 shows the server's message). PDF = `printPage`: adds `orbit-print-doc` to `<html>` and the page title as document
  title, calls `window.print()`, restores on `afterprint`; `@media print` rules in `src/index.css` keep only
  `[data-print-root]` (DocEditor's content; `[data-print-hide]` drops the add icon/cover row), full width, light theme
  (also over BlockNote's own `.dark` containers), images fitted, page breaks avoided inside images/code/tables/headings.
  Static CSS (production CSP). Smoke: `target/orbit-smoke/export.mjs`.
- Editor: BlockNote 0.55 (rich text, markdown shortcuts, nested blocks, drag handles, undo, slash menu), lazy-loaded in its own
  chunk. The schema lives in `packages/editor` (`@orbit/editor`): `createEditorSchemas(views)` builds the page and task
  schemas from fixed block configs (`page`, `callout`, `mention`, code block + `sugar-high` highlighting); a host only
  passes how blocks render (web: `editor/schema.ts` with the shadcn views; mobile: `PageEditor.dom.tsx`). The package
  test checks that any views give `blocknote-schema.json`, so every editor bound to a page's Y.Doc has the server's
  schema. The package also holds `codeLanguages`, `commentMarks()` (the comment mark for editors without threads),
  the framework-free `CollabSession` (status, close codes) and `ticketWebSocket` (a fresh socket ticket per connect). Custom `page` block links to a page; it greys out as "Missing page" when the target is trashed or gone.
  Slash items "Sub-page" (creates a child page, inserts the link, opens it) and "Link a page" (picker over the tree).
  Custom `database` block `{databaseId, linkId}` (`editor/DatabaseBlock.tsx`, databases P2 spec section 3): the database's
  title, view tabs, toolbar and table or board inside the page (`database/DatabaseSurface.tsx`, shared with the full
  database page), 25 rows then "Load more" (25 cards per board column), rows open in the peek (`?row=&row_block=`). Its
  root is isolated (`@orbit/editor/isolation`): keys, pastes and drags inside never reach the editor. Slash "Database –
  inline" makes a database sub-page (shown in the tree) and the block; "Linked view of database" picks a database and
  `POST /databases/{id}/links` gives the block views of its own (`database_views.link_id`; changes follow the host page's
  lock, the database's own views stay as they are; `GET /databases/{id}?link=`). Deleting an inline block keeps the
  database ("Move to trash" in the toast); "Turn into" swaps a page link to a database and a database block. States: "No
  access to this database" (404), "Database in trash", "View not found" (offers the database's own views). Mobile shows a
  card (icon, title, rows, first view) that opens the database screen with `link` and `view`; Markdown writes the block as
  a link to its database; task text drops it; duplicates copy links and their views.
- Database list and calendar views (databases P2/P3 spec section 13). List (`database/DatabaseList.tsx`): one 36 px line
  per row (icon, title, then the visible columns that have a value, right-aligned); drag to reorder without sorts; click
  opens the peek. Calendar (`database/DatabaseCalendar.tsx`, shared logic `@orbit/database/calendar`): config
  `date_property_id` (a date, created time or last edited time; repair takes the first date property) and
  `calendar_mode` (`month` 6-week grid, or `week`); a range is a bar across its days, a month cell shows 3 cards then
  "+N more", "No date (N)" lists undated rows. Cards of a date property drag to another day (start and end move by the
  same days, times kept in the viewer's zone) and a range's right edge drags to change the end; "+" on a day adds a row
  with that date (plus filter values and the default template). Week start: the locale, or "⋯ → Start week on" (this
  browser, `orbit:calendar-week-start`). Mobile: list views show all visible properties; a calendar is a month grid with
  dots and the tapped day's rows under it (`components/database/Calendar.tsx`), no drag.
- Database form views, members only (databases P2/P3 spec section 18, `database/DatabaseForm.tsx`, shared logic
  `@orbit/database/form`). Config `form` `{questions: [{property_id, label?, description?, required}], title?,
  description?, submit_label?, confirmation?, access: members|closed}`; a form view without one asks for the title.
  Editors (view edit rules) build it: texts, question cards (drag or arrows to reorder, label, help text, Required),
  "Add question" (a property not asked yet, or a new property), "Accepting answers"; "Preview" tries it without
  sending. "Copy form link" copies `/docs/<database>/form/<view>`, a full-page form (`DatabaseFormPage.tsx`) for members
  who can open the database. `POST /databases/{id}/forms/{view}/submit` `{answers}` adds the row as the submitter in
  one transaction (row cap, `database.row_created` and `database.form_submitted` audit events); closed is 409, more
  than 30 submissions per member per hour in a workspace is 429 (counted from the audit events). No computed,
  unique ID, files, relation or button questions. Mobile fills and submits form views (`components/database/
  FormFill.tsx`; screen `/docs/form/<database>/<view>`, which a web form link in a page opens); the builder is on the web.
- Database email, phone, files and unique ID properties (databases P2/P3 spec section 12). Email and phone are checked
  text shown as `mailto:`/`tel:` links. Files hold `[{file_id, name}]` (max 20) of the row page's own files: the web
  popover uploads (button or drop), reorders and removes; mobile uploads from the photo library or files app. Unique ID
  (`{prefix, next}`, one per database) numbers existing rows by creation when added and each new row in its create
  transaction (also CSV import, template, duplicate, move-in, restore); numbers are never reused and only the Notion
  import may set them. Notion email, phone, unique ID and uploaded files import as these types.
- Database button property (databases P2/P3 spec section 17, server `repositories/databases/buttons.rs`, shared
  `@orbit/database/buttons`). Config `{label, actions (max 5), confirm}`; actions `set_values` (this row), `add_row` (this
  or another database the presser can open, appended) and `open_url` (one, client side). Values take `"me"` (person),
  `"today"`/`"now"` (date), and in `add_row` a title string and `"this_row"`. `POST /databases/{id}/rows/{row}/press/
  {property}` `{today?}` runs the server actions in one transaction (any failure rolls back all; 422 names
  `actions[i]`), records `database.button_pressed` (plus `database.row_created` per added row) and returns `{row,
  created_rows, open_url?}`; 10 presses per user per second per server (429 `database_button_rate_limit`). A button
  stores no value, cannot be filtered or sorted, and is skipped by search, CSV import and forms. Web: the cell button
  (confirm dialog, spinner, error toast; Enter presses it in the table), "Edit property → Edit button…" opens
  `ButtonConfigDialog`. Mobile presses in the row's property list and in list, gallery, timeline and calendar rows
  (`components/database/ButtonCell.tsx`); its config is edited on the web. Notion buttons stay skipped.
- Database gallery and timeline views (databases P2/P3 spec section 16). Gallery (`database/DatabaseGallery.tsx`, shared
  `@orbit/database/gallery`): a grid of 180/260/340 px cards (`card_size`) with a 3:2 preview (`card_preview`: `none`,
  `cover`, `content` = the body's first image else its first 300 characters, or `{files: id}` = a files property's
  first image; `fit_image`), the title and `card_properties`, "New" as the last card, drag to reorder without sorts.
  `GET /databases/{id}` adds `preview` to rows only when a returned view is a gallery that needs it. Timeline
  (`database/DatabaseTimeline.tsx`, shared `@orbit/database/timeline`): `start_property_id` and `end_property_id`
  (dates; no end: a range's end, else one day), `zoom` (day to year), `show_table` and `table_columns` for the left
  pane; drag a bar to move both dates or an edge to change one (a moved time keeps its local hour); undated rows list
  under "No date" and a click on their track sets a date; zoom and "Today" above the axis; its own scroller, rows
  virtualized. Mobile: a gallery is a 2-column grid (1 for large cards, `components/database/Gallery.tsx`); a timeline is
  a list grouped by month with "Timeline · Edit on the web" (`TimelineList.tsx`). Notion gallery and timeline views
  import with their preview, size, dates, zoom and table pane.
- Database relation and rollup properties (databases P2/P3 spec section 11, D-P3-1/D-P3-5). A relation links rows to
  rows of a target database (any space the user can open, or the same one); each link is one `page_relations` row under
  the pair's primary property, and the synced property of a two-way pair ("Show on <database>") reads the same rows
  from the other side. `GET /databases/{id}?tz=` fills relation values (visible page ids), `hidden_links` counts and
  `related_pages` titles, and computes rollups (`repositories/databases/computed.rs`, the shared computed-value layer
  that formulas also use); a write replaces the cell's visible links (max 100) and keeps hidden ones. Rollup functions
  as Notion's (show, counts, percents, number, date and checkbox functions). Trashed pages are left out, permanent
  deletes and moves out of a database drop links, a duplicated database keeps links one-way. Web: pills, a target-row
  picker and relation/rollup setup in "New property"; mobile shows and edits links (search sheet) and edits their
  configs on the web. Notion relations stay relations when both databases are imported (dual = two-way), outside
  links stay as "<name> (titles)" text, rollups over them stay rollups.
- Database formula property (databases P2/P3 spec section 15, D-P3-1/D-P3-3). Only the server runs formulas
  (`repositories/databases/formula/`: `syntax` lexer and parser, `check` type checker to IR, `eval` with a step counter,
  `dates` on jiff in the reader's `?tz=` zone), on every read as the formula pass of the computed-value layer. Config
  `{expression, result_type}`; clients send `prop("Name")` or ids, the server stores ids and infers the type. A failed
  cell is `{"error": message}` (`row.formulaErrors` on clients). Limits: 2,000 characters, 500 nodes, depth 32, 2,000
  steps per cell, lists 1,000, text 10,000, 20 formulas, 15 formula layers, 2 s per read. `POST
  …/formula/preview` checks an expression and computes the first 10 rows; save errors are 422 `formula_invalid` with
  `formula: {message, start, end}` (UTF-16). Filters, sorts and calculations follow the result type
  (`@orbit/database/formula/values`). Web: "Edit property → Edit formula…" (`FormulaDialog`: highlight, completion,
  error, preview); cells show results or a muted "Error" with the message on hover (`cells/FormulaCell.tsx`). Mobile
  shows results, taps show errors, editing says "Edit this formula on the web". Notion formulas that parse and type
  check import live (`notion/formula.rs`), others keep static values.
- Databases for API tokens and MCP (databases P2/P3 spec section 14): tools `get_database`, `query_database`,
  `create_database_row`, `update_database_row`, `trash_database_rows` and REST `GET /docs/{id}/database`, `POST
  /docs/{id}/database/query`, `POST /docs/{id}/rows`, `PATCH /docs/{id}/rows/{row}`, `POST /docs/{id}/rows/trash` under the
  docs scopes (personal tokens only). Keys are property names or ids, options go by name, people by id, email or "me";
  results name options and show people as `{id, name}`. Queries filter and sort on the server in memory
  (`repositories/databases/query.rs`, the rules of `@orbit/database` filter/sort; shared cases in
  `packages/database/cases/`), 100 rows per page with an opaque cursor; name translation is
  `repositories/databases/agent.rs`. `get_doc` of a row adds `values`.
  Fork: an external agent (MCP, `crate::agent_scope`) reads and writes only databases in the teamspaces of its card;
  related pages outside them count in `hidden_links`, and a relation write that targets such a database is refused.
  The built-in agent has `read_database`, `add_database_row` and `update_database_row` (session routes
  `GET /databases/{id}/schema`, `POST …/query`, `POST …/agent-rows`, `PATCH …/agent-rows/{row}`, same name rules, as
  its driver); it cannot delete in a database or trash rows except through `move_to_trash`.
- Fork (iPhone): databases are read-only. A database page shows the view tabs and each row of the chosen view (title
  and up to 4 shown properties); a row page lists its values under the title; a `database` block is a card that opens
  the database (`components/database/DatabaseRows.tsx`). The upstream mobile notes above (editing, boards, calendar,
  forms, linked views) are not ported. Notion import of data sources as databases is not ported either (later, with
  the Notion import tables work).
  Custom `callout` block (`editor/CalloutBlock.tsx`; slash "Callout" in Basic blocks after Quote, aliases callout/note/tip/
  warning/info): inline rich text, props `emoji` (default 💡; click it to pick another in the app's emoji picker),
  `backgroundColor` (BlockNote color names, default `gray`; `default` = border only) and `textColor`, both editable in the
  block "Colors" menu. Notion-like rounded box that also holds nested blocks; tint mixed per theme (light full, dark faint).
  Copy/paste inside Orbit keeps it; other apps get "emoji + text".
- Insert from Drive (`/` → Insert from Drive, `components/DriveFilePicker.tsx`, `editor/DriveFileBlock.tsx`): a page-only
  `driveFile` block holds `workspaceId` + `nodeId` (a reference, never a copy). Each read resolves it for the reader
  (`repositories/drive_refs.rs`, `page_drive_routes.rs`: `GET|POST …/pages/{id}/drive-files`, `POST …/drive-files/resolve`,
  `PUT|DELETE …/drive-files/{block}`, `GET …/pages/drive-file-uses/{node}`): `available` (image/video inline with a
  5-minute URL, other files a card that opens `DriveViewer`), `locked` (no Drive access to that workspace, for example a
  block pasted from another workspace: no name, no URL), `unavailable` ("File not available": trash, deleted, folder).
  Drive has no rights per file: access = non-guest membership of the file's workspace. Markdown export and the token
  API write `[name](/drive/<folder>)`, `*Locked Drive file*` or `*File not available*` per reader. Task editors drop
  the block; the iPhone shows the file's name from the same resolve call and opens the file in its preview. Orbit has no public share of Docs pages.
  Image and File blocks (slash menu, file panel, paste and drop) upload to the page; video/audio blocks stay off. Image/file
  block URLs are limited to page-file paths, http(s) or empty (anything else is blanked on load and before saving).
  A file block of an Orbit file (`/api/…`, page file or task attachment) shows, under its name row, a player for audio
  and video (by the file name's extension; page-file downloads answer one `Range`, so the player seeks), or the start of
  a PDF (`PdfPages`, up to 20 MB, loads near the screen) or text file (up to 200 KB, plain text in a `<pre>`) —
  `editor/FileBlockView.tsx` (upstream ab22dd7b, without its blob-iframe PDF and outside-link players: no CSP change).
  The block type stays `file`. On the iPhone a tap on a file block opens the file in the native preview.
- Math (upstream a0f568a7): inline `math` (`{ latex }`, slash "Inline math", click to edit the source) and a Math code
  block (language `latex`; slash "Math"; View/Edit like Mermaid). KaTeX (`trust: false`, CSS in `index.css`). Server:
  the sanitizer keeps a string `latex` (≤ 2000 chars); Markdown writes `$…$` and reads `$…$` and a `$$…$$` paragraph.
  The iPhone draws inline formulas.
- Block handle: "Turn into" (text, headings, lists, code, quote, callout, toggle headings; a selection turns every text
  block) in its menu (`editor/BlockSideMenu.tsx`, `turnInto.ts`), the handle centered on the block's first line.
  Cmd/Ctrl+A selects the current block's text first, then the page (`@orbit/editor/selectBlock`, web and iPhone).
  Headings use the Notion scale (1.875 / 1.5 / 1.25 em, `index.css` and the iPhone CSS).
- Page files: `POST /pages/{page_id}/files` (multipart, one `file` field) → `PageFile` with a same-origin `url`
  (`/api/v1/workspaces/{ws}/pages/{page_id}/files/{file_id}`, satisfies the CSP `img-src 'self'`); `GET` that url downloads.
  Access = the page's: teamspace pages for every member, private pages only for their owner, trashed pages for nobody
  (404). Bytes use the task-attachment blob layer (`UploadService`: size limits, sniffed type, per-workspace dedup);
  png/jpeg/gif/webp/avif are served inline, everything else (SVG, HTML, …) as an attachment, always `nosniff`. Upload
  audits `page.file_added`. Rows (`page_files`, migration 0025) go with the page (trash purge, teamspace/workspace
  delete) and quarantine the blob; reconciliation reclaims blobs no task attachment or page file references.
  `PageFileRepository::create_from_bytes` attaches server-held bytes (Notion import) through the same checks.
- File panel (`FilePanel`, web only for now): a click on a file block of the page opens the file beside the page, with
  a download button. From 1100px up, a divider (`FileSplit`) moves over the full width of the row: drag, arrow keys, double click for the
  default. Under 240px a side snaps away and stays mounted (edits and scroll stay), and the divider stays at the edge. The
  size is a share of the row in local storage (one per browser). A click on a file while the saved size hides files opens
  it at the default size. A full screen button in the panel header
  fills the row (the app sidebar stays), and a second click restores the size from before; after a drag to full width it
  restores the default. Below 1100px the panel is an overlay with no divider and no button. PDFs show real pages (`pdfjs-dist`, its own lazy chunk; a bundled same-origin worker, no CSP change; only pages within one panel height of the view hold a canvas bitmap, see `.ai/web-perf.md`),
  sheets a table with sheet tabs that loads in parts, text and images directly, `docx` read-only text, other types the
  name and a download. `GET …/files/{id}/content` reads one part (rows or characters; `extract=true` for PDF text);
  `file_parse.rs` is the only parser, shared with the agent. It runs in a child process (`orbit parse-file`, no
  environment, 1.5 GB memory and 30 s CPU limits, killed after 20 s, 2 at a time per server), and checks real
  decompressed sizes (256 MB) and cell counts (5 million), so a crafted file ends one read and not the server.
  HTML and SVG uploads stay downloads and are not text to edit.
- Editing and versions: `csv`, `tsv` and text files up to 2 MB, and `xlsx`/`xlsm` up to 25 MB (`can_edit`; xls and PDF are
  read-only). `edits` on an xlsx goes through `xlsx_patch.rs` in the child process: only the edited `<c>` elements of the
  sheet change, `workbook.xml` gets `fullCalcOnLoad`, and all other zip entries keep their compressed bytes. Formula cells,
  array-formula ranges, table headers and protected sheets refuse (422 `cell_read_only`). Results of formulas are not
  recalculated by Orbit, so the panel says that they can be old until the file opens in Excel.
  `PUT …/content` takes `text`, or `rows` for csv/tsv, which keeps the file's delimiter, line ends and BOM and quotes only
  what needs it. Same permission as the page's editor: every member who sees the page, and nobody while it is locked
  (423) or the workspace is read-only (402). There is no viewer role. A save needs `expected_version` (409 otherwise,
  nothing overwritten), makes a new blob and moves the old one to `page_file_versions` (migration 0069), which holds its
  blob like a page file does; `…/versions` lists them, `…/versions/{n}/restore` puts one back as a new version. Audited
  `page.file_saved` / `page.file_restored`. Duplicates and exports take the current version only.
- Header: breadcrumbs prefixed with the space (teamspace name, or a lock + "Private"; the mobile top bar too), presence
  avatars and the sync status (see "Real-time co-editing, web" below; a failed title/icon/cover save shows Save failed +
  Retry or Conflict instead), page menu with "Move to" (teamspaces + Private, current disabled; moves to
  the end of that space's root) and "Move to trash".
- Title input (empty title shows "Untitled" everywhere), emoji icon picker, cover (upload an image to the page, or an http(s)
  URL; `cover_url` also accepts a file url of the same page only) with remove/change and focal-point repositioning.
- Content is live-collaborative (next bullet but one); the client never PATCHes `content` (`savePage` takes
  `PageMetadataUpdate` = no `content`; REST content writes stay for API clients).
- Autosave (`autosave.ts`) covers title/icon/cover only: title debounces 800 ms; icon/cover save immediately; blur, page
  switch, unmount and tab hide flush. One PATCH in flight at a time; each save sends the latest `expected_version`. A 409
  on changes that touch the same fields shows a banner: "Reload page" (take the server's title/icon/cover) or "Overwrite".
- Remote metadata updates (realtime refresh, other tabs) apply title/icon/cover when there are no unsaved local edits;
  metadata-only changes (e.g. a move) just advance the version. Content never comes from the page query after mount.
- Real-time co-editing, web (`features/docs/collab/`: `session.ts` state machine, `connection.ts` socket factory +
  `CollabConnectContext` for tests, `useCollabSession.ts`, `presence.ts`, `PresenceAvatars.tsx`, `cursor.ts`,
  `blockPresence.ts`; test fake
  `src/test/fakeCollab.ts`): DocEditor opens one Y.Doc + y-websocket provider per page/epoch (yjs + y-websocket load on
  demand, `disableBc`, backoff ≤ 5 s) and mounts `PageEditor` with `collab` (`withCollaboration`, no `initialContent`,
  Yjs undo, caret labels `showCursorLabels: 'activity'`) only after the first sync; both are destroyed on page switch.
  Header status: "Live" (green dot) / "Connecting…" (before the first sync and for the first 2 s of a drop) / "Offline —
  changes will sync" / "Access lost" / "Not syncing". Close handling: 4404/4403 → the editor turns read-only, a toast
  ("“X” was moved to the trash." / "You no longer have access to “X”."), the page leaves the tree and the app goes to
  /docs (not for the user's own "Move to trash", which announces itself); 4409 → refetch the page (new epoch) and
  reconnect with a fresh document; 4402 (Orbit Cloud: the workspace lost its subscription; every server closes its
  editing sockets of the workspace) → read-only toast, billing refetched, then the same as 4409, and the new socket is
  read-only; 4401 → the app-wide unauthorized flow (login); 4413 → "too large" banner + read-only
  until "Reload page"; 4400/4426 → "Reload app" banner; 4429 → toast, reconnect after 5 s; 1012/1013 and drops →
  y-websocket retries. Handshakes refused before the upgrade (HTTP 401/404 arrive as 1006) trigger a throttled REST
  check of the page after 2 failures (404 → leave like a trash, 401 → login). `beforeunload` warns only while
  disconnected with local edits typed offline or within 3 s before the drop (and for unsaved title edits).
  Presence: avatars (max 4 + "+n", `aria-label` "Also here: …") from awareness, deduped by the server-stamped user id,
  without the own user (other tabs included). Colors come from the server (`hub.rs::room_color`): everyone on a page gets
  a different one of 9 while one is free (their usual, id-hashed color if nobody has it), all tabs of a user share it,
  and avatar ring, caret and marker use it. A full ring means editing (a tab publishes a cursor), a faint ring viewing;
  hover shows "Name · Editing/Viewing", a click opens the shell profile popover, with "Go to cursor" (scroll + name
  flag, `revealCollabCursor`) for someone editing. Carets carry `data-collab-user` (`renderCollabCursor`); each block
  holding someone else's caret gets a right-margin marker with initials (+n) in their color (`collabBlockPresence`). Restore from history, Notion import and REST content PATCH arrive
  live through Y; the history pane's restore only applies the returned title/icon (+ toast, list refresh).
  E2E: `target/orbit-smoke/collab.mjs [base] [label]` (two users, REST PATCH live, typing both ways with latency,
  presence colors, reload, restore both ways, trash notice, CSP/console check; `COLLAB_DB` backdates the test page so a
  version exists).
- Trash: lists pages trashed directly with their space; Restore brings back the subtree trashed with them (to the root of its
  space if the parent is gone). "Delete forever" (row, danger confirm) → `DELETE /pages/{page_id}/permanent?expected_version=`
  hard-deletes a directly-trashed page and the sub-pages trashed with it (live or not-directly-trashed pages: 409
  `page_not_trashed`); "Empty trash" (pane header, confirm with the count) → `POST /pages/trash/empty` → `{ purged }` deletes
  every trashed page the caller may purge. Rule: own private pages by their owner (others get 404, as everywhere);
  teamspace pages only by workspace owners/admins (members: 403 `workspace_action_forbidden`, and the UI hides the button;
  Empty trash leaves them alone). Files (blobs quarantined, then reconciled), favorites and the search entry go too; sub-pages
  trashed separately earlier keep their own entry and restore to their space root. Audited `page.purged` (`{"pages": n}`).
- Search: the command palette searches page titles and body text (debounced, only for a non-empty query), shows
  "Page · <space>", the title and a body snippet with matched words in bold, and opens `/docs/:id`. Server: SQLite FTS5
  (migration 0027: `page_search` over title + `content_text`, tokenizer `unicode61 remove_diacritics 2`, kept in sync by
  triggers; rowids come from `page_search_rows`, stable across VACUUM). Input is split on whitespace, words without a
  letter/digit dropped, each word quoted (FTS syntax is plain text), the last one a prefix, all must match (max 16 words,
  200 chars). Live, visible pages of the workspace only; ranked by `bm25` with title ×10. Results carry `snippet` (plain text,
  ~24 words, `…` where cut; the body start for title-only hits), `snippet_highlights` and `title_highlights` as
  `TextRange { start, end }` in UTF-16 code units (JS string indices, end exclusive); the UI renders them as `<strong>`
  text nodes (no HTML). On Postgres, `page_search` is a table with a `tsvector` column in the `orbit_search` text search
  configuration (unaccent + simple), ranked by `ts_rank` with titles weighted 10x.
- Notion import (`pages/NotionImportPane.tsx`, `components/NotionImportChooser.tsx`, `api/notionImports.ts`,
  `notionImport/selection.ts`; server `notion/import.rs`, routes `/imports/notion`): Documents header "…" → "Import from
  Notion" opens `/docs/import`, a pane next to the tree like Trash. Steps follow the import's status at
  `/docs/import/:importId`: Connect (password field for a Notion personal access token, sent once, never cached client-side;
  problems map to sentences: invalid token, app key missing, import in progress + link to it, Notion unavailable) →
  Scanning (polls every 2 s) → Choose pages (tri-state tree: checking a page includes its sub-pages, unchecking one also
  un-checks its ancestors; filter, Select all / Clear, "N pages selected", truncated/incomplete warnings; destination
  teamspace or Private plus optional "Inside page" of that space; sends `{all:true}` or the minimal checked roots) →
  Importing (progress bar, failed count, Cancel with confirmation) → Complete / Failed / Cancelled / Expired (stats, conversion
  notes, failures with titles and errors, links to the imported top-level pages, "Open imported pages", "Import more").
  The connect step lists the member's 20 recent imports. Imports are private to their creator. Import query keys live outside
  the workspace prefix (polled, not refetched on every realtime event); pages are refreshed when an import ends.
  `GET /imports/notion/{id}` is light (no scan tree; also list/create/start/cancel); `?include=tree` adds it. The pane polls
  the light detail every 2 s only while scanning/queued/importing and fetches the tree once, under its own query key, when
  the import is `ready`. Notion callouts become `callout` blocks (emoji icon, color, nested children; a non-emoji icon
  becomes 💡 and counts as `callout_icon` in the report).
  A Notion data source becomes an Orbit database (`notion/database.rs`, mapping in the databases spec section 14):
  typed properties (computed Notion types as static values), option colors, row values, one table, board, list or calendar view for
  each Notion view (AND filters and sorts kept), rows as row pages in Notion order (max 5,000). A database with several
  data sources is one tree node and one database for each data source. An inline database is a database sub-page,
  and its block becomes a `database` block of the database's own views. Pass 1 fetches each data source before writing and creates databases and
  rows through the databases repository; property and option ids derive from the Notion ids, so a resumed import
  finds them. The report adds `databases_imported`, `rows_truncated`, database lossy reasons and skipped
  `property:<type>`; web and mobile render them as sentences (`@orbit/database/notionImport`).
  When an import fails (e.g. revoked token) or is cancelled, the pages it had created but not filled go to the trash (one
  audited batch per top-level page; a subtree is kept if anything in it has content or is not from the import) and the report
  counts them (`unfilled_pages_trashed`). Filled pages stay.
- Version history (`components/PageHistoryPane.tsx`, `api/pageVersions.ts`; server `repositories/page_versions.rs`,
  migration 0028 `page_versions`): page "…" → "Version history" opens a right pane next to the editor (full screen on
  phones): "Current version" on top, then versions grouped by day (time, author avatar + name, "Before a restore" /
  "Imported from Notion"), "Load older versions" (cursor pages of 50); the selected version (newest by default) is
  previewed read-only with BlockNote (same lazy chunk, never collaborative); "Restore this version" asks first, flushes
  pending title/icon/cover edits, then every open editor receives the restored content live (Yjs replace), this one takes
  the restored title/icon from the response, the pane closes and a toast confirms. Arrow keys/Home/End move through the
  list, Escape closes. No history yet: "Versions appear after you edit this page."
  Snapshot rule (server, inside the save transaction): an edit that changes title or content stores the *previous* state
  (title, icon, content, author = its last editor) as `auto` when the newest version, or the page itself if it has none,
  is at least 10 minutes old; blank states and states equal to the newest version are skipped. Restore stores the current
  state as `restore` first, then writes through `page_versions::replace_content` (the single server-side document
  replacement; it also replaces the live collaborative document); Notion imports store the imported state as `import`;
  duplicates start without history; versions go with their page. Retention (`workspace.retention` job): all from the last
  30 days, then the newest per UTC day up to a year, always the newest 20 per page. API: `GET /pages/{id}/versions`
  (`?cursor&limit` 1–100) → `{ items, next_cursor }` without content, `GET /pages/{id}/versions/{vid}` (with content),
  `POST /pages/{id}/versions/{vid}/restore` `{ expected_version }` → `Page` (409 on a stale version, audited
  `page.restored_version` with `version_id`). Visibility = the page's: hidden or trashed pages answer `page_not_found`
  like unknown ids; an unknown version of a visible page is `page_version_not_found`. Cover and place are not versioned.
- Real-time co-editing, server side (`server/internal/collab`, migration 0029 `page_collab_*`; web side above): one in-memory Yjs document ("room", yrs 0.28) per open page, always on.
  Socket `GET /api/v1/workspaces/{ws}/pages/{id}/collab?v=1&epoch=<Page.collab_epoch>` speaks y-sync v1 (y-websocket 3:
  `new WebsocketProvider(origin + '/api/v1/workspaces/{ws}/pages/{id}', 'collab', doc, { params: { v: '1', epoch } })`,
  fragment `prosemirror`). Handshake: one allowed `Origin` (platform layer, 403), session cookie (401), then membership +
  live page visible to the user, else 404 exactly like an unknown id. A WebView socket (mobile editor) that cannot send
  the cookie instead appends `ticket=` from `POST /api/v1/auth/socket-ticket` (`socket_ticket.rs`: stateless, HMAC
  under an HKDF subkey of the app key, 60 s, session re-checked); with a ticket and no Cookie any Origin passes, and a
  ticket plus a cookie or bearer is 401. After the upgrade: `v` ≠ 1 → 4426, stale/missing
  epoch → 4409. Close codes (4400–4499 terminal for y-websocket): 4400 malformed, 4401 session ended, 4403 no access (moved
  into someone's Private, removed from the workspace), 4404 trashed/deleted, 4409 reset, 4413 frame > 1 MiB or document
  > 8 MiB (checked before applying), 4429 > 200 sync / 30 awareness msgs/s; 1012 restart, 1013 overloaded (50 sockets per
  page, 20 per user, 2000 per process, 256 MiB document budget, lagging socket). Every socket re-checks access every
  15 s and at once after page move/trash/purge, empty trash, teamspace delete, member removal, workspace delete, user
  suspension and session revocation. Pings every 20 s; accepted TCP sockets use TCP_NODELAY (`App::serve`).
  Awareness: the server echoes updates to everyone incl. the sender, overwrites `state.user` with
  `{ id, name: display name, color: one of 8 by user id }`, lets a socket speak only for its own client ids (≤ 4) and
  broadcasts their removal when it closes.
  Storage: first open converts `content_json` on the server (`collab/doc/blocknote.go`, schema table `blocknote-schema.json`
  generated from `pageEditorSchema`; parity goldens in `server/internal/collab/doc/testdata`, both directions) inside the
  room lock, so no client ever binds to an empty document. Updates are applied in memory, broadcast, and written as one
  merged row per 150 ms / 64 updates; the log is folded into the snapshot every 500 updates or 1 MiB and on eviction
  (30 s after the last socket closes, LRU above the budget). Shutdown writes everything and closes sockets with 1012;
  clients re-push what the server missed on reconnect. Projection: 2 s after the last change (≤ 10 s while typing), on
  eviction and on demand (page GET, duplicate, restore) the document is written to `content_json`/`content_text` through
  `page_versions::project_collab_content` — history rule of edits, `updated_by` = last editor, `pages.version` unchanged,
  at most one `page.updated` audit/outbox event per page per 10 min. Unsafe links / image-file URLs arriving in Yjs updates
  are repaired by a server transaction that everyone receives. Server-side content writes (version restore, REST PATCH
  `content`, Notion import) lock the room, apply a normal Yjs replace transaction logged in the same DB transaction and
  broadcast it after commit (open editors switch live); pages never opened only get `content_json`. `Page.collab_epoch`
  changes on converter/schema changes (stored document rebuilt from JSON) and on backup restore (all epochs and the
  generation of never-opened pages rotate), so clients holding newer state reset instead of re-pushing it.
- Page options (migration 0031: `pages.full_width`, `locked_at`, `locked_by` → users SET NULL; `page_visits`):
  `Page` carries `full_width`, `locked_at`, `locked_by { id, display_name }` and `updated_by_user { id, display_name }`.
  Full width: PATCH `full_width` with `expected_version` (any member who can see the page; a layout change, not an edit:
  `updated_by`/`updated_at` stay; allowed while locked); page "…" → "Full width" (checkbox item, saved through the
  autosaver) makes the editor column use the pane width.
  Lock: `POST /pages/{id}/lock { locked }` → `Page` (any member who can see the page; setting the current state is a no-op;
  a change bumps the version, audited `page.locked` / `page.unlocked`); page "…" → "Lock page" / "Unlock page". While
  locked, PATCH title/icon/cover/content, version restore and Notion import fills answer 423 `page_locked` (checked before
  the version); moving, trashing, duplicating (the copy is unlocked), favorites and full width stay allowed. Co-editing:
  the room holds `locked` (loaded from the page; flipped by `CollabHub::lock_change` holding the room lock across the
  transaction); while locked, client Update/SyncStep2 messages are ignored (not applied, broadcast or stored), SyncStep1
  and awareness still work; lock and unlock close every socket with **4423**, which the web treats like 4409 (refetch the
  page, fresh Y.Doc, reconnect), so refused edits never resurface. Web: locked pages render read-only (editor
  `editable=false`, title read-only, icon picker disabled, no Add icon/cover or cover controls) with a "🔒 Locked by
  <name|you>" pill + Unlock above the title; unsaved title/icon/cover edits are dropped when the lock arrives.
  Header "Edited <just now | n minutes/hours/days ago | on Mon d> by <name | you>" (`lastEdited.ts`, hidden below
  1100 px): the server's `updated_by_user`/`updated_at`, overridden by live edits seen on the Y doc (local typing → you;
  remote updates → the awareness user of the writing client id), re-evaluated every 30 s.
  Recent pages: `POST /pages/{id}/visit` (204; sent once after 1.5 s on a page, so background refetches never count;
  upsert, newest 50 kept per member and workspace) and `GET /pages/recent?limit=1..50` (default 10) → `{ items: RecentPage }`
  with live pages the caller can see now only (a page moved into someone else's private space or trashed drops out).
  Private to the member, not audited. Shown as a "Recent" group (6) at the top of the command palette while the query is
  empty; not in the docs sidebar (Favorites + spaces already fill it; the palette is one keystroke away).
  E2E: `target/orbit-smoke/options.mjs`.
- Comments + @mentions (migration 0030: `page_threads`, `page_comments`, `page_comment_mentions`; `notifications`
  rebuilt with optional `task_id` and `page_id`/`page_thread_id`/`page_comment_id`, kind `page_comment_mentioned`):
  server `repositories/page_comments.rs` + `page_comment_routes.rs`; web `features/docs/comments/` (`threadStore.ts`,
  `api.ts`, `mentions.ts`, `CommentEditor.tsx`, `CommentComposer.tsx`, `ThreadCard.tsx`, `ThreadList.tsx`,
  `CommentsPanel.tsx`). REST under `/pages/{page_id}/threads`: GET (open and
  resolved threads with comments oldest first) / POST `{ body, quote }` → 201 `PageThread`; `DELETE /threads/{id}` (thread
  creator); `POST /threads/{id}/comments { body }` → 201 `PageComment`; `PATCH|DELETE /threads/{id}/comments/{cid}` (author
  only, else 403 `page_comment_forbidden`; delete keeps a placeholder, the last live comment takes the thread with it);
  `POST /threads/{id}/resolve|reopen` (anyone who sees the page; `resolved_by`/`resolved_at`). Access = the page's (hidden,
  trashed or foreign pages answer 404 `page_not_found`, like an unknown id). Bodies are comment-editor BlockNote blocks,
  cleaned server-side (paragraphs; text with bold/italic/underline/strike/code, safe links, `mention { userId, name }`;
  ≤ 10 000 chars); `body_text` for plain text. Mentions come from the body and count only for members who can see the page
  (every member for teamspace pages, only the owner for private pages); newly mentioned ones (never the author, once per
  comment) get an Inbox notification. The Inbox lists "You were mentioned in a comment … on “<page>”" and opens
  `/docs/<page>?thread=<id>` (Comments panel open, thread selected); entries hide while the page is trashed or out of the
  recipient's reach, and go when the comment is deleted. Every change is audited (`page.thread_created|resolved|reopened|
  deleted`, `page.comment_created|updated|deleted`), so other viewers refresh through workspace events.
  Agents in comments (2026-12-23, `docs/agent.md` "Agents in doc comments"): mentioning an agent asks it for the
  commenter; it answers in the thread (`markdown`) and may suggest a replacement of the anchored text (`suggestions`,
  Accept / Reject with edit rights; the editor makes the accepted edit). iPhone: Comment on selected text from the
  editor toolbar, agent replies and Accept / Reject on the Comments sheet, inline suggestion marks in the editor.
  Anchors: BlockNote's `comment` mark (`threadId`, `orphan`) inside the collaborative document (y-prosemirror key
  `comment--<hash>`), set by the author's editor; the JSON projection never contains it (the server's converter ignores it; golden
  `tests/fixtures/collab/marks/comment_marks.json`). Every collaborative editor loads `CommentsExtension` (without the
  mark y-prosemirror would drop the anchored text) and mounts only after the threads query settled (an empty store would
  flip every anchor to orphan). Resolved/deleted threads keep their mark as `orphan` (no highlight; reopen restores it).
  UI (Orbit components on BlockNote's comment data flow; BlockNote's stock thread/composer/sidebar are not used): select
  text → "Comment" in the formatting toolbar → floating composer: a textarea-style field (2–8 lines, "Add a comment… Use @
  to mention", "@" button opening the member picker), Cancel + primary "Comment" (disabled while empty); Enter is a new
  line, Cmd/Ctrl+Enter sends (also replies and edits), Esc cancels. Thread card (floating next to a clicked highlight, or
  in the panel): quoted anchor text on top (amber left border, 2 lines), Resolve/Reopen icon button, comment rows (avatar,
  name, relative time, "edited", kebab with Edit/Delete on own comments), "Resolved by X · time" on resolved threads
  (dimmed, no reply field), a one-line "Reply…" field that expands on focus. Header comment button with an open-count
  badge toggles the "Comments" panel (segmented Open / Resolved tabs with counts, empty states; cards in document order,
  anchorless threads last and labelled "Text removed"; clicking a card scrolls to and highlights its anchor; while the
  panel is open, threads show there instead of floating cards). Anchors: amber wash + underline, stronger when selected
  (light and dark). Comment placeholders are static CSS (CSP). No reactions. REST content writes, version restores and
  converter rebuilds replace the document without marks (their threads show as "Text removed" in the panel). E2E:
  `target/orbit-smoke/comments.mjs`; visual check `target/orbit-smoke/comments-ui.mjs` (dark + light screenshots).
- @mentions in the page body (migration 0032: `notifications` rebuilt with kind `page_mentioned` and optional
  `page_block_id`): inline content `mention { userId, name }` (`name` = snapshot for export/fallback) in
  `pageEditorSchema` (`editor/MentionInline.tsx`, `PageMentionChip.tsx`, `mentionItems.tsx`, `MentionMenu.tsx`,
  `pageMentions.ts`). Typing "@" at a word start (not inside "a@b", never in code blocks) opens BlockNote's suggestion menu
  (next to "/"): members who can see the page (teamspace page: every active member, yourself last; private page: only you,
  under the hint "Only you can see this private page"), filtered by name/handle/email (≤ 10), avatar initials, keyboard
  navigable; picking inserts a non-editable chip "@Name" (primary text on a subtle primary wash) plus a space. Chips show the
  member's current name, the stored one while members load, "Unknown user" once the member is gone. Works in co-editing:
  the server's converter (`collab/doc/blocknote.go`) writes/reads mentions as y-prosemirror atom elements (`inline` section of
  `blocknote-schema.json`; parity golden `tests/fixtures/collab/editor_mentions.json`); `sanitize.rs` keeps only a UUID
  `userId` (lowercased) and a ≤ 100-char `name` (invalid ones become `@name` text in JSON and are removed from live
  documents). `content_text` has "@Name" (search finds mentions); Markdown export writes "@<current name>".
  Notifications (`repositories/page_mentions.rs`): the collab projection and REST content edits (not imports, restores or
  duplicates) diff the mentioned user sets before/after; a user newly mentioned on the page gets `page_mentioned` ("<editor>
  mentioned you in “<page>”", actor = editor, `page_block_id` = first block with the mention) unless they are the editor,
  cannot see the page (private page of someone else, non-member, suspended) or already got one for this page in the last
  10 minutes. Moving or re-projecting a mention never notifies. Each batch is audited `page.mentioned` (workspace events
  refresh the Inbox). The Inbox opens `/docs/<page>?block=<id>`; the page scrolls to and flashes that block, then drops the
  parameter. Notion import: user mentions whose `person.email` matches an active member become `mention`s, others stay
  "@Name" text. `MemberRecord.suspended_at` lets the picker skip suspended members. E2E `target/orbit-smoke/mention.mjs`.
- Links: the editor accepts http(s), mailto and exact in-app page links `/docs/<uuid>` (what the import writes between
  imported pages); clicking one navigates in the app (Cmd/Ctrl/Shift-click opens a new tab). `javascript:`, `data:` and
  other relative paths are dropped.

Not supported yet: video and audio blocks, offline storage of co-edited content (IndexedDB; edits live only in the open
tab while disconnected), presence dots in the page tree, teamspace membership or per-page sharing, comment reactions, templates, export and ZIP import. External image blocks, covers and chat images load through Orbit's image proxy
(`GET /api/v1/image`, `@orbit/editor/outsideUrl`), so the image host sees Orbit's address, not the viewer's.

## Support email (helpdesk)

Core files: server `support/` (`inbound.rs` MIME parse with `mail-parser`, `html.rs` ammonia clean-up, `thread.rs` signed
Message-IDs and subject tags, `outbound.rs` the `support.send` job), `repositories/support.rs`, `support_routes.rs`;
web `features/tasks/api/support.ts`, `components/TaskSupport.tsx`, `components/ProjectSupportCard.tsx`,
`public/support-email.css`. Migration `20261119075838_support_desk.sql` (new tables `support_mailboxes`, `support_contacts`,
`support_tickets`, `support_messages`). User docs and the Cloudflare Email Worker: `docs/support.md`, `docs/support/`.
Design: `.ai/helpdesk-design.md`.

- A ticket is a task in a project with a connected mailbox (one per project). No inbox page: support lives in Tasks.
- Setup: Project settings → Support email (owners and admins, `integrations.manage`): address, sender name, the
  mailbox's own SMTP server (password encrypted with the app key; public hosts and ports 25/465/587/2525 only outside
  development), Move to Pending after a reply, Assign new tickets to. Connecting adds Open/Pending/Solved/Closed statuses
  (by name; categories unstarted/started/completed/cancelled) when missing. The inbound URL
  `POST /api/v1/hooks/support/{mailbox_id}/{secret}` (hooks origin) is shown once; only its SHA-256 is stored; Make new
  URL rotates it; Disconnect keeps the tickets. Needs `ORBIT_APP_KEY`.
- Inbound: raw MIME (≤ 36 MB, 60 per minute per mailbox via the webhook rate limit, origin-exempt like chat hooks, body
  limit raised for this path). The mailbox is found by id + secret only. Auto-replies and bounces are dropped (`200
  dropped`); redeliveries (same Message-ID) are filed once. Threading (only tickets of this mailbox): HMAC-signed Orbit
  Message-IDs in In-Reply-To/References (`orbit.<task>.<random>.<tag>@domain`), then earlier Message-IDs of the ticket,
  then `[#KEY-12]` from the ticket's own customer. Closed (cancelled) or trashed → new ticket in Open (created by the
  service account "Support email"); a customer email moves Solved (completed) or the Pending status back to Open.
- Emails show in the task activity between comments (`buildFeed`), HTML cleaned on the server (ammonia allow list, cid:
  images → task attachment URLs, links `_blank` + noopener) and shown in an iframe `sandbox="allow-same-origin
  allow-popups allow-popups-to-escape-sandbox"` (no scripts or forms) with a meta CSP that blocks external images until
  "Show images". Attachments (≤ 20 files, ≤ 25 MB) are task attachments of the ticket (`attachment_references`; same
  quota, type detection and download rules). "Unverified sender" from failing DMARC, or SPF/DKIM without a DKIM pass.
- Composer: Internal note (comment, default) / Reply to customer (blue, "Sends email to x", plain text, Cmd/Ctrl+Enter).
  A reply is queued in the transaction with the `support.send` job (5 attempts, 30 s–30 min backoff, lettre with the
  mailbox SMTP; permanent SMTP errors and the 500/24 h cap per mailbox in `email_sends` fail at once) and moves the ticket
  to Pending. Failed replies show Not sent + Retry (`POST support/messages/{id}/retry`).
- Microsoft 365 mailboxes (docs/support.md): a mail flow rule redirects to the Cloudflare Worker address. A forward by the
  support domain (From = the mailbox or a colleague) files the customer from the forwarded `From:` block or `Reply-To`
  (`InboundEmail::requester`); a reply to the support address itself is refused (loop). New mailboxes default to
  smtp.office365.com:587 STARTTLS; an empty SMTP user means the mailbox address. **Test connection**
  (`POST …/support-mailbox/test`) signs in and quits. SMTP errors explain 535 5.7.139 (SMTP AUTH off, with the fix),
  535 (wrong password) and 550 5.7.30 (Basic auth off), and never contain the password (`outbound::scrub`).
- Customer card in the task side panel: name, email, the customer's other tickets the reader sees.
- Notifications: each customer email notifies the ticket's assignees and followers (`task_commented`, external actor in
  `actor_github_login` = the email address; the Inbox and push say "New email from …").
- Access: tickets follow task access (project visibility; guests never pass). Mailbox routes need `integrations.manage`.
- Not yet: Donna tools, the iPhone app, IMAP, canned replies, signatures, auto-close, attachments on replies.

## Mail (trial)

Upstream's Mail (Orbit as the mail host of a workspace domain), turned on in the fork on 2026-12-10 for a Wellrox trial on
`mail.wellrox.com` (orbit.wellrox.com is the old web address, a CNAME, so it cannot hold MX records). The Go mail packages came with the Go port; the fork had them off (`registerUpstreamOnly`).

- On: the web app's mail routes (`/mail`, Settings → Mail, Admin → Mail server / Mail providers), the mail jobs and
  schedules, the provider webhooks (`/api/v1/mail/inbound/…`, `/api/v1/mail/events/…`: no Origin check, signed per
  provider, raw MIME may use the large body limit). The Mail link and pages show only while Admin → Mail server is on.
- Off: the SMTP listener (`ORBIT_MAIL_ENABLED` unset; exe.dev has no port 25), the public API and MCP mail tools
  (`forkMailOff`; no token can hold `mail:*`).
- Receiving: the domain's MX is Cloudflare Email Routing; Orbit's Email Worker (shown once when the provider is added)
  posts each message to Orbit, HMAC-signed, refused after 5 minutes. Unknown addresses bounce at Cloudflare.
  People keep Microsoft 365 and forward a copy of their mail to their `@mail.wellrox.com` address.
  Cloudflare has one literal routing rule per address (no catch-all, which would also catch support-in.wellrox.com).
  Changes and rollback: /root/ops/mail-trial/prod/cloudflare-changes.md (VM).
- Cloudflare routing rules (since 2026-12-16, `mailcfrules`, Settings → Mail → Providers → "Cloudflare routing
  rules"): per domain, a zone id, Worker name and API token (Zone → Email Routing Rules → Edit; sealed, write-only;
  `mail_cloudflare_routing`). Orbit syncs after each mailbox/alias change, every 10 min (job `mail.cloudflare_rules`)
  and on "Check rules"/"Retry": it creates the missing literal rule, adopts an existing rule to the same Worker, and
  deletes only rules it created or adopted (`mail_cloudflare_rules`, keyed by address text). Other rules are listed,
  never deleted. A failure keeps the address; after 1 h of failures owners and admins get one inbox item
  (`mail_rules_failed`, web only: mobile does not ask for mail items). Turning it off leaves the rules in Cloudflare.
  Deleting a whole workspace leaves its rules in Cloudflare.
- Sending (since 2026-12-10): a workspace `cloudflare` send route made from the Cloudflare provider ("Also send
  through this provider"), Cloudflare Email Sending on mail.wellrox.com (records on `cf-bounce.mail.wellrox.com`).
  Orbit signs with its own DKIM (`o2026a`, d=mail.wellrox.com), so DMARC aligns. The API token needs Email Sending: Edit.
- Reading view (since 2026-12-15): remote images load at once through Orbit's image proxy (`load_images_default`,
  `mailstore.imagesAtOnce`); the "Remote images are hidden" bar shows only in Spam, on DMARC failure, for a lookalike
  sender, or for a member with Account settings → Mail → "Ask before showing images"
  (`mail_member_settings.ask_before_images`). Tracking pixels (0/1 px, hidden, known open-tracking paths and hosts) are
  removed before proxying (`mail.isTrackingPixel`). Mail content (view document, images, parts, file links) is served
  from `ORBIT_MAIL_CONTENT_ORIGIN`, else the app host (`ORBIT_PUBLIC_APP_URL`): the web host sits behind exe.dev, and
  the sandboxed frame sends no cookie, so every image there was refused. A mail with its own background sits on a band
  of its own page colour across the reading pane (frame posts `orbitMailSurface`); a mail with only text colours (a
  signature) follows the theme, its dark text lightened in the dark theme (`data-orbit-ink`).
- Lookalike name banner (computed when a thread is read): "My other addresses" (Account settings → Mail)
  lets each member confirm addresses they own elsewhere with a 6-digit code (system mailer, 30 min, 5 tries, 1 min
  between codes, at most 10); a confirmed one counts as theirs (`user_mail_aliases`, one account per address). The
  banner offers "Add as my address" to the member it names and "Hide for this sender" to anyone else
  (`mail_trusted_senders`, per viewer; Trusted senders undoes it). The Failed authentication (DMARC) banner never hides;
  it reads the result stored at ingest.
- `mail.manage` is not a published permission in the fork: the web shows the managing pages to owners and admins
  (`useCanManageMail`), as the server's `policy.Can` does.
- Agents: `mail_list`, `mail_search`, `mail_read`, `mail_draft`, `mail_attach`, `mail_send` (sidecar `apps/agent/src/mail.ts`, server
  `agent/mail_tools.go`, `agent/mail_send.go`, POST `…/agent-tools/mail`). They run as the driver, only in a DM of the
  driver and the agent (mail is private; a thread's transcript is shared); `mail_draft` asks the driver (approval rule
  `orbit:mail_draft`). `mail_send` (since 2026-12-11) is risky: an email asks with the whole email shown (no general
  Always allow); only per-recipient rules ("Send email to x@y", driver + agent) skip it when every recipient has one; then
  Mail's own send (undo time, limits, suppressions); see `docs/agent.md` → Sending email. Agent sessions are
  denied the web mail routes (`agent/scope.go`). Since 2026-12-15 `mail_draft`/`mail_send` take `attachments` and
  `mail_attach` changes a draft's files: Drive, chat, task, doc or mail files the driver reads, copied as the driver
  (`agent/mail_files.go`; `docs/agent.md` → Files on email).
- Notifications (since 2026-12-10, `docs/mail-notifications.md`): new mail in a mailbox's Inbox pushes to each reader
  (web, desktop app, iPhone) and adds a bell item (`mail_received`, one per thread); not for Spam/Trash, the reader's
  own sends, or bulk mail (List-Unsubscribe / Precedence: item only). Switch "New mail in my mailboxes" (`mail`). The
  iPhone app opens Home on a tap and leaves mail out of its badge until it has mail screens.
- Styles and the workspace signature (since 2026-12-11): signatures, snippets, vacation replies and sent mail keep a
  safe CSS subset in `style` (`mail.SafeStyle`, `server/internal/mail/safe_style.go`: an allowlist of properties, each
  value checked, the declaration written again; no `url()`, `expression`, escapes, comments, `position`) and the
  `width`/`height`/`align`/`valign`/`cellpadding`/`cellspacing`/`border`/`bgcolor` attributes of tables and images. The
  quoted original of a reply keeps ammonia's defaults; received mail is shown as before. Settings → Mail → Workspace
  signature (owners and admins): an HTML template with `{name}`, `{title}`, `{email}`, `{phone}`, `{company}` (values
  escaped; a line only an empty value filled goes), a preview per member or shared mailbox (server-filled), each
  member's title and phone (`mail_signature_fields`; a member sets their own in Account settings → Mail → Signature
  details), and each shared mailbox's signature (`mail_mailbox_signatures`). A member's effective signature for an
  address (`from-addresses` `signature_html` + `signature_source`): their own, else the shared mailbox's, else the
  template filled for them (a shared mailbox: `{name}` = the mailbox name, no title or phone). Account settings → Mail shows
  "Using the workspace signature" with "Make my own copy"; a styled own signature is edited as HTML. The composer puts
  the signature in as one block (`<div class="orbit-signature">`, the only class the sanitizer keeps) that keeps its
  HTML; the agents' `mail_draft`/`mail_send` add it too. Admin routes are in the OpenAPI contract (`orbit_api`:
  template, titles and mailbox signatures are writes with Always allow; the preview is a read). Snippets inserted in
  the composer still go through the text editor (styles dropped there).
- Not yet: iPhone mail screens, mail → task.

## Chat

Core files: `features/chat/pages/ChatPage.tsx`, `features/chat/components/*`, `features/chat/api/*`.
Design: `docs/superpowers/specs/2026-10-01-chat-redesign-design.md` (UI) and
`2026-10-02-chat-backend-design.md` (backend); both are local files.

Chat runs on the server and is on in every build. `lib/chatEnabled.ts` is the one switch that
turns its routes, navigation and shortcuts off.

- One chat space for each workspace: public and private channels, direct messages (1:1 and
  group), shared categories, personal favorites. `#general` has every member.
- Media and big files (`docs/file-previews.md`): types come from file bytes; videos play inline (server MP4 copy + poster from the `file.preview` job, "Processing the video…" until then, original as fallback); PDFs, videos and office files open in `FileViewer` (`components/common/FileViewer.tsx`, shared with `DriveViewer`); office files show a LibreOffice PDF. Files above the chat limit upload to Drive `Uploads/<conversation>` (`features/chat/api/largeFiles.ts`, resumable) and attach as `chat_drive_files`; nodes with `chat_conversation_id` are visible only to the conversation's readers.
- Closing and deleting a DM (row and header `…` menus, web and mobile): every member can **hide** a DM in their own
  list (`chat_members.hidden`, `PATCH …/state {hidden}`; it also reads the DM). The next message in it, or opening it
  again (`POST …/dms`), shows it again. A workspace **owner or admin** who is in a DM can **delete it for good**
  (`DELETE …/chat/conversations/{id}`, counts for the confirm from `GET …/deletion`) only when everyone else in it
  (`dm_key`) is removed from the workspace or suspended (a deleted account or agent is suspended). One transaction
  deletes the messages (search rows by trigger; reactions, files, mentions, notifications, agent inputs by cascade),
  purges the DM's Drive folder (`purge_chat_folders`; a file moved out stays) and writes the
  `chat_conversation.deleted` audit event; members get `conversation.removed`. Chat blobs go in the attachment
  reconcile when nothing else refers to them (a forward keeps its blob).
- Threads are the only reply model (side pane and full view), with follow state for each member.
- Move into thread (`.ai/move-to-thread.md`): drag a message onto another one (web, desktop), or "Move to thread…"
  (menu, iPhone long press), and it becomes a reply in that message's thread with its id, author and time; Undo, a
  "Moved here by X" mark, and a cheap model's "N more messages look related — Review". Agents: `move_to_thread`.
- Pins: any member of a conversation that is not archived pins a message from its menu (`PUT …/chat/messages/{id}/pin`; a
  "pinned a message" row), and the Pinned messages pane lists them (`GET …/pins`, newest message first, at most 100).
  The pinned bar (`components/PinnedBar.tsx`, iPhone `components/chat/PinnedBar.tsx`, logic in
  `packages/api/src/pinnedBar.ts`) sits under the header while there are pins: the pin it shows (newest first; a click
  jumps to it and shows the next), "N pinned" (opens the pane) and a close button. Closing it is kept per person and
  conversation on the device (pin ids at that moment) and lasts until a message is pinned that was not pinned then; a new
  pin is shown at once. The bar reads the pins cache that live `message.updated` events patch (web `events.ts`, iPhone
  `chat-cache.ts` `patchPins`): one `GET …/pins` per opened conversation, never one per event. Agents pin with
  `pin_message` (docs/agent.md, "Pins").
- Reactions, pins, files, mentions (`@user`, `@channel`, `@here`, `#channel`), search, the
  Unreads and Threads views, a notify level for each conversation. Unreads also has a group for each thread with
  unread replies, followed or not, in a joined conversation that is not muted (`GET …/chat/unread-threads`,
  `unreadGroups` in `lib/sidebar.ts`). Following only decides notifications and the Threads view. In a thread with no
  `chat_thread_members` row, the replies after the later of `chat_members.joined_at` and `threads_read_to` (migration
  `20261113100300_chat_thread_unreads`: the newest message at upgrade) are unread; reading the thread or "Mark all as read" writes a row that does not
  follow. A reply also sent to the channel shows in the channel's group only.
- Read receipts (fork, 2026-12-14, like Microsoft Teams) in DMs and group DMs only (no channel, no self DM, no thread):
  only your latest own message in the conversation ends in a mark, also when others wrote after it (user choice
  2026-12-15; web: hover, iPhone: tap for the text):
  hollow circle Sending, circle with check Sent, filled circle with check Delivered (every other member's client got
  it), eye Seen (every other member read it; group: "Seen by 2 of 3: names, times"). Two positions per member, not
  rows per message: `chat_members.delivered_message_id/_at` (a client calls `POST …/chat/delivered` after each live
  `hello` and, throttled, after a message of someone else) and `seen_message_id/_at` (a read, a message the member
  sent, or an agent that took the message for a run: `SeenByAgent` from the sidecar's input ack); both only move
  forward. Changes go to the other members as `receipts` live signals; `GET …/chat/conversations/{id}/receipts`
  on open. "Send read receipts" (`users.chat_read_receipts`, Account → Notifications): off records no seen position
  and hides the Seen of others (Teams' rule); Delivered always shows. Server `chat/fork_receipts.go`, shared logic
  `packages/api/src/readReceipts.ts`.
- Search (`GET …/chat/search`, `repositories/chat/search.rs`; FTS5 on SQLite, `tsvector` on Postgres) opens in the
  right pane (`panes/SearchPane.tsx`) with the matched words marked from server offsets (`ranges`, never HTML).
  Filters are SQL `AND`s, so they combine: conversation, author, has file, mentions me (a `chat_message_mentions` row,
  or `@channel`/`@here` where the reader is a member), has link (`http(s)://` in the body) and threads only; sort
  newest (default) or oldest, paged by message id. Only conversations the reader can read (guests: their channels).
  Recent searches (last 10, per workspace and person) are in `localStorage` only (`lib/recentSearches.ts`) and open
  under the empty header search field.
- The team agent reads chat files (`read_chat_file`) through `GET …/chat/files/{id}/content`: the page file query and
  parser (`file_content.rs`), only files of sent, not deleted messages that the driver can read; read-only. With the
  media sandbox it looks at chat images (`view_image` `chat_file_ids`): an agent session may download a chat file only
  when it is an image (`download_chat_file` checks the type, `file_source` the driver's access).
- Unread and mention counts come from the server (counters, not count queries).
- Live updates, typing and presence come over the workspace's live socket
  (`GET /api/v1/workspaces/{id}/live`).
- A mention in a channel makes an Inbox item; reading the channel reads it.
- `features/chat/api/client.ts` is the contract and `httpClient.ts` is its implementation.
- URLs in a message get a card (`components/messages/LinkEmbed.tsx`). The server reads the page
  (`GET …/chat/link-preview`, `server/internal/linkpreview`): an X post through the FxTwitter API
  (its video plays in the card), a YouTube video through oEmbed (player on click), any other page
  through its Open Graph tags. Only public addresses are read (SSRF). The CSP names the two media
  hosts (`frame-src` YouTube, `media-src` `video.twimg.com`).
- A copy of chat stays on the device (`lib/localCache.ts`, `features/chat/api/persist.ts`): lists and
  the newest messages in IndexedDB (shown at once, then confirmed by the server), images of messages in
  the service worker's cache (`public/sw.js`). Account settings > Storage shows it, limits the images
  and clears it; sign-out clears it.
- Messages: an inline reply quotes a message of the same conversation (`reply_to_id`). A click (tap on the
  iPhone) on the quote shows the quoted message: a loaded one scrolls into view and is marked for a moment, an
  older one loads around it (`?m=`, iPhone `?message=`), a thread reply that is also in the channel opens its
  thread at the quoted reply; a deleted original shows "Original message was deleted" and does nothing. A forward
  is a copy of the text and files in another conversation (`POST …/messages/{id}/forward`) and cannot be
  edited.
- Image editor: an image picked or pasted into the composer has Edit (web: the pencil beside × on the preview;
  iPhone: a tap on the file's picture) before it is sent: crop, rotate, freehand drawing, arrows, rectangles and
  text (6 colours, 3 sizes), blur boxes (pixelated), undo/redo (Ctrl/⌘ Z). Save uploads the edit in place of the
  original (PNG stays PNG, the rest becomes JPEG); Cancel keeps the original. One editor for both: own canvas code
  in `@orbit/editor/imageEdit` (model, painting) and `@orbit/editor/ImageEditor` (screen; inline styles), loaded on
  the first Edit on the web and run in an Expo DOM component (`ImageEditor.dom.tsx`) on the iPhone, so no new
  native module. Emoticons (`:D`) become emoji, a typed task ID (`GEN-1`) of a real project shows as a chip
  and a card, a message of only emoji (1 to 30) shows them large, and `<https://…>` is a link with no
  card. A backslash keeps `\:D`, `\:name:` and `\GEN-1` as text.
- Incoming webhooks (`docs/chat-webhooks.md`): a tool posts JSON to a secret URL
  (`POST /api/v1/hooks/chat/{id}/{secret}`, `chat_routes/hooks.rs`) and a message shows in one channel as that
  tool (`message.bot`: name, icon, an "App" badge). The channel's creator and owners and admins manage them in
  Edit channel > Integrations; only a hash of the secret is stored, so the URL shows once. `author_id` of such a
  message is the member who made the webhook, but it is unread for them too, makes no Inbox item, and nobody
  can edit it (`MessageRecord::sender_id`, `lib/bot.ts`). All bot posts go through `ChatRepository::post_as_bot`. A webhook may send Slack Block Kit `blocks` (header, section, context, image,
  divider, markdown, rich_text; `repositories/chat/blocks.rs`, stored in `chat_messages.blocks`): they show in place
  of the body (`MessageBlocks.tsx`; rich text becomes Markdown in `lib/blocks.ts`), and the body is their plain text. The hook is a drop-in for Slack's (`repositories/chat/slack.rs`): mrkdwn becomes
  Markdown, legacy `attachments` become `attachment` blocks, form `payload=` works, unknown block types are left out,
  long text is cut, `icon_emoji` is the avatar (`bot.icon_emoji`), and the answer is plain `ok`. Buttons without a URL are interactive when the webhook has a request URL
  (Integrations > Interactivity): `chat_routes/interactions.rs` sends a Slack-signed `block_actions` payload (3 s, no
  redirects, public addresses only outside development), and the integration answers through
  `/api/v1/hooks/chat/{id}/responses/{token}` (5 uses, 30 min): replace, delete, `in_channel`, or an ephemeral reply
  (live-only `message.ephemeral` event, `EphemeralMessages.tsx`). The signing secret is encrypted with the app key.
  With events on (`chat_webhooks.events`, the Interactivity switch), the webhook is a two-way bot
  (`chat_routes/events.rs`): each member's new message in its channel goes, signed, as a Slack `event_callback`
  (`app_mention` when the text has `@<webhook name>`, else `message`) to the request URL in the background; its URL
  secret reads the channel and threads (`GET /api/v1/hooks/chat/{id}/messages`, `Authorization: Bearer`); and
  `thread_ts` in a post makes a thread reply. A webhook without events only posts. A bot reply adds no avatar to
  the thread summary and makes its creator follow nothing (`after_reply`).
- The team agent's cards (`docs/agent.md`): a `ui` block (json-render spec, catalog `apps/agent/src/ui-catalog.ts`,
  checked by `repositories/chat/ui.rs`) on the agent's answer, shown under the body by `AgentCard.tsx` on the web (own
  SVG chart, `lib/agentCard.ts` falls back to the body) and on the phone (`@json-render/react-native`,
  `components/chat/AgentCard.tsx`, `data/agent-card.ts`). The agent writes it as a ```spec fence of JSONL patches
  (`apps/agent/src/ui.ts`); the progress edits carry the card so far with `live: true` (no clicks). Only the agent's edit
  route takes it. A click goes through the same actions route: on the agent's message
  `ChatRepository::queue_agent_action` writes an `agent_inputs` row of kind `action` with an id of its own and no chat
  message (5 per card in 30 min); `GET …/messages/{id}/actions` lists the reader's sends, so the card shows "Sent".
- The team agent's media tools (`docs/agent.md`, `apps/agent/src/media.ts`), only with `AGENT_SANDBOX_SOCKET`: bash
  with ffmpeg, ImageMagick, gs, poppler and exiftool in a per-conversation `/work` (bubblewrap as `donna-sandbox`, no
  network, 2 GiB disk image; setup `deploy/donna-sandbox/setup.sh`), images from `/work` or Drive sent to the model as
  image blocks, Drive files in only as the driver (`drive_fetch`) and out only as new files (`drive_upload_*`).
- Custom emoji belong to the workspace (Workspace Settings > Emoji, owners and admins): `:name:` stays
  text in the body and in reactions and becomes the image when it is shown.
- Stickers belong to the workspace too (Workspace Settings > Stickers, owners and admins; 512 KiB, 100 for
  each workspace). The sticker button of the composer sends one at once as its own message
  (`chat_messages.sticker_id`); a deleted sticker shows "Sticker was deleted".
- Voice notes (`docs/chat-voice-notes.md`): the "Record a voice note" button beside the mic (empty composer only)
  records with MediaRecorder (`composer/useVoiceRecorder.ts`, pure logic and the recorder state machine in
  `lib/voiceNote.ts`; iPhone: expo-audio, `hooks/voice-note.ts`, `data/voice-note.ts`), then a preview (play, record
  again, send); the message shows `VoiceNotePlayer` (waveform seek, 1×/1.5×/2×, "Show transcript"). The server's
  `chat.voice` job (`previews/voice.go`) makes an M4A copy of non-AAC notes and a whisper.cpp transcript; agents read
  the transcript and answer a note that names them.
- Voice input: the mic beside Send (`composer/MicButton.tsx`, logic in `voiceInput.ts`) uses the Web Speech API
  (`webkitSpeechRecognition`, also in the desktop app's WebView2/WKWebView; the Windows app 0.1.9+ records and transcribes with a local Whisper model, in parts of about 5 s while it records since 0.1.10, see `apps/desktop/README.md`; after `not-allowed` a `getUserMedia` check names the cause and retries once). Tap to start, tap to stop; live words go
  after the field's text and nothing sends by itself; typing, emoji or send end it. The same mic is in the Ask bar (`features/askDonna/AskDonnaBar.tsx`; its panel uses the
  composer). States: idle; listening (red stop button that pulses, a timer, the field's placeholder "Listening… click
  the mic to stop", and a level meter when the recognizer reports levels: the Windows app's `onlevel`); transcribing
  (a tap stops at once; a spinner until the recognizer ends); the model's download percent; denied and not available
  (crossed-out mic; a tap explains). A refusal or error also shows beside the mic for 6 s (`VoiceStatus`). Firefox and Linux WebKitGTK have no recognizer.
- Huddles (since 2026-12-16, design and limits in `.ai/huddles.md`): audio calls with optional camera and screen share
  in a channel or DM, through Cloudflare Realtime (SFU and TURN); Orbit carries no media. Off until an installation
  admin saves a Cloudflare Realtime app in Admin → Huddles (`features/admin/pages/AdminHuddlesPage.tsx`: app id,
  secret, optional TURN key, monthly data limit with the month's estimate; secrets sealed, write-only).
  Server: `server/internal/huddles` (routes under `/chat/huddles` and `/chat/conversations/{id}/huddle`, the
  Cloudflare client, the sweeper for participants without a heartbeat, the egress estimate), live events on the
  socket's `huddle` topic, push "X started a huddle in #channel" (`push/fork_huddle.go`), audit `huddle.*`.
  Members of the conversation only; one live huddle per conversation, 15 people, one huddle per person and workspace;
  agents cannot join. Web and desktop (`features/huddles`): the headphones button in the header
  (`HuddleButton`: start, join with the count, leave), a headphones mark on the sidebar row, and `HuddleDock` in the
  app shell: the others' audio, the floating bar (people with a speaking ring, mute, camera, screen, devices, leave;
  it can be moved; expanded it shows cameras and screens, and only then pulls them), and the Join card for a DM's new
  huddle and for a notification's link (`/chat/<id>?huddle=join`); the microphone opens only after a click. The call
  engine and store are shared with the iPhone app (`packages/api/src/huddle.ts`, `huddleStore.ts`). iPhone: audio
  only (`src/huddle.ts`, `components/chat/Huddle.tsx`: header button, bar above the dock and in the conversation,
  mute, speaker, leave), with `react-native-webrtc`; in builds without its native code the button does not show.
  Ringing and invitations (`huddles/rings.go`, table `huddle_invites`): a DM's huddle rings its other people for 30 s
  on every device (web and desktop: the "X is calling" card with Join and Decline and a Web Audio ring; iPhone: the
  card in the huddle bar and a time-sensitive push with the ring sound); it stops on an answer on any device, a
  decline (the caller sees "X declined"), the timeout or the caller's leave; nobody answered: "📞 Missed huddle" in
  the DM. A channel's huddle does not ring. "Add people" in the bar rings chosen workspace members; a person from
  outside the conversation joins this one huddle only and reads none of its messages. "Do not disturb": no ring.
  Huddle notes (since 2026-12-16, `.ai/huddle-notes.md`): the bar's Notes button (anyone in the huddle starts or
  stops them; everybody sees "Notes on"); each client transcribes only its own microphone (web: 10–20 s pieces to
  the server's whisper.cpp, nothing stored but text; Windows desktop 0.1.27+: its own model, text only; iPhone:
  opt-in "Include my voice"); private rough notes; at the end the Team PA (channels) or the starter's default agent
  (DMs) writes notes, posted as one "Huddle notes" card (transcript page `/chat/huddle-notes/<id>`, "Create tasks").
  Readers: the conversation's readers and the people who were in the huddle. Settings → General: on/off and
  retention. Chat search finds notes by their transcript; agents read them with `read_huddle_notes`.
  Agent in huddles (since 2026-12-30, `.ai/huddle-voice.md`): the workspace's team agent (Team PA, e.g. Nora) listens
  in every huddle through Cloudflare's WebSocket adapters, transcribes live into the shared notes (Workers AI
  Deepgram), stays quiet unless asked by name or a cheap gate (Haiku) finds a useful comment, answers aloud (Aura-2)
  with team context and web search only (workspace key), stops when someone talks over it; "be quiet" / "stop
  listening"; panel with quiet and stop; private "Donna tips": each person's own agent writes them text tips only
  they see (own switch); Settings → General: on, comments, language, monthly limit; use on Models & billing.
- A lost connection keeps the app on screen (`lib/connection.ts`, `app/shell/ConnectionBanner.tsx`):
  a banner shows while the sockets and core queries reconnect; after a minute "Orbit is unavailable" covers
  the app (`app/ConnectionScreen.tsx`, the animated logo and Retry) until the connection is back. A page
  shows its error state only with no data or on an answer that is not a connection failure.
- The fork's own webhook bots (step 10, Settings → Agentic → Bots) were replaced by upstream's two-way webhooks (events,
  above); migration `20261113100500_drop_webhook_bots.destructive` drops their tables.

## Notifications, profile, and settings

- Siri and message notifications on the iPhone (`.ai/carplay.md`, step 1 toward CarPlay): send to a person or a
  channel, read and mark unread messages, and call a person by voice (Siri extension, `GET …/siri/recipients`,
  `GET …/siri/unread`); a chat push shows as a message from its sender with their picture (Notification Service
  Extension). Web: nothing (Siri is iPhone only).

- Settings map since the UX audit of 2026-12-28 (`settingsNav.ts`; iPhone `data/settings-nav.ts`): Settings is the
  workspace's only. Settings → Mail is one page with tabs (`MAIL_TABS`, `MailTabs`: Domains, Providers, Mailboxes,
  Labels, Signature, Sending, Suppressions, Failed messages; owners and admins; the tabs keep the old
  `/settings/mail/<tab>` addresses). Each person's own choices are in Account settings: Mail (`/profile/mail`, the old
  Mail preferences; `/settings/mail/me` redirects), Ask bar (`/profile/ask-bar`, the Ask bar agent card that was on
  Settings → Agents → Agents; iPhone: Settings → Account → Ask bar), Device storage (this browser's offline data, was
  "Storage"). Admin has a Mail section: Outgoing email (SMTP) (`/admin/email`, was "Email"), Mail server, Mail
  providers. Settings → Agents → Models (was "Models & billing"). Account → Notifications has one Devices card (this
  device, the devices that get notifications, when the other devices get one; iPhone: this iPhone and the browsers).
- Activity rows of chat and mail items show a preview (since 2026-12-28): the server's `chat_preview` (the start of the
  message, stored form) and `mail_subject`, each only while the reader may read the source (chat rules of
  `chat.loadAccess` plus blocks and deleted messages; mailbox membership), also on the item mark-read returns; the
  token API's notification view does not have them. The row's second line is the preview alone (the title names the
  sender). Web and iPhone: `chatPreviewLine` (mention names, no Markdown marks, 140 characters).
- Inbox can mark individual/all notifications read and links to resources (tasks; docs comment mentions open the page
  with the thread; page body mentions open the page at the mentioned block).
- Inbox and Profile remain mock-backed.
- Profile edits the current mock user's name, email, and title.
- Account → Profile → `Profile in <workspace>` (upstream e5ea6e4e / #49, `member_profiles`,
  `GET/PUT/DELETE /api/v1/workspaces/{id}/profile`): a separate title, phone and bio for the current workspace (fork:
  no pronouns; the column stays for upstream and the API rejects the field). While it is on, the profile popover/sheet
  of that workspace shows it in place of the account's parts (an empty part stays empty); name, picture and time zone
  stay account-wide. Only the member sets their own; members of the workspace read it through
  `GET /profiles/{user_id}` (also the agent's `orbit_api` `get_member_profile`). The row goes with the membership and
  the account. Mobile has the same card in Settings → Profile. Not changed: mail signatures keep their own
  per-membership title and phone (Mail → Signatures, set by the member or `mail.manage`), the people search keeps the
  account title, and MCP `list_members`/`get_me` show no profile parts.
- Account → Profile changes the email (`POST /api/v1/auth/me/email`, password or a fresh sign-in; a one-use 60-minute
  link to the new address, confirmed on `/confirm-email` via `POST /api/v1/auth/email-change/confirm`; other sessions
  are signed out, the old address gets a notice, and on Orbit Cloud the owned workspaces' Stripe customers get the new
  address through the `billing.stripe_customer_email` job). Taken addresses get the same answer and no email.
- Admin → Users (web and mobile) starts with Overview (people: accounts minus deleted ones and agent users; on Orbit
  Cloud also ongoing and expired trials) and Active users (daily, weekly, monthly: people with a signed-in session
  whose `last_activity_at` is within 24 h, 7 days, 30 days; the agent's own sessions in `agent_sessions` and API tokens
  do not count). `GET /api/v1/admin/users/summary`, instance admins only (`IdentityRepository::active_user_counts`,
  `billing::trial_counts`). The user list stays paged (upstream made it search-only).
- Admin → Users → Manage → Change email (web and mobile; `PUT /api/v1/admin/users/{user_id}/email`, admins only,
  with or without a mail server) sets the new address at once, verified, with no confirmation email. It shares
  `apply_email_change` (`repositories/account.rs`) with the link confirmation: pending email change and password
  reset links are deleted, the account is signed out everywhere (an admin changing their own email keeps the current
  session), Stripe jobs are queued, and the audit event `account.email_changed` has `changed_by: admin` (`self` for
  the link). The old address gets the notice only when a mail server is saved. Errors: `invalid_email`, `same_email`
  (422), `email_taken`, `account_deleted`, `root_account` (409), `user_not_found` (404). The menu shows the action on
  the admin's own row too (only that action); never on deleted accounts.
- Admin → Users on Orbit Cloud never acts silently (`AccountNotice` in `workspace_routes.rs`): Change email, the
  recovery link (`POST …/recovery-link`) and Reset two-factor (`POST …/two-factor/reset`) answer 409 `smtp_required`
  without a mail server (non-admins still get 403), and email the person after the commit (`send_later`, a failed send
  only logs a warning): the old and the new address (`email_changed`, `email_set_by_admin`), the reset link to the
  account (`admin_recovery`, 30 minutes; the answer is 202 `{sent_to, expires_at}` with no `url`), and a two-factor
  notice (`two_factor_reset`). Self-hosted keeps 201 `{url, expires_at}` and its old notices. Web and mobile read
  `billing_enabled`/`email_enabled` from `/api/v1/auth/options`: on Cloud the item is "Send password reset email" and
  shows "Sent to …" (web toast, mobile note) instead of the link dialog, and without SMTP the three items are disabled
  with "Needs a mail server on Orbit Cloud" (mobile `adminActionBlocked`).
- Orbit Cloud always needs a mail server (`repositories/instance_settings.rs`): `DELETE /api/v1/admin/settings/smtp`
  answers 409 `smtp_required` and Admin → Outgoing email (SMTP) hides Remove (web and mobile; saving a replacement works), and
  opening registration needs SMTP even with a sign-in provider (409 `email_not_configured`). While Cloud has no mail
  server (right after setup), installation admins see a red banner linking to Admin → Outgoing email (SMTP) (web `MailServerBanner`
  above the top bar, mobile above the dock; computed from `billing_enabled` and `email_enabled` in `/api/v1/auth/options`),
  and the server logs one `warn!` at startup. Self-hosted servers keep "SMTP or provider" and can remove SMTP.
- Account → Profile → Delete account (`DELETE /api/v1/auth/me`, typed email + password or fresh sign-in) anonymizes the
  account (`users.deleted_at`, "Deleted user", `deleted-<id>@deleted.invalid`) and removes its sign-in methods,
  sessions, tokens, personal data and memberships; refused with `owns_workspaces` (lists them) and `root_account`.
  Admin → Users shows it as Deleted and cannot reinstate it. Mobile has both flows in Settings → Profile.
- Workspace Settings: General, Members, Roles, Sessions.
- Custom roles (#73, upstream 632519e9; migrations 20261122200100-200400): Settings → Roles (owner/admin, `roles.manage`)
  makes workspace roles: extra permissions that an ordinary member holds on top of the member role (`workspace_roles`,
  `memberships.custom_role_id`; `server/internal/policy/actor.go`). Project-scoped permissions
  (`Permission::is_project_scoped`: `comments.moderate`, `tasks.purge`, `projects.view_private`, `projects.manage`) can
  also be held for single projects, by a role (`workspace_role_projects`) or directly by a member
  (`member_project_grants`, "Project access"); `Actor::can_in` checks them.
  - Changing a project (settings, visibility, icon, delete/restore, members, statuses, labels) takes `projects.manage`.
    A plain member works inside the project; creating projects, milestones and cycles stays open. A member who creates
    a project gets `projects.manage` for it (`projects.created_by` is stored; a service account gets none).
  - Not grantable (`Permission::is_grantable`): `workspace.delete`, `workspace.transfer`, `billing.manage`,
    `roles.manage`, `api_tokens.manage` (a service account acts as the owner), `storage.manage`, `apps.manage`,
    `agents.manage`, `agent_memory.manage`, `routines.manage`. `agents.manage` (owner/admin) gates every agent setup
    route, so `workspace.update` and `integrations.manage` of a role reach no agent setting. Workspace storage files
    (list, delete) take `storage.manage`.
  - `repositories/membership.rs` is the one place that loads grants, and `may_hold_grants_sql` says who may hold any: an
    active (not suspended, not deleted) `member` who is no agent's bot user. `project_access.rs` is the only SQL form of
    `projects.view_private`. A permission is no longer proof that the person sees every project: check the project scope
    too (label rules, support mailboxes and Empty trash do).
  - Grants end when the base role changes (`workspace_roles::drop_grants`), on an ownership transfer, and with the
    membership. Deleting a role takes it from its members. A member who manages members never makes or changes admins.
  - Routes (session only; no token, MCP or agent session): `GET/POST /roles`, `PATCH/DELETE /roles/{id}`,
    `GET/PUT /project-grants`, `DELETE /project-grants/{project_id}/{user_id}`, `PUT /members/{id}/custom-role`. Every
    change is audited, refreshes the workspace record in open apps (`realtime.rs`) and re-checks open task sockets. Tokens,
    MCP connections, Donna and routines act with the person's rights of the moment.
  - Clients gate with `canIn` / `canPurgeTask` (`packages/api/src/permissions.ts`) on `permissions` and
    `project_permissions` of the workspace record.
- Workspace logo (Settings → General, owner/admin `workspace.update`; members and guests get 403):
  `PUT/DELETE /api/v1/workspaces/{id}/logo` (multipart `file`, PNG/JPEG/WebP by magic bytes, ≤512 KiB, SVG refused;
  the apps crop to a 256 px square like avatars). Stored like avatars: table `workspace_logos` → an unmetered
  attachment blob of the workspace, listed in every blob-reference list (`BLOB_REFERENCE_COUNT`, reconcile, storage
  delete guard, `replace_blob`, workspace purge, largest files kind `logo`); remove or replace deletes the row and
  reconcile deletes the file. `GET …/logo` serves it to members (guests too) only; `WorkspaceRecord.logo_url` and the
  OAuth consent workspaces carry a versioned URL; the invitation preview carries a `data:` URL (invitee is no member)
  and the invitation email gets an HTML part with the logo inline (`cid:logo`). Shown by `WorkspaceLogo` (web and
  mobile; letter tile fallback) in the switcher/sidebar, phone top bar, consent page, invitation page and mobile drawer.
- Workspace creation, members, invitations, fixed roles, ownership transfer, and sessions use persistent APIs.
- Sessions lists the current account's active devices. It shows device/browser and last active only, with controls to revoke any non-current session.
- Chat administration remains separate at `/chat/settings`.
- Workspace Settings → Advanced → Export (owner/admin, `workspace.export`; also on read-only billing workspaces):
  `POST /workspaces/{id}/exports` queues a `workspace.export` job (one queued/running export per workspace, else 409
  `export_in_progress`; adjustable job limits); `GET …/exports` lists unexpired ones (polled while active);
  `GET …/exports/{export_id}/download` streams the ZIP (owner/admin only, audited `workspace.export_downloaded`).
  The job (`server/internal/workspaceexport`) writes `workspace.json`, `tasks/<KEY>-<n>.json` (comments,
  attachments, activity, trash flag), `pages/<Teamspace|Private>/…md` (page-export converter) + `pages/comments.json`,
  `chat/<channel>.json` (public channels plus private channels/DMs the requester is in), `files/<blob>/<name>` and
  `README.txt`, streamed to a temp file, then stored at `exports/{ws}/{id}.zip` in the attachment tier (workspace
  bucket, installation bucket, or `<backups>/exports/`). Retention deletes it 7 days after it is ready. Layout:
  `docs/operations.md` → Workspace export. The iPhone has Settings → Export too.
- Settings → Import (web `ImportPage`, iPhone `settings/import.tsx`) lists the in-app importers: only Notion (Docs →
  Import) today. The wellrox-cloud Drive import is an operator CLI (`orbit drive import-wellrox-cloud`).
- Admin → General → Suggest a change (off by default; `docs/improvements.md`): installation admins and members of a
  workspace send a bug or an idea from the account menu (dialog: category, at most 4,000 characters, optional
  PNG/JPEG/WebP screenshot up to 5 MB, page path, window size, build revision, workspace). A member's request is
  `pending_approval` until an installation admin approves (`new`) or declines it on Admin → Feedback & fixes
  (`/admin/feedback`); authors follow theirs on My suggestions (`/profile/suggestions`) and get an inbox item and a
  push (kind `improvement_status`, opt-in list flag `improvements=true`) at each status/note/link change. Routes
  `/api/v1/improvements*` (senders) and `/api/v1/admin/improvements*` (admins) in `server/internal/improvements`
  (not in the OpenAPI contract; client `packages/api/src/improvements.ts`). An agent on the host reads approved
  requests with `orbit improvements list|update|screenshot` (works next to a serving Orbit: `db.Beside`). The text and
  note are untrusted and shown as plain text only. The iPhone has Suggest a change, My suggestions and Feedback &
  fixes with Approve/Decline.

## Drive

Orbit Drive (design `/root/orbit-drive-design/orbit-drive-full-design.md`, v1 in progress on `drive-core`): one drive per
workspace, every member reads and writes. Server and API only so far (M2): migration 0075 (`drive_nodes`, `drive_blobs`,
`drive_media`, `drive_shares`), `repositories/drive.rs`, `drive.rs` (S3 orchestration), routes under
`/api/v1/workspaces/{id}/drive` (tree, rename, move, trash/restore of whole trees, delete forever with `drive.purge`
(owners and admins), search, folder file lists for ZIP, download URLs, single-PUT and multipart uploads with resume).
Bytes never pass through Orbit: presigned URLs, signed only after the membership check. Operator notes:
`docs/operations.md` (Drive files).
Web (M3): `/drive`, `/drive/:folderId`, `/drive/trash` (`features/drive/`): folder tree, breadcrumbs (drop targets),
list/grid, sort, "Load more" paging, multi-select (Ctrl/Cmd, Shift), drag-and-drop move, files and folders dropped from
the computer, search with type and date filters, trash (delete forever only with `drive.purge`). Upload queue
(`uploads.ts`): 2 files at a time, 4 parts at a time, the server's one part size per file, retries, resume after a
reload by picking the same file. Folder ZIP in the browser with `client-zip` (streamed to disk where the browser can).
Shared logic in `packages/api/src/drive.ts`. The iPhone's Drive is in the dock; what it lacks is in `.ai/iphone-audit.md`.
Media (M4): thumbnails (480 px, WebP) and video posters (1280 px) are made in the browser (`features/drive/media.ts`):
from the local file after an upload, and for older files the first time they show in the grid (one at a time, once
per tab). `POST .../nodes/{id}/media` records width/height/duration and returns PUT URLs; `.../media/complete` keeps
only objects that exist and are small enough (1 MiB thumb, 4 MiB poster). Node responses carry `media` and 5-minute
`thumbnail_url`/`poster_url`. `DriveViewer`: images with previous/next, HTML5 video with poster, audio, PDFs through the
existing pdf.js `PdfPages`.
Public links (M5): `drive_share_routes.rs`, `repositories/drive_shares.rs`; member dialog `ShareDialog` (expiry, optional
password, address shown once, list, turn off) and the public page `/s/:token` (`PublicSharePage`, outside `AuthGate`,
imported eagerly) with password form, file card and folder browser limited to the shared folder.
MCP (M6): `mcp_drive.rs`, scopes `drive:read` / `drive:write` (API tokens, OAuth consent; not for service accounts).
Read: list, search, info, read (parser child, 16 MiB, `drive_kind` maps real MIME types). Write: folder, text file
(48 KiB), move, rename, trash. No purge/restore/share/import tools. Results are
`<orbit-data>` blocks (`docs/mcp.md`).
Import (M7): `orbit drive import-wellrox-cloud` (`drive_import.rs`, CLI in `cli.rs`): D1 SQL dump -> `/wellrox-cloud/`,
rows only, HEAD checks, trash with original dates, idempotent by `source_ref`, one transaction (dry run = rollback),
needs Orbit stopped. Operator notes in `docs/operations.md`.

## Connectors

Settings → Connectors (`apps/web/src/features/connectors/`, iPhone `settings/connectors.tsx`; design and research
`.ai/connectors-ux.md`; server `server/internal/agent/connectors.go`, `connectors_catalog.go`; user docs
`docs/agent.md`, "Connectors"). One place for the services agents use, on top of `agent_integrations`:

- **In this workspace**: each connector with Team / Each person / Each person or team, its state for the viewer
  (Working, Sign-in ends soon, Signed out, Not connected, Ready) and Connect or Reconnect. Members see the connectors
  their role may use; owners and admins see all.
- **Add a connector**: the catalog as a gallery (logos, search, categories, "2 servers" for a bundle), Custom connector
  (any MCP URL; owners and admins), Orbit's built-in apps as info tiles, and a link to API & MCP (the other direction).
- **Detail**: Add and connect with Who connects (Just me = `personal`, The whole team = `team`, Both = `either`), the
  person's own sign-in and the team's with Reconnect and Disconnect, what agents do without asking and what they ask
  first, and for owners and admins Who connects, the agents that may use it, Remove.
- **Agent access** (owners and admins): connectors × agents switches (`PUT /connectors/{id}/agents`).
- A sign-in runs in a popup (`/settings/connectors?workspace=&start=&scope=`), which comes back to
  `/settings/connectors?integration=&connect=`, tells other tabs (BroadcastChannel `orbit-connectors`), signs in to the
  next server of a bundle, and closes. The iPhone opens the same page in the in-app browser.
- **Connect apps**: the grid button in the chat composer (web) and Attach → Connect apps (iPhone).
- **In chat**: the agent's Connect card (logo, can / asks first, whose account, Connect, Reconnect, Ask an admin) and
  `connect_card` (ask to connect); see `docs/agent.md`.
- Expiry emails: the team's sign-in to owners and admins, a person's own to that person (14 days before, or when it
  stops working).
- **Registered OAuth apps** (`oauth_apps.go`, `agent_oauth_apps`): a service without client registration (Google)
  needs the workspace's own OAuth client: owners and admins paste its client ID and secret in the connector's detail
  (web `OAuthAppSetup`, iPhone `OAuthAppCard` on Connectors); Connect waits for it. Chosen by the discovered issuer.
  Google Analytics (GA4 Data API MCP server, `analytics.readonly` only) uses it; setup steps in `docs/agent.md`.

## Token API and MCP tools

`token_api.rs` (and `token_api/*.rs`) holds every rule; `mcp.rs` (`mcp/*.rs`) and `public_api.rs` (`public_api/*.rs`) are
thin. Docs: `docs/mcp.md`, `docs/public-api.md`. Upstream 3860dd71, c1467e24, c9a1aa2f, e0991fee, 00f614a9, without mail,
docs databases, permanent deletes, members, private/public and teamspace writes (decisions of 2026-11-22).

- Settings → API & MCP (`/settings/api`, web `ApiMcpPage`, mobile `settings/api.tsx`; upstream 98a37988, 2026-12-04):
  the MCP cards, API tokens (owners and admins; Create token opens a dialog, the secret shows once on the card) and
  Connected apps. `/settings/api-tokens` redirects there; so does `/settings/agentic` when the server says the agent is
  off (the Agents nav item then hides). Settings → Agents (`/settings/agentic/…`, since 2026-12-24) has the tabs Agents,
  Routines, Skills, Models, Safety and Memory; Account settings → Agentic is gone (map and old addresses:
  `.ai/agentic-settings.md`). A new part (webhooks, API tools) is one more card on API & MCP.

- Scopes `tasks:manage` and `docs:manage` (with the write scope, never for service accounts or external agents): the
  deletes and project setup. So credentials from before gain no delete. The REST doc move and trash stay on `docs:write`.
  `delete_task` with `permanent` needs `tasks:manage` (MCP and REST, decision of 2026-11-23) and still an owner or admin.
- Every id is checked against the workspace, the approved projects and the person's access; task writes check the whole
  parent/sub-issue tree (`check_project_grant`, one query for a bulk). A token for chosen projects changes nothing
  shared: no project trash, no workspace view. Writes are the token's in the audit log (`record_write`).
- `list_task_activity` keeps a closed list of metadata fields; linked docs need docs access (our feed adds titles).
- External agents: `agent_allowed` in `mcp.rs` is the closed list of shared tools. A new tool is off for them.
- MCP body: 64 KiB; 1.5 MiB only for a person's write credential with a `Content-Length`, 4 at a time per server.
- Tests: `tests/api_agent_tools.rs` has the full tool and route matrix (scope, annotations): a new tool or route fails
  it until someone decides.

## Apps

Owners and admins add custom web apps in Workspace settings → Apps (`docs/apps.md`, `.ai/apps-design.md`). Each has allowed roles, an icon and an open mode. Members with an allowed role get a sidebar section "Apps" and `/apps/:slug`: a full-size frame of a same-origin wrapper document with its own CSP, plus Reload and Open in a new tab. The header shows the app's host (`appHost`). Both frames have `allow="fullscreen; clipboard-write"` (for the app's origin only); the sandbox flags are in `apps/mod.rs` (`SANDBOX`). `new_tab` apps open directly from the sidebar. Others get a 404; agent sessions are refused. With redirect URIs set, the app is an OpenID Connect client on Orbit's OAuth server: secret shown once, no consent screen, tokens that work only at `/oauth/userinfo`. Mobile lists the apps in Settings and opens the browser.

## Mobile presentation

- Tasks, Docs, Chat, DMs, and Inbox use their own compact headers instead of the global topbar.
- Chat uses compact messages, avatars, attachment grids, date separators, and pinned system notices; header search is an icon that expands when used.
- Docs drop BlockNote's side-menu gutter on phones; the page list and the page are separate screens.
- The mobile app (`apps/mobile`) edits the page body with BlockNote in an Expo DOM component
  (`src/components/docs/PageEditor.dom.tsx`, a web view): `@orbit/editor`'s schema bound to the page's Y.Doc over the
  same collab socket as the web, so both co-edit one document. The socket uses `ticketWebSocket`: the native side
  fetches `POST /auth/socket-ticket` with its bearer token before every connect and reconnect (401 → close 4401).
  BlockNote's own menus are off (`BlockNoteViewRaw`); a native bar above the keyboard (`EditorToolbar.tsx`) sends
  commands (styles, block types, lists, indent, image, divider, undo/redo) through the DOM ref, and the editor reports
  its selection state, caret line and height back. The page scrolls natively (the web view is as tall as its content)
  and the screen scrolls the caret above the bar. Close codes map to `PROBLEM_RESPONSES` (`src/data/page-editor.ts`):
  4409/4423 reload the page and reconnect, 4402 read-only, 4403/4404/4401 stop. Orbit files load through the native
  side as data URLs. Mobile never PATCHes page content (`savePage` takes title, icon and cover only).
- Shared confirmation and input modals remain vertically and horizontally centered at mobile sizes.
