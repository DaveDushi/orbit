import { toast } from 'sonner'
import { confirmAction } from '@/components/common/confirmAction'
import { ProviderMark } from '@/components/common/icons/ProviderMark'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { useConnectGithub, useDisconnectGithub, useGithubConnection } from '@/features/github/api'
import { ConnectGithubPrompt } from '@/features/github/components/ConnectGithubPrompt'
import { RowIcon, SettingsRow } from '@/features/settings/components/SettingsParts'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { loadFailed } from '@/lib/connection'

/**
 * The member's own GitHub account in this workspace, with Connect or Disconnect: on Account settings → GitHub and on
 * the workspace's Settings → GitHub (where people look for it).
 */
export function GithubAccountCard({ title }: { title: string }) {
  const { workspace } = useWorkspace()
  const query = useGithubConnection(workspace.id)
  const connect = useConnectGithub(workspace.id)
  const disconnect = useDisconnectGithub(workspace.id)

  const description = `Review, comment on and merge pull requests in ${workspace.name} as yourself, also through agents. GitHub shows your name, and your own GitHub permissions apply.`
  if (loadFailed(query)) return <SettingsCard title={title} description={description}>Your GitHub connection could not be loaded.</SettingsCard>
  if (query.data === undefined) return <SettingsCard title={title} description={description}>Loading your GitHub connection.</SettingsCard>
  const { status, login } = query.data
  if (status === 'unavailable' || status === 'needs_recreate') {
    return <SettingsCard title={title} description={description}><ConnectGithubPrompt workspaceId={workspace.id} /></SettingsCard>
  }

  async function confirmDisconnect() {
    const confirmed = await confirmAction({
      title: 'Disconnect GitHub?',
      description: 'You can no longer review pull requests in Orbit until you connect again.',
      confirmLabel: 'Disconnect',
      danger: true,
    })
    if (confirmed) disconnect.mutate(undefined, { onSuccess: () => toast('GitHub is disconnected') })
  }

  return <SettingsCard title={title} description={description} flush>
    <SettingsRow className="flex-nowrap">
      <RowIcon className="text-foreground"><ProviderMark provider="github" /></RowIcon>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-[0.8125rem] font-medium text-foreground">{login ?? 'GitHub'}</span>
        <span className="text-xs text-muted-foreground/70">{status === 'connected' ? 'Connected' : status === 'broken' ? 'GitHub no longer accepts this connection' : 'Not connected'}</span>
      </div>
      {status === 'connected'
        ? <Button variant="ghost" aria-label="Disconnect GitHub" disabled={disconnect.isPending} onClick={() => void confirmDisconnect()}>Disconnect</Button>
        : <Button variant="outline" disabled={connect.isPending} onClick={() => connect.mutate(undefined)}>{status === 'broken' ? 'Reconnect GitHub' : 'Connect GitHub'}</Button>}
    </SettingsRow>
    {connect.isError || disconnect.isError ? <SettingsRow role="alert" className="text-[0.8125rem] text-destructive">{connect.isError ? 'The connection could not start. Try again.' : 'GitHub could not be disconnected.'}</SettingsRow> : null}
  </SettingsCard>
}
