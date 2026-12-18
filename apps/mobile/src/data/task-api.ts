/**
 * The task calls the detail page and the New task dialog make beyond `orbit.ts`: relations, sub-issues, task search,
 * labels, attachments, and a create that takes every property. Plain functions over the generated SDK, so the
 * screens and `scripts/api-check-tasks.ts` share them.
 */
import {
  bulkTasks,
  createCycle,
  listGithubLinks,
  createLabel,
  createMilestone,
  createTask,
  createTaskRelation,
  deleteCycle,
  deleteLabel,
  deleteMilestone,
  deleteTaskAttachment,
  deleteTaskRelation,
  followTask,
  linkDoc as linkDocCall,
  linkDriveItem as linkDriveItemCall,
  listDriveLinkedTasks,
  listTaskDriveLinks,
  listCommentAttachments,
  listCycles,
  listLinkedDocs,
  listLinkedTasks,
  listMilestones,
  listProjectTaskFields,
  listTaskFields,
  listTaskFieldValues,
  setProjectTaskFields,
  setTaskFieldValue,
  createTaskField,
  updateTaskField,
  deleteTaskField,
  listTaskAttachments,
  listTaskFollowers,
  listTaskRelations,
  listTasks,
  moveUnfinishedCycleTasks,
  reorderMilestones,
  unfollowTask,
  unlinkDoc as unlinkDocCall,
  unlinkDriveItem as unlinkDriveItemCall,
  updateCycle,
  updateMilestone,
  uploadTaskAttachments,
} from '@orbit/api/generated/sdk.gen'
import type {
  GithubLink,
  AttachmentRecord,
  CreateTaskBody,
  LinkedDoc,
  LinkedDriveItem,
  LinkedTask,
  NewTaskRelationType,
  TaskCycle,
  TaskCycleBody,
  TaskCycleMoveOutcome,
  TaskCycleUpdateBody,
  TaskFollowers,
  TaskField,
  TaskFieldBody,
  TaskFieldKind,
  TaskFieldOptionInput,
  TaskFieldUpdateBody,
  TaskFieldValue,
  TaskMilestone,
  TaskMilestoneBody,
  TaskMilestoneUpdateBody,
  TaskRelationRecord,
} from '@orbit/api/generated/types.gen'

import type { LabelRecord, OrbitClient, TaskRecord } from './orbit'
import type { PickedFile } from './tasks'

export type {
  AttachmentRecord,
  CreateTaskBody,
  LinkedDoc,
  LinkedDriveItem,
  LinkedTask,
  NewTaskRelationType,
  TaskCycle,
  TaskCycleBody,
  TaskCycleMoveOutcome,
  TaskCycleUpdateBody,
  TaskFollowers,
  TaskField,
  TaskFieldBody,
  TaskFieldKind,
  TaskFieldOptionInput,
  TaskFieldUpdateBody,
  TaskFieldValue,
  TaskMilestone,
  TaskMilestoneBody,
  TaskMilestoneUpdateBody,
  TaskRelationRecord,
}

const task = (client: OrbitClient, workspaceId: string, taskId: string) => ({ client, path: { workspace_id: workspaceId, task_id: taskId }, throwOnError: true as const })

/** Follows `next_cursor` until the server has no more. */
async function allPages<T>(page: (cursor: string | undefined) => Promise<{ items: T[]; next_cursor?: string | null }>): Promise<T[]> {
  const items: T[] = []
  let cursor: string | undefined
  do {
    const next = await page(cursor)
    items.push(...next.items)
    cursor = next.next_cursor ?? undefined
  } while (cursor)
  return items
}

export async function createTaskWith(client: OrbitClient, workspaceId: string, body: CreateTaskBody): Promise<TaskRecord> {
  return (await createTask({ client, path: { workspace_id: workspaceId }, body, throwOnError: true })).data
}

