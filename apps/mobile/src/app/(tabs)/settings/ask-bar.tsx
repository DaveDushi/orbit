import { AskAgentCard } from '../../../components/agentic/AskAgent'
import { ACCOUNT_NAV, SettingsShell } from '../../../components/settings/Shell'
import { useAgentStatus } from '../../../hooks/agent'

/** The web's Account settings → Ask bar: which agent Ask Donna asks for this person (it was on Agents → Agents). */
export default function AskBarScreen() {
  const status = useAgentStatus()
  return (
    <SettingsShell title="Account settings" nav={ACCOUNT_NAV} refreshing={status.isRefetching} onRefresh={() => void status.refetch()}>
      <AskAgentCard />
    </SettingsShell>
  )
}
