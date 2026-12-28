import { View } from 'react-native'

import { SelectField } from '../settings/Fields'
import { Note, SettingsCard } from '../settings/Shell'
import { problemDetail, whenLabel } from '../../data/agentic'
import { useAgentStatus, useSaveTeamPA, useTeamPA } from '../../hooks/agent'
import { useIsGuest } from '../../orbit-context'
import { Text } from '../../ui'

const NONE = 'none'
const DEFAULT_CHANNEL = 'default'
const OUTCOME: Record<string, string> = { started: 'running', quiet: 'nothing to post', messaged: 'posted', failed: 'failed' }

/** The web's Agents → Agents → Team PA: owners and admins pick the agent for team items and its channel. */
export function TeamPACard() {
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const view = useTeamPA(status?.enabled === true && !guest)
  const save = useSaveTeamPA()
  if (guest || status?.enabled !== true || !view.data) return null
  const pa = view.data
  const personal = status.name
  const description = `${personal} is each person's personal PA: their own tasks, direct messages, follow-ups and check-ins. The Team PA handles team items (unassigned, blocked and overdue team tasks, unanswered questions in public channels, team summaries) and posts in one team channel, once or twice a workday, with the permissions of the owner or admin who set it. When ${personal} cannot run for someone, the Team PA gives them their personal check-ins, so nobody gets two and nobody gets none. The roles split only work nobody asked for: the agent you mention, DM or reply to in its thread answers you itself, also in a team channel. It hands a job to the other agent only when you ask for that agent, or when it lacks the access the job needs (then the other one answers once, and never hands it back). The agents skip items the other one handled in the last 12 hours.`
  if (!pa.can_edit) {
    return (
      <SettingsCard title="Team PA" description={description}>
        <Note>{pa.agent_name ? `${pa.agent_name} is the Team PA and posts in #${pa.conversation_name ?? 'general'}.` : `No Team PA: ${personal} is everyone's PA.`}</Note>
      </SettingsCard>
    )
  }
  const change = (next: Partial<{ agent: string | null; channel: string | null; beats: number }>) =>
    save.mutate({
      agent_user_id: next.agent !== undefined ? next.agent : pa.agent_user_id,
      conversation_id: next.channel !== undefined ? next.channel : pa.conversation_id,
      beats_per_day: next.beats ?? pa.beats_per_day,
    })
  return (
    <SettingsCard title="Team PA" description={description}>
      <View className="gap-3">
        <SelectField label="Agent" value={pa.agent_user_id ?? NONE} options={[{ value: NONE, label: 'None' }, ...pa.candidates.map((agent) => ({ value: agent.user_id, label: agent.name }))]} onChange={(value) => change({ agent: value === NONE ? null : value })} description={pa.candidates.length === 0 ? 'Create an agent in Agents first.' : undefined} />
        {pa.agent_user_id ? (
          <>
            <SelectField label="Team channel" value={pa.conversation_id ?? DEFAULT_CHANNEL} options={[{ value: DEFAULT_CHANNEL, label: 'Default channel' }, ...pa.channels.map((channel) => ({ value: channel.id, label: `#${channel.name}` }))]} onChange={(value) => change({ channel: value === DEFAULT_CHANNEL ? null : value })} />
            <SelectField label="Team check-ins per workday" value={String(pa.beats_per_day)} options={[{ value: '1', label: 'Once (9:00)' }, { value: '2', label: 'Twice (9:00 and 14:00)' }]} onChange={(value) => change({ beats: Number(value) })} />
            <Text className="text-[12px] leading-[17px] text-muted-foreground">
              Runs as {pa.driver_name ?? 'a former member'}
              {pa.next_beat_at ? ` · next ${whenLabel(pa.next_beat_at)}` : ''}
              {pa.last_beat_at ? ` · last ${whenLabel(pa.last_beat_at)}${pa.last_outcome ? `: ${OUTCOME[pa.last_outcome] ?? pa.last_outcome}` : ''}` : ''}
            </Text>
          </>
        ) : null}
        {pa.last_error ? <Note error>{pa.last_error}</Note> : null}
        {save.isError ? <Note error>{problemDetail(save.error, 'The Team PA could not be saved.')}</Note> : null}
      </View>
    </SettingsCard>
  )
}
