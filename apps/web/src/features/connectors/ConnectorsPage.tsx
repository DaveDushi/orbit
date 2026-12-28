import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { readConnectors, startConnect } from '@orbit/api/connectors'
import { apiClient } from '@/api/client'
import { LoadingText } from '@/components/ui/spinner'
import { AgentToolsPage } from '@/features/agentIntegrations/AgentToolsPage'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { CONNECT_CHANNEL, CONNECT_WINDOW, nextOfBundle, startPath } from './connect'
import { ConnectorsView } from './ConnectorsView'

/** What the sign-in's callback reports in `?connect=`. */
const OUTCOMES: Record<string, string> = {
  connected: 'Connected.',
  denied: 'The sign-in was cancelled.',
  expired: 'The sign-in took longer than 10 minutes or was already used. Try again.',
  session: 'Finish the sign-in in the browser and Orbit session that started it.',
  changed: 'The connector changed during the sign-in. Try again.',
  failed: 'The sign-in failed. Try again.',
  scope: 'The sign-in did not allow the access Orbit asked for. Connect again and tick every box on the consent page.',
  invalid: 'The sign-in failed. Try again.',
}

/**
 * Settings → Connectors. Besides the list, the gallery and the Advanced card, the page runs a sign-in in its window: `?start=` starts one
 * (in a popup from the chat or the iPhone's in-app browser) and opens the service; the service comes back with
 * `?connect=`, and the page tells the other tabs, signs in to the next server of a bundle, or closes the popup.
 */
export function ConnectorsPage() {
  const { workspace } = useWorkspace()
  const [params, setParams] = useSearchParams()
  const start = params.get('start')
  if (start) return <StartConnect workspaceId={params.get('workspace') ?? workspace.id} integrationId={start} scope={params.get('scope') === 'personal' ? 'personal' : 'team'} />
  return <ConnectorsHome workspaceId={workspace.id} params={params} setParams={setParams} />
}

function ConnectorsHome({ workspaceId, params, setParams }: { workspaceId: string; params: URLSearchParams; setParams: ReturnType<typeof useSearchParams>[1] }) {
  const outcome = params.get('connect')
  const integration = params.get('integration')
  const handled = useRef(false)

  useEffect(() => {
    if (!outcome || handled.current) return
    handled.current = true
    const channel = new BroadcastChannel(CONNECT_CHANNEL)
    channel.postMessage({ outcome, integration })
    channel.close()
    const popup = window.name === CONNECT_WINDOW
    const finish = () => {
      if (outcome === 'connected') toast(OUTCOMES.connected)
      else toast.error(OUTCOMES[outcome] ?? OUTCOMES.failed)
      if (popup && outcome === 'connected') setTimeout(() => window.close(), 1_200)
      setParams((current) => { current.delete('connect'); current.delete('integration'); return current }, { replace: true })
    }
    if (outcome !== 'connected' || !integration) return finish()
    // A bundle: the next server of the same entry, in this window.
    void readConnectors(apiClient, workspaceId).then((list) => {
      const done = list.items.find((item) => item.id === integration)
      const scope = done && (done.connect_mode === 'personal' || done.mine) ? 'personal' : 'team'
      const next = done ? nextOfBundle(list.items, done, scope) : undefined
      if (next) {
        toast(`Connected. Next: ${next.name}.`)
        window.location.assign(startPath(workspaceId, next.id, scope))
      } else finish()
    }, finish)
  }, [outcome, integration, workspaceId, setParams])

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <ConnectorsView workspaceId={workspaceId} />
      {/* owners and admins: every connector's address, credential, roles and tools (it was Agentic → Workspace → Connected services) */}
      <AgentToolsPage />
    </div>
  )
}

function StartConnect({ workspaceId, integrationId, scope }: { workspaceId: string; integrationId: string; scope: 'personal' | 'team' }) {
  const [failure, setFailure] = useState<string | null>(null)
  const started = useRef(false)
  useEffect(() => {
    if (started.current) return
    started.current = true
    startConnect(apiClient, workspaceId, integrationId, scope)
      .then((result) => (result.ok ? window.location.assign(result.authorize_url) : setFailure(result.detail)))
      .catch(() => setFailure('This connector cannot be connected from this account. Ask an owner or admin.'))
  }, [workspaceId, integrationId, scope])
  return (
    <div className="flex max-w-md flex-col gap-3 py-6">
      {failure ? (
        <>
          <p role="alert" className="text-[0.8125rem]">{failure}</p>
          <p className="text-xs text-muted-foreground">A server that needs no sign-in is ready as it is: agents use it without one.</p>
          <Link to="/settings/connectors" className="text-[0.8125rem] text-primary underline-offset-4 hover:underline">Back to Connectors</Link>
        </>
      ) : (
        <LoadingText>Opening the service…</LoadingText>
      )}
    </div>
  )
}
