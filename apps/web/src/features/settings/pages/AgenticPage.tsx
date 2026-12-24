import { Navigate, Outlet, useLocation, useNavigate } from 'react-router'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { AgentPage } from '@/features/agent/AgentPage'
import { AgentsPage } from '@/features/agent/AgentsPage'
import { BrowserSitesCard } from '@/features/agent/BrowserSitesCard'
import { CloudBrowserCard } from '@/features/cloudBrowser/CloudBrowserCard'
import { ApprovalsPage } from '@/features/agent/ApprovalsPage'
import { AskAgentCard } from '@/features/askDonna/AskAgentCard'
import { DefaultModelCard } from '@/features/agent/DefaultModelCard'
import { HeartbeatCard } from '@/features/agent/HeartbeatCard'
import { InternetAccessPage } from '@/features/agent/InternetAccessPage'
import { MemoryPage } from '@/features/agent/MemoryPage'
import { RoutinesPage } from '@/features/agent/RoutinesPage'
import { SkillsPage } from '@/features/agent/SkillsPage'
import { TeamInstructionsPage } from '@/features/agent/TeamInstructionsPage'
import { TeamPACard } from '@/features/agent/TeamPACard'
import { WorkspaceModelCard } from '@/features/agent/WorkspaceModelCard'
import { useAgentStatus } from '@/features/agent/api'
import { AGENTIC_TABS, agenticTabsView } from '../settingsNav'

/** The page's sections, as tabs. One tab needs no bar. Each section keeps the access check it always had. */
export function AgenticTabs() {
  const { pathname, search, hash } = useLocation()
  const navigate = useNavigate()
  const status = useAgentStatus()
  // The answer decides the tabs, so a redirect must wait for it.
  if (status.isPending) return null
  const { tabs, current, redirect } = agenticTabsView(AGENTIC_TABS, status.data?.enabled ?? null, pathname, search)
  if (redirect) return <Navigate to={{ pathname: redirect, search, hash }} replace />
  if (tabs.length < 2 || !current || !tabs.includes(current)) return <Outlet />
  return (
    <Tabs className="gap-5" value={current.to} onValueChange={(to) => void navigate(to as string)}>
      <TabsList variant="line" className="sticky top-0 z-10 min-h-10 w-full justify-start gap-1.5 border-b bg-background group-data-horizontal/tabs:h-auto">
        {tabs.map((tab) => <TabsTrigger key={tab.to} value={tab.to} className="h-7 flex-none px-2.5 text-[0.8125rem]">{tab.label}</TabsTrigger>)}
      </TabsList>
      <TabsContent value={current.to} className="flex min-w-0 flex-col gap-6"><Outlet /></TabsContent>
    </Tabs>
  )
}

/**
 * Agents → Agents: the workspace's agents, the default one first (every member reads them, owners and admins manage
 * them), the Ask bar's agent, the Team PA and the team instructions that every agent follows.
 */
export function AgenticAgents() {
  if (useAgentStatus().data?.enabled !== true) return null
  return (
    <>
      <AgentsPage />
      <AskAgentCard />
      <TeamPACard />
      <TeamInstructionsPage />
    </>
  )
}

/** One agent's Internet access (rules, pending requests, log): opened from its row on the Agents tab. */
export function AgenticInternetAccess() {
  return useAgentStatus().data?.enabled === true ? <InternetAccessPage /> : null
}

/** Routines: the person's heartbeat (check-ins), their own routines, and every routine of the workspace for owners and admins. */
export function AgenticRoutines() {
  if (useAgentStatus().data?.enabled !== true) return null
  return (
    <>
      <HeartbeatCard />
      <RoutinesPage />
    </>
  )
}

/** Skills: owners and admins add them and turn each one on per agent; others see only a note. */
export function AgenticSkills() {
  return useAgentStatus().data?.enabled === true ? <SkillsPage /> : null
}

/**
 * Models & billing: who pays for runs and which model answers. The person's ChatGPT sign-in (it pays for the runs they
 * start; it says when the status fails to load), the workspace's Anthropic key with its budget and use (owners and
 * admins), and the installation's default and heartbeat check models (installation admins).
 */
export function AgenticModels() {
  const agent = useAgentStatus().data?.enabled ?? null
  if (agent === false) return null
  return (
    <>
      <AgentPage />
      {agent ? <WorkspaceModelCard /> : null}
      {agent ? <DefaultModelCard /> : null}
    </>
  )
}

/** Safety: how often agents ask the person (approvals, Never ask, Always allow), and the sites and browser they may use. */
export function AgenticSafety() {
  if (useAgentStatus().data?.enabled !== true) return null
  return (
    <>
      <ApprovalsPage />
      <BrowserSitesCard />
      <CloudBrowserCard />
    </>
  )
}

/** Memory: what one agent remembers in this workspace, for the team and for the person. */
export function AgenticMemory() {
  return useAgentStatus().data?.enabled === true ? <MemoryPage /> : null
}
