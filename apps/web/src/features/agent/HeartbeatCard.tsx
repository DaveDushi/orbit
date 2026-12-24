import { toast } from 'sonner'
import { DAY_NAMES, heartbeatTimes, heartbeatWhy, toggleDay, type AgentHeartbeat, type HeartbeatChange } from '@orbit/api/scheduled'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { InfoTip } from '@/components/common/InfoTip'
import { Button } from '@/components/ui/button'
import { useHeartbeats, useSaveWorkDays, useSetHeartbeat, useSetHeartbeatDefault, useWorkDays } from '@/features/scheduled/api'
import { problemDetail } from '@/features/scheduled/problem'
import { whenLabel } from '@/features/scheduled/times'
import { useIsGuest } from '@/features/workspaces/permissions'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useAgentStatus } from './api'

const EVERY = [1, 2, 3, 4, 6, 8, 12]
const HOURS = Array.from({ length: 24 }, (_, hour) => hour)
const OUTCOME: Record<string, string> = { started: 'running', quiet: 'nothing to say', messaged: 'wrote to you', failed: 'failed' }

/**
 * Agents → Routines → Heartbeat: per agent, the switch of its check-ins in the person's working hours. On by default while
 * the person uses the agent (the server's rule); their own choice wins. Owners and admins also see the agent's
 * workspace default.
 */
export function HeartbeatCard() {
  const { workspace } = useWorkspace()
  const guest = useIsGuest()
  const agent = useAgentStatus(!guest).data?.enabled === true
  const heartbeats = useHeartbeats(workspace.id, agent && !guest)
  const save = useSetHeartbeat(workspace.id)
  const saveDefault = useSetHeartbeatDefault(workspace.id)
  if (guest || !agent || !heartbeats.data) return null
  const change = (beat: AgentHeartbeat, value: HeartbeatChange) =>
    save.mutate({ agentUserId: beat.agent_user_id, change: value }, { onError: (error) => toast.error(problemDetail(error, 'The heartbeat could not be saved.')) })

  return (
    <SettingsCard
      title="Heartbeat"
      description="An agent with its heartbeat on checks in on its own a few times a day in your working hours, on your work days (your time zone). A cheap model first looks at its follow-ups, your overdue and changed tasks, threads that wait for you, new mentions and (from your personal PA) your own mail, and decides whether there is something to do; only then does the agent work with your permissions or write in your DM with it. Most beats end without a message. It is on by default for your personal PA (the default agent, or the Team PA when the default agent cannot run for you) while you gave an agent work in the last 14 days; your own choice here always wins. Without your ChatGPT sign-in (or with the workspace budget used up) beats are skipped. Agents also set their own follow-ups: see them in Routines."
    >
      <WorkDaysRow />
      <ul className="-mx-2 flex flex-col">
        {heartbeats.data.map((beat) => (
          <li key={beat.agent_user_id} data-slot="heartbeat" className="flex flex-col gap-2 rounded-md px-2 py-3 not-last:border-b not-last:border-border">
            <label className="flex items-center justify-between gap-3 text-sm font-medium text-foreground">
              {beat.agent_name}
              <Switch aria-label={`Heartbeat of ${beat.agent_name}`} checked={beat.enabled} disabled={save.isPending} onCheckedChange={(enabled) => change(beat, { enabled })} />
            </label>
            <p className="text-xs text-muted-foreground">
              {heartbeatTimes(beat)} ({beat.time_zone})
              {beat.enabled && beat.next_beat_at ? ` · next ${whenLabel(beat.next_beat_at)}` : ''}
              {beat.last_beat_at ? ` · last ${whenLabel(beat.last_beat_at)}${beat.last_outcome ? `: ${OUTCOME[beat.last_outcome] ?? beat.last_outcome}` : ''}` : ''}
            </p>
            <p className="text-xs text-muted-foreground">
              {heartbeatWhy(beat)}
            </p>
            {beat.last_error ? <p className="text-xs text-destructive">{beat.last_error}</p> : null}
            {beat.enabled ? (
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-foreground">
                <HourSelect label="Every" suffix="h" value={beat.every_hours} options={EVERY} onChange={(every_hours) => change(beat, { every_hours })} />
                <HourSelect label="From" suffix=":00" value={beat.start_hour} options={HOURS} onChange={(start_hour) => change(beat, { start_hour, end_hour: Math.max(start_hour, beat.end_hour) })} />
                <HourSelect label="To" suffix=":00" value={beat.end_hour} options={HOURS.filter((hour) => hour >= beat.start_hour)} onChange={(end_hour) => change(beat, { end_hour })} />
              </div>
            ) : null}
            {beat.enabled && beat.personal ? (
              <label className="flex items-center gap-2 text-xs text-muted-foreground">
                <Switch size="sm" aria-label={`Include my mail in the heartbeat of ${beat.agent_name}`} checked={beat.include_mail} disabled={save.isPending} onCheckedChange={(include_mail) => change(beat, { include_mail })} />
                Include my mail
                <InfoTip text={`${beat.agent_name} also checks your own mailboxes in Mail (never shared ones): mails that wait for your answer, new unread mails and answers you promised, without newsletters and spam. It tells you only in your DM with it, once per mail in 12 hours.`} />
              </label>
            ) : null}
            {beat.can_set_default ? (
              <label className="flex items-center gap-2 text-xs text-muted-foreground">
                <Switch size="sm" aria-label={`Default heartbeat of ${beat.agent_name}`} checked={beat.default_on} disabled={saveDefault.isPending} onCheckedChange={(enabled) => saveDefault.mutate({ agentUserId: beat.agent_user_id, enabled }, { onError: (error) => toast.error(problemDetail(error, 'The default could not be saved.')) })} />
                On by default for everyone who uses {beat.agent_name}
                <InfoTip text="Owners and admins: when off, nobody gets this agent's heartbeat by default in this workspace; people can still switch it on for themselves." />
              </label>
            ) : null}
          </li>
        ))}
      </ul>
    </SettingsCard>
  )
}

