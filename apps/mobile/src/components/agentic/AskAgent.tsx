import { View } from 'react-native'

import { askAgentOf } from '@orbit/api/agent'
import { SelectField } from '../settings/Fields'
import { Note, SettingsCard } from '../settings/Shell'
import { problemDetail } from '../../data/agentic'
import { useAgentStatus, useAskAgents, useChooseAskAgent } from '../../hooks/agent'
import { useIsGuest } from '../../orbit-context'

const AUTOMATIC = 'automatic'

/** The web's "Ask bar agent" card (Account settings → Ask bar): which agent Ask Donna uses in this workspace. */
export function AskAgentCard() {
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const view = useAskAgents(!guest && status?.enabled === true, status?.enabled === true && status.chatgpt.connected)
  const choose = useChooseAskAgent()
  if (guest || !view.data) return null
  const now = askAgentOf(view.data)
  const options = [{ value: AUTOMATIC, label: 'Automatic' }, ...view.data.agents.filter((agent) => agent.ready || agent.user_id === view.data.choice).map((agent) => ({ value: agent.user_id, label: agent.name }))]
  const waiting = view.data.agents.filter((agent) => !agent.ready)
  return (
    <SettingsCard title="Ask bar agent" description="The agent that Ask Donna asks, in this workspace. Automatic uses the default agent when it can run for you, else an agent that the workspace pays for.">
      <View className="gap-3">
        <SelectField label="Agent" value={view.data.choice ?? AUTOMATIC} options={options} onChange={(value) => choose.mutate(value === AUTOMATIC ? null : value)} description={now ? `Ask Donna asks ${now.name} now.` : 'No agent can run for you now.'} />
        {waiting.map((agent) => <Note key={agent.user_id}>{agent.name}: {agent.reason}</Note>)}
        {choose.isError ? <Note error>{problemDetail(choose.error, 'Could not change the agent.')}</Note> : null}
      </View>
    </SettingsCard>
  )
}
