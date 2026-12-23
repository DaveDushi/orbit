import { useState } from 'react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { Danger, People, TickCircle, User } from 'reicon-react'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { useConnectFlow, useMayManage } from './ConnectorDialog'
import { ConnectorLogo } from './ConnectorLogo'
import { allConnectors, ago, connectionOf, usePreviewState } from './preview'

const lower = (text: string) => text.charAt(0).toLowerCase() + text.slice(1)

/** The card under the agent's message: connect (or reconnect) in one tap, then the agent goes on in the thread. */
export function ConnectCard({ kind, connectorId, agentName = 'Donna' }: { kind: 'connect' | 'reconnect'; connectorId: string; agentName?: string }) {
  const state = usePreviewState()
  const connector = allConnectors(state).find((item) => item.id === connectorId)
  const connection = connectionOf(state, connectorId)
  const mayManage = useMayManage()
  const flow = useConnectFlow()
  const [skipped, setSkipped] = useState(false)
  if (!connector) return null

  const scope = connection?.scope ?? (connector.mode === 'team' ? 'team' : 'personal')
  const done = connection && connection.status !== 'expired'
  const blocked = scope === 'team' && !mayManage
  const frame = 'mt-1.5 flex max-w-[560px] min-w-0 gap-3 rounded-lg border bg-card p-3'

  if (done) {
    return (
      <div data-slot="connect-card" className={frame}>
        <ConnectorLogo logo={connector.logo} size={36} />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium"><TickCircle className="size-4 text-emerald-500" />{connector.name} {kind === 'reconnect' ? 'reconnected' : 'connected'} as {connection.account}</span>
          <span className="flex items-center gap-1.5 text-xs text-muted-foreground"><Spinner className="size-3" />{agentName} is going on with your request…</span>
          <Link to="/settings/connectors" className="text-xs text-muted-foreground underline-offset-2 hover:underline">{connection.scope === 'team' ? 'Team connection' : 'Only you'} · manage in Settings → Connectors</Link>
        </div>
      </div>
    )
  }
  if (skipped) {
    return <p className="mt-1 text-xs text-muted-foreground italic">Not now. {agentName} goes on without {connector.name}.</p>
  }

  const reconnect = kind === 'reconnect' || connection?.status === 'expired'
  return (
    <div data-slot="connect-card" className={frame}>
      <ConnectorLogo logo={connector.logo} size={36} />
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div className="flex flex-col gap-0.5">
          {reconnect ? (
            <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium"><Danger className="size-4 text-red-500" />{connector.name} signed Orbit out{connection?.endsAt ? ` ${ago(connection.endsAt)} ago` : ''}</span>
          ) : (
            <span className="text-[0.8125rem] font-medium">Connect {connector.name}</span>
          )}
          <span className="text-xs text-muted-foreground">
            Can: {lower(connector.reads[0])} · Asks you first: {lower(connector.asks[0])}
          </span>
          <span className="flex items-center gap-1 text-xs text-muted-foreground">
            {scope === 'team' ? <People className="size-3.5" /> : <User className="size-3.5" />}
            {scope === 'team' ? `Team account${connection ? ` (${connection.account})` : ''}: works for everyone` : 'Your own account: only for your requests'}
          </span>
        </div>
        {blocked ? (
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="outline" onClick={() => toast('Owners and admins got a note to reconnect it.')}>Ask an admin</Button>
            <span className="text-xs text-muted-foreground">Only owners and admins can {reconnect ? 'reconnect' : 'connect'} the team account.</span>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" onClick={() => flow.start(connector, scope)}>{reconnect ? 'Reconnect' : 'Connect'} {connector.name}</Button>
            {reconnect ? null : <Button size="sm" variant="ghost" onClick={() => setSkipped(true)}>Not now</Button>}
          </div>
        )}
      </div>
      {flow.element}
    </div>
  )
}
