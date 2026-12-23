import { useContext, useState, type ReactNode } from 'react'
import { cn } from 'cn'
import { toast } from 'sonner'
import { Danger, Eye, Lock, People, TickCircle, User } from 'reicon-react'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { ConnectorLogo } from './ConnectorLogo'
import { ago, connectionOf, PREVIEW_AGENTS, previewActions, usePreviewState, type Connection, type ConnectionScope, type Connector } from './preview'

/** PROTOTYPE. Owners and admins may connect a team account. */
export function useMayManage(): boolean {
  const role = useContext(WorkspaceContext)?.workspace.role
  return role === 'owner' || role === 'admin'
}

/** The status line of a connection: a dot and a few words. */
export function ConnectionStatus({ connection, className }: { connection: Connection; className?: string }) {
  const tone = connection.status === 'ok' ? 'bg-emerald-500' : connection.status === 'expiring' ? 'bg-amber-500' : 'bg-red-500'
  const text = connection.status === 'ok' ? 'Working' : connection.status === 'expiring' ? `Sign-in ends in ${ago(connection.endsAt ?? 0)}` : 'Signed out'
  return (
    <span className={cn('inline-flex items-center gap-1.5 text-xs', connection.status === 'expired' ? 'text-red-500' : connection.status === 'expiring' ? 'text-amber-600 dark:text-amber-400' : 'text-muted-foreground', className)}>
      <span className={cn('size-2 rounded-full', tone)} />
      {text}
    </span>
  )
}

export function ScopeBadge({ scope }: { scope: ConnectionScope }) {
  return (
    <Badge variant="secondary" className="gap-1 font-normal">
      {scope === 'team' ? <People /> : <User />}
      {scope === 'team' ? 'Team' : 'Only you'}
    </Badge>
  )
}

export function AgentMark({ agentId, size = 'size-6' }: { agentId: string; size?: string }) {
  const agent = PREVIEW_AGENTS.find((item) => item.id === agentId)
  if (!agent) return null
  return <span title={agent.name} className={cn('flex shrink-0 items-center justify-center rounded-full text-[0.625rem] font-semibold text-white ring-2 ring-card', agent.color, size)}>{agent.name.charAt(0)}</span>
}

/**
 * The connect flow of the prototype: the service's own sign-in page (a mock of the popup that OAuth opens), then the
 * connection. `onDone` runs after Allow.
 */
export function useConnectFlow() {
  const [pending, setPending] = useState<{ connector: Connector; scope: ConnectionScope; onDone?: () => void } | null>(null)
  const start = (connector: Connector, scope: ConnectionScope, onDone?: () => void) => setPending({ connector, scope, onDone })
  const element = pending ? (
    <ConsentWindow
      connector={pending.connector}
      scope={pending.scope}
      onClose={() => setPending(null)}
      onAllow={() => {
        previewActions.connect(pending.connector, pending.scope)
        pending.onDone?.()
        setPending(null)
        toast(`${pending.connector.name} is connected.`)
      }}
    />
  ) : null
  return { start, element }
}

