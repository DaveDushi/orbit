import { toast } from 'sonner'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { FieldGrid } from '@/features/settings/components/SettingsParts'
import { useSaveTeamPA, useTeamPA } from '@/features/scheduled/api'
import { problemDetail } from '@/features/scheduled/problem'
import { whenLabel } from '@/features/scheduled/times'
import { useIsGuest } from '@/features/workspaces/permissions'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useAgentStatus } from './api'

const NONE = 'none'
const DEFAULT_CHANNEL = 'default'
const OUTCOME: Record<string, string> = { started: 'running', quiet: 'nothing to post', messaged: 'posted', failed: 'failed' }

/**
 * Agents → Agents → Team PA: owners and admins pick the agent for team items and its channel; members see who it is.
 * The default agent stays each person's personal PA.
 */
export function TeamPACard() {
  const { workspace } = useWorkspace()
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const view = useTeamPA(workspace.id, status?.enabled === true && !guest)
  const save = useSaveTeamPA(workspace.id)
  if (guest || status?.enabled !== true || !view.data) return null
  const pa = view.data
  const personal = status.name
  const description = `${personal} is each person's personal PA: their own tasks, direct messages, follow-ups and check-ins. The Team PA handles team items (unassigned, blocked and overdue team tasks, unanswered questions in public channels, team summaries) and posts in one team channel, once or twice a workday, with the permissions of the owner or admin who set it. When ${personal} cannot run for someone, the Team PA gives them their personal check-ins, so nobody gets two and nobody gets none. The roles split only work nobody asked for: the agent you mention, DM or reply to in its thread answers you itself, also in a team channel. It hands a job to the other agent only when you ask for that agent, or when it lacks the access the job needs (then the other one answers once, and never hands it back). The agents skip items the other one handled in the last 12 hours.`
  if (!pa.can_edit) {
    return (
      <SettingsCard title="Team PA" description={description}>
        <p className="text-sm text-muted-foreground">{pa.agent_name ? `${pa.agent_name} is the Team PA and posts in #${pa.conversation_name ?? 'general'}.` : `No Team PA: ${personal} is everyone's PA.`}</p>
      </SettingsCard>
    )
  }
  const change = (next: Partial<{ agent: string | null; channel: string | null; beats: number }>) => {
    const agent = next.agent !== undefined ? next.agent : pa.agent_user_id
    save.mutate(
      { agent_user_id: agent, conversation_id: next.channel !== undefined ? next.channel : pa.conversation_id, beats_per_day: next.beats ?? pa.beats_per_day },
      { onSuccess: () => toast(agent ? 'Team PA saved' : 'Team PA removed'), onError: (error) => toast.error(problemDetail(error, 'The Team PA could not be saved.')) },
    )
  }
  const agents = [{ value: NONE, label: 'None' }, ...pa.candidates.map((agent) => ({ value: agent.user_id, label: agent.name }))]
  const channels = [{ value: DEFAULT_CHANNEL, label: 'Default channel' }, ...pa.channels.map((channel) => ({ value: channel.id, label: `#${channel.name}` }))]
  const beats = [{ value: '1', label: 'Once (9:00)' }, { value: '2', label: 'Twice (9:00 and 14:00)' }]
  return (
    <SettingsCard title="Team PA" description={description}>
      <FieldGrid>
        <Field>
          <FieldLabel htmlFor="team-pa-agent">Agent</FieldLabel>
          <Select items={agents} value={pa.agent_user_id ?? NONE} onValueChange={(value) => change({ agent: !value || value === NONE ? null : value })}>
            <SelectTrigger id="team-pa-agent"><SelectValue /></SelectTrigger>
            <SelectContent>{agents.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}</SelectContent>
          </Select>
          {pa.candidates.length === 0 ? <FieldDescription>Create an agent in Agents first.</FieldDescription> : null}
        </Field>
        <Field>
          <FieldLabel htmlFor="team-pa-channel">Team channel</FieldLabel>
          <Select items={channels} value={pa.conversation_id ?? DEFAULT_CHANNEL} disabled={!pa.agent_user_id} onValueChange={(value) => change({ channel: !value || value === DEFAULT_CHANNEL ? null : value })}>
            <SelectTrigger id="team-pa-channel"><SelectValue /></SelectTrigger>
            <SelectContent>{channels.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}</SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel htmlFor="team-pa-beats">Team check-ins per workday</FieldLabel>
          <Select items={beats} value={String(pa.beats_per_day)} disabled={!pa.agent_user_id} onValueChange={(value) => change({ beats: Number(value) })}>
            <SelectTrigger id="team-pa-beats"><SelectValue /></SelectTrigger>
            <SelectContent>{beats.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}</SelectContent>
          </Select>
        </Field>
      </FieldGrid>
      {pa.agent_user_id ? (
        <p className="mt-3 text-xs text-muted-foreground">
          Runs as {pa.driver_name ?? 'a former member'}
          {pa.next_beat_at ? ` · next ${whenLabel(pa.next_beat_at)}` : ''}
          {pa.last_beat_at ? ` · last ${whenLabel(pa.last_beat_at)}${pa.last_outcome ? `: ${OUTCOME[pa.last_outcome] ?? pa.last_outcome}` : ''}` : ''}
        </p>
      ) : null}
      {pa.last_error ? <p className="mt-1 text-xs text-destructive">{pa.last_error}</p> : null}
    </SettingsCard>
  )
}
