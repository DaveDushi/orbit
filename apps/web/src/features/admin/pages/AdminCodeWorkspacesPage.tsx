import { useState } from 'react'
import { toast } from 'sonner'
import { type CodeAdminView, type CodeSettings, usdText, vmStatusText } from '@orbit/api/codeWorkspaces'
import { ApiProblem } from '@orbit/api/problem'
import { CopyCodeButton } from '@/components/common/CopyCodeButton'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { LoadingText } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { useCodeAdmin, useSaveCodeAdmin, useTestCodeAdmin } from '@/features/codeWorkspaces/api'
import { FieldGrid } from '@/features/settings/components/SettingsParts'

const DESCRIPTION =
  'A project connected to a GitHub repository can get its own exe.dev VM for code work (owners and admins turn it on in the project’s GitHub settings). Agents give a coding agent there a task; Orbit opens the pull request itself, with a GitHub token that never reaches the VM. The coding agent’s model calls go through the workspace’s Anthropic key. VMs pause when idle and are deleted when their project turns it off.'

const KEY_HELP =
  'Make a key that may only create, list, run commands on, pause, resume and delete VMs with the orbit-code tag, so it cannot reach any other VM: run the command below in a terminal with your exe.dev account, then paste the key here. Orbit keeps it encrypted with the app key.'

/** Admin → Code workspaces: the exe.dev key, on/off, VM size and limits, and every project VM. */
export function AdminCodeWorkspacesPage() {
  const view = useCodeAdmin()
  if (view.isPending) return <SettingsCard title="Code workspaces"><p><LoadingText>Loading settings…</LoadingText></p></SettingsCard>
  if (view.isError) return <SettingsCard title="Code workspaces"><p role="alert">Settings could not be loaded. <Button variant="ghost" onClick={() => void view.refetch()}>Retry</Button></p></SettingsCard>
  return <CodeSettingsForm key={JSON.stringify(view.data.settings) + view.data.api_key_hint} view={view.data} />
}

