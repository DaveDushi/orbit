import { toast } from 'sonner'
import { useState, type FormEvent, type ReactNode } from 'react'
import { Copy, Key } from 'reicon-react'
import { confirmAction } from '@/components/common/confirmAction'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { OAuthConnections } from '@/features/auth/components/OAuthConnections'
import { McpSetup } from '@/features/settings/components/McpSetup'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Field, FieldContent, FieldLabel, FieldTitle } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { relativeTime, shortDate } from '@/lib/format'
import { useCan } from '@/features/workspaces/permissions'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useProjects } from '@/features/tasks/api/projects'
import { SettingsCard } from '@/components/common/SettingsCard'
import { InfoTip } from '@/components/common/InfoTip'
import { AccessPicker, ProjectPicker, type ScopeResource } from '@/components/common/ScopeAccess'
import { FieldGrid, RequiredMark, RowIcon, SettingsRow } from '@/features/settings/components/SettingsParts'
import { useApiTokens, useCreateApiToken, useRevokeApiToken } from '@/features/settings/api/apiTokens'
import type { ApiTokenScope } from '@orbit/api/generated/types.gen'
import { LoadingText } from '@/components/ui/spinner'

const EXPIRATION_OPTIONS = [
  { value: 'never', label: 'Never expires' },
  { value: '7', label: '7 days' },
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '365', label: '1 year' },
] as const

type ExpirationValue = typeof EXPIRATION_OPTIONS[number]['value']

function tokenResources(serviceAccount: boolean, projects: ReactNode): ScopeResource<ApiTokenScope>[] {
  return [
    { name: 'Tasks', hint: 'In the selected projects. Write can trash tasks; Manage adds other deletes, the trash, project members and project setup.', read: 'tasks:read', write: 'tasks:write', manage: serviceAccount ? undefined : 'tasks:manage', details: projects },
    { name: 'Docs', hint: 'Including your private docs. Manage adds doc locks and deletes of comments and, over MCP, moving, trashing and deleting docs forever, and teamspaces.', read: 'docs:read', write: 'docs:write', manage: 'docs:manage', disabled: serviceAccount },
    { name: 'Chat', hint: 'Including your private channels and DMs.', read: 'chat:read', disabled: serviceAccount },
    { name: 'Mail', hint: 'MCP only. Your mailboxes and drafts. Write includes sending mail.', read: 'mail:read', write: 'mail:write', disabled: serviceAccount },
    { name: 'Drive', hint: 'MCP only. Write can move, rename and trash files, never delete forever.', read: 'drive:read', write: 'drive:write', disabled: serviceAccount },
  ]
}


function isExpired(expiresAt?: string | null) {
  return expiresAt != null && new Date(expiresAt).getTime() <= Date.now()
}

/**
 * Workspace settings → API & MCP: the MCP address and client setup, this workspace's API tokens, and the connected
 * apps. Each part is one card (or two) in this list, so a new part (webhooks, API tools) is one more line.
 */
export function ApiMcpPage() {
  return <>
    <McpSetup tokens={<>A client that cannot sign in with OAuth can send an API token with selected permissions instead. Owners and administrators create one under API tokens below.</>} />
    <ApiTokens />
    <OAuthConnections />
  </>
}

