import { Redirect, router, useLocalSearchParams } from 'expo-router'

import { AgentConnection } from '../agentic/AgentConnection'
import { Approvals } from '../agentic/Approvals'
import { HeartbeatCard } from '../agentic/Heartbeat'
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
import { HuddleVoiceUsageCard } from '../agentic/HuddleVoiceUsage'
import { LineTabs } from './Fields'
import { SettingsShell, WORKSPACE_NAV } from './Shell'
import { agenticTabs, pickedTab } from '../../data/agentic'
import { useAgentStatus } from '../../hooks/agent'

/**
 * The web's Settings → Agents with its tabs (`agenticTabs`, `.ai/agentic-settings.md`): Agents (with the Ask bar
 * agent, Team PA and team instructions), Routines (with the heartbeat), Skills, Models (the ChatGPT
 * sign-in, the workspace key, the default model), Safety (approvals, cloud browser) and Memory. The MCP setup and
 * connected apps are on API & MCP (`settings/api.tsx`): with the agent off this page has nothing, so it opens that page.
 * Each tab keeps its own access check. `?tab=routines` opens a tab (the old `you` and `workspace` open their new
 * place); `?tab=agents&agent=<id>` an agent's Internet access. Until the server says the agent is off, its tabs and
 * cards show (they load, or say they failed, with Retry).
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
    <SettingsShell title="Agents" nav={WORKSPACE_NAV} refreshing={status.isRefetching} onRefresh={() => void status.refetch()}>
      <LineTabs label="Agents" value={section} tabs={tabs} onChange={(next) => router.setParams({ tab: next })} />
      {section === 'agents' && internetOf ? <InternetAccess agentId={internetOf} onBack={() => router.setParams({ agent: undefined })} /> : null}
      {section === 'agents' && !internetOf ? (
        <>
          <AgentsCard />
          <TeamPACard />
          <TeamInstructions />
        </>
      ) : null}
      {section === 'routines' ? (
        <>
          {agent ? <HeartbeatCard /> : null}
          <RoutinesSection />
        </>
      ) : null}
      {section === 'skills' ? <SkillsCard /> : null}
      {section === 'models' ? (
        <>
          <AgentConnection />
          <WorkspaceModelCard />
          <DefaultModelCard />
          {agent ? <HuddleVoiceUsageCard /> : null}
        </>
      ) : null}
      {section === 'safety' ? (
        <>
          {agent ? <Approvals /> : null}
          {agent ? <CloudBrowserCard /> : null}
        </>
      ) : null}
      {section === 'memory' ? <AgentMemory /> : null}
    </SettingsShell>
  )
}