function CodeSettingsForm({ view }: { view: CodeAdminView }) {
  const save = useSaveCodeAdmin()
  const check = useTestCodeAdmin()
  const [settings, setSettings] = useState<CodeSettings>(view.settings)
  const [key, setKey] = useState('')
  const set = (change: Partial<CodeSettings>) => setSettings((current) => ({ ...current, ...change }))
  const number = (value: string) => Math.round(Number(value))
  const failed = (error: unknown) => toast.error(error instanceof ApiProblem ? error.detail : 'The settings could not be saved.')
  function submit(event: React.FormEvent) {
    event.preventDefault()
    save.mutate({ ...settings, ...(key.trim() ? { api_key: key.trim() } : {}) }, { onSuccess: () => toast('Code workspace settings saved'), onError: failed })
  }
  const hourly = 0.105 * Math.max(settings.cpu / 2, settings.memory_gb / 4)
  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <SettingsCard title="Code workspaces" description={DESCRIPTION}>
        {!view.app_key ? <p role="alert" className="mb-4 text-sm text-destructive">This server has no app key (ORBIT_APP_KEY), so it cannot keep an exe.dev key.</p> : null}
        <label className="mb-4 flex items-center gap-2 text-sm">
          <Switch checked={settings.enabled} onCheckedChange={(enabled) => set({ enabled })} aria-label="Code workspaces on" />
          {settings.enabled ? 'On' : 'Off'}
          {settings.enabled && !view.has_api_key && !key ? <span className="text-xs text-muted-foreground">(needs the exe.dev key)</span> : null}
        </label>
        <div className="mb-4 grid gap-1.5">
          <FieldLabel htmlFor="code-key">exe.dev API key <InfoTip text={KEY_HELP} /></FieldLabel>
          <div className="flex flex-wrap items-center gap-2">
            <Input id="code-key" type="password" autoComplete="off" className="max-w-md" placeholder={view.has_api_key ? `Saved ${view.api_key_hint}` : 'exe1.…'} value={key} onChange={(event) => setKey(event.target.value)} />
            {view.has_api_key ? <Button type="button" variant="secondary" disabled={check.isPending} onClick={() => check.mutate(undefined, { onSuccess: (answer) => (answer.ok ? toast(answer.detail) : toast.error(answer.detail)) })}>Test</Button> : null}
            {view.has_api_key ? <Button type="button" variant="ghost" disabled={save.isPending} onClick={() => save.mutate({ ...settings, enabled: false, api_key: '' }, { onSuccess: () => toast('Key removed; code workspaces are off'), onError: failed })}>Remove key</Button> : null}
          </div>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 truncate rounded bg-secondary px-2 py-1 text-xs">{view.key_command}</code>
            <CopyCodeButton getText={() => view.key_command} />
          </div>
        </div>
        <FieldGrid>
          <Field>
            <FieldLabel htmlFor="code-cpu">vCPUs per VM <InfoTip text="1–8. exe.dev bills $0.105 an hour for each 2 vCPU / 4 GiB while a VM runs; a paused VM costs only its disk." /></FieldLabel>
            <Input id="code-cpu" type="number" min={1} max={8} required value={settings.cpu} onChange={(event) => set({ cpu: number(event.target.value) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="code-memory">Memory per VM (GiB) <InfoTip text="2–16, at most 2 GiB per vCPU (exe.dev's limit)." /></FieldLabel>
            <Input id="code-memory" type="number" min={2} max={16} required value={settings.memory_gb} onChange={(event) => set({ memory_gb: number(event.target.value) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="code-idle">Pause after idle (minutes) <InfoTip text="A VM with no task for this long pauses (5–240). The next task resumes it." /></FieldLabel>
            <Input id="code-idle" type="number" min={5} max={240} required value={settings.idle_minutes} onChange={(event) => set({ idle_minutes: number(event.target.value) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="code-cap">Monthly cap per workspace ($) <InfoTip text="VM cost per workspace and month. At the cap, new tasks are refused, running tasks stop and the VMs pause." /></FieldLabel>
            <Input id="code-cap" type="number" min={0} max={10000} step={1} required value={settings.monthly_cap_cents / 100} onChange={(event) => set({ monthly_cap_cents: Math.round(Number(event.target.value) * 100) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="code-minutes">Time limit per task (minutes) <InfoTip text="The coding agent stops after this long (5–240)." /></FieldLabel>
            <Input id="code-minutes" type="number" min={5} max={240} required value={settings.task_minutes} onChange={(event) => set({ task_minutes: number(event.target.value) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="code-budget">Model cost per task ($) <InfoTip text="The most model cost one task may use on the workspace's Anthropic key ($0.10–$100). The workspace's own monthly model budget applies too." /></FieldLabel>
            <Input id="code-budget" type="number" min={0.1} max={100} step={0.1} required value={settings.task_budget_cents / 100} onChange={(event) => set({ task_budget_cents: Math.round(Number(event.target.value) * 100) })} />
          </Field>
        </FieldGrid>
        <p className="mt-4 mb-0 text-sm text-muted-foreground">About {usdText(hourly)} per running VM hour · {usdText(view.month_cost_usd)} this month on all workspaces.</p>
        <div className="mt-4 flex justify-end">
          <Button type="submit" disabled={save.isPending}>Save</Button>
        </div>
      </SettingsCard>
      <SettingsCard title="Project VMs" description="Every project with a code workspace, and the state of its VM.">
        {view.vms.length === 0 ? (
          <p className="m-0 text-sm text-muted-foreground">No project has a code workspace yet.</p>
        ) : (
          <ul data-slot="code-vms" className="-mx-2 m-0 flex list-none flex-col p-0">
            {view.vms.map((vm) => (
              <li key={vm.project_id} className="flex flex-wrap items-center gap-3 rounded-md px-2 py-2 text-sm not-last:border-b not-last:border-border">
                <span className="min-w-0 flex-1 truncate font-medium">{vm.workspace_name} · {vm.project_name}</span>
                <span className="text-xs text-muted-foreground">{vm.repository ?? 'no repository'}</span>
                <span className="text-xs text-muted-foreground">{vm.enabled ? vmStatusText(vm.vm_status) : 'Off'}</span>
                <code className="text-xs">{vm.vm_name}</code>
                {vm.vm_error ? <span className="basis-full text-xs text-destructive">{vm.vm_error}</span> : null}
              </li>
            ))}
          </ul>
        )}
      </SettingsCard>
    </form>
  )
}
