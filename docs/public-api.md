# Orbit public REST API

The public REST API lets scripts, CI jobs and the Orbit CLI use Orbit with a
workspace API token. The base path is `<public origin>/api/public/v1`.
The OpenAPI document in the repository (`packages/api/src/generated/openapi.json`,
or `orbit openapi --output <file>`) describes this API under the tag `public-api`.

This API is separate from the internal `/api/v1` API of the web and mobile apps.
The internal API can change in each release. Use only the public API in your
scripts.

## Authentication

1. As a workspace owner or administrator, open **Settings → API & MCP**.
2. Select the projects, the permissions and an expiry. Then create the token.
   `project_ids` is required, with at least one project, when `scopes` includes
   `tasks:read` or `tasks:write`. Alternatively, set `all_projects: true` (the
   **All projects, including future ones** box): the token then covers every
   live project of the workspace, also projects created later. Without a task
   scope, projects have no effect: the token stores none (`project_ids: []`).
3. Copy the token (`orb_…`). Orbit shows it one time only.
4. Send the token in the `Authorization` header of each request:

```bash
export ORBIT_URL='https://orbit.example.com'
read -rs -p 'Orbit API token: ' ORBIT_TOKEN; echo
export ORBIT_TOKEN

curl -sS "$ORBIT_URL/api/public/v1/me" -H "Authorization: Bearer $ORBIT_TOKEN"
```

Do not put the token in a URL, in a repository, or in a shared shell history.

Each token belongs to one workspace and to the projects that you selected, or to
all live projects of the workspace when you selected all projects.
Task and doc paths contain the workspace ID:
`/api/public/v1/workspaces/{workspace_id}/…`. Get the ID from `GET /me`. A
path with another workspace ID returns `404`. The API does not use cookies, sessions or CSRF tokens. Requests
without an `Origin` header are accepted. If a request has an `Origin` header, the
origin must be the Orbit public origin. The `X-Orbit-Contract` header is not
necessary.

A personal token acts as the person who created it. Orbit checks on each request
that this person is still a member of the workspace and that their account is
not suspended. If not, the token stops working.

A service-account token does not depend on the person who created it. It keeps
working when that person leaves the workspace, changes role or is suspended,
until an owner or administrator revokes it. When you revoke a token and the
service account has no other token that is not revoked and not expired, Orbit
disables the service account; its past work keeps its
name. A new token with the same service-account name enables it again. The
GitHub integration's service account (named `GitHub`) is never disabled this way.
A service-account token can use tasks only, not docs. Orbit refuses to create a service-account token
with a docs, chat or manage scope (`422`). It also has no inbox, saved views, comment edits, file uploads or deleting a task
forever (`403` or `404`): those belong to a person. Its writes show the service account as the author:
as the creator of the tasks that it makes, and as the author of its comments.
Its writes do not send notifications (assignments and mentions), because no
member made them.

The audit log records each task and comment write with the ID of the token
(`api_token_id`). A personal token shows its creator as the actor. A
service-account token shows the service account as the actor.

## Scopes

API tokens and MCP OAuth connections use the same scopes. In
**Settings → API & MCP**, set the access for each resource to **No access**,
**Read**, **Write** or **Manage** (tasks and docs). API tokens also have a
webhook scope (`webhooks:manage`), which MCP does not use.

