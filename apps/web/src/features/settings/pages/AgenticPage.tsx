import { Link, Navigate, Outlet, useLocation, useNavigate } from 'react-router'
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
import { AgentToolsPage } from '@/features/agentIntegrations/AgentToolsPage'
import { OAuthConnections } from '@/features/auth/components/OAuthConnections'
import { McpSetup } from '../components/McpSetup'
import { AGENTIC_TABS, agenticTabsView } from '../settingsNav'

/** The page's sections, as tabs. One tab needs no bar. Each section keeps the access check it always had. */
export function AgenticTabs() {
  const { pathname, search, hash } = useLocation()
  const navigate = useNavigate()
  const status = useAgentStatus()
  // The answer decides the tabs, so a redirect must wait for it.
  if (status.isPending) return null
  const { tabs, current, redirect } = agenticTabsView(AGENTIC_TABS, status.data?.enabled ?? null, pathname)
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
 * The You tab: the person's ChatGPT sign-in, how often the agent asks them (approvals), the Ask bar's agent, the
 * agents' heartbeat and memory. With the agent off it redirects to API & MCP (`agenticTabsView`).
 */
export function AgenticYou() {
  // AgentPage says when the status fails to load; ApprovalsPage and MemoryPage need the agent.
  const agent = useAgentStatus().data?.enabled ?? null
  if (agent === false) return null
  return (
    <>
      <AgentPage />
      {agent ? <ApprovalsPage /> : null}
      {agent ? <AskAgentCard /> : null}
      {agent ? <HeartbeatCard /> : null}
      {agent ? <BrowserSitesCard /> : null}
      {agent ? <CloudBrowserCard /> : null}
      {agent ? <MemoryPage /> : null}
    </>
  )
}

/**
 * Account settings → Agentic: the agent's ChatGPT sign-in and memory (when the server runs it), and the person's MCP
 * clients. The workspace's API & MCP page shows the same MCP cards next to its API tokens.
 */
export function AgenticAccount() {
  const agent = useAgentStatus().data?.enabled === true
  return (
    <>
      {agent ? <AgentPage /> : null}
      <McpSetup tokens={<>
        A client that cannot sign in with OAuth can send an API token with selected permissions instead. A workspace admin creates it in{' '}
        <Link to="/settings/api" className="text-foreground underline underline-offset-2">Settings → API & MCP</Link>.
      </>} />
      <OAuthConnections />
      {agent ? <MemoryPage /> : null}
    </>
  )
}

/**
 * The team's instructions, which every member reads, the workspace model key (owners and admins), the Team PA, and the tools,
 * which only `integrations.manage` sees.
 */
export function AgenticWorkspace() {
  return (
    <>
      <TeamInstructionsPage />
      {useAgentStatus().data?.enabled === true ? <WorkspaceModelCard /> : null}
      <TeamPACard />
      <AgentToolsPage />
    </>
  )
}

/**
 * The workspace's agents, the default one first: every member reads them, owners and admins manage them. Below them,
 * installation admins set the default model of every agent that keeps Default.
 */
export function AgenticAgents() {
  if (useAgentStatus().data?.enabled !== true) return null
  return (
    <>
      <AgentsPage />
      <DefaultModelCard />
    </>
  )
}

/** One agent's Internet access (rules, pending requests, log): opened from its row on the Agents tab. */
export function AgenticInternetAccess() {
  return useAgentStatus().data?.enabled === true ? <InternetAccessPage /> : null
}

/** Routines: the person's own, and every routine of the workspace for owners and admins. */
export function AgenticRoutines() {
  return useAgentStatus().data?.enabled === true ? <RoutinesPage /> : null
}

/** Skills: owners and admins add them and turn each one on per agent; others see only a note. */
export function AgenticSkills() {
  return useAgentStatus().data?.enabled === true ? <SkillsPage /> : null
}
