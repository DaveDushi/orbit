import { toast } from 'sonner'
import { heartbeatTimes, type AgentHeartbeat, type HeartbeatChange } from '@orbit/api/scheduled'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useHeartbeats, useSetHeartbeat } from '@/features/scheduled/api'
import { problemDetail } from '@/features/scheduled/problem'
import { whenLabel } from '@/features/scheduled/times'
import { useIsGuest } from '@/features/workspaces/permissions'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useAgentStatus } from './api'

const EVERY = [1, 2, 3, 4, 6, 8, 12]
const HOURS = Array.from({ length: 24 }, (_, hour) => hour)
const OUTCOME: Record<string, string> = { started: 'running', quiet: 'nothing to say', messaged: 'wrote to you', failed: 'failed' }

/**
 * Agentic → You → Heartbeat: per agent, one switch that lets it wake up on its own in the person's working hours and
 * write to them when something is worth it. Off until the person switches it on: each beat is a run they pay for.
 */
export function HeartbeatCard() {
  const { workspace } = useWorkspace()
  const guest = useIsGuest()
  const agent = useAgentStatus(!guest).data?.enabled === true
  const heartbeats = useHeartbeats(workspace.id, agent && !guest)
  const save = useSetHeartbeat(workspace.id)
  if (guest || !agent || !heartbeats.data) return null
  const change = (beat: AgentHeartbeat, value: HeartbeatChange) =>
    save.mutate({ agentUserId: beat.agent_user_id, change: value }, { onError: (error) => toast.error(problemDetail(error, 'The heartbeat could not be saved.')) })

  return (
    <SettingsCard
      title="Heartbeat"
      description="An agent with its heartbeat on wakes up on its own a few times a day in your working hours (your time zone). It looks at its follow-ups, your overdue and changed tasks, threads that wait for you and new mentions, and writes in your DM with it only when something is worth it; most beats end without a message. Each beat is a run with your permissions that counts like a message to it (your ChatGPT or the workspace's budget). Agents also set their own follow-ups: see them in Routines."
    >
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
            {beat.last_error ? <p className="text-xs text-destructive">{beat.last_error}</p> : null}
            {beat.enabled ? (
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-foreground">
                <HourSelect label="Every" suffix="h" value={beat.every_hours} options={EVERY} onChange={(every_hours) => change(beat, { every_hours })} />
                <HourSelect label="From" suffix=":00" value={beat.start_hour} options={HOURS} onChange={(start_hour) => change(beat, { start_hour, end_hour: Math.max(start_hour, beat.end_hour) })} />
                <HourSelect label="To" suffix=":00" value={beat.end_hour} options={HOURS.filter((hour) => hour >= beat.start_hour)} onChange={(end_hour) => change(beat, { end_hour })} />
                <label className="flex items-center gap-2">
                  <Switch checked={beat.weekends} onCheckedChange={(weekends) => change(beat, { weekends })} />
                  Weekends
                </label>
              </div>
            ) : null}
          </li>
        ))}
      </ul>
    </SettingsCard>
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
