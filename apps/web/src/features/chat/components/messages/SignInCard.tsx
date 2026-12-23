import { useContext, useEffect, useState } from 'react'
import { Danger, People, TickCircle, User } from 'reicon-react'
import { mayAskAdmin, maySignIn, signedIn, signInEnded, signInPagePath, type SignInCard as Card } from '@orbit/api/agentSignIn'
import { catalogEntryFor, connectionFor, connectorLogo } from '@orbit/api/connectors'
import { Button } from '@/components/ui/button'
import { SIGN_IN_CHANNEL, SIGN_IN_RETURN_KEY } from '@/features/agentIntegrations/AgentSignInPage'
import { useConnectorCatalog, useConnectors } from '@/features/connectors/api'
import { ConnectorLogo } from '@/features/connectors/ConnectorLogo'
import { useMembers } from '@/features/workspaces/api'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useChatContext } from '../../api/chatContext'
import { useSendMessage } from '../../api/mutations'
import { useSentActions } from '../../api/queries'
import type { Message } from '../../api/types'

const lower = (text: string) => text.charAt(0).toLowerCase() + text.slice(1)

/**
 * The agent's Connect card under its message, for its driver only (others read the message): the service's logo, what
 * agents do with it, whose account it is, and one button. Connect opens the service's sign-in in a popup
 * (`/agent-sign-in`; a catalog card adds the connector first), and the card says "connected" once the server queued the
 * driver's run again. A driver who cannot connect it (the team's account, or a connector to add) gets Ask an admin: a
 * reply in the thread that mentions the owners and admins.
 */
export function SignInCard({ message, card }: { message: Message; card: Card }) {
  const workspaceId = useContext(WorkspaceContext)?.workspace.id ?? ''
  const { currentUserId } = useChatContext()
  const mine = maySignIn(card, currentUserId)
  const ask = mayAskAdmin(card, currentUserId)
  const sent = useSentActions(message.id, mine)
  const { refetch } = sent
  const connectors = useConnectors(workspaceId, mine || ask)
  const refetchConnectors = connectors.refetch
  const catalog = useConnectorCatalog(workspaceId, mine || ask)
  const members = useMembers(mine || ask ? workspaceId : null)
  const { send } = useSendMessage()
  const [asked, setAsked] = useState(false)

  // The popup's page tells every tab when it is done (the popup may lose its opener on the service's site).
  useEffect(() => {
    if (!mine) return
    const channel = new BroadcastChannel(SIGN_IN_CHANNEL)
    channel.onmessage = () => {
      void refetch()
      void refetchConnectors()
    }
    return () => channel.close()
  }, [mine, refetch, refetchConnectors])

  if (!workspaceId || (!mine && !ask)) return null
  const connector = connectors.data?.items.find((item) => item.id === card.integrationId || (card.catalogId !== null && item.catalog_id === card.catalogId))
  const entry = catalogEntryFor(catalog.data, card.catalogId ?? connector?.catalog_id, card.integration)
  const scope = connector ? connectionFor(connector).scope : entry ? (entry.connect_mode === 'team' ? 'team' : 'personal') : null
  const done = signedIn(sent.data)
  const ended = signInEnded(message.body)
  const logo = <ConnectorLogo logo={connectorLogo(entry?.id, card.integration)} size={36} />
  const frame = 'mt-1.5 flex max-w-[560px] min-w-0 gap-3 rounded-lg border bg-card p-3'

  if (done) {
    const account = connector ? connectionFor(connector).connection?.account : null
    return (
      <div data-slot="sign-in-card" className={frame}>
        {logo}
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium">
            <TickCircle className="size-4 shrink-0 text-emerald-500" />
            {card.integration} connected{account ? ` as ${account}` : ''}
          </span>
          <span className="text-xs text-muted-foreground">The agent goes on in this thread.</span>
        </div>
      </div>
    )
  }

  const open = () => {
    const path = signInPagePath(workspaceId, card, message.id)
    if (window.open(path, 'orbit-agent-sign-in', 'popup,width=520,height=720')) return
    // No popup (blocked): this tab signs in, and the page links back here.
    sessionStorage.setItem(SIGN_IN_RETURN_KEY, `${window.location.pathname}${window.location.search}`)
    window.location.assign(path)
  }
  const askAdmins = () => {
    const admins = (members.data ?? []).filter((member) => (member.role === 'Owner' || member.role === 'Admin') && member.id !== currentUserId)
    const mentions = admins.map((member) => `<@${member.id}>`).join(' ')
    const what = card.catalogId ? `add and connect **${card.integration}**` : `connect the team's **${card.integration}** account`
    send({ conversationId: message.conversationId, threadRootId: message.threadRootId ?? message.id, body: `${mentions} Could you ${what} for the agent? Settings → Agentic → Workspace, or the card above.`.trim() })
    setAsked(true)
  }

  return (
    <div data-slot="sign-in-card" className={frame}>
      {logo}
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div className="flex flex-col gap-0.5">
          {ended ? (
            <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium">
              <Danger className="size-4 shrink-0 text-red-500" />
              {card.integration}: the sign-in has ended
            </span>
          ) : (
            <span className="text-[0.8125rem] font-medium">{card.catalogId ? 'Add' : 'Connect'} {card.integration}</span>
          )}
          {entry ? (
            <span className="text-xs text-muted-foreground">
              Can: {lower(entry.reads[0])} · Asks you first: {lower(entry.asks[0])}
            </span>
          ) : null}
          {scope ? (
            <span className="flex items-center gap-1 text-xs text-muted-foreground">
              {scope === 'team' ? <People className="size-3.5" /> : <User className="size-3.5" />}
              {scope === 'team' ? 'The team’s account: it works for everyone' : 'Your own account: only for your requests'}
            </span>
          ) : null}
        </div>
        {mine ? (
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" onClick={open}>
              {ended ? 'Reconnect' : 'Connect'} {card.integration}
            </Button>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="outline" disabled={asked || members.isPending} onClick={askAdmins}>
              {asked ? 'Asked' : 'Ask an admin'}
            </Button>
            <span className="text-xs text-muted-foreground">Only owners and admins can {card.catalogId ? 'add it' : 'connect the team’s account'}.</span>
          </div>
        )}
      </div>
    </div>
  )
}
