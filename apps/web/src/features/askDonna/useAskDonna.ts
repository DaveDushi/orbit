import { useReducer } from 'react'
import { useLocation } from 'react-router'
import { toast } from 'sonner'
import { askAgentOf, type AskAgent } from '@orbit/api/agent'
import { useAgentStatus, useAskAgents, useChooseAskAgent } from '@/features/agent/api'
import { useOpenDm, useSendMessage } from '@/features/chat/api/mutations'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useIsGuest } from '@/features/workspaces/permissions'
import { pageContextFor, usePageItem, type PageContext } from './pageContext'
import { closedPanel, panelIn, panelReducer, type PanelState } from './panelState'

export interface AskDonna {
  /** The agent's name, which the bar and the panel show. */
  name: string
  /** The agent the bar uses (the other member of the DM). */
  agentUserId: string
  /** Every agent the person may use, with whether it can run for them; the picker shows it when there are two or more. */
  agents: AskAgent[]
  /** The person's own choice in this workspace; `null`: automatic. */
  choice: string | null
  /** Chooses the bar's agent (`null`: automatic); remembered per person and workspace. */
  choose: (agentUserId: string | null) => void
  /** Where the person is now; `null` in Chat, where the bar and the panel do not show. */
  context: PageContext | null
  panel: PanelState
  /** Sends `text` (if any) to the DM with the agent and opens the panel; the files go to the panel's composer. */
  ask: (text: string, files?: File[]) => Promise<boolean>
  close: () => void
  filesTaken: () => void
  busy: boolean
}

/**
 * The Ask bar and its panel, for members of a workspace where the agent is on and an agent can run for them: the
 * server picks it (their choice, else the default agent with their ChatGPT sign-in, else a workspace-paid agent, so a
 * person without ChatGPT needs no setup). `null` for a guest (who cannot use the agent), without the agent and when no
 * agent can run; that also closes an open panel. The conversation is the person's DM with that agent, so it is the
 * same one as in Chat.
 */
export function useAskDonna(): AskDonna | null {
  const { workspace } = useWorkspace()
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const agents = useAskAgents(workspace.id, !guest && status?.enabled === true, status?.enabled === true && status.chatgpt.connected).data
  const choose = useChooseAskAgent(workspace.id)
  const agent = askAgentOf(agents)
  const { pathname } = useLocation()
  const item = usePageItem()
  const [state, dispatch] = useReducer(panelReducer, closedPanel)
  const openDm = useOpenDm()
  const { send } = useSendMessage()
  const panel = panelIn(state, workspace.id, agent?.user_id ?? null)
  const context = pageContextFor(pathname, item)

  if (guest || !status?.enabled || !agent || !agents) {
    // closed now, so a new connection shows the bar without the old panel
    if (state.open) dispatch({ type: 'close' })
    return null
  }
  const agentUserId = agent.user_id

  async function conversation(): Promise<string | null> {
    if (panel.conversationId) return panel.conversationId
    try {
      return (await openDm.mutateAsync([agentUserId])).id
    } catch {
      toast.error(`Could not open your conversation with ${agent?.name ?? 'the agent'}. Try again.`)
      return null
    }
  }

  return {
    name: agent.name,
    agentUserId,
    agents: agents.agents,
    choice: agents.choice,
    choose: (next) => choose.mutate(next, { onError: () => toast.error('Could not change the agent. Try again.') }),
    context,
    panel,
    busy: openDm.isPending,
    ask: async (text, files = []) => {
      const id = await conversation()
      if (!id) return false
      const body = text.trim()
      if (body) send({ conversationId: id, body, pageContext: context })
      dispatch({ type: 'open', workspaceId: workspace.id, agentUserId, conversationId: id, files })
      return true
    },
    close: () => dispatch({ type: 'close' }),
    filesTaken: () => dispatch({ type: 'filesTaken' }),
  }
}
