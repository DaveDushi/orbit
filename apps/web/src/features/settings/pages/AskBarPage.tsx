import { AskAgentCard } from '@/features/askDonna/AskAgentCard'
import { useAgentStatus } from '@/features/agent/api'

/** Account settings → Ask bar: the person's own choice of agent for the Ask bar (it was on Settings → Agents). */
export function AskBarPage() {
  return useAgentStatus().data?.enabled === true ? <AskAgentCard /> : null
}