/** A mock of the service's sign-in popup (in the product this is the service's real page, in a popup or the in-app browser). */
function ConsentWindow({ connector, scope, onClose, onAllow }: { connector: Connector; scope: ConnectionScope; onClose: () => void; onAllow: () => void }) {
  const host = connector.custom && connector.url ? new URL(connector.url).host : `accounts.${connector.publisher.toLowerCase().replace(/\s+/g, '')}.com`
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent className="gap-0 overflow-hidden bg-white p-0 text-zinc-900 sm:max-w-md" showCloseButton={false}>
        <div className="flex items-center gap-2 border-b border-zinc-200 bg-zinc-100 px-3 py-2 text-xs text-zinc-500">
          <span className="flex gap-1"><span className="size-2.5 rounded-full bg-zinc-300" /><span className="size-2.5 rounded-full bg-zinc-300" /><span className="size-2.5 rounded-full bg-zinc-300" /></span>
          <span className="flex min-w-0 flex-1 items-center gap-1 rounded-md bg-white px-2 py-1"><Lock className="size-3 shrink-0" /><span className="truncate">{host}/oauth/authorize</span></span>
          <span className="rounded bg-amber-100 px-1.5 py-0.5 text-[0.625rem] font-medium text-amber-800">Mock</span>
        </div>
        <div className="flex flex-col items-center gap-4 px-6 pt-6 pb-5 text-center">
          <div className="flex items-center gap-3">
            <ConnectorLogo logo={connector.logo} size={44} />
            <span className="text-zinc-400">⇄</span>
            <img src="/logo.svg" alt="" className="size-11 rounded-[22%] bg-zinc-900 p-2" />
          </div>
          <div>
            <DialogTitle className="text-base font-semibold text-zinc-900">Orbit wants to use your {connector.name} {scope === 'team' ? 'team account' : 'account'}</DialogTitle>
            <DialogDescription className="mt-1 text-[0.8125rem] text-zinc-500">Signed in as {scope === 'team' ? 'team@wellrox.com' : 'test@example.com'}</DialogDescription>
          </div>
          <ul className="flex w-full flex-col gap-2 rounded-lg border border-zinc-200 p-3 text-left text-[0.8125rem]">
            {[...connector.reads, ...connector.asks].map((item) => (
              <li key={item} className="flex items-start gap-2"><TickCircle className="mt-0.5 size-4 shrink-0 text-emerald-600" />{item}</li>
            ))}
          </ul>
          <div className="flex w-full gap-2">
            <Button variant="outline" className="flex-1 border-zinc-300 bg-white text-zinc-900 hover:bg-zinc-50" onClick={onClose}>Cancel</Button>
            <Button className="flex-1 bg-zinc-900 text-white hover:bg-zinc-800" onClick={onAllow}>Allow</Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-xs font-medium tracking-wide text-muted-foreground uppercase">{title}</h3>
      {children}
    </section>
  )
}

