import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { cn } from 'cn'
import { toast } from 'sonner'
import { Danger, Eye, Lock, People, TickCircle, User } from 'reicon-react'
import type { AgentIntegrationConnection } from '@orbit/api/agentIntegrations'
import { connectorLogo, GOOGLE_AUDIENCE_URL, googleTestMode, type CatalogEntry, type ConnectMode, type Connector } from '@orbit/api/connectors'
import { confirmAction } from '@/components/common/confirmAction'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Switch } from '@/components/ui/switch'
import { fullDate, relativeTime } from '@/lib/format'
import { useDeleteAgentIntegration, useUpdateAgentIntegration } from '@/features/agentIntegrations/api'
import { useAddCatalogEntry, useDisconnect, useOAuthApps, useSetConnectorAgents } from './api'
import { connectWindow, openConnect } from './connect'
import { ConnectorLogo } from './ConnectorLogo'
import { OAuthAppSetup } from './OAuthAppSetup'

/** An agent that can use connectors: the default one ("default") or a custom one (its user id). */
export interface ConnectorAgent {
  id: string
  name: string
}

const MODES: { mode: ConnectMode; icon: ReactNode; title: string; text: string }[] = [
  { mode: 'personal', icon: <User className="size-4" />, title: 'Just me', text: 'Each person connects their own account. Agents use it only for that person’s requests.' },
  { mode: 'team', icon: <People className="size-4" />, title: 'The whole team', text: 'One shared account, connected by an owner or admin. Agents use it for everyone.' },
  { mode: 'either', icon: <People className="size-4" />, title: 'Both', text: 'People can connect their own; the team’s account serves everyone else.' },
]

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-xs font-medium tracking-wide text-muted-foreground uppercase">{title}</h3>
      {children}
    </section>
  )
}

function ModeChoice({ modes, value, onChange, disabled }: { modes: ConnectMode[]; value: ConnectMode; onChange: (mode: ConnectMode) => void; disabled?: boolean }) {
  return (
    // 1 to 3 columns, by the dialog's width
    <div role="radiogroup" aria-label="Who connects" className="grid grid-cols-[repeat(auto-fit,minmax(10rem,1fr))] gap-2">
      {MODES.filter((item) => modes.includes(item.mode)).map((item) => (
        <button
          key={item.mode}
          type="button"
          role="radio"
          aria-checked={value === item.mode}
          disabled={disabled}
          onClick={() => onChange(item.mode)}
          className={cn('flex flex-col gap-1 rounded-lg border p-3 text-left transition-colors hover:bg-muted/40 disabled:opacity-50', value === item.mode && 'border-primary bg-primary/5 ring-1 ring-primary')}
        >
          <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium">{item.icon}{item.title}</span>
          <span className="text-xs text-muted-foreground">{item.text}</span>
        </button>
      ))}
    </div>
  )
}

