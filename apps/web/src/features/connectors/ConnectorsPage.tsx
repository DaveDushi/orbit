import { useState } from 'react'
import { Link } from 'react-router'
import { cn } from 'cn'
import { Add, ArrowRight2, Code, Search4 as Search } from 'reicon-react'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { AgentMark, ConnectionStatus, ConnectorDialog, CustomConnectorDialog, ScopeBadge, useMayManage } from './ConnectorDialog'
import { ConnectorLogo } from './ConnectorLogo'
import { allConnectors, CATEGORIES, connectionOf, PREVIEW_AGENTS, previewActions, usePreviewState, type Connector, type ConnectorCategory } from './preview'

/**
 * PROTOTYPE (`.ai/connectors-ux.md`). Settings → Connectors: one place for every service the agents can use. The
 * connected ones first with their status, then a gallery with logos, search and categories, and any MCP server as a
 * custom connector. Mock data only (`preview.ts`).
 */
export function ConnectorsPage() {
  const state = usePreviewState()
  const [query, setQuery] = useState('')
  const [category, setCategory] = useState<ConnectorCategory | 'All'>('All')
  const [open, setOpen] = useState<Connector | null>(null)
  const [adding, setAdding] = useState(false)
  const connectors = allConnectors(state)
  const words = query.trim().toLowerCase()
  const shown = connectors.filter((item) => (category === 'All' || item.category === category) && (!words || `${item.name} ${item.publisher} ${item.blurb}`.toLowerCase().includes(words)))
  const connected = connectors.filter((item) => connectionOf(state, item.id))
  const attention = connected.filter((item) => connectionOf(state, item.id)?.status !== 'ok').length

  return (
    <div className="flex min-w-0 flex-col gap-5">
      <div className="flex flex-col gap-1">
        <h1 className="flex items-center gap-2 text-lg font-semibold">Connectors <Badge variant="outline" className="font-normal text-muted-foreground">Prototype</Badge></h1>
        <p className="text-[0.8125rem] text-muted-foreground">Give your agents access to the apps you use. Connect once; they ask before they change anything.</p>
      </div>

      <Tabs defaultValue="browse" className="gap-5">
        <TabsList variant="line" className="w-full justify-start gap-1.5 border-b group-data-horizontal/tabs:h-auto">
          <TabsTrigger value="browse" className="h-7 flex-none px-2.5 text-[0.8125rem]">Browse</TabsTrigger>
          <TabsTrigger value="access" className="h-7 flex-none px-2.5 text-[0.8125rem]">Agent access</TabsTrigger>
        </TabsList>

        <TabsContent value="browse" className="flex min-w-0 flex-col gap-6">
          {connected.length > 0 ? (
            <SettingsCard title={`Connected · ${connected.length}`} actions={attention > 0 ? <span className="pr-2 text-xs text-red-500">{attention} need{attention === 1 ? 's' : ''} attention</span> : null} flush>
              <ul className="flex flex-col divide-y">
                {connected.map((item) => <ConnectedRow key={item.id} connector={item} onOpen={() => setOpen(item)} />)}
              </ul>
            </SettingsCard>
          ) : null}

          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-2">
              <InputGroup className="w-full sm:w-72">
                <InputGroupAddon><Search /></InputGroupAddon>
                <InputGroupInput aria-label="Search connectors" placeholder="Search connectors" value={query} onChange={(event) => setQuery(event.target.value)} />
              </InputGroup>
              <Button variant="outline" className="max-sm:w-full sm:ml-auto" onClick={() => setAdding(true)}><Add />Custom connector</Button>
            </div>
            <div className="-mx-1 flex gap-1.5 overflow-x-auto px-1 pb-1">
              {(['All', ...CATEGORIES] as const).map((item) => (
                <button key={item} type="button" aria-pressed={category === item} onClick={() => setCategory(item)} className={cn('h-7 shrink-0 rounded-full border px-3 text-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground', category === item && 'border-foreground/20 bg-muted text-foreground')}>
                  {item}
                </button>
              ))}
            </div>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {shown.map((item) => <Tile key={item.id} connector={item} onOpen={() => setOpen(item)} />)}
              {category === 'All' && !words ? (
                <button type="button" onClick={() => setAdding(true)} className="flex items-center gap-3 rounded-lg border border-dashed p-4 text-left transition-colors hover:bg-muted/40">
                  <span className="flex size-10 shrink-0 items-center justify-center rounded-[22%] bg-muted"><Code className="size-5 text-muted-foreground" /></span>
                  <span className="flex min-w-0 flex-col gap-0.5"><span className="text-sm font-medium">Custom connector</span><span className="text-xs text-muted-foreground">Any remote MCP server, by its URL.</span></span>
                </button>
              ) : null}
            </div>
            {shown.length === 0 ? <p className="py-6 text-center text-[0.8125rem] text-muted-foreground">No connector matches. Add it as a custom connector with its MCP URL.</p> : null}
          </div>

          <Link to="/settings/api" className="flex items-center gap-3 rounded-lg border p-4 transition-colors hover:bg-muted/40">
            <img src="/logo.svg" alt="" className="size-10 rounded-[22%] bg-zinc-900 p-2" />
            <span className="flex min-w-0 flex-1 flex-col gap-0.5"><span className="text-sm font-medium">Use Orbit in Claude, ChatGPT or Codex</span><span className="text-xs text-muted-foreground">The other way round: other AI apps connect to Orbit's MCP server. Set it up in API & MCP.</span></span>
            <ArrowRight2 className="size-4 text-muted-foreground" />
          </Link>
        </TabsContent>

        <TabsContent value="access" className="flex min-w-0 flex-col gap-4">
          <AccessMatrix connectors={connected} onOpen={setOpen} />
        </TabsContent>
      </Tabs>

      {open ? <ConnectorDialog connector={open} onClose={() => setOpen(null)} /> : null}
      {adding ? <CustomConnectorDialog onClose={() => setAdding(false)} onAdded={(connector) => { setAdding(false); setOpen(connector) }} /> : null}
    </div>
  )
}