/** One connector: what it does, connect (for me or for the team), its connection and which agents may use it. */
export function ConnectorDialog({ connector, onClose }: { connector: Connector; onClose: () => void }) {
  const state = usePreviewState()
  const connection = connectionOf(state, connector.id)
  const mayManage = useMayManage()
  const [scope, setScope] = useState<ConnectionScope>(connector.mode === 'team' ? 'team' : 'personal')
  const flow = useConnectFlow()
  const blocked = scope === 'team' && !mayManage

  return (
    <>
      <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
        <DialogContent className="gap-5 sm:max-w-xl">
          <header className="flex items-start gap-3 pr-8">
            <ConnectorLogo logo={connector.logo} size={48} />
            <div className="flex min-w-0 flex-col gap-0.5">
              <DialogTitle className="text-base font-semibold">{connector.name}</DialogTitle>
              <DialogDescription className="text-xs">{connector.builtIn ? 'Built into Orbit' : connector.custom ? `Custom connector · ${connector.publisher}` : `${connector.publisher} · ${connector.category}`}</DialogDescription>
              <p className="mt-1 text-[0.8125rem] text-foreground">{connector.blurb}</p>
            </div>
          </header>

          {connector.builtIn ? (
            <div className="flex items-center gap-2 rounded-lg bg-muted/50 px-3 py-2.5 text-[0.8125rem]"><TickCircle className="size-4 text-emerald-500" />Always on. Agents use it with your permissions in Orbit; nothing to connect.</div>
          ) : connection ? (
            <ConnectionPanel connector={connector} connection={connection} onReconnect={() => flow.start(connector, connection.scope)} mayManage={mayManage} />
          ) : (
            <div className="flex flex-col gap-3">
              {connector.mode === 'either' ? (
                <div role="radiogroup" aria-label="Who connects" className="grid gap-2 sm:grid-cols-2">
                  <ScopeOption on={scope === 'personal'} onSelect={() => setScope('personal')} icon={<User className="size-4" />} title="Just me" text="Agents use your account when you ask. Teammates connect their own." />
                  <ScopeOption on={scope === 'team'} onSelect={() => setScope('team')} icon={<People className="size-4" />} title="The whole team" text="One shared account that agents use for everyone. Owners and admins." disabled={!mayManage} />
                </div>
              ) : (
                <p className="flex items-center gap-2 text-[0.8125rem] text-muted-foreground">
                  {connector.mode === 'team' ? <People className="size-4" /> : <User className="size-4" />}
                  {connector.mode === 'team' ? 'One shared account for the team. Owners and admins connect it.' : 'Each person connects their own account. Agents use yours only when you ask.'}
                </p>
              )}
              <Button size="lg" className="w-full sm:w-auto sm:self-start" disabled={blocked} onClick={() => flow.start(connector, scope)}>
                Connect {connector.name}
              </Button>
              {blocked ? <p className="text-xs text-muted-foreground">Ask an owner or admin to connect the team account.</p> : null}
            </div>
          )}

          <Section title="What agents can do">
            <div className="grid gap-3 sm:grid-cols-2">
              <ul className="flex flex-col gap-1.5 text-[0.8125rem]">
                <li className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground"><Eye className="size-3.5" />Without asking</li>
                {connector.reads.map((item) => <li key={item}>{item}</li>)}
              </ul>
              <ul className="flex flex-col gap-1.5 text-[0.8125rem]">
                <li className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground"><Lock className="size-3.5" />Asks you first</li>
                {connector.asks.map((item) => <li key={item}>{item}</li>)}
              </ul>
            </div>
          </Section>

          {connection || connector.builtIn ? <AgentAccess connectorId={connector.id} connection={connection} disabled={!mayManage} /> : null}

          {connection && !connector.builtIn ? (
            <details className="text-[0.8125rem]">
              <summary className="cursor-pointer text-muted-foreground select-none">Advanced <span className="text-xs">tools, address, who may use it</span></summary>
              <p className="mt-2 text-muted-foreground">The tool list, roles and the server address stay in Settings → Agentic → Workspace → Connected services.</p>
            </details>
          ) : null}
        </DialogContent>
      </Dialog>
      {flow.element}
    </>
  )
}

function ScopeOption({ on, onSelect, icon, title, text, disabled }: { on: boolean; onSelect: () => void; icon: ReactNode; title: string; text: string; disabled?: boolean }) {
  return (
    <button type="button" role="radio" aria-checked={on} disabled={disabled} onClick={onSelect} className={cn('flex flex-col gap-1 rounded-lg border p-3 text-left transition-colors hover:bg-muted/40 disabled:opacity-50', on && 'border-primary bg-primary/5 ring-1 ring-primary')}>
      <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium">{icon}{title}</span>
      <span className="text-xs text-muted-foreground">{text}</span>
    </button>
  )
}

function ConnectionPanel({ connector, connection, onReconnect, mayManage }: { connector: Connector; connection: Connection; onReconnect: () => void; mayManage: boolean }) {
  const canChange = connection.scope === 'personal' || mayManage
  return (
    <div className={cn('flex flex-col gap-3 rounded-lg border p-3', connection.status === 'expired' && 'border-red-500/50 bg-red-500/5', connection.status === 'expiring' && 'border-amber-500/50 bg-amber-500/5')}>
      {connection.status === 'expired' ? (
        <p className="flex items-start gap-2 text-[0.8125rem]"><Danger className="mt-0.5 size-4 shrink-0 text-red-500" /><span><span className="font-medium">{connector.name} signed Orbit out {ago(connection.endsAt ?? 0)} ago.</span> Agents cannot use it until someone reconnects. Donna says so in chat when she needs it.</span></p>
      ) : connection.status === 'expiring' ? (
        <p className="flex items-start gap-2 text-[0.8125rem]"><Danger className="mt-0.5 size-4 shrink-0 text-amber-500" /><span>The sign-in ends in {ago(connection.endsAt ?? 0)}. Reconnect before then so agents keep working.</span></p>
      ) : null}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="text-[0.8125rem]">Connected as <span className="font-medium">{connection.account}</span></span>
          <span className="flex flex-wrap items-center gap-2"><ScopeBadge scope={connection.scope} /><ConnectionStatus connection={connection} />{connection.lastUsedAt ? <span className="text-xs text-muted-foreground">Used {ago(connection.lastUsedAt)} ago</span> : null}</span>
        </div>
        {canChange ? (
          <div className="flex gap-2">
            <Button variant={connection.status === 'ok' ? 'outline' : 'default'} size="sm" onClick={onReconnect}>Reconnect</Button>
            <Button variant="outline" size="sm" className="text-destructive" onClick={() => { previewActions.disconnect(connector.id); toast(`${connector.name} is disconnected.`) }}>Disconnect</Button>
          </div>
        ) : <span className="text-xs text-muted-foreground">Owners and admins manage the team account.</span>}
      </div>
    </div>
  )
}