| Scope | Access in **Settings → API & MCP** | Public API endpoints |
| --- | --- | --- |
| `tasks:read` | Tasks: **Read** | `GET` projects, statuses, labels, milestones, cycles, members, tasks, comments, relations, time entries, activity, GitHub links, attachments, the task and project trash, notifications, saved views, custom task fields and their values |
| `tasks:write` | Tasks: **Write** | Create, update, trash and restore tasks (also in bulk), comments, log, edit and delete time, labels, milestones, cycles, relations, saved views, uploads, add and change custom task fields, set a project's fields and a task's values, mark notifications read, `POST /integrations/discord/events` |
| `tasks:manage` | Tasks: **Manage** | Project name, color and statuses; deleting a task forever (`permanent=true`); deletes of statuses, labels, milestones, cycles, comments, time entries, attachments, views and custom task fields; trash and restore a project |
| `docs:read` | Docs: **Read** | `GET` docs, databases (also `POST /docs/{page_id}/database/query`), search, recent, favorites, versions, comments, files, teamspaces and the doc trash |
| `docs:write` | Docs: **Write** | Create, update, move, trash, restore and copy docs, databases, their rows, properties and views, restore a version, comments and threads, favorites, uploads |
| `docs:manage` | Docs: **Manage** | Doc locks; deletes of doc comments and threads, and of database properties, views and linked views. Over MCP, also moving and trashing docs |
| `webhooks:manage` | **Manage webhooks** | The workspace's outgoing webhooks: `GET`, `POST`, `PATCH` and `DELETE` under `/webhooks`, rotate a secret, list and retry deliveries. Personal tokens of owners and admins (`integrations.manage`) only, and not with a token limited to some projects |
| `chat:read` | Chat: **Read** | `GET` conversations, messages, threads and search. A bot that reads and writes one channel uses a [chat webhook with events](chat-webhooks.md#events). |

`tasks:manage` needs `tasks:write`, and `docs:manage` needs `docs:write` (`422` otherwise). A token from before these
scopes does not have them.
`tasks:write` includes `tasks:read`, and `docs:write` includes `docs:read`.
`mail:read` and `mail:write` (Mail: **Read** / **Write**) are for [MCP](mcp.md#permissions-and-tools) only: the public
API has no mail endpoints.
`GET /me` works with each valid token.
`GET /search` works with any of `tasks:read`, `docs:read` and `chat:read`, and searches what they
cover (see [Search](#search)).

## Conventions

- Field names are the same as in the internal Orbit records, so clients can
  share models.
- IDs are UUID strings. Times are RFC 3339 strings in UTC with milliseconds, for
  example `2026-11-04T09:30:00.000Z`.
- A `{task}` path segment is a task UUID or a task identifier such as `ENG-12`
  (the letter case is not important).
- A `{task}` value that is neither a UUID nor an identifier gives `400`
  (`invalid_request`) on every method. An identifier of no visible task gives
  `404`.
- A task's or doc's `version` is an opaque number below 2^53. It changes with
  every change, including live edits in the editor. Send it back unchanged as
  `expected_version`, and compare it only for equality; it does not count up.
- Lists return `{"items": [...], "next_cursor": string | null}`. To get the next
  page, send `next_cursor` as `cursor` with the same
  other parameters. `next_cursor` is `null` on the last page and on lists that
  have no pages.
- `limit` is 1 to 100. The default is 50.
- A task contains no embedded parent, duplicate or ancestor records.
  `parent_task_id` is `null` when the parent is not in an approved project.

- The creates (`POST` of tasks, comments, relations, labels, statuses,
  milestones, cycles, views, doc comments and doc copies) take an optional
  `Idempotency-Key` header (1 to 255 visible ASCII characters, for example a
  UUID), so a client can retry after a timeout without a second record.
  Orbit keeps the first successful response (`200` or `201`) for 24 hours for
  each token and key. A repeat with the same path and JSON body (the order of
  fields does not matter) gets that response again, with the header
  `Idempotent-Replayed: true`. The same key with another path or body gets `422`
  (`idempotency_key_reused`). If the first request still runs, the repeat gets
  `409` (`idempotency_request_running`) with `Retry-After: 1`; retry it. Orbit
  keeps no response of an error, so a retry after an error runs again. Use a
  new key for each new record.

## Endpoints

### Token and workspace

`GET /me`. Scope: none.

```bash
curl -sS "$ORBIT_URL/api/public/v1/me" -H "Authorization: Bearer $ORBIT_TOKEN"
```

```json
{
  "token": {"id": "…", "name": "ci", "scopes": ["tasks:read", "tasks:write"],
            "project_ids": ["…"], "expires_at": "2026-12-01T00:00:00.000Z"},
  "workspace": {"id": "…", "name": "Acme"},
  "workspaces": [{"id": "…", "name": "Acme", "scopes": ["tasks:read", "tasks:write"],
                  "project_ids": ["…"]}],
  "user": {"id": "…", "email": "dev@example.com", "display_name": "Dev"},
  "service_account": null
}
```

For a service-account token, `user` is `null` and `service_account` is
`{"id", "name"}`.

`workspaces` lists each workspace that the token can use, with the scopes and
projects there. Today a token has exactly one workspace, so the list has one
item, the same as `workspace`. Read `workspaces` in new clients: a later version
can give a token more than one workspace.

In the examples below, set the workspace first:

```bash
export ORBIT_WS="$ORBIT_URL/api/public/v1/workspaces/$WORKSPACE_ID"
```

### Projects, statuses, labels, milestones, cycles and members

`GET /workspaces/{workspace_id}/projects`. Scope: `tasks:read`. The approved live projects. Item:
`{id, name, key, color, version, created_at, updated_at}`.

```bash
curl -sS "$ORBIT_WS/projects" -H "Authorization: Bearer $ORBIT_TOKEN"
```

`POST /workspaces/{workspace_id}/projects`. Scope: `tasks:write`, and the token must cover
**all projects**; a token for chosen projects gets 403 `all_projects_required`, because it could
not use the new project. Body: `{name, key, color?}`. `key` is the prefix of task identifiers:
1 to 20 letters, digits or underscores, unique in the workspace, stored in upper case. `color` is
`#rrggbb` (default `#6366f1`). The project gets the default workflow statuses. Answers 201 with
the project, or 400 when the key is already used.

```bash
curl -sS -X POST "$ORBIT_WS/projects" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' --data '{"name":"Video series","key":"VID"}'
```

`GET /workspaces/{workspace_id}/projects/{project_id}/statuses?cursor&limit`. Scope: `tasks:read`. Item:
`{id, project_id, name, description, color, category, position, version}`.
`category` is `unstarted`, `started`, `completed`, `cancelled` or `duplicate`.

```bash
curl -sS "$ORBIT_WS/projects/$PROJECT_ID/statuses" \
  -H "Authorization: Bearer $ORBIT_TOKEN"
```

`GET /workspaces/{workspace_id}/projects/{project_id}/labels?cursor&limit`.
Scope: `tasks:read`. Item: `{id, project_id, name, color, version}`. Use the
IDs in `label_ids`.

```bash
curl -sS "$ORBIT_WS/projects/$PROJECT_ID/labels" \
  -H "Authorization: Bearer $ORBIT_TOKEN"
```

`GET /workspaces/{workspace_id}/projects/{project_id}/milestones`. Scope: `tasks:read`. Every
milestone of the project in its order, on one page (`next_cursor` is `null`). Item:
`{id, project_id, name, description, target_at, position, version, task_count, completed_count,
estimate_total, estimate_completed}`. Use the IDs in `milestone_id`.

`GET /workspaces/{workspace_id}/projects/{project_id}/cycles`. Scope: `tasks:read`. Every cycle of
the project by start date, on one page. Item: `{id, project_id, number, name, starts_at, ends_at,
relative, version, task_count, completed_count, estimate_total, estimate_completed,
carried_over_count}`. `carried_over_count` counts the live tasks that "Move unfinished tasks to
next cycle" took out of the cycle and that are not back in it; they are not in `task_count`. A cycle
covers `starts_at` up to `ends_at`, exclusive. `relative` is `current` (the cycle that runs now),
`next` (the first that starts after now), `previous` (the last that ended before now) or `null`.
Use the IDs in `cycle_id`.

The counts cover the live tasks, without cancelled and duplicate tasks. `completed_count` and
`estimate_completed` cover the tasks in a `completed` status.

```bash
curl -sS "$ORBIT_WS/projects/$PROJECT_ID/cycles" \
  -H "Authorization: Bearer $ORBIT_TOKEN"
```

`GET /workspaces/{workspace_id}/members?cursor&limit`. Scope: `tasks:read`. The
workspace members, to find assignee IDs. Item: `{user_id, display_name}`. The
API does not show email addresses or roles.

```bash
curl -sS "$ORBIT_WS/members" -H "Authorization: Bearer $ORBIT_TOKEN"
```

### Tasks

A task:

```json
{
  "id": "…", "project_id": "…", "number": 12, "status_id": "…",
  "title": "Fix login", "description": "Markdown text", "priority": "high",
  "assignee_ids": ["…"], "label_ids": ["…"],
  "due_start_at": null, "due_at": null,
  "milestone_id": null, "cycle_id": null, "estimate": 3,
  "created_at": "…", "updated_at": "…", "version": 4503599627370495,
  "parent_task_id": null,
  "identifier": "ENG-12",
  "url": "https://orbit.example.com/tasks/…?workspace=…"
}
```

`identifier` is the project key and the task number. Use it in `{task}` paths.
`url` is the task's page in the Orbit web app.

`priority` is `none`, `low`, `medium`, `high` or `urgent`. `estimate` is a number of points from
0 to 1000, or `null`.

`GET /workspaces/{workspace_id}/tasks`. Scope: `tasks:read`. Tasks in the approved projects, newest first,
including completed tasks and sub-issues. Optional parameters: `project_id`,
`status_id`, `assignee_id` (a user ID, or `none` for tasks without an
assignee), `label_id`, `priority`, `milestone_id` (a milestone ID, or `none`), `cycle_id` (a
cycle ID; `current`, `next` or `previous` for that cycle of each task's project; or `none`),
`due_before` and `due_after` (a date such as
`2026-11-12`, which means 00:00 UTC, or a UTC time such as `2026-11-12T15:00:00Z`; both bounds are
exclusive, and tasks without a due date never match), `has_due_date` (`true` or `false`),
`parent_task_id` (only the direct sub-issues
of this task, as a UUID or an identifier such as `ENG-12`; the task must be in an approved project), `q` (text in the title or description, or an
identifier), `sort` (`created_at`, `updated_at`, `priority`, `due_date`,
`title` or `estimate`; default `created_at`; tasks without an estimate come last), `order` (`desc` or `asc`; default `desc`; with
`sort=priority`, `desc` gives `urgent` first and `none` last),
`view_id` (only the tasks of a saved view from `GET /views`, with its filter, its "show completed" option
and, without `sort` and `order`, its order; personal tokens only; a view that the token cannot use answers
`404` as a missing one does), `cursor` and `limit`. Keep the same parameters when you send `cursor`.

```bash
curl -sS -G "$ORBIT_WS/tasks" -H "Authorization: Bearer $ORBIT_TOKEN" \
  --data-urlencode "project_id=$PROJECT_ID" --data-urlencode 'q=login' -d limit=20
```

Overdue tasks, oldest first:

```bash
curl -sS -G "$ORBIT_WS/tasks" -H "Authorization: Bearer $ORBIT_TOKEN" \
  --data-urlencode "due_before=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -d sort=due_date -d order=asc
```

`GET /workspaces/{workspace_id}/tasks/{task}`. Scope: `tasks:read`.

```bash
curl -sS "$ORBIT_WS/tasks/ENG-12" -H "Authorization: Bearer $ORBIT_TOKEN"
```

`POST /workspaces/{workspace_id}/tasks`. Scope: `tasks:write`. Response: `201` with the task. Body:
`project_id` and `status_id` (required), `title` (required, 1 to 500
characters), and the optional `description` (Markdown, up to 50,000 bytes),
`priority` (default `none`), `assignee_ids`, `label_ids`, `parent_task_id`,
`milestone_id`, `cycle_id`, `estimate`, `due_start_at` and `due_at` (RFC 3339 times; `due_start_at` needs `due_at` and
must not be after it).
The assignees must be members of the workspace. The labels, the status, the
milestone and the cycle must be in the task's project. The parent and all the tasks related to it must be in
approved projects. `parent_task_id` takes a task UUID or an identifier such as `ENG-12`.

```bash
curl -sS "$ORBIT_WS/tasks" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"project_id\":\"$PROJECT_ID\",\"status_id\":\"$STATUS_ID\",\"title\":\"Fix login\",\"priority\":\"high\"}"
```

`PATCH /workspaces/{workspace_id}/tasks/{task}`. Scope: `tasks:write`. Response: `200` with the task. Body:
`expected_version` (required, the `version` that you read), and the optional
`project_id`, `title`, `description`, `status_id`, `priority`, `assignee_ids`, `label_ids`,
`due_start_at`, `due_at`, `milestone_id`, `cycle_id`, `estimate` and `parent_task_id`. A list
replaces the old list. `project_id` moves the task to another approved project, as the web app
does: a `status_id` that you send must be a status of that project; without one, the task takes
the status with the same name and category, else one of the same category. Labels and the
milestone move to the ones with the same name, and the cycle is cleared. A move into a project
that the token is not approved for answers `404`. A missing field keeps its value, `null` clears
a due date, the milestone, the cycle or the estimate, and `parent_task_id: null` detaches the
task from its
parent (a new parent is a task UUID or an identifier such as `ENG-12`). A new parent and all the tasks related to it must be in approved projects. If the task changed after you read it, the
response is `409`. This includes edits that people make to the description in
the editor. Read the task again, then try again. All the tasks in the
task's parent and sub-issue tree must be in approved projects.

```bash
curl -sS -X PATCH "$ORBIT_WS/tasks/ENG-12" \
  -H "Authorization: Bearer $ORBIT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"expected_version":4503599627370495,"status_id":"…","assignee_ids":[]}'
```

`DELETE /workspaces/{workspace_id}/tasks/{task}?expected_version={version}`. Scope: `tasks:write`. Moves the task and
its sub-issues to the trash. Response: `204` with no body. The tasks stay in the Orbit
trash for 30 days, where members can restore them in Orbit. Then Orbit deletes them
forever. After the delete, `GET` answers `404` for these tasks.

```bash
curl -sS -X DELETE "$ORBIT_WS/tasks/ENG-12?expected_version=4503599627370495" \
  -H "Authorization: Bearer $ORBIT_TOKEN"
```

Add `permanent=true` to delete the task forever. You cannot undo this. It removes
the task and its sub-issues with their comments, attachments (and the stored
files), relations and description, as the end of the 30 days in the trash does.
Stored files are deleted at the next daily maintenance run. Response: `204`.

- A task that is not in the trash needs its current `expected_version` (`409`
  otherwise). Its sub-issues that are not in the trash go with it.
- It also works for a task that is already in the trash, for example one that
  you moved there earlier. The sub-issues that went to the trash with it go
  too. A task in the trash cannot change, and `GET` cannot read it, so Orbit
  does not check `expected_version` (send the last version that you read, or any
  number).
- It needs the `tasks:manage` scope (the Manage level). A token with only
  `tasks:write` gets `403` (`insufficient_scope`); service account tokens never
  have Manage, so they cannot delete a task forever.
- Like deleting teamspace docs forever, it also needs a token of a workspace
  owner or admin, or of a member whose custom role may permanently delete tasks
  in the project. Other tokens get `403` (`workspace_action_forbidden`), and the
  task does not change.

```bash
curl -sS -X DELETE "$ORBIT_WS/tasks/ENG-12?expected_version=4503599627370495&permanent=true" \
  -H "Authorization: Bearer $ORBIT_TOKEN"
```

### Custom task fields

The workspace has one gallery of custom task fields (web app: **Settings → Task fields**). Each
project shows some of them, in its order, and a task can have a value of each field that its project
shows. Kinds: `text`, `number`, `date`, `select`, `multi_select`, `checkbox`, `url` and
`time_tracking` (at most one; it has no values: the task's logged minutes show as its value, and a
project takes new time entries only while it shows that field). A field never changes its kind.

A token limited to some projects lists the whole gallery, as every member but a guest sees it in
Settings. Its `project_count` counts only the token's approved projects. The fields of a project and
the values of a task follow the grant: another project and its tasks answer 404.

`GET /workspaces/{workspace_id}/task-fields`. Scope: `tasks:read`. Every field, by name, on one
page (`next_cursor` is `null`). Item: `{id, workspace_id, name, kind, options, created_by,
project_count, can_manage, version, created_at, updated_at}`. `options` lists the `{id, name,
color}` choices of a `select` or `multi_select` field; it is empty for other kinds. `can_manage`
tells if the token's creator may change or delete the field (its creator, or an owner or admin).

`POST /workspaces/{workspace_id}/task-fields`. Scope: `tasks:write`. Body: `{name, kind,
options?}`: a name of 1 to 100 characters, unique in the workspace without case (409 otherwise),
and for `select` and `multi_select` up to 100 options of `{name, color}` (`#rrggbb`). Answers 201
with the field. No project shows it yet. A workspace has at most 200 fields (409). Not for guests.

`PATCH /workspaces/{workspace_id}/task-fields/{field_id}`. Scope: `tasks:write`. Body:
`{expected_version, name?, options?}`. `options` replaces every option: send an option's `id` to
keep it and the values that use it; an option without an `id` is new. Values of a removed option
stop showing it. Answers 200, or 409 after a change.

`DELETE /workspaces/{workspace_id}/task-fields/{field_id}?expected_version=…`. Scope:
`tasks:manage`. Answers 204. It removes the field from every project and deletes every task's value
of it.

A change or a delete reaches every project that shows the field, so both need a token for all
projects (403 `workspace_action_forbidden` otherwise). The token's creator must also be the field's
creator, or an owner or admin (403).

`GET /workspaces/{workspace_id}/projects/{project_id}/fields`. Scope: `tasks:read`. The fields that
the project shows, in its order, on one page, as the gallery shows them.

`PUT /workspaces/{workspace_id}/projects/{project_id}/fields`. Scope: `tasks:write`. Body:
`{field_ids}`: every gallery field that the project shows, in order (at most 200, each once; 400
otherwise). A field that you leave out leaves the project, and its tasks keep their values. Answers
200 with the project's fields. The token's creator must be allowed to manage the project (403).

`GET /workspaces/{workspace_id}/tasks/{task}/fields`. Scope: `tasks:read`. `{task}` is the task's
UUID or identifier (`ENG-12`). The task's values, on one page: `{field_id, value}` for each field
with a value, also of a field that the project no longer shows.

`PUT /workspaces/{workspace_id}/tasks/{task}/fields/{field_id}`. Scope: `tasks:write`. Body:
`{value}`. The field must be one that the task's project shows (400 otherwise). Answers 200 with all
the task's values. The value by kind:

| Kind | Value |
| --- | --- |
| `text` | A string, up to 2,000 characters after trimming |
| `number` | A JSON number, up to 1e15 either way |
| `date` | `YYYY-MM-DD` |
| `select` | The `id` of one of the field's options |
| `multi_select` | A list of option ids |
| `checkbox` | `true` |
| `url` | An `http` or `https` URL, up to 2,048 bytes |

`null` clears the value, and so do `""`, `false` and `[]`. A value that does not fit the kind
answers 400. Each change shows in the task's activity ("changed Points"). For a service-account
token, the audit log names the service account.

```bash
curl -sS -X PUT "$ORBIT_WS/tasks/ENG-12/fields/$FIELD_ID" \
  -H "Authorization: Bearer $ORBIT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"value":"2026-12-01"}'
```

### Time entries

`GET /workspaces/{workspace_id}/tasks/{task}/time-entries`. Scope: `tasks:read`. The time logged on
the task, by day worked: `{items, total_minutes, sub_issues_minutes}`. Item: `{id, task_id,
project_id, user_id, minutes, worked_on, note, billable, created_by, version, created_at,
updated_at, can_edit}`. `worked_on` is a calendar day (`YYYY-MM-DD`) in the person's timezone, not
a time. `note` is Markdown. `total_minutes` is the task's own time; `sub_issues_minutes` is the
time of its live sub-issues, at every depth, in approved projects.

`POST /workspaces/{workspace_id}/tasks/{task}/time-entries`. Scope: `tasks:write`. Body:
`{minutes, worked_on?, note?, billable?, user_id?}`. `minutes` is 1 to 1440. `worked_on` is today
in the member's profile timezone (UTC when it has none) by default. `user_id` is the token's user by
default; logging time for another member needs the `time.manage` permission (owners and admins), and
a service-account token must name the member. Answers 201 with the entry.

`PATCH /workspaces/{workspace_id}/time-entries/{entry_id}` with any of `{minutes, worked_on, note,
billable, user_id, expected_version}` (scope: `tasks:write`), and
`DELETE /workspaces/{workspace_id}/time-entries/{entry_id}` (scope: `tasks:manage`, as other deletes). Your own
entries, or any entry with `time.manage` (404 otherwise).

```bash
curl -sS -X POST "$ORBIT_WS/tasks/ENG-12/time-entries" \
  -H "Authorization: Bearer $ORBIT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"minutes":90,"worked_on":"2026-11-10","note":"Fixed SMTP retry on timeouts."}'
```

### Comments

`GET /workspaces/{workspace_id}/tasks/{task}/comments?cursor&limit`. Scope:
`tasks:read`. Oldest first. Item:
`{id, task_id, author_id, author_service_account, body, parent_id, version,
created_at, updated_at}`. `author_service_account` is `{id, name}` for a comment
that a service account wrote, and `null` otherwise. Show it as the author when
it is set.
`body` is Markdown.

```bash
curl -sS "$ORBIT_WS/tasks/ENG-12/comments" -H "Authorization: Bearer $ORBIT_TOKEN"
```

`POST /workspaces/{workspace_id}/tasks/{task}/comments`. Scope: `tasks:write`.
Body: `{"body": "Markdown", "parent_id"?: "…", "mentioned_user_ids"?: ["…"]}` (1 to 100,000
bytes in UTF-8, not only spaces). `parent_id` is a comment of the same task: the new comment is
its reply. `mentioned_user_ids` notifies these members (user IDs from `GET /members`, no
duplicates), as an `@` mention in the web app does. A member who cannot see the task is skipped;
an ID of someone who is not an active member answers `422`. Write `@Display Name` in `body` to
show the mention: it becomes a mention when exactly one member has that name. Service-account tokens
notify nobody, so they get `400 invalid_request` for `mentioned_user_ids`.
Response: `201` with the comment. The author is the token's creator, or for a service-account
token the service account.

```bash
curl -sS "$ORBIT_WS/tasks/ENG-12/comments" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' -d '{"body":"Deployed in build 512."}'
```

### Outgoing webhooks

A personal token with `webhooks:manage` manages the workspace's outgoing webhooks, as
**Settings → Webhooks** does: `GET /webhooks`, `POST /webhooks`, `GET`, `PATCH` and
`DELETE /webhooks/{webhook_id}`, `POST /webhooks/{webhook_id}/rotate-secret`,
`GET /webhooks/{webhook_id}/deliveries` and
`POST /webhooks/{webhook_id}/deliveries/{delivery_id}/retry`. The token's creator must still be a
workspace owner or admin (`integrations.manage`) at each request (`403
webhook_manager_required`), and a webhook covers only projects that the creator sees. Service
accounts and tokens limited to some projects get `403 insufficient_scope`. Bodies, answers and
the signed deliveries are described in [Outgoing webhooks](webhooks.md).

### Docs

Docs show only the documents that the token's creator can see, including their
private docs. The `docs:read` and `docs:write` scopes are off by default. Doc
writes act as the token's creator: their name shows as the last editor, and
mentions in the Markdown notify the mentioned members.

`GET /workspaces/{workspace_id}/docs`. Scope: `docs:read`. Item: `{id, parent_id, teamspace_id, private,
title, icon, position, version, updated_at}`. `next_cursor` is always `null`. With the query
`project_id` (an approved project), the list leaves out the docs of teamspaces that hold other
projects' docs: you get the global docs, the docs of that project's teamspace and private docs.

```bash
curl -sS "$ORBIT_WS/docs" -H "Authorization: Bearer $ORBIT_TOKEN"
```

`GET /workspaces/{workspace_id}/docs/{page_id}`. Scope: `docs:read`. The document record, as the MCP
`get_doc` tool returns it. `content` is the editor's BlockNote JSON, and
`markdown` is the same content as GitHub-flavored Markdown, the format that doc
writes take. `POST` and `PATCH` return the same record. Links to other docs show
as `[Title](/docs/{page_id})`. A doc that the token's creator cannot see shows as
`[Untitled](/docs/{page_id})`.

```bash
curl -sS "$ORBIT_WS/docs/$PAGE_ID" -H "Authorization: Bearer $ORBIT_TOKEN"
```

`POST /workspaces/{workspace_id}/docs`. Scope: `docs:write`. Body: `title`
(optional, up to 500 characters), `markdown` (optional, up to 200,000 bytes),
`icon` (optional, up to 64 characters) and the place of the doc: `parent_id`
(the doc goes under this doc, in its space), or for a root doc `teamspace_id` or
`"private": true`. Without a place, the doc goes to the root of the default
teamspace. The doc and its content are created in one step. Response: `201`
with the document record. A doc can have at most 4,000 blocks (paragraphs,
headings, list items and other blocks, nested ones included). Markdown with
more blocks gets `413` (`doc_too_large`), and no doc is created.

```bash
curl -sS "$ORBIT_WS/docs" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"title":"Release notes","markdown":"## Build 512\n\n- Faster sync"}'
```

`PATCH /workspaces/{workspace_id}/docs/{page_id}`. Scope: `docs:write`. Body:
`expected_version` (required) and optional `title`, `icon` (`null` clears it)
and `markdown`. `markdown` is the doc's whole new content. Send the `markdown`
you read, with your edits. Orbit compares it with the current content and
changes only what you changed, also for people who have the doc open. Blocks you
leave as read stay exactly as they are, with their colors, comments and other
settings. An edited block keeps its settings and its kind: a toggle stays a
toggle, a callout stays a callout. Text you did not touch keeps its colors and
comments. Markdown cannot create colors, alignment, toggles, callouts, comments,
file or sub-page blocks, image sizes or table cell styling: new blocks get only
what Markdown can show. A write that changes nothing (the same title, icon and
content) changes no data: the response has the same `version`, so other clients
that hold it can still write. Orbit checks `expected_version` first, so a stale
version gets `409` also for such a write. If the doc changed after you read it (title, icon or content,
including live edits in the editor), the response is `409`. Read the doc again,
then try again. The `version` in the doc list is the same value. Response: `200`
with the document record. A locked doc answers `423` (`page_locked`).
`markdown` that gives the doc more than 4,000 blocks, or any `markdown` for a
doc that already has more than 4,000 blocks (for example, from the editor), gets
`413` (`doc_too_large`), and nothing changes. Such a doc keeps its title and
icon writes; edit its content in Orbit, or split it into several docs.

```bash
curl -sS -X PATCH "$ORBIT_WS/docs/$PAGE_ID" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' -d '{"expected_version":4503599627370495,"markdown":"Updated."}'
```

`POST /workspaces/{workspace_id}/docs/{page_id}/move`. Scope: `docs:write`. Body:
`expected_version` (required), `parent_id` (required: a doc ID, or `null` for a
space root) and optional `position`, `teamspace_id` and `private`. The doc and
its sub-docs go under the new parent and take the parent's space. With
`parent_id: null`, `teamspace_id` moves the doc to that teamspace and
`private: true` moves it to the token creator's private space; with neither,
the doc keeps its space. `position` is the index among the new siblings, from 0;
without it, or past the last sibling, the doc goes last. `dry_run: true` does every
check, changes nothing and answers with the doc as it would be, with its current
`version`. Response: `200` with
the doc record, as `GET` shows it after the move. `expected_version` works as
in `PATCH`: a stale value gets `409`. A move under the doc itself or under one
of its sub-docs gets `422`; moving teamspace docs that others created into a
private space needs a workspace owner or admin (`403`,
`workspace_action_forbidden`).

### Databases

A database is a doc with `"kind": "database"` in the doc list. Its rows are docs
too: `GET /docs/{row_id}` returns a row's body, its `database_id` and its
`values`. The database endpoints use the docs scopes and show only the
databases that the token's creator can see. Writes act as the token's creator.

Values use the same keys and names that people see:

- **Keys** are property names or property IDs. A name matches in any letter case
  when no property has the exact name. A name that two properties share gets
  `422`: use the ID.
- **Select and status** take an option name or ID. **Multi-select** takes a list
  of them. A value never adds an option: an unknown option gets `422`.
- **Person** takes a list of user IDs or member emails, or `"me"`.
- **Date** takes `YYYY-MM-DD`, a UTC time (`2026-11-09T14:00:00Z`), the
  interval `start/end`, or `{"start": …, "end": …}`. A time can also have a UTC
  offset (`2026-11-10T14:00:00+01:00`): Orbit stores it as the UTC time
  (`2026-11-10T13:00:00Z`). A date without a time stays a date. Date filters
  take the same forms.
- **Relation** takes a list of page IDs of rows of the related database. Titles
  are not accepted.
- **Text, URL and number** take their value; a percent number stores `0.5`
  for 50%. **Checkbox** takes `true` or `false`. `null` clears a value.
- **Results** show option names, people as `{id, name}`, dates as
  `{start, end}`, related pages as `{id, title}` and unique IDs as
  `"PREFIX-12"` (`"12"` without a prefix), and every property except the title
  and the created and edited ones (the row has these as its own fields). Two
  properties with the same name show under their IDs. Rollups and formulas show
  as computed when the database is read; a formula's people and pages show as
  `{id, name}` and `{id, title}` too. A relation shows only the pages that the
  token's creator can read; the row's `hidden_links` counts the others per
  relation key (absent when there are none).
- **Unique ID filters** take `"PREFIX-12"` (the prefix in any letter case),
  `"12"` or `12`.

`GET /workspaces/{workspace_id}/docs/{page_id}/database`. Scope: `docs:read`.
The database's `title`, `url`, `locked`, `row_count`, `properties` (`id`, `name`,
`type`, `options` with names, and the rest of the `config`), `views` (`id`,
`name`, `type`) and `templates` (`id`, `name`).

`POST /workspaces/{workspace_id}/docs/{page_id}/database/query`. Scope:
`docs:read`. Body (all optional):

- `filter`: an AND/OR group, as a view's filter: up to 3 levels, 10 children
  per group and 20 rules. A rule is `{property_id, operator, value}`, with a
  property name or ID. A rule without a value matches every row.
- `sorts`: up to 10 `{property_id, direction}`, `direction` `asc` (default) or
  `desc`. Empty values sort last.
- `view_id`: starts from this view's filter and sorts. `filter` must then match
  too, and `sorts` replace the view's.
- `limit` (1 to 100, default 50), `cursor` (the `next_cursor` of the previous
  page), and `tz` (an IANA zone such as `Europe/Budapest` for relative dates
  and computed values; default `UTC`).

Response: `{items, next_cursor, total}`. Each item is a row: `id`, `title`,
`icon`, `url`, `created_at`, `created_by`, `updated_at`, `updated_by` and
`values`. Orbit filters and sorts on the server with the same rules as the web
app. A cursor works only with the same filter, sorts, view and zone; another
query with it gets `400` (`invalid_cursor`). A `422` names the invalid field in
`errors`, with a message that says what the field needs, such as `limit`:
"Send a limit from 1 to 100."

```bash
curl -sS "$ORBIT_WS/docs/$DATABASE_ID/database/query" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"filter":{"op":"and","children":[{"property_id":"Status","operator":"is","value":["In progress"]},{"property_id":"Due","operator":"on_or_before","value":"today"}]},"sorts":[{"property_id":"Due","direction":"asc"}],"tz":"Europe/Budapest"}'
```

`POST /workspaces/{workspace_id}/docs/{page_id}/rows`. Scope: `docs:write`.
Body (all optional): `title` (up to 500 characters), `values` (up to 50),
`markdown` (the row's body) and `template_id` (a template of the database, which
fills the title, values and body; `title` and `values` in the body win, and
`markdown` replaces the template's body). The row goes last. Response: `201`
with the row. A database holds at most 5,000 rows (`409`
`database_row_limit`).

`PATCH /workspaces/{workspace_id}/docs/{page_id}/rows/{row_id}`. Scope:
`docs:write`. Body: `values` (up to 50), `title`, or both. The last write wins,
as in the web app: there is no `expected_version`. A locked database still takes
value writes; the lock covers its properties and views. Response: `200` with the
row.

`POST /workspaces/{workspace_id}/docs/{page_id}/rows/trash`. Scope:
`docs:write`. Body: `row_ids` (1 to 100). Each row goes to the trash for 30
days with its sub-pages. IDs that are not live rows of the database are
skipped. Response: `{"trashed": n}`.

```bash
curl -sS -X PATCH "$ORBIT_WS/docs/$DATABASE_ID/rows/$ROW_ID" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"values":{"Status":"Done","Owner":["ada@example.com"],"Due":"2026-11-20"}}'
```

#### Database schema

The schema endpoints add, change and delete a database's properties (its
columns). They need `docs:write` (a delete `docs:manage`) and act as the token's creator, who must be
able to edit the database. A locked database refuses them (`423`
`page_locked`). `{property}` is a property name or ID, with the same matching
as value keys.

`POST /workspaces/{workspace_id}/docs/{page_id}/database/properties`. Body:
`name` (1 to 200 characters), `type` (any type but `title`: `text`, `number`,
`select`, `multi_select`, `status`, `date`, `person`, `checkbox`, `url`,
`email`, `phone`, `files`, `unique_id`, `relation`, `rollup`, `created_time`,
`created_by`, `last_edited_time`, `last_edited_by`, `button` or `formula`), and
optional `config` and `position` (index among the properties; omitted appends
it). Select, multi-select and status options in `config` can be names or
`{name, color, group}` objects. Colors: `default`, `gray`, `brown`, `orange`,
`yellow`, `green`, `blue`, `purple`, `pink`, `red`. `group` (`todo`,
`in_progress` or `done`) is only for a status. Without `config`, a type gets its
default (a status gets Not started, In progress and Done). Every view shows the
new property. Response: `201` with the property (`id`, `name`, `type`, `config`,
`position`). A database holds at most 100 properties (`409`
`database_property_limit`).

`PATCH /workspaces/{workspace_id}/docs/{page_id}/database/properties/{property}`.
Body: one or more of `name`, `type`, `config`, `add_options` and `position`,
and optional `dry_run`.

- `type` converts the values (it clears the values that cannot convert) and
  gives the type's default config. To set the config too, send it in a later
  request.
- `config` replaces the whole config. Options left out are removed from every
  row. An option sent by name only keeps the ID, color and group of the option
  with that name, so its values stay.
- `add_options` adds options after the current ones and skips names the
  property already has (in any letter case). Send it without `config`.
- `dry_run: true` returns the result without saving it.

Response: `200` with `{property, converted, cleared}`: the counts of values
that a type change converted, and of values that a type change or a removed
option cleared. The title property cannot change its type (`409`
`database_title_property`).

`DELETE /workspaces/{workspace_id}/docs/{page_id}/database/properties/{property}`. Scope:
`docs:manage`. Deletes the property and its values in every row. You cannot undo this. The
title property cannot be deleted (`409` `database_title_property`). Response:
`204`.

```bash
curl -sS -X PATCH "$ORBIT_WS/docs/$DATABASE_ID/database/properties/Status" \
  -H "Authorization: Bearer $ORBIT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"add_options":["Blocked",{"name":"Shipped","color":"green"}]}'
```

#### Create a database

`POST /workspaces/{workspace_id}/databases`. Scope: `docs:write`. Body:

- `title` (up to 500 characters), `icon`, and where it goes, as for `POST /docs`: `parent_id`, or
  `teamspace_id`, or `private: true`. A database cannot go directly under another database
  (`409` `database_in_database`).
- `properties` (optional): the properties after the title property "Name", each
  `{name, type, config}` as in `POST …/database/properties`. Types: `text`, `number`, `select`,
  `multi_select`, `status`, `date`, `person`, `checkbox`, `url`, `email`, `phone`, `files`,
  `created_time`, `created_by`, `last_edited_time`, `last_edited_by`. Add relations, rollups,
  formulas, buttons and unique IDs afterwards. Omitted: a "Tags" multi-select.
- `views` (optional, 1 to 50): each as in [Views](#views). Their filters, sorts, columns and group
  name the properties above and their options. Omitted: one "Table" view.

Response: `201` with the database, as `GET …/database` shows it. The whole database is written
in one step: if a property or view is invalid, nothing is created (`422`).

#### Views

A database has views (table, board, list, calendar, gallery, timeline, form) with a filter, sorts
and visible columns. These endpoints read and change them with property and option **names**, as
`query_database` does. They need `docs:write` (read: `docs:read`) and an editable, unlocked
database (`423` `page_locked`). Add `?link_id=` to work on the views of a [linked view
block](#linked-views) instead of the database's own views.

- `GET /workspaces/{workspace_id}/docs/{page_id}/database/views` lists the views, and `GET
  …/views/{view_id}` returns one.
- `POST …/views` adds a view. Body: `name` (1 to 200 characters), `type` (default `table`),
  `filter` (an AND/OR group as in `query_database`, `property_id` is a property name or ID and
  `value` takes option names), `sorts` (up to 10 `{property_id, direction}`), `columns` (the
  visible properties in order; the others are hidden; the title always shows) and `group_by` (a
  board's select, status, multi-select or person property). Omitted fields give every row, no
  sorts and every property. Response: `201`. A database holds at most 50 views and a linked view
  block at most 20 (`409` `database_view_limit`, `database_link_view_limit`).
- `PATCH …/views/{view_id}` changes `name`, `position`, `filter`, `sorts`, `columns` or
  `group_by`. A field you send replaces what the view has; other fields stay. Send
  `{"op": "and", "children": []}` to clear the filter and `[]` to clear the sorts. The view's
  type cannot change: add a view of the new type. Last write wins: there is no `expected_version`.
- `DELETE …/views/{view_id}` (scope `docs:manage`) returns `204`. The last view of a database or of a linked view block
  stays (`409` `database_last_view`).

A view returned by the API has `id`, `name`, `type`, `position`, `filter`, `sorts`, `columns` and,
for a board, `group_by`. A property that shares its name with another is shown by ID.

```bash
curl -sS -X POST "$ORBIT_WS/docs/$DATABASE_ID/database/views" \
  -H "Authorization: Bearer $ORBIT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Dessert","filter":{"property_id":"Type","operator":"is","value":"Dessert"}}'
```

#### Linked views

A linked view block shows an existing database inside a doc, with views of its own. The rows are
not copied, and its filters and columns do not change the database's own views.

`POST /workspaces/{workspace_id}/docs/{page_id}/database/links`, where `{page_id}` is the
database. Scope: `docs:write`. Body: `host_page_id` (the doc that shows the database; you must be
able to edit it) and optional `from_view_id` (an own view whose type and config the block's first
view copies; default: the first view). Orbit adds the block at the end of the host doc, so the
request fails with `409 conflict` if someone changed the doc at the same time (send it again), and
with `423 page_locked` for a locked doc. Response: `201` with `link_id`, `database_id`,
`host_page_id` and the block's `views`. Use `link_id` as `?link_id=` in the view endpoints above.
`GET /docs/{host_page_id}` shows the block as a `database` block in `content` with the same
`linkId`.

`DELETE …/database/links/{link_id}` (scope `docs:manage`) removes the block from its doc and deletes its views. The
database and its rows stay. Response: `204`.


```bash
curl -sS "$ORBIT_WS/docs/$PAGE_ID/move" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"expected_version\":4503599627370495,\"parent_id\":\"$PARENT_ID\",\"position\":0}"
```

`DELETE /workspaces/{workspace_id}/docs/{page_id}?expected_version=…`. Scope:
`docs:write`. Moves the doc and its live sub-docs to the trash, where people (and
`POST /docs/{page_id}/restore`) can restore them for 30 days. Deleting forever is not part of the API.
Response: `204`. A stale `expected_version` gets `409`. Afterwards `GET` on the
doc answers `404`.

`GET /workspaces/{workspace_id}/docs/{page_id}/versions`. Scope: `docs:read`.
The history of a doc, newest first, without content: `id`, `kind` (`auto`,
`restore` or `import`), `title`, `icon`, `created_at` and `created_by`. Query:
`cursor` and `limit` (1 to 100, default 50), as in other lists. Orbit keeps a
version when someone edits the title or content, at most one per 10 minutes.

`GET /workspaces/{workspace_id}/docs/{page_id}/versions/{version_id}`. Scope:
`docs:read`. One version with its `content` and its `markdown`, the format that
doc writes take. `POST …/versions/{version_id}/restore` (`docs:write`, body
`{expected_version}`) puts it back.

### More endpoints

Paths are under `/workspaces/{workspace_id}`. Bodies and answers are in the OpenAPI document. A
version is a query parameter (`expected_version`) on `DELETE` and a body field elsewhere. Every id is
checked: one outside the workspace, the approved projects or the person's access answers `404`.

| Scope | Endpoints |
| --- | --- |
| `tasks:read` | `GET /tasks/{task}/relations`, `/activity`, `/github-links`, `/attachments`, `/attachments/{id}/download` (also under `/comments/{comment_id}`), `GET /tasks/trash`, `GET /tasks/trash/{task}`, `GET /projects/trash`, `GET /projects/trash/{project_id}` (all-projects token), `GET /notifications`, `GET /views`, `GET /views/{view_id}` |
| `tasks:write` | `POST /tasks/bulk`, `POST /tasks/reorder`, `POST /tasks/{task}/restore`, `POST` and `DELETE /tasks/{task}/relations…`, `PATCH /tasks/{task}/comments/{comment_id}`, `POST /tasks/{task}/attachments` (multipart), `POST` and `PATCH` labels, milestones and cycles of a project, `POST …/milestones/reorder`, `POST …/cycles/{cycle_id}/move-unfinished`, `POST /notifications/…/read`, `POST` and `PATCH /views…`, `PUT` and `DELETE /views/{view_id}/favorite`, `PUT /view-favorites/order` |
| `tasks:manage` | `DELETE /tasks/{task}?permanent=true`, `PATCH` and `DELETE /projects/{project_id}`, `POST /projects/{project_id}/restore` (all-projects token), `POST` and `PATCH` statuses, `POST …/statuses/reorder`, `DELETE` of statuses, labels, milestones, cycles, comments, attachments and views |
| `docs:read` | `GET /teamspaces`, `/docs/search`, `/docs/recent`, `/docs/favorites`, `/docs/trash`, `/docs/{page_id}/comments`, `/docs/{page_id}/files/{file_id}` |
| `docs:write` | `POST /docs/{page_id}/restore` (answers `restored_descendant_ids`), `/duplicate`, `/comments`, `/files` (multipart), `/versions/{version_id}/restore`, `/threads/{thread_id}/resolve` and `/reopen`, `PATCH` of your own doc comments, `PUT` and `DELETE /docs/{page_id}/favorite`, `POST /docs/favorites/{page_id}/move` |
| `docs:manage` | `POST /docs/{page_id}/lock`, `DELETE /docs/{page_id}/threads/{thread_id}` and its comments |
| `chat:read` | `GET /chat/conversations`, `/chat/conversations/{conversation_id}/messages`, `/chat/threads/{message_id}`, `/chat/search` |

A token acts with its creator's rights of the moment. Changing a project, its statuses or its labels needs a person who
may manage the project (an owner, an admin, or `projects.manage` for it, see Settings → Roles); otherwise the answer is
403. A service account acts as the owner. Tokens cannot read or change roles and project access.

A bulk update or reorder takes up to 100 items and writes all of them or none. A token for chosen projects cannot use
the project trash or workspace views. Downloads have the detected type, `Content-Disposition` and `nosniff`. There are
no endpoints for project members, private projects, teamspace changes, or deleting docs, projects or the trash forever.

### Search

`GET /workspaces/{workspace_id}/search?q&section&utc_offset` searches tasks, docs, chat, mail and
people at once, as `⌘K` does in the web app, best match first. Each section needs its read scope:
tasks and people `tasks:read` (tasks of the approved projects only; projects and pull requests
also need a token for all projects), docs `docs:read`, chat `chat:read`. Mail is never in the public
API's search (mail is MCP only). A service account searches tasks and people only. A token with
none of these scopes gets `403`.

- `q` (up to 200 characters): the words to find. The last word matches as a prefix, and
  `"quoted phrases"` match exactly. Orbit tries every word first, then any word, then words with
  a typo corrected (`corrected` names the corrected query).
- Filter words narrow the search: `from:` and `to:` (a member's email or name, or `me`),
  `subject:`, `in:` (a channel such as `in:#general`, a project key or a mail folder),
  `project:`, `assignee:`, `status:`, `label:`, `is:` (`open`, `done`, `closed`, `mine`,
  `unread`, `starred`), `has:file`, `due:` (`overdue`, `today`, `week`), and `before:` and
  `after:` (`YYYY-MM-DD`). A section that cannot apply a filter is left out. With filters, `q`
  needs no other word.
- `section` (`tasks`, `docs`, `chat`, `mail`, `people`): one section, up to 30 results. Without
  it, up to 5 of each section.
- `utc_offset`: your clock in minutes ahead of UTC (`-840` to `840`, default `0`), for the days
  of `before:`, `after:` and `due:`.

The response is `{top, sections, corrected, partial, suggestions}`: `top` holds the best results
of every kind, and each section has its `kind`, `items`, `total` and `more` (`true` when more than
1,000 matched). `partial` is `true` when a section took too long and is left out. `suggestions`
are filters that the plain words may mean ("from sam", "last week"), each with the `token` that
would replace the words in `replace`; none of them is applied.

```bash
curl -sS "$ORBIT_WS/search?q=deploy%20from:me" -H "Authorization: Bearer $ORBIT_TOKEN"
```


### Webhooks

The workspace's outgoing webhooks, as in **Settings → Webhooks**. Scope: `webhooks:manage`, on a
personal token whose creator is a workspace owner or administrator when the call runs (`403
webhook_manager_required` otherwise). These endpoints run the web app's handlers, so their errors
use its codes: `422 validation_failed` names the invalid field in `detail` (`name`, `url`,
`event_types`, `project_ids`), and `404 webhook_not_found` covers an unknown webhook or delivery. The
events, their payloads and how to verify the signature are in [Outgoing webhooks](webhooks.md).

- `GET /workspaces/{workspace_id}/webhooks` lists the subscriptions, oldest first.
- `POST /workspaces/{workspace_id}/webhooks` creates one. Body: `name` (1 to 100 characters),
  `url` (a public `https` URL; addresses of private networks are refused), `event_types` (at
  least one of `task.created`, `task.updated`, `task.deleted`), `project_ids` (1 to 200 live
  projects of the workspace) and `enabled` (default `true`). Answers `201` with the subscription
  and its `signing_secret` (`whsec_…`), which Orbit shows only this once.
- `GET /workspaces/{workspace_id}/webhooks/{webhook_id}` returns one subscription.
- `PATCH /workspaces/{workspace_id}/webhooks/{webhook_id}` changes it. A missing field keeps its
  value. Turning it off cancels its pending deliveries.
- `DELETE /workspaces/{workspace_id}/webhooks/{webhook_id}` deletes it with its deliveries.
  Answers `204`.
- `POST /workspaces/{workspace_id}/webhooks/{webhook_id}/rotate-secret` replaces the signing
  secret and answers `{signing_secret}`. Deliveries sent from now on, retries included, use it.
- `GET /workspaces/{workspace_id}/webhooks/{webhook_id}/deliveries` lists the newest 50
  deliveries. Finished ones are kept for 30 days.
- `POST /workspaces/{workspace_id}/webhooks/{webhook_id}/deliveries/{delivery_id}/retry` sends a
  failed or cancelled delivery again, with the same body and `webhook-id`. A pending or delivered
  one answers `409 webhook_delivery_not_retryable`.

```bash
curl -sS -X POST "$ORBIT_WS/webhooks" -H "Authorization: Bearer $ORBIT_TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"name\":\"CI\",\"url\":\"https://hooks.example.com/orbit\",\"event_types\":[\"task.created\"],\"project_ids\":[\"$PROJECT_ID\"]}"
```

### Discord integration

`POST /integrations/discord/events`. Scope: `tasks:write`. A Discord bot sends a
message here to make a task from it. Body: `event_id` (required, 1 to 200
characters, the same ID for a retry), `message` (required), `message_url`
(required, a `https://discord.com/channels/…` link) and `project_id` (optional
when the token has one project only). Response: `201` with
`{"task": {...}, "duplicate": false}`, or `200` with `"duplicate": true` when
Orbit already has a task for this `event_id`. This endpoint was at
`/api/v1/integrations/discord/events` before. Update the bot configuration to
the new path.

This endpoint has its own error codes, not the codes in [Errors](#errors):

| Status | `code` | Cause |
| --- | --- | --- |
| 400 | `invalid_request` | The body is not valid JSON or has unknown fields. |
| 401 | `api_token_required` | No `Authorization: Bearer` token. |
| 401 | `invalid_api_token` | The token is not correct, expired or revoked. |
| 402 | `workspace_read_only` | Orbit Cloud: the workspace has no active subscription. |
| 403 | `api_token_scope_forbidden` | The token does not have `tasks:write`. |
| 409 | `integration_event_conflict` | The `event_id` was used before with a different message or `message_url`. |
| 422 | `validation_failed` | A field is not valid, or `project_id` is not a project of the token. `errors` names the field. |
| 422 | `integration_project_unavailable` | The project or its first status is not available. |
| 500 | `internal_error` | Orbit could not complete the request. Try again later. |

```bash
curl -sS "$ORBIT_URL/api/public/v1/integrations/discord/events" \
  -H "Authorization: Bearer $ORBIT_TOKEN" -H 'Content-Type: application/json' \
  -d '{"event_id":"1234","message":"Login fails","message_url":"https://discord.com/channels/1/2/3"}'
```

## Errors

Errors are RFC 9457 problem documents (`Content-Type: application/problem+json`):

```json
{
  "type": "https://docs.orbit.dev/problems/not_found",
  "title": "Not found", "status": 404, "code": "not_found",
  "detail": "The resource does not exist or this token cannot use it.",
  "instance": "/api/public/v1/workspaces/…/tasks/PRV-3",
  "request_id": "…"
}
```

| Status | `code` | Cause |
| --- | --- | --- |
| 400 | `invalid_request`, `invalid_cursor` | A parameter or the body is not correct. Orbit checks the token and its scope first, so a token without the scope gets `403`, also with an incorrect body. |
| 401 | `unauthorized` | No token, or the token is not correct, expired or revoked. The response has `WWW-Authenticate: Bearer realm="orbit"`. |
| 402 | `workspace_read_only` | Orbit Cloud: the workspace has no active subscription. |
| 403 | `insufficient_scope` | The token does not have the scope of the endpoint, or `tasks:manage` to delete a task forever (`permanent=true`). |
| 403 | `workspace_action_forbidden` | The token's member may not do this, for example delete a task forever (`permanent=true`) without being a workspace owner or admin, or without a custom role that allows it. |
| 404 | `not_found` | The resource does not exist, is in the trash, or is not in an approved project. |
| 405 | `method_not_allowed` | The path does not take this HTTP method, for example `PUT /tasks`. The `Allow` header lists the methods that it takes (`GET,HEAD,POST`). Orbit sends this before it checks the token. |
| 409 | `conflict` | The resource changed after you read it (for docs and task descriptions, also through live edits; then `conflict.current_version` has the current version), or the change conflicts with the current state (a taken label or milestone name, overlapping cycles, a status that tasks use). `detail` tells what to change. |
| 409 | `task_conflict`, `github_content_read_only`, `github_linked_move` | The change conflicts with the task's current state. |
| 409 | `idempotency_request_running` | The first request with this `Idempotency-Key` has not finished. Retry after the `Retry-After` time. |
| 413 | `upload_too_large`, `storage_quota_exceeded` | The file is over the upload limit, or does not fit in the workspace's storage quota. |
| 413 | `doc_too_large` | The doc would have, or already has, more than 4,000 blocks. Nothing changed. |
| 422 | `validation_failed`, `parent_cycle`, `parent_invalid` | A value is not valid for the workspace or project, for example an unknown assignee, label, milestone or cycle, or an estimate above 1000. `errors` names the field. |
| 422 | `idempotency_key_reused` | The `Idempotency-Key` was used for another path or body. |
| 423 | `page_locked` | The doc is locked. Unlock it in Orbit to change its title, icon or content. |
| 429 | `rate_limit_exceeded` | Too many requests. Wait as the `Retry-After` header tells (RFC 9110). Orbit sends a number of seconds. |
| 500 | `internal_error` | Orbit could not complete the request, for example because the database is unavailable. Try again later. |
| 503 | `task_busy`, `page_busy`, `service_unavailable` | The task's description or the doc's content is busy on the server, or a service is unavailable. Try again later. |

Orbit returns `404`, not `403`, for a resource in a project that the token
cannot use. Thus a token cannot find out which other resources exist.

## Limits

- Rate limit: the public API has its own budget, apart from the web app's, so
  busy tokens do not slow down the members who use Orbit in the browser. Every
  `/api/public/` endpoint and MCP (`/mcp`) share it. Its limit is the general
  limit (`ORBIT_RATE_LIMIT_GENERAL_PER_MINUTE`) for each client IP address and,
  separately, for each token. All the tokens of one workspace also share a
  workspace budget (`ORBIT_RATE_LIMIT_WORKSPACE_MULTIPLIER` times the general
  limit) on the `/workspaces/{workspace_id}/…` paths. Only successful responses
  (status below 400) count against the workspace budget, so requests with an
  unknown token or a wrong method cannot use it up. Each server counts on its
  own: with N servers, the limits are N times the setting.
- The usual request body limit and request timeout of the Orbit server apply.
- Databases: 100 rows per query page, 100 rows per trash request, and 50 values
  per row write.
- The token's expiry, its revocation and the projects in its grant apply
  immediately. A deleted project leaves the grant.

## Automated checks

```bash
go test ./server/internal/publicapi/...
ORBIT_TEST_POSTGRES_URL=postgres://orbit:orbit@127.0.0.1:15432/orbit \
  go test ./server/internal/publicapi/...
```
