import { Redirect, router, useLocalSearchParams } from 'expo-router'

import { AgentConnection } from '../agentic/AgentConnection'
import { Approvals } from '../agentic/Approvals'
import { AskAgentCard } from '../agentic/AskAgent'
import { HeartbeatCard } from '../agentic/Heartbeat'
import { AgentToolsCard } from '../agentic/AgentTools'
import { AgentMemory } from '../agentic/AgentMemory'
import { CloudBrowserCard } from '../agentic/CloudBrowser'
import { AgentsCard } from '../agentic/Agents'
import { InternetAccess } from '../agentic/AgentSandbox'
import { DefaultModelCard } from '../agentic/DefaultModel'
import { RoutinesSection } from '../agentic/Routines'
import { SkillsCard } from '../agentic/Skills'
import { TeamInstructions } from '../agentic/TeamInstructions'
import { TeamPACard } from '../agentic/TeamPA'
import { WorkspaceModelCard } from '../agentic/WorkspaceModel'
import { LineTabs } from './Fields'
import { SettingsShell, WORKSPACE_NAV } from './Shell'
import { agenticTabs, pickedTab } from '../../data/agentic'
import { useAgentStatus } from '../../hooks/agent'

/**
 * The one Agentic page, the web's with its tabs: You (the ChatGPT sign-in and memory), and with the team agent
 * Workspace, Agents, Routines and Skills (`agenticTabs`). The MCP setup and connected apps are on API & MCP
 * (`settings/api.tsx`): with the agent off this page has nothing else, so it opens that page. Each tab keeps its own
 * access check; the installation's default model is on Agents, as on the web (there is no Admin tab). `?tab=routines` opens a tab; `?tab=agents&agent=<id>` an agent's Internet access. Until the server says the agent is off, its tabs and cards show
 * (they load, or say they failed, with Retry).
 */
export function AgenticScreen() {
  const status = useAgentStatus()
  const agent = status.data?.enabled ?? null
  // `agent`: on the Agents tab, that agent's Internet access.
  const { tab, agent: internetOf } = useLocalSearchParams<{ tab?: string; agent?: string }>()
  const tabs = agenticTabs(agent)
  const section = pickedTab(tabs, tab)

  if (agent === false) return <Redirect href="/settings/api" />
  return (
    <SettingsShell title="Agentic" nav={WORKSPACE_NAV} refreshing={status.isRefetching} onRefresh={() => void status.refetch()}>
      {tabs.length > 1 ? <LineTabs label="Agentic" value={section} tabs={tabs} onChange={(next) => router.setParams({ tab: next })} /> : null}
      {section === 'you' ? (
        <>
          <AgentConnection />
          {agent ? <Approvals /> : null}
          {agent ? <AskAgentCard /> : null}
          {agent ? <HeartbeatCard /> : null}
          {agent ? <CloudBrowserCard /> : null}
          <AgentMemory />
        </>
      ) : null}
      {section === 'workspace' ? (
        <>
          <TeamInstructions />
          <WorkspaceModelCard />
          <TeamPACard />
          <AgentToolsCard />
        </>
      ) : null}
      {section === 'agents' && internetOf ? <InternetAccess agentId={internetOf} onBack={() => router.setParams({ agent: undefined })} /> : null}
      {section === 'agents' && !internetOf ? (
        <>
          <AgentsCard />
          <DefaultModelCard />
        </>
      ) : null}
      {section === 'routines' ? <RoutinesSection /> : null}
      {section === 'skills' ? <SkillsCard /> : null}
    </SettingsShell>
  )
}