/** Owners and admins only (`api_tokens.manage`): others see a note, and the page asks the server for no token. */
function ApiTokens() {
  const { workspace } = useWorkspace()
  const canManage = useCan('api_tokens.manage')
  const tokens = useApiTokens(workspace.id, canManage)
  const projectsQuery = useProjects(workspace.id, canManage)
  const projects = projectsQuery.data ?? []
  const revokeToken = useRevokeApiToken(workspace.id)
  const projectNames = new Map(projects.map((project) => [project.id, project.name]))
  const [creating, setCreating] = useState(false)
  const [issuedToken, setIssuedToken] = useState<string>()
  const [copied, setCopied] = useState(false)

  if (!canManage) return <SettingsCard title="API tokens"><p className="m-0 text-muted-foreground">Only workspace owners and administrators can manage API tokens.</p></SettingsCard>

  return <SettingsCard title="API tokens" description="Personal tokens, and tokens of non-login service accounts for integrations, for the public API and MCP. A secret is shown only once." actions={<Button type="button" onClick={() => setCreating(true)}>Create token</Button>} flush>
    {/* Only in this page's state: it is gone after a reload, and the server never returns it again. */}
    {issuedToken ? <div className="m-4 grid gap-2.5 rounded-lg border border-primary bg-primary/10 p-3 text-xs" role="status"><strong>Copy this token now. You cannot see it again.</strong><div className="flex items-center gap-2"><code className="min-w-0 flex-1 [overflow-wrap:anywhere] select-all">{issuedToken}</code><Button variant="outline" type="button" onClick={() => { void navigator.clipboard.writeText(issuedToken).then(() => { setCopied(true); toast('Token copied') }, () => toast.error('Could not copy the token.')) }}><Copy className="size-4" /> {copied ? 'Copied' : 'Copy'}</Button></div></div> : null}
    <div className={issuedToken ? 'flex flex-col divide-y border-t' : 'flex flex-col divide-y'}>
      {tokens.isPending ? <SettingsRow><LoadingText>Loading API tokens…</LoadingText></SettingsRow> : null}
      {tokens.isError ? <SettingsRow role="alert">API tokens could not be loaded.</SettingsRow> : null}
      {tokens.data?.length === 0 ? <SettingsRow>No active API tokens.</SettingsRow> : null}
      {tokens.data?.map((token) => <SettingsRow className="flex-nowrap" key={token.id}>
        <RowIcon><Key /></RowIcon>
        <div className="flex min-w-0 flex-1 flex-col gap-2 sm:flex-row sm:items-center sm:gap-3">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5"><span className="flex items-center gap-2 text-[0.8125rem] font-medium text-foreground">{token.name}{isExpired(token.expires_at) ? <Badge variant="destructive">Expired</Badge> : null}</span><span className="text-xs text-muted-foreground/70">{token.service_account_name ? `Service account: ${token.service_account_name}` : 'Personal token'} · <code>{token.token_prefix}…</code> · {token.all_projects ? 'All projects · ' : token.project_ids.length ? `${token.project_ids.map((id) => projectNames.get(id) ?? 'Unavailable project').join(', ')} · ` : null}{token.expires_at ? `${isExpired(token.expires_at) ? 'expired' : 'expires'} ${shortDate(token.expires_at)}` : 'never expires'} · created {relativeTime(token.created_at)}</span></div>
          {/* Phones have no room beside the text, so the badges go under it, as in the mobile app. */}
          <span className="flex flex-wrap gap-1">{token.scopes.map((scope) => <Badge variant="secondary" key={scope}>{scope}</Badge>)}</span>
        </div>
        <Button variant="ghost" type="button" disabled={revokeToken.isPending} onClick={async () => { if (await confirmAction({ title: `Revoke ${token.name}?`, description: 'The integration will lose access immediately.', confirmLabel: 'Revoke', danger: true })) revokeToken.mutate(token.id) }}>Revoke</Button>
      </SettingsRow>)}
    </div>
    {creating ? <CreateTokenDialog projects={projects} projectsLoading={projectsQuery.isPending} onClose={() => setCreating(false)} onCreated={(token) => { setIssuedToken(token); setCopied(false) }} /> : null}
  </SettingsCard>
}

