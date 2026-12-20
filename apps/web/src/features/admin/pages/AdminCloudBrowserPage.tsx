import { useState } from 'react'
import { toast } from 'sonner'
import type { CloudAdminView, CloudSettings } from '@orbit/api/cloudBrowser'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { LoadingText } from '@/components/ui/spinner'
import { Switch } from '@/components/ui/switch'
import { useAdminUsers } from '@/features/admin/api'
import { useCloudAdmin, useSaveCloudAdmin } from '@/features/cloudBrowser/api'
import { FieldGrid } from '@/features/settings/components/SettingsParts'

const DESCRIPTION =
  'Each person who may use it gets one browser on this server (Chromium in its own sandbox, without access to Orbit’s data or the server’s internal network). Agents use it when the person’s desktop app is closed; people watch and use it from the web, the desktop app and the iPhone. A browser stops after the idle time and keeps its sign-ins encrypted with the app key.'

const ACCESS = [
  { value: 'everyone', label: 'Every member (not guests)' },
  { value: 'admins', label: 'Installation admins' },
  { value: 'list', label: 'Chosen people' },
]

/** Admin → Cloud browser: on/off, who may use it, the limits, and the browsers that run now. */
export function AdminCloudBrowserPage() {
  const view = useCloudAdmin()
  if (view.isPending) return <SettingsCard title="Cloud browser"><p><LoadingText>Loading settings…</LoadingText></p></SettingsCard>
  if (view.isError) return <SettingsCard title="Cloud browser"><p role="alert">Settings could not be loaded. <Button variant="ghost" onClick={() => void view.refetch()}>Retry</Button></p></SettingsCard>
  return <CloudBrowserSettings key={JSON.stringify(view.data.settings)} view={view.data} />
}

function CloudBrowserSettings({ view }: { view: CloudAdminView }) {
  const save = useSaveCloudAdmin()
  const [settings, setSettings] = useState<CloudSettings>(view.settings)
  const [people, setPeople] = useState(view.allowed_users)
  const [search, setSearch] = useState('')
  const found = useAdminUsers(search)
  const set = (change: Partial<CloudSettings>) => setSettings((current) => ({ ...current, ...change }))
  const number = (value: string) => Math.round(Number(value))
  function submit(event: React.FormEvent) {
    event.preventDefault()
    save.mutate(
      { ...settings, allowed_user_ids: people.map((person) => person.id) },
      {
        onSuccess: () => toast('Cloud browser settings saved'),
        onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The settings could not be saved.'),
      },
    )
  }
  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <SettingsCard title="Cloud browser" description={DESCRIPTION}>
        {!view.installed ? (
          <p className="mb-4 text-sm text-muted-foreground">The browser host is not installed on this server (deploy/cloud-browser/README.md). You can save the settings now; they apply once it is.</p>
        ) : view.host_error ? (
          <p role="alert" className="mb-4 text-sm text-destructive">{view.host_error}</p>
        ) : null}
        <label className="mb-4 flex items-center gap-2 text-sm">
          <Switch checked={settings.enabled} onCheckedChange={(enabled) => set({ enabled })} aria-label="Cloud browser on" />
          {settings.enabled ? 'On' : 'Off'}
        </label>
        <FieldGrid>
          <Field>
            <FieldLabel htmlFor="cloud-access">Who may use it</FieldLabel>
            <Select items={ACCESS} value={settings.access} onValueChange={(access) => set({ access: access as CloudSettings['access'] })}>
              <SelectTrigger id="cloud-access"><SelectValue /></SelectTrigger>
              <SelectContent>{ACCESS.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}</SelectContent>
            </Select>
          </Field>
          <Field>
            <FieldLabel htmlFor="cloud-max">At most at the same time <InfoTip text="Browsers that run at once (1–10). A new start stops the one that was idle the longest (2 minutes or more); else the person waits." /></FieldLabel>
            <Input id="cloud-max" type="number" min={1} max={10} required value={settings.max_concurrent} onChange={(event) => set({ max_concurrent: number(event.target.value) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="cloud-idle">Idle stop (minutes) <InfoTip text="A browser without use for this long stops (2–120). Its sign-ins stay saved, and it starts again when the person or an agent needs it." /></FieldLabel>
            <Input id="cloud-idle" type="number" min={2} max={120} required value={settings.idle_minutes} onChange={(event) => set({ idle_minutes: number(event.target.value) })} />
          </Field>
          <Field>
            <FieldLabel htmlFor="cloud-ram">Memory per browser (MB) <InfoTip text="The most memory one browser may use (512–4096). When a page needs more, that tab crashes, not the server." /></FieldLabel>
            <Input id="cloud-ram" type="number" min={512} max={4096} step={128} required value={settings.memory_mb} onChange={(event) => set({ memory_mb: number(event.target.value) })} />
          </Field>
        </FieldGrid>
        {settings.access === 'list' ? (
          <div className="mt-4 flex flex-col gap-2">
            <FieldLabel htmlFor="cloud-people">Chosen people</FieldLabel>
            <ul className="m-0 flex list-none flex-wrap gap-2 p-0">
              {people.map((person) => (
                <li key={person.id} className="flex items-center gap-1 rounded-md bg-secondary px-2 py-1 text-sm">
                  {person.name || person.email}
                  <Button type="button" size="sm" variant="ghost" aria-label={`Remove ${person.email}`} onClick={() => setPeople(people.filter((other) => other.id !== person.id))}>×</Button>
                </li>
              ))}
            </ul>
            <Input id="cloud-people" placeholder="Search people by name or email" value={search} onChange={(event) => setSearch(event.target.value)} className="max-w-sm" />
            {search.trim() ? (
              <ul className="m-0 flex max-w-sm list-none flex-col p-0">
                {(found.data ?? []).slice(0, 6).filter((user) => !people.some((person) => person.id === user.id)).map((user) => (
                  <li key={user.id}>
                    <Button type="button" variant="ghost" size="sm" onClick={() => setPeople([...people, { id: user.id, name: user.display_name, email: user.email }])}>
                      Add {user.display_name} ({user.email})
                    </Button>
                  </li>
                ))}
              </ul>
            ) : null}
          </div>
        ) : null}
        <div className="mt-4 flex justify-end">
          <Button type="submit" disabled={save.isPending}>Save</Button>
        </div>
      </SettingsCard>
      <SettingsCard title="Running now" description="The browsers that run on this server now, with their memory and CPU time.">
        {view.browsers.length === 0 ? (
          <p className="m-0 text-sm text-muted-foreground">No cloud browser runs now.</p>
        ) : (
          <ul data-slot="cloud-browsers" className="-mx-2 m-0 flex list-none flex-col p-0">
            {view.browsers.map((browser) => (
              <li key={browser.user_id} className="flex flex-wrap items-center gap-3 rounded-md px-2 py-2 text-sm not-last:border-b not-last:border-border">
                <span className="min-w-0 flex-1 truncate font-medium">{browser.name || browser.email}</span>
                {browser.agent ? <span className="text-xs text-primary">agent working</span> : null}
                <span className="text-xs text-muted-foreground">{Math.round(browser.memory_bytes / 1_048_576)} MB · {(browser.cpu_usec / 1_000_000).toFixed(0)} s CPU</span>
                <span className="text-xs text-muted-foreground">since {new Date(browser.started_at).toLocaleTimeString()}</span>
              </li>
            ))}
          </ul>
        )}
      </SettingsCard>
    </form>
  )
}