/** One sign-in: whose, as whom, its state, and its buttons. */
function SignInRow({ label, connection, canChange, onConnect, onDisconnect, emptyText, google }: {
  label: string
  connection: AgentIntegrationConnection | null
  /** A Google sign-in: a 7-day one means the Google app is still in test mode. */
  google?: boolean
  canChange: boolean
  onConnect: () => void
  onDisconnect: () => void
  emptyText: string
}) {
  const [now] = useState(Date.now)
  const ending = connection?.grant_expires_at != null && connection.grant_expires_at - now < 14 * 86_400_000
  const testMode = googleTestMode(google ? 'google' : undefined, connection)
  return (
    <div className={cn('flex flex-col gap-2 rounded-lg border p-3', connection?.needs_reconnect && 'border-red-500/50 bg-red-500/5', ending && !connection?.needs_reconnect && 'border-amber-500/50 bg-amber-500/5')}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {/* 14rem before the buttons wrap below it (a phone) */}
        <div className="flex min-w-0 flex-[1_1_14rem] flex-col gap-0.5">
          <span className="text-xs font-medium text-muted-foreground">{label}</span>
          {connection ? (
            <span className="text-[0.8125rem]">
              Connected{connection.account ? <> as <span className="font-medium">{connection.account}</span></> : null}
              {connection.connected_at ? <span className="text-muted-foreground"> · {relativeTime(new Date(connection.connected_at).toISOString())}</span> : null}
            </span>
          ) : (
            <span className="text-[0.8125rem] text-muted-foreground">{emptyText}</span>
          )}
          {connection?.needs_reconnect ? (
            <span className="flex items-center gap-1 text-xs text-red-500"><Danger className="size-3.5" />The service ended the sign-in{connection.invalid_reason ? `: ${connection.invalid_reason}` : ''}. Agents cannot use it until it is connected again.</span>
          ) : ending && connection?.grant_expires_at ? (
            <span className="text-xs text-amber-600 dark:text-amber-400">
              The sign-in ends on {fullDate(new Date(connection.grant_expires_at).toISOString())}.{' '}
              {testMode ? (
                <>Google test mode: sign-ins last 7 days. <a href={GOOGLE_AUDIENCE_URL} target="_blank" rel="noreferrer" className="underline underline-offset-2">Publish the app</a> (Google Auth Platform → Audience), then Reconnect.</>
              ) : 'Reconnect before then.'}
            </span>
          ) : connection ? (
            <span className="flex items-center gap-1 text-xs text-muted-foreground"><span className="size-2 rounded-full bg-emerald-500" />Working</span>
          ) : null}
        </div>
        {canChange ? (
          <div className="flex shrink-0 gap-2">
            <Button size="sm" variant={connection && !connection.needs_reconnect && !ending ? 'outline' : 'default'} onClick={onConnect}>
              {connection ? 'Reconnect' : 'Connect'}
            </Button>
            {connection ? <Button size="sm" variant="outline" className="text-destructive" onClick={onDisconnect}>Disconnect</Button> : null}
          </div>
        ) : null}
      </div>
    </div>
  )
}

/**
 * One connector: a catalog entry to add (owners and admins choose who connects), or one of the workspace's, with the
 * person's own sign-in and the team's, what agents do with it, and which agents may use it.
 */
/** The Advanced card of the Connectors page (`AgentToolsPage`): address, credential, roles, tools, HTTP APIs. */
const ADVANCED_PATH = '/settings/connectors#advanced'


