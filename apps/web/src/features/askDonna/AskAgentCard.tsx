import { toast } from 'sonner'
import { askAgentOf } from '@orbit/api/agent'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useAgentStatus, useAskAgents, useChooseAskAgent } from '@/features/agent/api'
import { useIsGuest } from '@/features/workspaces/permissions'
import { useWorkspace } from '@/features/workspaces/workspaceContext'

const AUTOMATIC = 'automatic'

/** Agents → Agents: which agent the person's Ask bar uses in this workspace (the bar has the same picker). */
export function AskAgentCard() {
  const { workspace } = useWorkspace()
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const view = useAskAgents(workspace.id, !guest && status?.enabled === true, status?.enabled === true && status.chatgpt.connected)
  const choose = useChooseAskAgent(workspace.id)
  if (guest || !view.data) return null
  const now = askAgentOf(view.data)
  const options = [
    { value: AUTOMATIC, label: 'Automatic', disabled: false },
    ...view.data.agents.map((agent) => ({ value: agent.user_id, label: agent.ready ? agent.name : `${agent.name} (${agent.reason})`, disabled: !agent.ready })),
  ]
  return (
    <SettingsCard title="Ask bar agent" description="The agent that the Ask bar at the bottom of each page asks, in this workspace. Automatic uses the default agent when it can run for you, else an agent that the workspace pays for.">
      <Field>
        <FieldLabel htmlFor="ask-agent">Agent</FieldLabel>
        <Select items={options} value={view.data.choice ?? AUTOMATIC} onValueChange={(value) => choose.mutate(value === AUTOMATIC || !value ? null : value, { onError: () => toast.error('Could not change the agent. Try again.') })}>
          <SelectTrigger id="ask-agent" className="w-full max-w-sm"><SelectValue /></SelectTrigger>
          <SelectContent>
            {options.map((option) => <SelectItem key={option.value} value={option.value} disabled={option.disabled}>{option.label}</SelectItem>)}
          </SelectContent>
        </Select>
        <FieldDescription>{now ? `The bar asks ${now.name} now.` : 'No agent can run for you now: connect ChatGPT above, or ask an owner or admin for a workspace agent.'}</FieldDescription>
      </Field>
    </SettingsCard>
  )
}
