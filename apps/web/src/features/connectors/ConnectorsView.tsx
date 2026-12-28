import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router'
import { cn } from 'cn'
import { Add, ArrowRight2, Code, Search4 as Search } from 'reicon-react'
import { catalogEntryFor, connectionFor, connectorLogo, connectorState, type CatalogEntry, type Connector, type ConnectorState } from '@orbit/api/connectors'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Switch } from '@/components/ui/switch'
import { useAgentProfiles } from '@/features/agent/api'
import { useConnectorCatalog, useConnectors, useOAuthApps, useSetConnectorAgents } from './api'
import { CONNECT_CHANNEL, openConnect } from './connect'
import { ConnectorDetail, type ConnectorAgent } from './ConnectorDetail'
import { ConnectorLogo } from './ConnectorLogo'
import { CustomConnectorDialog } from './CustomConnectorDialog'

/** Orbit's own apps: always there for the agents, nothing to connect. */
const BUILT_IN = [
  { logo: 'orbit:tasks', name: 'Tasks & Docs', text: 'Tasks, comments and pages, with your permissions in Orbit.' },
  { logo: 'orbit:drive', name: 'Drive', text: 'Find, read and file documents in the workspace Drive.' },
  { logo: 'orbit:mail', name: 'Mail', text: 'Your Orbit mail, in your direct message with the agent.' },
]

const STATE_TEXT: Record<ConnectorState, string> = {
  ready: 'Ready',
  connected: 'Working',
  ending: 'Sign-in ends soon',
  signed_out: 'Signed out',
  not_connected: 'Not connected',
}

const STATE_DOT: Record<ConnectorState, string> = {
  ready: 'bg-emerald-500',
  connected: 'bg-emerald-500',
  ending: 'bg-amber-500',
  signed_out: 'bg-red-500',
  not_connected: 'bg-muted-foreground/40',
}

function ScopeBadge({ connector }: { connector: Connector }) {
  const text = connector.kind !== 'mcp' || connector.connect_mode === 'team' ? 'Team' : connector.connect_mode === 'personal' ? 'Each person' : 'Each person or team'
  return <Badge variant="secondary" className="font-normal">{text}</Badge>
}

type Opened = { connector: Connector | null; entry: CatalogEntry | undefined }

/**
 * Settings → Connectors (and the chat's Connect apps): the workspace's connectors with their state for this person,
 * then the catalog as a gallery (search, categories), a custom MCP connector, and which agents may use each.
 */
