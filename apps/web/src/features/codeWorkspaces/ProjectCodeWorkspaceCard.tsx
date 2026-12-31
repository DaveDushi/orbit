import { useState } from 'react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { codeTaskStatusText, usdText, vmStatusText } from '@orbit/api/codeWorkspaces'
import { ApiProblem } from '@orbit/api/problem'
import { confirmAction } from '@/components/common/confirmAction'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useProjectCodeWorkspace, useSaveProjectCodeWorkspace } from '@/features/codeWorkspaces/api'

const DESCRIPTION =
  'The project gets its own VM on exe.dev for code work. Agents give a coding agent there a task; it changes the code and runs the tests, and Orbit opens a pull request on a new branch. Nothing is pushed to the default branch, and merging stays a person’s step. The VM is made on the first task and pauses when it is idle.'

/** Project settings → GitHub → Code workspace: the switch (owners and admins), the VM's state and the last task. */
export function ProjectCodeWorkspaceCard({ workspaceId, projectId }: { workspaceId: string; projectId: string }) {
  const query = useProjectCodeWorkspace(workspaceId, projectId)
  if (query.isPending) return null
  if (query.isError) {
    return <SettingsCard title="Code workspace (own VM)"><p role="alert" className="text-sm">The code workspace could not be loaded. <Button variant="ghost" onClick={() => void query.refetch()}>Retry</Button></p></SettingsCard>
  }
  return <CodeWorkspaceContent key={`${query.data.setup_script ?? ''}`} workspaceId={workspaceId} projectId={projectId} view={query.data} />
}

function CodeWorkspaceContent({ workspaceId, projectId, view }: {
  workspaceId: string
  projectId: string
  view: NonNullable<ReturnType<typeof useProjectCodeWorkspace>['data']>
}) {
  const save = useSaveProjectCodeWorkspace(workspaceId, projectId)
  const [script, setScript] = useState(view.setup_script ?? '')
  const failed = (error: unknown) => toast.error(error instanceof ApiProblem ? error.detail : 'The code workspace could not be saved.')
  async function toggle(enabled: boolean) {
    if (!enabled) {
      const sure = await confirmAction({
        title: 'Turn off the code workspace?',
        description: 'Orbit stops its tasks and deletes the project’s VM with everything on it (the repository stays on GitHub, and pull requests stay open).',
        confirmLabel: 'Turn off and delete the VM',
        danger: true,
      })
      if (!sure) return
    }
    save.mutate({ enabled }, { onError: failed })
  }
  const task = view.last_task
  return (
    <SettingsCard title="Code workspace (own VM)" description={DESCRIPTION}>
      <div className="flex flex-col gap-4">
        {!view.connected ? <p className="m-0 text-sm text-muted-foreground">Connect a GitHub repository above first.</p> : null}
        {view.connected && !view.available && !view.enabled ? (
          <p className="m-0 text-sm text-muted-foreground">Code workspaces are off on this server. An installation admin turns them on in <Link className="text-primary underline" to="/admin/code-workspaces">Admin → Code workspaces</Link>.</p>
        ) : null}
        {view.can_manage ? (
          <label className="flex items-center gap-2 text-sm">
            <Switch
              checked={view.enabled}
              disabled={save.isPending || (!view.enabled && (!view.available || !view.connected))}
              onCheckedChange={(enabled) => void toggle(enabled)}
              aria-label="Code workspace on"
            />
            {view.enabled ? 'On' : 'Off'}
          </label>
        ) : (
          <p className="m-0 text-sm">{view.enabled ? 'On' : 'Off'}</p>
        )}
        {view.enabled ? (
          <dl className="m-0 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
            <dt className="text-muted-foreground">VM</dt>
            <dd className="m-0">{vmStatusText(view.vm_status)}</dd>
            {view.vm_error ? <><dt className="text-muted-foreground">Error</dt><dd className="m-0 text-destructive">{view.vm_error}</dd></> : null}
            <dt className="text-muted-foreground">Cost</dt>
            <dd className="m-0">{usdText(view.hourly_usd)} per hour while it runs · {usdText(view.month_cost_usd)} this month for this workspace (cap {usdText(view.cap_usd)})</dd>
            <dt className="text-muted-foreground">Last task</dt>
            <dd className="m-0">
              {task ? (
                <>
                  {task.title} · {codeTaskStatusText[task.status]}
                  {task.pull_url ? <> · <a className="text-primary underline" href={task.pull_url} target="_blank" rel="noreferrer">pull request #{task.pull_number}</a></> : null}
                </>
              ) : 'None yet. Ask an agent for a code change in this project.'}
            </dd>
          </dl>
        ) : null}
        {view.can_manage && view.enabled ? (
          <div className="grid gap-1.5">
            <Label htmlFor="code-setup">
              Setup script
              <InfoTip text="Optional. Runs as root on the VM in the repository folder after the first clone, and again when you change it (for example: apt-get install -y postgresql-client). Orbit already installs Go, Node.js or Bun when the repository needs them." />
            </Label>
            <Textarea id="code-setup" rows={4} maxLength={8000} value={script} onChange={(event) => setScript(event.target.value)} className="font-mono text-xs" />
            <div className="flex justify-end">
              <Button
                type="button"
                variant="secondary"
                disabled={save.isPending || script === (view.setup_script ?? '')}
                onClick={() => save.mutate({ enabled: true, setup_script: script }, { onSuccess: () => toast('Setup script saved'), onError: failed })}
              >
                Save setup script
              </Button>
            </div>
          </div>
        ) : null}
        {view.enabled && view.can_manage ? <p className="m-0 text-xs text-muted-foreground">Disconnecting GitHub also deletes the VM.</p> : null}
      </div>
    </SettingsCard>
  )
}
