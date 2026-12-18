import { useState } from 'react'
import { Link } from 'react-router'
import { Add, Xmark as X } from 'reicon-react'
import type { DriveNode } from '@orbit/api/generated/types.gen'
import { Modal } from '@/components/common/Modal'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { useDriveLinkedTasks, useDriveLinkWrites } from '@/features/tasks/api/driveLinks'
import { taskIdentifier } from '@/features/tasks/api/models'
import { useAllStatuses, useProjects } from '@/features/tasks/api/projects'
import { TaskPickerDialog } from '@/features/tasks/components/TaskPickerDialog'
import { TaskStatusIcon } from '@/features/tasks/components/TaskStatusIcon'

/**
 * "Link to task…" of a Drive item: the tasks it is linked to (those the reader sees), each opens its task or
 * unlinks; "Link to task" picks another one. A link, not a copy: the task follows renames and moves.
 */
export function TaskLinksDialog({ workspaceId, node, onClose }: { workspaceId: string; node: DriveNode; onClose: () => void }) {
  const linked = useDriveLinkedTasks(workspaceId, node.id)
  const tasks = linked.data ?? []
  const projects = useProjects(workspaceId).data ?? []
  const statuses = useAllStatuses(workspaceId, projects).data
  const { link, unlink } = useDriveLinkWrites(workspaceId)
  const [picking, setPicking] = useState(false)
  const count = tasks.length

  return (
    <Modal title={node.name} onClose={onClose} className="sm:max-w-lg">
      <div className="flex min-h-8 items-center gap-2">
        <h3 className="flex-1 text-[0.8125rem] font-medium text-muted-foreground">
          {linked.isPending ? 'Linked tasks' : count === 0 ? 'Not linked to a task' : `Linked to ${count} ${count === 1 ? 'task' : 'tasks'}`}
        </h3>
        <Button type="button" size="sm" variant="outline" disabled={link.isPending} onClick={() => setPicking(true)}>
          <Add className="size-3.5" /> Link to task
        </Button>
      </div>
      {linked.isPending ? (
        <div className="flex justify-center py-6"><Spinner className="text-muted-foreground" /></div>
      ) : linked.isError ? (
        <p role="alert" className="text-xs text-destructive">Couldn't load the linked tasks.</p>
      ) : (
        <ul className="-mx-2 m-0 grid max-h-80 list-none gap-y-px overflow-y-auto p-0">
          {tasks.map(({ task }) => {
            const identifier = taskIdentifier(task.id, projects.find((project) => project.id === task.project_id), task.number)
            return (
              <li key={task.id} className="group/task flex min-h-8 items-center rounded-md transition-colors duration-150 ease-out hover:bg-muted">
                <Link
                  to={`/tasks/${task.id}`}
                  className="flex min-w-0 flex-1 items-center gap-2 self-stretch rounded-md px-2 text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                >
                  <TaskStatusIcon status={statuses.find((status) => status.id === task.status_id)} />
                  <span className="shrink-0 text-muted-foreground tabular-nums">{identifier}</span>
                  <span className="truncate text-foreground">{task.title || 'Untitled'}</span>
                </Link>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`Unlink ${identifier}`}
                  disabled={unlink.isPending && unlink.variables.taskId === task.id}
                  className="mr-1 shrink-0 text-muted-foreground hover-fine:opacity-0 hover-fine:group-hover/task:opacity-100 focus-visible:opacity-100"
                  onClick={() => unlink.mutate({ taskId: task.id, nodeId: node.id })}
                >
                  <X className="size-3" />
                </Button>
              </li>
            )
          })}
        </ul>
      )}
      {link.isError ? <p role="alert" className="text-xs text-destructive">Couldn't link the task. {link.error.message}</p> : null}
      {unlink.isError ? <p role="alert" className="text-xs text-destructive">Couldn't unlink the task. {unlink.error.message}</p> : null}
      {picking ? (
        <TaskPickerDialog
          open
          onOpenChange={(open) => { if (!open) setPicking(false) }}
          title={`Link “${node.name}” to…`}
          statuses={statuses}
          excludeIds={tasks.map(({ task }) => task.id)}
          onSelect={(task) => link.mutate({ taskId: task.id, nodeId: node.id })}
        />
      ) : null}
    </Modal>
  )
}
