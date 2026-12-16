import type { AgentProfile } from '@orbit/api/agent'
import { CopyIdField } from '@/features/settings/components/CopyId'

type ConnectionProfile = Pick<AgentProfile, 'id' | 'user_id'> & {
  external?: AgentProfile['external'] & { workspace_id?: string; agent_id?: string }
}

export function ConnectionIds({ agent, workspaceId, userId }: { agent: ConnectionProfile; workspaceId: string; userId?: string }) {
  return (
    <fieldset className="flex min-w-0 flex-col gap-3 border-t border-border pt-4">
      <legend className="pr-2 text-sm font-medium text-foreground">Connection IDs</legend>
      <CopyIdField id="external-server-url" label="Server URL" value={window.location.origin} help="Use this as the server origin." />
      <CopyIdField id="external-workspace-id" label="Workspace ID" value={agent.external?.workspace_id ?? workspaceId} help="Sent as team_id in push events." />
      <CopyIdField id="external-agent-id" label="Agent ID" value={agent.external?.agent_id ?? agent.id} help="Sent as api_app_id in push events." />
      {userId ? <CopyIdField id="external-user-id" label="Your User ID" value={userId} help="Sent as event.user when you write the message. Use this to link your account." /> : null}
    </fieldset>
  )
}