function Tile({ connector, onOpen }: { connector: Connector; onOpen: () => void }) {
  const connection = connectionOf(usePreviewState(), connector.id)
  return (
    <button type="button" onClick={onOpen} className="flex items-start gap-3 rounded-lg border bg-card p-4 text-left transition-colors hover:bg-muted/40">
      <ConnectorLogo logo={connector.logo} />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex items-center gap-2">
          <span className="truncate text-sm font-medium">{connector.name}</span>
          {connector.builtIn ? <Badge variant="secondary" className="font-normal">Built in</Badge> : connection ? (connection.status === 'expired' ? <Badge variant="destructive" className="font-normal">Signed out</Badge> : <Badge variant="secondary" className="font-normal text-emerald-600 dark:text-emerald-400">Connected</Badge>) : null}
        </span>
        <span className="line-clamp-2 text-xs text-muted-foreground">{connector.blurb}</span>
      </span>
    </button>
  )
}

function ConnectedRow({ connector, onOpen }: { connector: Connector; onOpen: () => void }) {
  const connection = connectionOf(usePreviewState(), connector.id)
  if (!connection) return null
  return (
    <li>
      <button type="button" onClick={onOpen} className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-muted/40">
        <ConnectorLogo logo={connector.logo} size={36} />
        <span className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1"><span className="text-sm font-medium">{connector.name}</span><ScopeBadge scope={connection.scope} /></span>
          <span className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground"><span className="truncate">as {connection.account}</span><span aria-hidden>·</span><ConnectionStatus connection={connection} /></span>
        </span>
        <span className="flex -space-x-1.5 max-sm:hidden">{connection.agents.map((id) => <AgentMark key={id} agentId={id} />)}</span>
        {connection.status === 'expired' ? <Button size="sm" render={<span />} nativeButton={false}>Reconnect</Button> : <ArrowRight2 className="size-4 text-muted-foreground" />}
      </button>
    </li>
  )
}

/** Connectors × agents: a switch per pair. On a phone, one card per connector. */
function AccessMatrix({ connectors, onOpen }: { connectors: Connector[]; onOpen: (connector: Connector) => void }) {
  const state = usePreviewState()
  const mayManage = useMayManage()
  return (
    <SettingsCard title="Which agents may use which connectors" description="An agent uses a connector only when its switch is on. A person's own connection serves only that person's requests." flush>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[520px] text-[0.8125rem] max-sm:min-w-0">
          <thead className="max-sm:hidden">
            <tr className="border-b text-xs text-muted-foreground">
              <th className="px-4 py-2 text-left font-normal">Connector</th>
              {PREVIEW_AGENTS.map((agent) => (
                <th key={agent.id} className="w-24 px-2 py-2 font-normal">
                  <span className="flex flex-col items-center gap-1"><AgentMark agentId={agent.id} /><span>{agent.name}</span></span>
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="divide-y">
            {connectors.map((connector) => {
              const connection = connectionOf(state, connector.id)
              if (!connection) return null
              return (
                <tr key={connector.id} className="max-sm:flex max-sm:flex-col max-sm:gap-2 max-sm:py-3">
                  <td className="px-4 py-2.5">
                    <button type="button" onClick={() => onOpen(connector)} className="flex items-center gap-2.5 text-left">
                      <ConnectorLogo logo={connector.logo} size={28} />
                      <span className="flex flex-col"><span className="font-medium">{connector.name}</span><span className="text-xs text-muted-foreground">{connection.scope === 'team' ? 'Team' : 'Only you'} · {connection.account}</span></span>
                    </button>
                  </td>
                  {PREVIEW_AGENTS.map((agent) => (
                    <td key={agent.id} className="px-2 py-2.5 text-center max-sm:flex max-sm:items-center max-sm:justify-between max-sm:px-4 max-sm:py-0">
                      <span className="text-xs text-muted-foreground sm:hidden">{agent.name}</span>
                      <Switch aria-label={`${agent.name} may use ${connector.name}`} checked={connection.agents.includes(agent.id)} disabled={connection.scope === 'team' && !mayManage} onCheckedChange={(on) => previewActions.setAgent(connector.id, agent.id, on)} />
                    </td>
                  ))}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </SettingsCard>
  )
}