/** The token form. It mounts on open, so each dialog starts empty; on success it closes and the card shows the secret. */
function CreateTokenDialog({ projects, projectsLoading, onClose, onCreated }: {
  projects: { id: string; name: string }[]
  projectsLoading: boolean
  onClose: () => void
  onCreated: (token: string) => void
}) {
  const { workspace } = useWorkspace()
  const createToken = useCreateApiToken(workspace.id)
  const canManageWebhooks = useCan('integrations.manage')
  const [name, setName] = useState('')
  const [projectIds, setProjectIds] = useState<string[]>([])
  const [allProjects, setAllProjects] = useState(false)
  const [scopes, setScopes] = useState<ApiTokenScope[]>(['tasks:read'])
  const [serviceAccount, setServiceAccount] = useState(false)
  const [expiration, setExpiration] = useState<ExpirationValue>('never')

  // Projects only limit task access, so a token without a task scope needs none.
  const taskScope = scopes.some((scope) => scope.startsWith('tasks:'))
  const ready = name.trim() !== '' && scopes.length > 0 && (!taskScope || allProjects || projectIds.length > 0)

  // A service account has task access only, so selecting it drops the docs and chat scopes.
  function selectServiceAccount(checked: boolean) {
    setServiceAccount(checked)
    if (!checked) return
    const taskScopes = scopes.filter((scope) => scope === 'tasks:read' || scope === 'tasks:write')
    setScopes(taskScopes.length ? taskScopes : ['tasks:read'])
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!ready || createToken.isPending) return
    const issued = await createToken.mutateAsync({ name: name.trim(), projectIds: taskScope && !allProjects ? projectIds : [], allProjects: taskScope && allProjects, scopes, serviceAccount, expiresInDays: expiration === 'never' ? null : Number(expiration) })
    onCreated(issued.token)
    onClose()
  }

  return <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
    <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-2xl">
      <DialogHeader>
        <DialogTitle>Create API token</DialogTitle>
        <DialogDescription>Create a personal token, or select a non-login service account for an integration. The secret is shown only once.</DialogDescription>
      </DialogHeader>
      {/* the error shows below; the catch only keeps a failed create from being an unhandled rejection */}
      <form id="api-token-form" onSubmit={(event) => void submit(event).catch(() => undefined)}>
        <FieldGrid>
        <Field><FieldLabel htmlFor="api-token-name">Name <RequiredMark /></FieldLabel><Input id="api-token-name" autoFocus value={name} maxLength={100} onChange={(event) => setName(event.target.value)} placeholder="Discord bot" /></Field>
        <Field>
          <FieldLabel htmlFor="api-token-expiration">Expiration</FieldLabel>
          {/* `items` lets Select.Value render the option label instead of the raw value. */}
          <Select items={EXPIRATION_OPTIONS} value={expiration} onValueChange={(value) => setExpiration(value as ExpirationValue)}>
            <SelectTrigger id="api-token-expiration" aria-label="Expiration">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {EXPIRATION_OPTIONS.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
            </SelectContent>
          </Select>
        </Field>
        {/* a choice card: the whole card toggles the checkbox and tints while checked */}
        <FieldLabel className="min-[900px]:col-span-2">
          <Field orientation="horizontal">
            <Checkbox checked={serviceAccount} onCheckedChange={selectServiceAccount} />
            <FieldContent>
              <FieldTitle className="gap-1.5">Use a service account <InfoTip text="For bots, such as a Discord bot. Changes show as made by this account, not by you. Tokens with the same name share one account." /></FieldTitle>
            </FieldContent>
          </Field>
        </FieldLabel>
        <div className="min-[900px]:col-span-2">
          <AccessPicker id="api-token-access" resources={tokenResources(serviceAccount, taskScope ? <ProjectPicker id="api-token-projects" projects={projects} selected={projectIds} onChange={setProjectIds} all={allProjects} onAllChange={setAllProjects} empty={projectsLoading ? 'Loading projects…' : projects.length ? undefined : 'This workspace has no active projects.'} /> : null)} scopes={scopes} onChange={setScopes} />
        </div>
        {serviceAccount || !canManageWebhooks ? null : (
          <FieldLabel className="min-[900px]:col-span-2">
            <Field orientation="horizontal">
              <Checkbox checked={scopes.includes('webhooks:manage')} onCheckedChange={(checked) => setScopes(checked ? [...scopes, 'webhooks:manage'] : scopes.filter((scope) => scope !== 'webhooks:manage'))} />
              <FieldContent>
                <FieldTitle className="gap-1.5">Manage webhooks <InfoTip text="REST API only: lists, creates, changes and deletes the workspace's outgoing webhooks. Works only while you are a workspace owner or admin, and not with a token limited to some projects." /></FieldTitle>
              </FieldContent>
            </Field>
          </FieldLabel>
        )}
        {createToken.isError ? <p className="m-0 text-destructive min-[900px]:col-span-2" role="alert">The API token could not be created.</p> : null}
        </FieldGrid>
      </form>
      <DialogFooter>
        <Button variant="outline" type="button" onClick={onClose}>Cancel</Button>
        <Button type="submit" form="api-token-form" disabled={createToken.isPending || !ready}>Create token</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
}