/** Which agents may use the connector: one switch per agent. */
export function AgentAccess({ connectorId, connection, disabled }: { connectorId: string; connection?: Connection; disabled?: boolean }) {
  return (
    <Section title="Agents that may use it">
      <ul className="flex flex-col divide-y rounded-lg border">
        {PREVIEW_AGENTS.map((agent) => {
          const on = connection ? connection.agents.includes(agent.id) : true
          return (
            <li key={agent.id} className="flex items-center gap-3 px-3 py-2">
              <AgentMark agentId={agent.id} size="size-7" />
              <span className="flex min-w-0 flex-1 flex-col"><span className="text-[0.8125rem] font-medium">{agent.name}</span><span className="text-xs text-muted-foreground">{agent.role}</span></span>
              <Switch aria-label={`${agent.name} may use it`} checked={on} disabled={disabled || !connection} onCheckedChange={(next) => previewActions.setAgent(connectorId, agent.id, next)} />
            </li>
          )
        })}
      </ul>
    </Section>
  )
}

/** Any remote MCP server, by URL: the name comes from the host, and Connect signs in when the server asks. */
export function CustomConnectorDialog({ onClose, onAdded }: { onClose: () => void; onAdded: (connector: Connector) => void }) {
  const [url, setUrl] = useState('')
  const [name, setName] = useState('')
  let host = ''
  try {
    host = url ? new URL(url).host : ''
  } catch {
    host = ''
  }
  const shownName = name || host.replace(/^(www|mcp)\./, '').split('.')[0].replace(/^./, (c) => c.toUpperCase())
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent className="gap-4 sm:max-w-md">
        <div className="flex flex-col gap-1">
          <DialogTitle className="text-base font-semibold">Add a custom connector</DialogTitle>
          <DialogDescription className="text-xs">Paste the address of a remote MCP server. Orbit signs in when the server asks.</DialogDescription>
        </div>
        <Field>
          <FieldLabel htmlFor="custom-url">Server URL</FieldLabel>
          <Input id="custom-url" autoFocus placeholder="https://mcp.example.com/mcp" value={url} onChange={(event) => setUrl(event.target.value)} />
        </Field>
        <Field>
          <FieldLabel htmlFor="custom-name">Name</FieldLabel>
          <Input id="custom-name" placeholder={shownName || 'From the address'} value={name} onChange={(event) => setName(event.target.value)} />
        </Field>
        <details className="text-[0.8125rem]">
          <summary className="cursor-pointer text-muted-foreground select-none">Advanced <span className="text-xs">API key header, HTTP API</span></summary>
          <p className="mt-2 text-muted-foreground">A server without sign-in takes a fixed header here; an HTTP API keeps today's form.</p>
        </details>
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button disabled={!host || !url.startsWith('https://')} onClick={() => onAdded(previewActions.addCustom(shownName || host, url))}>Add</Button>
        </div>
      </DialogContent>
    </Dialog>
  )
}