/** The draft of the New task dialog as the create body: trimmed text, and no description when it is empty. */
export function newTaskBody(draft: {
  title: string
  description: string
  projectId: string
  statusId: string
  priority: string
  assigneeIds: readonly string[]
  labelIds: readonly string[]
  dueAt: string | null
  dueStartAt: string | null
  parentId: string | null
  milestoneId: string | null
  cycleId: string | null
  estimate: number | null
  sourceUrl?: string | null
}): CreateTaskBody {
  const description = draft.description.trim()
  return {
    title: draft.title.trim(),
    ...(description ? { description } : {}),
    project_id: draft.projectId,
    status_id: draft.statusId,
    priority: draft.priority,
    assignee_ids: [...draft.assigneeIds],
    label_ids: [...draft.labelIds],
    due_at: draft.dueAt,
    due_start_at: draft.dueStartAt,
    parent_task_id: draft.parentId,
    milestone_id: draft.milestoneId,
    cycle_id: draft.cycleId,
    estimate: draft.estimate,
    ...(draft.sourceUrl ? { source_url: draft.sourceUrl } : {}),
  }
}

/** Recently updated tasks, or the server's search over titles, descriptions and identifiers (`ENG-12`). */
export async function searchTasks(client: OrbitClient, workspaceId: string, search: string): Promise<TaskRecord[]> {
  const query = { sort: 'updated_at', order: 'desc', limit: 100, search: search.trim() || undefined }
  return (await listTasks({ client, path: { workspace_id: workspaceId }, query, throwOnError: true })).data.items
}

/** Direct sub-issues, oldest first. */
export function subIssues(client: OrbitClient, workspaceId: string, parentId: string): Promise<TaskRecord[]> {
  return allPages(
    async (cursor) =>
      (await listTasks({ client, path: { workspace_id: workspaceId }, query: { parent_task_id: parentId, sort: 'created_at', order: 'asc', limit: 100, cursor }, throwOnError: true }))
        .data,
  )
}

export async function relations(client: OrbitClient, workspaceId: string, taskId: string): Promise<TaskRelationRecord[]> {
  return (await listTaskRelations(task(client, workspaceId, taskId))).data
}

export async function addRelation(client: OrbitClient, workspaceId: string, taskId: string, body: { type: NewTaskRelationType; task_id: string }): Promise<TaskRelationRecord> {
  return (await createTaskRelation({ ...task(client, workspaceId, taskId), body })).data
}

/** The Docs pages linked to the task that the reader sees. */
export async function linkedDocs(client: OrbitClient, workspaceId: string, taskId: string): Promise<LinkedDoc[]> {
  return (await listLinkedDocs(task(client, workspaceId, taskId))).data
}

export async function linkDoc(client: OrbitClient, workspaceId: string, taskId: string, pageId: string): Promise<LinkedDoc> {
  return (await linkDocCall({ ...task(client, workspaceId, taskId), body: { page_id: pageId } })).data
}

export async function unlinkDoc(client: OrbitClient, workspaceId: string, taskId: string, pageId: string): Promise<void> {
  await unlinkDocCall({ client, path: { workspace_id: workspaceId, task_id: taskId, page_id: pageId }, throwOnError: true })
}

/** The Drive files and folders linked to the task: all of them, the item itself only when the reader sees it in Drive. */
export async function driveLinks(client: OrbitClient, workspaceId: string, taskId: string): Promise<LinkedDriveItem[]> {
  return (await listTaskDriveLinks(task(client, workspaceId, taskId))).data
}

export async function linkDriveItem(client: OrbitClient, workspaceId: string, taskId: string, nodeId: string): Promise<LinkedDriveItem> {
  return (await linkDriveItemCall({ ...task(client, workspaceId, taskId), body: { node_id: nodeId } })).data
}

export async function unlinkDriveItem(client: OrbitClient, workspaceId: string, taskId: string, nodeId: string): Promise<void> {
  await unlinkDriveItemCall({ client, path: { workspace_id: workspaceId, task_id: taskId, node_id: nodeId }, throwOnError: true })
}

/** The tasks linked to a Drive item that the reader sees. */
export async function driveLinkedTasks(client: OrbitClient, workspaceId: string, nodeId: string): Promise<LinkedTask[]> {
  return (await listDriveLinkedTasks({ client, path: { workspace_id: workspaceId, node_id: nodeId }, throwOnError: true })).data
}