export function ConnectorsView({ workspaceId, compact = false }: { workspaceId: string; compact?: boolean }) {
  const list = useConnectors(workspaceId)
  const catalog = useConnectorCatalog(workspaceId)
  const canManage = list.data?.can_manage === true
  const profiles = useAgentProfiles(workspaceId, canManage)
  const [query, setQuery] = useState('')
  const [category, setCategory] = useState('All')
  const [opened, setOpened] = useState<Opened | null>(null)
  const [adding, setAdding] = useState(false)
  const [now] = useState(Date.now)

  const { refetch } = list
  // A sign-in in the popup ended: show it here at once.
  useEffect(() => {
    const channel = new BroadcastChannel(CONNECT_CHANNEL)
    channel.onmessage = () => void refetch()
    return () => channel.close()
  }, [refetch])

  const items = useMemo(() => list.data?.items ?? [], [list.data])
  const entries = catalog.data ?? []
  const agents: ConnectorAgent[] = [
    { id: 'default', name: `${profiles.data?.default_agent.name ?? 'Default agent'} (default)` },
    ...(profiles.data?.agents ?? []).filter((agent) => agent.kind !== 'external').map((agent) => ({ id: agent.user_id, name: agent.name })),
  ]
  const categories = ['All', ...new Set(entries.map((entry) => entry.category))]
  const words = query.trim().toLowerCase()
  const shown = entries.filter((entry) => (category === 'All' || entry.category === category) &&
    (!words || `${entry.name} ${entry.publisher} ${entry.description}`.toLowerCase().includes(words)))
  // A connector whose sign-in needs the workspace's OAuth app (Google) cannot connect before it is set up (its detail).
  const apps = useOAuthApps(workspaceId, entries.some((entry) => entry.oauth_app))
  const appMissing = (entry: CatalogEntry | undefined) => Boolean(entry?.oauth_app) && !apps.data?.find((app) => app.id === entry?.oauth_app)?.configured
  const added = (entry: CatalogEntry) => items.some((item) => catalogEntryFor(entries, item.catalog_id, item.name)?.id === entry.id)
  const attention = items.filter((item) => item.usable && ['signed_out', 'ending'].includes(connectorState(item, now))).length

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <SettingsCard
        title={items.length ? `In this workspace · ${items.length}` : 'In this workspace'}
        description="The services your agents can use. Connect your own account where it says Each person; owners and admins connect the team’s. Agents ask you before they change anything."
        actions={attention > 0 ? <span className="pr-2 text-xs text-red-500">{attention} need{attention === 1 ? 's' : ''} attention</span> : null}
        flush
      >
        {list.isPending ? <p className="px-4 py-3 text-[0.8125rem] text-muted-foreground">Loading connectors…</p> : null}
        {list.isError ? <p role="alert" className="px-4 py-3 text-[0.8125rem] text-destructive">Connectors could not be loaded.</p> : null}
        {list.data && items.length === 0 ? <p className="px-4 py-3 text-[0.8125rem] text-muted-foreground">None yet. Add one from the gallery below.</p> : null}
        <ul className="flex flex-col divide-y">
          {items.map((item) => {
            const entry = catalogEntryFor(entries, item.catalog_id, item.name)
            const state = connectorState(item, now)
            const { scope, connection } = connectionFor(item)
            const mayConnect = item.kind === 'mcp' && item.usable && (scope === 'personal' || canManage) && (state === 'not_connected' || state === 'signed_out') && !appMissing(entry)
            return (
              <li key={item.id} className="flex items-center gap-3 px-4 py-3">
                <button type="button" onClick={() => setOpened({ connector: item, entry })} className="flex min-w-0 flex-1 items-center gap-3 text-left">
                  <ConnectorLogo logo={connectorLogo(entry?.id, item.name)} size={36} />
                  <span className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="text-sm font-medium">{item.name}</span><ScopeBadge connector={item} /></span>
                    <span className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                      <span className={cn('inline-flex items-center gap-1.5', state === 'signed_out' && 'text-red-500', state === 'ending' && 'text-amber-600 dark:text-amber-400')}>
                        <span className={cn('size-2 rounded-full', STATE_DOT[state])} />
                        {STATE_TEXT[state]}
                      </span>
                      {connection?.account ? <span className="truncate">as {connection.account}{scope === 'personal' ? ' (you)' : ''}</span> : null}
                    </span>
                  </span>
                </button>
                {mayConnect ? (
                  <Button size="sm" variant={state === 'signed_out' ? 'default' : 'outline'} onClick={() => openConnect(workspaceId, item.id, scope)}>
                    {state === 'signed_out' ? 'Reconnect' : 'Connect'}
                  </Button>
                ) : (
                  <ArrowRight2 className="size-4 shrink-0 text-muted-foreground" />
                )}
              </li>
            )
          })}
        </ul>
      </SettingsCard>

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="mr-auto text-sm font-medium text-muted-foreground">Add a connector</h2>
          <InputGroup className="w-full sm:w-64">
            <InputGroupAddon><Search /></InputGroupAddon>
            <InputGroupInput aria-label="Search connectors" placeholder="Search" value={query} onChange={(event) => setQuery(event.target.value)} />
          </InputGroup>
          {canManage ? <Button variant="outline" className="max-sm:w-full" onClick={() => setAdding(true)}><Add />Custom connector</Button> : null}
        </div>
        <div className="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1">
          {categories.map((item) => (
            <button key={item} type="button" aria-pressed={category === item} onClick={() => setCategory(item)}
              className={cn('h-7 shrink-0 rounded-full border px-3 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground', category === item && 'border-foreground/20 bg-muted text-foreground')}>
              {item}
            </button>
          ))}
        </div>
        <div className={cn('grid gap-3 sm:grid-cols-2', !compact && 'xl:grid-cols-3')}>
          {shown.map((entry) => (
            <button key={entry.id} type="button" onClick={() => setOpened({ connector: items.find((item) => catalogEntryFor(entries, item.catalog_id, item.name)?.id === entry.id) ?? null, entry })}
              className="flex items-start gap-3 rounded-lg border bg-card p-4 text-left transition-colors hover:bg-muted/40">
              <ConnectorLogo logo={connectorLogo(entry.id, entry.name)} />
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="flex items-center gap-2">
                  <span className="truncate text-sm font-medium">{entry.name}</span>
                  {added(entry) ? <Badge variant="secondary" className="font-normal text-emerald-600 dark:text-emerald-400">Added</Badge> : null}
                  {entry.servers.length > 1 ? <Badge variant="outline" className="font-normal">{entry.servers.length} servers</Badge> : null}
                </span>
                <span className="line-clamp-2 text-xs text-muted-foreground">{entry.description}</span>
              </span>
            </button>
          ))}
          {canManage && category === 'All' && !words ? (
            <button type="button" onClick={() => setAdding(true)} className="flex items-center gap-3 rounded-lg border border-dashed p-4 text-left transition-colors hover:bg-muted/40">
              <span className="flex size-10 shrink-0 items-center justify-center rounded-[22%] bg-muted"><Code className="size-5 text-muted-foreground" /></span>
              <span className="flex min-w-0 flex-col gap-0.5"><span className="text-sm font-medium">Custom connector</span><span className="text-xs text-muted-foreground">Any remote MCP server, by its address.</span></span>
            </button>
          ) : null}
        </div>
        {catalog.data && shown.length === 0 ? <p className="py-4 text-center text-[0.8125rem] text-muted-foreground">No connector matches.{canManage ? ' Add it as a custom connector with its MCP address.' : ''}</p> : null}
        {!compact && category === 'All' && !words ? (
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {BUILT_IN.map((item) => (
              <div key={item.name} className="flex items-start gap-3 rounded-lg border bg-card p-4">
                <ConnectorLogo logo={item.logo} />
                <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                  <span className="flex items-center gap-2"><span className="text-sm font-medium">{item.name}</span><Badge variant="secondary" className="font-normal">Built in</Badge></span>
                  <span className="text-xs text-muted-foreground">{item.text}</span>
                </span>
              </div>
            ))}
          </div>
        ) : null}
      </section>

      {canManage && items.length > 0 && !compact ? <AgentAccess workspaceId={workspaceId} items={items} entries={entries} agents={agents} /> : null}

      {!compact ? (
        <Link to="/settings/api" className="flex items-center gap-3 rounded-lg border p-4 transition-colors hover:bg-muted/40">
          <img src="/logo.svg" alt="" className="size-10 rounded-[22%] bg-zinc-900 p-2" />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5"><span className="text-sm font-medium">Use Orbit in Claude, ChatGPT or Codex</span><span className="text-xs text-muted-foreground">The other way round: other AI apps connect to Orbit. Set it up in API & MCP.</span></span>
          <ArrowRight2 className="size-4 text-muted-foreground" />
        </Link>
      ) : null}

      {opened ? (
        <ConnectorDetail
          workspaceId={workspaceId}
          connector={opened.connector ? (items.find((item) => item.id === opened.connector?.id) ?? null) : null}
          entry={opened.entry}
          canManage={canManage}
          agents={agents}
          onClose={() => setOpened(null)}
        />
      ) : null}
      {adding ? <CustomConnectorDialog workspaceId={workspaceId} onClose={() => setAdding(false)} /> : null}
    </div>
  )
}