/** The person's work days: one toggle per day, and back to their time zone's default. */
function WorkDaysRow() {
  const { workspace } = useWorkspace()
  const days = useWorkDays(workspace.id)
  const save = useSaveWorkDays(workspace.id)
  if (!days.data) return null
  const { days: chosen, default_days: defaults, is_default: isDefault, time_zone: zone } = days.data
  const set = (next: number[] | null) => save.mutate(next, { onError: (error) => toast.error(problemDetail(error, 'The work days could not be saved.')) })
  return (
    <div data-slot="work-days" className="mb-2 flex flex-wrap items-center gap-2 border-b border-border pb-3 text-sm text-foreground">
      <span className="flex items-center gap-1">
        Work days
        <InfoTip text="The days your heartbeats run, for every agent and workspace. The default comes from your time zone: Sunday to Thursday in Israel and most Gulf states, else Monday to Friday." />
      </span>
      <div role="group" aria-label="Work days" className="flex gap-1">
        {DAY_NAMES.map((name, day) => (
          <Button key={name} type="button" size="sm" variant={chosen.includes(day) ? 'default' : 'outline'} aria-pressed={chosen.includes(day)} disabled={save.isPending} className="h-7 w-11 px-0" onClick={() => set(toggleDay(chosen, day))}>
            {name}
          </Button>
        ))}
      </div>
      <span className="text-xs text-muted-foreground">
        {isDefault ? `Default for ${zone}` : 'Your choice'}
        {!isDefault ? (
          <> · <button type="button" className="underline underline-offset-2" onClick={() => set(null)}>Use the default ({defaults.map((day) => DAY_NAMES[day]).join(', ')})</button></>
        ) : null}
      </span>
    </div>
  )
}

function HourSelect({ label, suffix, value, options, onChange }: { label: string; suffix: string; value: number; options: number[]; onChange: (value: number) => void }) {
  const items = options.map((option) => ({ value: String(option), label: `${option}${suffix}` }))
  return (
    <label className="flex items-center gap-2">
      {label}
      <Select items={items} value={String(value)} onValueChange={(next) => next !== null && onChange(Number(next))}>
        <SelectTrigger size="sm" className="w-20" aria-label={label}><SelectValue /></SelectTrigger>
        <SelectContent>
          {items.map((item) => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
        </SelectContent>
      </Select>
    </label>
  )
}