/** The tasks linked to a Docs page that the reader sees. */
export async function linkedTasks(client: OrbitClient, workspaceId: string, pageId: string): Promise<LinkedTask[]> {
  return (await listLinkedTasks({ client, path: { workspace_id: workspaceId, page_id: pageId }, throwOnError: true })).data
}

export async function removeRelation(client: OrbitClient, workspaceId: string, taskId: string, relationId: string): Promise<void> {
  await deleteTaskRelation({ client, path: { workspace_id: workspaceId, task_id: taskId, relation_id: relationId }, throwOnError: true })
}

export async function newLabel(client: OrbitClient, workspaceId: string, projectId: string, body: { name: string; color: string }): Promise<LabelRecord> {
  return (await createLabel({ client, path: { workspace_id: workspaceId, project_id: projectId }, body, throwOnError: true })).data
}

export async function removeLabel(client: OrbitClient, workspaceId: string, label: Pick<LabelRecord, 'id' | 'project_id' | 'version'>): Promise<void> {
  await deleteLabel({ client, path: { workspace_id: workspaceId, project_id: label.project_id, label_id: label.id }, query: { expected_version: label.version }, throwOnError: true })
}

// ---- milestones and cycles of a project

const inProject = (client: OrbitClient, workspaceId: string, projectId: string) => ({ client, path: { workspace_id: workspaceId, project_id: projectId }, throwOnError: true as const })

/** Every milestone of the project, with its task counts. The server returns them in one page. */
export async function milestones(client: OrbitClient, workspaceId: string, projectId: string): Promise<TaskMilestone[]> {
  return (await listMilestones(inProject(client, workspaceId, projectId))).data.items
}

export async function newMilestone(client: OrbitClient, workspaceId: string, projectId: string, body: TaskMilestoneBody): Promise<TaskMilestone> {
  return (await createMilestone({ ...inProject(client, workspaceId, projectId), body })).data
}

export async function changeMilestone(client: OrbitClient, workspaceId: string, milestone: Pick<TaskMilestone, 'id' | 'project_id'>, body: TaskMilestoneUpdateBody): Promise<TaskMilestone> {
  return (await updateMilestone({ client, path: { workspace_id: workspaceId, project_id: milestone.project_id, milestone_id: milestone.id }, body, throwOnError: true })).data
}

export async function removeMilestone(client: OrbitClient, workspaceId: string, milestone: Pick<TaskMilestone, 'id' | 'project_id' | 'version'>): Promise<void> {
  await deleteMilestone({ client, path: { workspace_id: workspaceId, project_id: milestone.project_id, milestone_id: milestone.id }, query: { expected_version: milestone.version }, throwOnError: true })
}

/** Gives the milestones the positions of their order in `ordered`; returns them in the new order. */
export async function reorderProjectMilestones(client: OrbitClient, workspaceId: string, projectId: string, ordered: readonly Pick<TaskMilestone, 'id' | 'version'>[]): Promise<TaskMilestone[]> {
  const items = ordered.map((milestone, position) => ({ id: milestone.id, expected_version: milestone.version, position }))
  return (await reorderMilestones({ ...inProject(client, workspaceId, projectId), body: { items } })).data.items
}

/** Every cycle of the project, with its task counts. */
export async function cycles(client: OrbitClient, workspaceId: string, projectId: string): Promise<TaskCycle[]> {
  return (await listCycles(inProject(client, workspaceId, projectId))).data.items
}

export async function newCycle(client: OrbitClient, workspaceId: string, projectId: string, body: TaskCycleBody): Promise<TaskCycle> {
  return (await createCycle({ ...inProject(client, workspaceId, projectId), body })).data
}

export async function changeCycle(client: OrbitClient, workspaceId: string, cycle: Pick<TaskCycle, 'id' | 'project_id'>, body: TaskCycleUpdateBody): Promise<TaskCycle> {
  return (await updateCycle({ client, path: { workspace_id: workspaceId, project_id: cycle.project_id, cycle_id: cycle.id }, body, throwOnError: true })).data
}

