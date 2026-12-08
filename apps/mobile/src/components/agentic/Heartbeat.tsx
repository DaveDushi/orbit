import { View } from 'react-native'
import { heartbeatTimes, type AgentHeartbeat, type HeartbeatChange } from '@orbit/api/scheduled'

import { SelectField } from '../settings/Fields'
import { Note, SettingsCard, SettingsRow, Toggle } from '../settings/Shell'
import { problemDetail, whenLabel } from '../../data/agentic'
import { useAgentStatus, useHeartbeats, useSetHeartbeat, useSetHeartbeatDefault } from '../../hooks/agent'
import { useIsGuest } from '../../orbit-context'
import { Text } from '../../ui'

const EVERY = [1, 2, 3, 4, 6, 8, 12]
const HOURS = Array.from({ length: 24 }, (_, hour) => hour)
const OUTCOME: Record<string, string> = { started: 'running', quiet: 'nothing to say', messaged: 'wrote to you', failed: 'failed' }

const DESCRIPTION =
  'An agent with its heartbeat on checks in on its own a few times a day in your working hours (your time zone). A cheap model first looks at its follow-ups, your overdue and changed tasks, threads that wait for you and new mentions, and decides whether there is something to do; only then does the agent work with your permissions or write in your DM with it. Most beats end without a message. It is on by default for agents you gave work in the last 14 days, and off after 14 days without; your own choice here always wins. Without your ChatGPT sign-in (or with the workspace budget used up) beats are skipped. Agents also set their own follow-ups: see them in Routines.'

/** The web's Agentic → You → Heartbeat: per agent, the switch and its hours (on by default while the person uses it), and the workspace default for owners and admins. */
export function HeartbeatCard() {
  const guest = useIsGuest()
  const agent = useAgentStatus(!guest).data?.enabled === true
  const heartbeats = useHeartbeats(agent && !guest)
  const save = useSetHeartbeat()
  const saveDefault = useSetHeartbeatDefault()
  if (guest || !agent || !heartbeats.data) return null
  const change = (beat: AgentHeartbeat, value: HeartbeatChange) => save.mutate({ agentUserId: beat.agent_user_id, change: value })
  return (
    <SettingsCard title="Heartbeat" description={DESCRIPTION} flush>
      {heartbeats.data.map((beat, index) => (
        <SettingsRow key={beat.agent_user_id} first={index === 0}>
          <View className="flex-1 min-w-0 gap-2">
            <View className="flex-row items-center justify-between gap-3">
              <Text className="flex-1 text-[14px] font-medium text-foreground">{beat.agent_name}</Text>
              <Toggle label={`Heartbeat of ${beat.agent_name}`} value={beat.enabled} disabled={save.isPending} onChange={(enabled) => change(beat, { enabled })} />
            </View>
            <Text className="text-[12px] leading-[17px] text-muted-foreground">
              {heartbeatTimes(beat)} ({beat.time_zone})
              {beat.enabled && beat.next_beat_at ? ` · next ${whenLabel(beat.next_beat_at)}` : ''}
              {beat.last_beat_at ? ` · last ${whenLabel(beat.last_beat_at)}${beat.last_outcome ? `: ${OUTCOME[beat.last_outcome] ?? beat.last_outcome}` : ''}` : ''}
            </Text>
            <Text className="text-[12px] leading-[17px] text-muted-foreground">
              {beat.source === 'user' ? 'Your choice.' : beat.enabled ? 'On by default because you use this agent.' : beat.default_on ? 'Off by default: you have not given this agent work in the last 14 days.' : 'Off by default in this workspace.'}
            </Text>
            {beat.last_error ? <Note error>{beat.last_error}</Note> : null}
            {beat.enabled ? (
              <View className="gap-3">
                <SelectField label="Every" value={String(beat.every_hours)} options={EVERY.map((hours) => ({ value: String(hours), label: `${hours} h` }))} onChange={(value) => change(beat, { every_hours: Number(value) })} />
                <SelectField label="From" value={String(beat.start_hour)} options={HOURS.map((hour) => ({ value: String(hour), label: `${hour}:00` }))} onChange={(value) => change(beat, { start_hour: Number(value), end_hour: Math.max(Number(value), beat.end_hour) })} />
                <SelectField label="To" value={String(beat.end_hour)} options={HOURS.filter((hour) => hour >= beat.start_hour).map((hour) => ({ value: String(hour), label: `${hour}:00` }))} onChange={(value) => change(beat, { end_hour: Number(value) })} />
                <View className="flex-row items-center justify-between gap-3">
                  <Text className="text-[14px] text-foreground">Weekends</Text>
                  <Toggle label="Weekends" value={beat.weekends} onChange={(weekends) => change(beat, { weekends })} />
                </View>
              </View>
            ) : null}
            {beat.can_set_default ? (
              <View className="flex-row items-center justify-between gap-3">
                <Text className="flex-1 text-[12px] leading-[17px] text-muted-foreground">On by default for everyone who uses {beat.agent_name} (owners and admins; people can still switch it on for themselves)</Text>
                <Toggle label={`Default heartbeat of ${beat.agent_name}`} value={beat.default_on} disabled={saveDefault.isPending} onChange={(enabled) => saveDefault.mutate({ agentUserId: beat.agent_user_id, enabled })} />
              </View>
            ) : null}
          </View>
        </SettingsRow>
      ))}
      {save.isError ? <View className="px-4 pb-3"><Note error>{problemDetail(save.error, 'The heartbeat could not be saved.')}</Note></View> : null}
    </SettingsCard>
  )
}