/** Owners and admins: connectors × agents, one switch each. A phone shows one block per connector. */
function AgentAccess({ workspaceId, items, entries, agents }: { workspaceId: string; items: Connector[]; entries: CatalogEntry[]; agents: ConnectorAgent[] }) {
  const setAgents = useSetConnectorAgents(workspaceId)
  return (
    <SettingsCard title="Agent access" description="An agent uses a connector only when its switch is on here, and only for people whose role may use it." flush>
      <div className="overflow-x-auto">
        <table className="w-full text-[0.8125rem]">
          <thead className="max-sm:hidden">
            <tr className="border-b text-xs text-muted-foreground">
              <th className="px-4 py-2 text-left font-normal">Connector</th>
              {agents.map((agent) => <th key={agent.id} className="w-28 px-2 py-2 text-center font-normal">{agent.name}</th>)}
            </tr>
          </thead>
          <tbody className="divide-y">
            {items.map((item) => (
              <tr key={item.id} className="max-sm:flex max-sm:flex-col max-sm:gap-2 max-sm:py-3">
                <td className="px-4 py-2.5">
                  <span className="flex items-center gap-2.5">
                    <ConnectorLogo logo={connectorLogo(catalogEntryFor(entries, item.catalog_id, item.name)?.id, item.name)} size={28} />
                    <span className="font-medium">{item.name}</span>
                  </span>
                </td>
                {agents.map((agent) => {
                  const on = item.agent_ids?.includes(agent.id) ?? false
                  return (
                    <td key={agent.id} className="px-2 py-2.5 text-center max-sm:flex max-sm:items-center max-sm:justify-between max-sm:px-4 max-sm:py-0">
                      <span className="text-xs text-muted-foreground sm:hidden">{agent.name}</span>
                      <Switch aria-label={`${agent.name} may use ${item.name}`} checked={on} disabled={setAgents.isPending}
                        onCheckedChange={(next) => setAgents.mutate({ id: item.id, agentIds: next ? [...(item.agent_ids ?? []), agent.id] : (item.agent_ids ?? []).filter((id) => id !== agent.id) })} />
                    </td>
                  )
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </SettingsCard>
  )
}