export async function removeCycle(client: OrbitClient, workspaceId: string, cycle: Pick<TaskCycle, 'id' | 'project_id' | 'version'>): Promise<void> {
  await deleteCycle({ client, path: { workspace_id: workspaceId, project_id: cycle.project_id, cycle_id: cycle.id }, query: { expected_version: cycle.version }, throwOnError: true })
}

/** Moves the cycle's tasks that are not done or cancelled to the next cycle by date; 409 `no_next_cycle` when there is none. */
export async function moveUnfinished(client: OrbitClient, workspaceId: string, cycle: Pick<TaskCycle, 'id' | 'project_id'>): Promise<TaskCycleMoveOutcome> {
  return (await moveUnfinishedCycleTasks({ client, path: { workspace_id: workspaceId, project_id: cycle.project_id, cycle_id: cycle.id }, throwOnError: true })).data
}

/** Files attached to the task itself (before rich text). Inline files of the description and comments are not in it. */
export function taskAttachments(client: OrbitClient, workspaceId: string, taskId: string): Promise<AttachmentRecord[]> {
  return allPages(async (cursor) => (await listTaskAttachments({ ...task(client, workspaceId, taskId), query: { limit: 100, cursor } })).data)
}

/** Files attached to a comment (before rich text). */
export function commentAttachments(client: OrbitClient, workspaceId: string, taskId: string, commentId: string): Promise<AttachmentRecord[]> {
  return allPages(
    async (cursor) =>
      (await listCommentAttachments({ client, path: { workspace_id: workspaceId, task_id: taskId, comment_id: commentId }, query: { limit: 100, cursor }, throwOnError: true })).data,
  )
}

/**
 * Uploads a file for a comment's or the description's text (`inline`), as the web's paperclip does; the text then
 * links it by its download path. The app's part is an expo-file-system `File`, which the SDK's serializer would turn
 * into JSON, so this one builds the form itself.
 */
export function uploadInline(client: OrbitClient, workspaceId: string, taskId: string, file: PickedFile): Promise<AttachmentRecord> {
  return uploadTaskFile(client, workspaceId, taskId, file, true)
}

/** Uploads a file to the task's attachment list (`inline`: for a comment's or the description's text instead). */
export async function uploadTaskFile(client: OrbitClient, workspaceId: string, taskId: string, file: Pick<PickedFile, 'name' | 'blob'>, inline = false): Promise<AttachmentRecord> {
  const { data } = await uploadTaskAttachments({
    ...task(client, workspaceId, taskId),
    query: inline ? { inline: '1' } : undefined,
    body: { file: file.blob },
    bodySerializer: () => {
      const form = new FormData()
      if (file.blob instanceof Blob) form.append('file', file.blob, file.name)
      else form.append('file', file.blob)
      return form
    },
  })
  return data
}

export async function removeAttachment(client: OrbitClient, workspaceId: string, taskId: string, attachmentId: string): Promise<void> {
  await deleteTaskAttachment({ client, path: { workspace_id: workspaceId, task_id: taskId, attachment_id: attachmentId }, throwOnError: true })
}

/**
 * Moves the task to another project (the web's "Move to project", one bulk write): the server maps its status, gives
 * it the project's next number and clears the old project's labels, milestone and cycle.
 */
export async function moveToProject(client: OrbitClient, workspaceId: string, current: TaskRecord, projectId: string): Promise<TaskRecord | undefined> {
  const { data } = await bulkTasks({ client, path: { workspace_id: workspaceId }, body: { updates: [{ id: current.id, expected_version: current.version, project_id: projectId }] }, throwOnError: true })
  return data.items[0]
}

/** The GitHub issue or pull request the task syncs from (`source`), and the pull requests that mention it. */
export async function githubLinks(client: OrbitClient, workspaceId: string, taskId: string): Promise<GithubLink[]> {
  return (await listGithubLinks(task(client, workspaceId, taskId))).data
}

/**
 * The web's rule: a task's title and description are read-only while it syncs from GitHub, and until its links are
 * known.
 */
export const githubLocked = (links: readonly GithubLink[] | undefined) => !links || links.some((link) => link.source)