export function ConnectorDetail({ workspaceId, connector, entry, canManage, agents, onClose }: {
  workspaceId: string
  connector: Connector | null
  entry: CatalogEntry | undefined
  canManage: boolean
  agents: ConnectorAgent[]
  onClose: () => void
}) {
  const add = useAddCatalogEntry(workspaceId)
  const update = useUpdateAgentIntegration(workspaceId)
  const remove = useDeleteAgentIntegration(workspaceId)
  const disconnect = useDisconnect(workspaceId)
  const setAgents = useSetConnectorAgents(workspaceId)
  const [mode, setMode] = useState<ConnectMode>(entry?.connect_mode ?? 'team')
  const name = connector?.name ?? entry?.name ?? ''
  const bundle = (entry?.servers.length ?? 0) > 1
  // A service whose sign-in needs the workspace's own OAuth app (Google): set up once, before anyone connects.
  const apps = useOAuthApps(workspaceId, Boolean(entry?.oauth_app))
  const oauthApp = entry?.oauth_app ? apps.data?.find((app) => app.id === entry.oauth_app) : undefined
  const appMissing = Boolean(entry?.oauth_app) && !oauthApp?.configured

  const addAndConnect = async () => {
    if (!entry) return
    const popup = connectWindow()
    try {
      const added = await add.mutateAsync({ catalogId: entry.id, connectMode: mode })
      if (added[0]) popup.go(workspaceId, added[0].id, mode === 'personal' ? 'personal' : 'team')
      else popup.cancel()
      onClose()
    } catch (error) {
      popup.cancel()
      toast.error(error instanceof Error ? error.message : `${entry.name} could not be added.`)
    }
  }
  const disconnectOne = async (scope: 'personal' | 'team') => {
    if (!connector) return
    const confirmed = await confirmAction({
      title: scope === 'personal' ? `Disconnect your ${name} account?` : `Disconnect the team’s ${name} account?`,
      description: 'Orbit deletes the sign-in. The service keeps its grant until it ends or you remove Orbit there.',
      confirmLabel: 'Disconnect',
      danger: true,
    })
    if (confirmed) disconnect.mutate({ id: connector.id, scope }, { onSuccess: () => toast(`${name} is disconnected.`) })
  }
  const changeMode = async (next: ConnectMode) => {
    if (!connector || next === connector.connect_mode) return
    const drops = next === 'team' ? 'Everyone’s own sign-ins are removed.' : next === 'personal' ? 'The team’s sign-in is removed.' : ''
    if (drops && !(await confirmAction({ title: `Change who connects ${name}?`, description: drops, confirmLabel: 'Change' }))) return
    update.mutate({ id: connector.id, input: { connect_mode: next } }, { onSuccess: () => toast('Saved.') })
  }
  const removeIt = async () => {
    if (!connector) return
    const confirmed = await confirmAction({ title: `Remove ${name}?`, description: 'Agents can no longer use it, and every sign-in to it is deleted.', confirmLabel: 'Remove', danger: true })
    if (confirmed) remove.mutate(connector.id, { onSuccess: onClose })
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      {/* minmax(0, 1fr): a long client ID or account truncates or wraps instead of widening the dialog */}
      <DialogContent className="grid-cols-[minmax(0,1fr)] gap-5 sm:max-w-xl">
        <header className="flex items-start gap-3 pr-8">
          <ConnectorLogo logo={connectorLogo(entry?.id, name)} size={48} />
          <div className="flex min-w-0 flex-col gap-0.5">
            <DialogTitle className="text-base font-semibold">{name}</DialogTitle>
            <DialogDescription className="text-xs">
              {entry ? `${entry.publisher} · ${entry.category}` : connector?.kind === 'http' ? 'HTTP API' : 'Custom connector (MCP server)'}
            </DialogDescription>
            {entry ? <p className="mt-1 text-[0.8125rem] text-foreground">{entry.description}</p> : null}
          </div>
        </header>

        {oauthApp ? <OAuthAppSetup workspaceId={workspaceId} app={oauthApp} canManage={canManage} /> : null}

        {!connector && entry ? (
          entry.setup === 'shopify' ? (
            <p className="rounded-lg bg-muted/50 px-3 py-2.5 text-[0.8125rem]">
              Shopify connects with your store’s own app (its client ID and secret), for the whole team.{' '}
              {canManage ? (
                <Link to={ADVANCED_PATH} onClick={onClose} className="text-primary underline-offset-4 hover:underline">Set it up: Advanced → Add connector → HTTP API</Link>
              ) : 'Ask an owner or admin to set it up.'}{' '}
              The form fills in Shopify’s settings from the store’s address.
            </p>
          ) : canManage ? (
            <div className="flex flex-col gap-3">
              {entry.connect_modes.length > 1 ? <ModeChoice modes={entry.connect_modes} value={mode} onChange={setMode} /> : (
                <p className="flex items-center gap-2 text-[0.8125rem] text-muted-foreground"><People className="size-4" />One shared account for the team; you connect it.</p>
              )}
              {bundle ? <p className="text-xs text-muted-foreground">{entry.servers.length} servers, one after the other: {entry.servers.map((server) => server.name).join(', ')}.</p> : null}
              <Button size="lg" className="w-full sm:w-auto sm:self-start" disabled={add.isPending || appMissing} onClick={() => void addAndConnect()}>
                Add and connect {entry.name}
              </Button>
            </div>
          ) : (
            <p className="rounded-lg bg-muted/50 px-3 py-2.5 text-[0.8125rem]">Not added to this workspace yet. Ask an owner or admin to add it.</p>
          )
        ) : null}

        {connector ? (
          connector.kind !== 'mcp' || connector.auth_type === 'header' ? (
            <div className="flex items-center gap-2 rounded-lg bg-muted/50 px-3 py-2.5 text-[0.8125rem]"><TickCircle className="size-4 text-emerald-500" />Ready: it needs no sign-in.</div>
          ) : (
            <div className="flex flex-col gap-2">
              {connector.connect_mode !== 'team' ? (
                <SignInRow label="Your account (only for your requests)" connection={connector.mine} canChange={connector.usable && !appMissing} google={entry?.oauth_app === 'google'}
                  onConnect={() => openConnect(workspaceId, connector.id, 'personal')} onDisconnect={() => void disconnectOne('personal')}
                  emptyText="Not connected. Connect your own account to use it." />
              ) : null}
              {connector.connect_mode !== 'personal' ? (
                <SignInRow label="The team’s account (for everyone)" connection={connector.team} canChange={canManage && !appMissing} google={entry?.oauth_app === 'google'}
                  onConnect={() => openConnect(workspaceId, connector.id, 'team')} onDisconnect={() => void disconnectOne('team')}
                  emptyText={canManage ? 'Not connected yet.' : 'Not connected yet. Ask an owner or admin to connect it.'} />
              ) : null}
            </div>
          )
        ) : null}

        <Section title="What agents can do">
          {entry ? (
            <div className="grid gap-3 sm:grid-cols-2">
              <ul className="flex flex-col gap-1.5 text-[0.8125rem]">
                <li className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground"><Eye className="size-3.5" />Without asking</li>
                {entry.reads.map((item) => <li key={item}>{item}</li>)}
              </ul>
              <ul className="flex flex-col gap-1.5 text-[0.8125rem]">
                <li className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground"><Lock className="size-3.5" />Asks you first</li>
                {entry.asks.length ? entry.asks.map((item) => <li key={item}>{item}</li>) : <li className="text-muted-foreground">Nothing: it only reads.</li>}
              </ul>
            </div>
          ) : (
            <p className="text-[0.8125rem] text-muted-foreground">
              {connector?.tool_count === 1 ? '1 tool is on' : `${connector?.tool_count ?? 0} tools are on`}. Tools the server marks read-only run without asking; every other one asks you first in the thread.
            </p>
          )}
        </Section>

        {connector && canManage ? (
          <>
            {connector.kind === 'mcp' ? (
              <Section title="Who connects">
                <ModeChoice modes={entry?.connect_modes ?? ['personal', 'team', 'either']} value={connector.connect_mode} onChange={(next) => void changeMode(next)} disabled={update.isPending} />
              </Section>
            ) : null}
            <Section title="Agents that may use it">
              <ul className="flex flex-col divide-y rounded-lg border">
                {agents.map((agent) => {
                  const on = connector.agent_ids?.includes(agent.id) ?? false
                  return (
                    <li key={agent.id} className="flex items-center gap-3 px-3 py-2">
                      <span className="min-w-0 flex-1 truncate text-[0.8125rem]">{agent.name}</span>
                      <Switch aria-label={`${agent.name} may use ${name}`} checked={on} disabled={setAgents.isPending}
                        onCheckedChange={(next) => setAgents.mutate({ id: connector.id, agentIds: next ? [...(connector.agent_ids ?? []), agent.id] : (connector.agent_ids ?? []).filter((id) => id !== agent.id) })} />
                    </li>
                  )
                })}
              </ul>
            </Section>
            <div className="flex flex-wrap items-center justify-between gap-2 text-[0.8125rem]">
              <Link to={ADVANCED_PATH} onClick={onClose} className="text-muted-foreground underline-offset-4 hover:underline">Tools, roles and address (Advanced)</Link>
              <Button variant="outline" size="sm" className="text-destructive" onClick={() => void removeIt()}>Remove</Button>
            </div>
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}
