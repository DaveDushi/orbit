import { useContext } from 'react'
import { TickCircle } from 'reicon-react'
import type { GithubConnectCard as Card } from '@orbit/api/github'
import { ProviderMark } from '@/components/common/icons/ProviderMark'
import { Button } from '@/components/ui/button'
import { useConnectGithub, useGithubConnection } from '@/features/github/api'
import { ConnectGithubPrompt } from '@/features/github/components/ConnectGithubPrompt'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useChatContext } from '../../api/chatContext'

/**
 * The agent's GitHub Connect card under its message, for its driver only (others read the message): an API call
 * needed their own GitHub account. Connect starts GitHub's sign-in and comes back to this chat after it; the card then
 * says "connected", and the driver tells the agent to go on.
 */
export function GithubConnectCard({ card }: { card: Card }) {
  const workspaceId = useContext(WorkspaceContext)?.workspace.id ?? ''
  const { currentUserId } = useChatContext()
  const mine = currentUserId !== null && card.driverId === currentUserId
  const connection = useGithubConnection(workspaceId, mine && workspaceId !== '')
  const connect = useConnectGithub(workspaceId)
  if (!mine || !workspaceId || !connection.data) return null
  const { status, login } = connection.data
  const frame = 'mt-1.5 flex max-w-[560px] min-w-0 gap-3 rounded-lg border bg-card p-3'
  const logo = <span className="flex size-9 shrink-0 items-center justify-center rounded-md border text-foreground [&_svg]:size-5"><ProviderMark provider="github" /></span>

  if (status === 'unavailable' || status === 'needs_recreate') return <div data-slot="github-connect-card" className={frame}><ConnectGithubPrompt workspaceId={workspaceId} /></div>
  if (status === 'connected') {
    return (
      <div data-slot="github-connect-card" className={frame}>
        {logo}
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex items-center gap-1.5 text-[0.8125rem] font-medium">
            <TickCircle className="size-4 shrink-0 text-emerald-500" />
            GitHub connected{login ? ` as ${login}` : ''}
          </span>
          <span className="text-xs text-muted-foreground">Tell the agent to go on.</span>
        </div>
      </div>
    )
  }
  const again = status === 'broken' || card.reconnect
  return (
    <div data-slot="github-connect-card" className={frame}>
      {logo}
      <div className="flex min-w-0 flex-1 flex-col gap-2">
        <div className="flex flex-col gap-0.5">
          <span className="text-[0.8125rem] font-medium">{again ? 'Reconnect GitHub' : 'Connect GitHub'}</span>
          <span className="text-xs text-muted-foreground">Your own GitHub account: agents read and review pull requests as you, with your GitHub permissions.</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" disabled={connect.isPending} onClick={() => connect.mutate(`${window.location.pathname}${window.location.search}`)}>
            {again ? 'Reconnect GitHub' : 'Connect GitHub'}
          </Button>
          {connect.isError ? <span role="alert" className="text-xs text-destructive">The connection could not start. Try again.</span> : null}
        </div>
      </div>
    </div>
  )
}