/** `owner/name` as GitHub allows it (no `.` or `..` repository). */
const GITHUB_REPOSITORY = /^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?\/(?!\.\.?$)[A-Za-z0-9._-]+$/

/**
 * As on the web: the GitHub issue a task syncs from: "GitHub issue #12" ("GitHub issue acme/api#12" when the project syncs from more
 * than one repository) and its URL, built only from the stored repository and number. `null` for other tasks, a
 * pull request source, or a value that is not a valid repository or number.
 */
export function githubSourceIssue(links: readonly GithubLink[] | undefined): { label: string; url: string } | null {
  const link = links?.find((item) => item.source && item.kind === 'issue')
  const repository = link?.repository
  const number = link?.number
  if (!repository || !GITHUB_REPOSITORY.test(repository) || !Number.isSafeInteger(number) || !number || number < 1) return null
  const name = (link?.project_repositories ?? 1) > 1 ? `${repository}#${number}` : `#${number}`
  return { label: `GitHub issue ${name}`, url: `https://github.com/${repository}/issues/${number}` }
}

/** Who follows the task (gets its new comments and status changes), and whether the caller does. */
export async function followers(client: OrbitClient, workspaceId: string, taskId: string): Promise<TaskFollowers> {
  return (await listTaskFollowers(task(client, workspaceId, taskId))).data
}

/** Follows (`true`) or unfollows (`false`) the task for the signed-in member. */
export async function setFollowing(client: OrbitClient, workspaceId: string, taskId: string, follow: boolean): Promise<TaskFollowers> {
  return (await (follow ? followTask : unfollowTask)(task(client, workspaceId, taskId))).data
}

// ---- custom task fields (issue #87)

/** The fields a project's tasks show, in order. */
export async function projectTaskFields(client: OrbitClient, workspaceId: string, projectId: string): Promise<TaskField[]> {
  return (await listProjectTaskFields(inProject(client, workspaceId, projectId))).data.items
}

/** The task's values; removed options are gone. */
export async function taskFieldValues(client: OrbitClient, workspaceId: string, taskId: string): Promise<TaskFieldValue[]> {
  return (await listTaskFieldValues(task(client, workspaceId, taskId))).data.items
}

/** Sets or clears (`null`) one value; returns all the task's values. */
export async function saveTaskFieldValue(client: OrbitClient, workspaceId: string, taskId: string, fieldId: string, value: unknown): Promise<TaskFieldValue[]> {
  return (await setTaskFieldValue({ client, path: { workspace_id: workspaceId, task_id: taskId, field_id: fieldId }, body: { value }, throwOnError: true })).data.items
}

/** The workspace's field gallery, by name. */
export async function taskFields(client: OrbitClient, workspaceId: string): Promise<TaskField[]> {
  return (await listTaskFields({ client, path: { workspace_id: workspaceId }, throwOnError: true })).data.items
}

export async function newTaskField(client: OrbitClient, workspaceId: string, body: TaskFieldBody): Promise<TaskField> {
  return (await createTaskField({ client, path: { workspace_id: workspaceId }, body, throwOnError: true })).data
}

/** Renames a field or replaces its options (an option keeps its values while its `id` is sent). */
export async function changeTaskField(client: OrbitClient, workspaceId: string, fieldId: string, body: TaskFieldUpdateBody): Promise<TaskField> {
  return (await updateTaskField({ client, path: { workspace_id: workspaceId, field_id: fieldId }, body, throwOnError: true })).data
}

/** Deletes a gallery field with every task's value of it. */
export async function removeTaskField(client: OrbitClient, workspaceId: string, field: Pick<TaskField, 'id' | 'version'>): Promise<void> {
  await deleteTaskField({ client, path: { workspace_id: workspaceId, field_id: field.id }, query: { expected_version: field.version }, throwOnError: true })
}

/** Replaces the fields the project shows, in order; returns them. */
export async function saveProjectTaskFields(client: OrbitClient, workspaceId: string, projectId: string, fieldIds: string[]): Promise<TaskField[]> {
  return (await setProjectTaskFields({ ...inProject(client, workspaceId, projectId), body: { field_ids: fieldIds } })).data.items
}
