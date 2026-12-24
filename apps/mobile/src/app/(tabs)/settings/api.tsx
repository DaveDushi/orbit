import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Share, View } from 'react-native'

import { CheckRow, SelectField } from '../../../components/settings/Fields'
import { ConfirmDialog, type ConfirmRequest, Dialog } from '../../../components/settings/Dialog'
import { ConnectedApps, McpCards } from '../../../components/settings/Mcp'
import { Badge, FieldLabel, Note, OptionHint, OptionText, RowIcon, RowText, SettingsCard, SettingsRow, SettingsShell, WORKSPACE_NAV } from '../../../components/settings/Shell'
import * as tokens from '../../../data/api-tokens'
import { copyText } from '../../../data/copy'
import { relativeTime, shortDate } from '../../../data/format'
import { useOAuthConnections } from '../../../hooks/account'
import { useOrbit } from '../../../orbit-context'
import { useProjects } from '../../../queries'
import { errorMessage } from '../../../session-context'
import { Button, Input, Text } from '../../../ui'

const LEVELS: readonly { value: tokens.AccessLevel; label: string }[] = [
  { value: 'none', label: 'No access' },
  { value: 'read', label: 'Read' },
  { value: 'write', label: 'Write' },
  { value: 'manage', label: 'Manage' },
]

const EMPTY: tokens.TokenForm = { name: '', scopes: ['tasks:read'], projectIds: [], allProjects: false, serviceAccount: false, expiration: 'never' }

/**
 * The web's Settings → API & MCP: the MCP address and client setup, this workspace's API tokens and the connected apps.
 * Each part is one card (or two) in this list, so a new part is one more line. `/settings/api-tokens` opens this page.
 */
export default function ApiMcpScreen() {
  const { client, workspace, workspaceId } = useOrbit()
  const canManage = workspace.permissions.includes('api_tokens.manage')
  const list = useQuery({ queryKey: ['api-tokens', workspaceId], queryFn: () => tokens.apiTokens(client, workspaceId), enabled: canManage })
  const connections = useOAuthConnections()
  return (
    <SettingsShell
      title="Settings"
      nav={WORKSPACE_NAV}
      refreshing={list.isRefetching || connections.isRefetching}
      onRefresh={() => void Promise.all([connections.refetch(), ...(canManage ? [list.refetch()] : [])])}
    >
      <McpCards tokens="A client that cannot sign in with OAuth can send an API token with selected permissions instead. Owners and administrators create one under API tokens below." />
      {canManage ? (
        <ApiTokens />
      ) : (
        <SettingsCard title="API tokens">
          <Note>Only workspace owners and administrators can manage API tokens.</Note>
        </SettingsCard>
      )}
      <ConnectedApps />
    </SettingsShell>
  )
}

/**
 * Owners and admins only (`api_tokens.manage`): personal and service-account tokens. Create token opens the form in a
 * dialog; the new secret shows once above the list (selectable, with Share), only in this screen's state.
 */
function ApiTokens() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const key = ['api-tokens', workspaceId]
  const list = useQuery({ queryKey: key, queryFn: () => tokens.apiTokens(client, workspaceId) })
  const projects = useProjects()
  const onSettled = () => void queryClient.invalidateQueries({ queryKey: key })
  const revoke = useMutation({ mutationFn: (id: string) => tokens.revokeToken(client, workspaceId, id), onSettled })
  const [creating, setCreating] = useState(false)
  const [issued, setIssued] = useState<string | null>(null)
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  const projectNames = new Map((projects.data ?? []).map((project) => [project.id, project.name]))

  return (
    <SettingsCard
      title="API tokens"
      description="Personal tokens, and tokens of non-login service accounts for integrations, for the public API and MCP. A secret is shown only once."
      actions={<Button label="Create token" size="sm" onPress={() => setCreating(true)} />}
      flush
    >
      {issued ? (
        <View accessibilityRole="alert" className="m-4 gap-2.5 rounded-lg border border-primary bg-primary/10 p-3">
          <Text className="font-noto-semibold text-[12px]">Copy this token now. You cannot see it again.</Text>
          <Text selectable className="font-mono text-[12px]">{issued}</Text>
          <View className="flex-row gap-2">
            <Button label="Copy" icon="copy" variant="outline" size="sm" onPress={() => void copyText(issued, 'Token copied')} />
            <Button label="Share" icon="send" variant="outline" size="sm" onPress={() => void Share.share({ message: issued })} />
          </View>
        </View>
      ) : null}
      <View className={issued ? 'border-t border-border' : ''}>
        {list.isPending ? <View className="p-4"><Note loading>Loading API tokens…</Note></View> : null}
        {list.isError ? <View className="p-4"><Note error>API tokens could not be loaded.</Note></View> : null}
        {list.data?.length === 0 ? <View className="p-4"><Note>No active API tokens.</Note></View> : null}
        {list.data?.map((token, index) => {
          const expired = tokens.isExpired(token.expires_at)
          const projectText = token.all_projects ? 'All projects · ' : token.project_ids.length ? `${token.project_ids.map((id) => projectNames.get(id) ?? 'Unavailable project').join(', ')} · ` : ''
          const expiry = token.expires_at ? `${expired ? 'expired' : 'expires'} ${shortDate(token.expires_at)}` : 'never expires'
          return (
            <SettingsRow key={token.id} first={index === 0}>
              <RowIcon icon="key" />
              <View className="flex-1 min-w-0 gap-1.5">
                <RowText
                  title={token.name}
                  badges={expired ? <Badge label="Expired" tone="destructive" /> : null}
                  subtitle={`${token.service_account_name ? `Service account: ${token.service_account_name}` : 'Personal token'} · ${token.token_prefix}… · ${projectText}${expiry} · created ${relativeTime(token.created_at)}`}
                />
                <View className="flex-row flex-wrap gap-1">
                  {token.scopes.map((scope) => <Badge key={scope} label={scope} tone="secondary" />)}
                </View>
              </View>
              <Button
                label="Revoke"
                variant="ghost"
                size="sm"
                disabled={revoke.isPending}
                onPress={() => setConfirm({ title: `Revoke ${token.name}?`, description: 'The integration will lose access immediately.', confirmLabel: 'Revoke', danger: true, onConfirm: () => revoke.mutate(token.id) })}
              />
            </SettingsRow>
          )
        })}
        {revoke.isError ? <View className="p-4"><Note error>The token could not be revoked. {errorMessage(revoke.error)}</Note></View> : null}
      </View>
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
      {/* mounted only while open, so each dialog starts with an empty form */}
      {creating ? <CreateTokenDialog onClose={() => setCreating(false)} onCreated={setIssued} /> : null}
    </SettingsCard>
  )
}

function CreateTokenDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (secret: string) => void }) {
  const { client, workspace, workspaceId } = useOrbit()
  const canManageWebhooks = workspace.permissions.includes('integrations.manage')
  const queryClient = useQueryClient()
  const projects = useProjects()
  const create = useMutation({ mutationFn: (form: tokens.TokenForm) => tokens.createToken(client, workspaceId, form), onSettled: () => void queryClient.invalidateQueries({ queryKey: ['api-tokens', workspaceId] }) })
  const [form, setForm] = useState<tokens.TokenForm>(EMPTY)
  const set = (fields: Partial<tokens.TokenForm>) => setForm((current) => ({ ...current, ...fields }))
  const activeProjects = (projects.data ?? []).filter((project) => !project.deleted_at)

  const submit = () => {
    if (!tokens.tokenFormReady(form) || create.isPending) return
    create.mutate(form, {
      onSuccess: (secret) => {
        onCreated(secret)
        onClose()
      },
    })
  }

  return (
    <Dialog
      visible
      title="Create API token"
      description="Create a personal token, or select a non-login service account for an integration. The secret is shown only once."
      onClose={onClose}
      footer={
        <>
          <Button label="Cancel" variant="outline" onPress={onClose} />
          <Button label="Create token" loading={create.isPending} disabled={!tokens.tokenFormReady(form)} onPress={submit} />
        </>
      }
    >
      <View className="gap-4">
        <Input label="Name" required value={form.name} maxLength={100} placeholder="Discord bot" onChangeText={(name) => set({ name })} />
        <SelectField label="Expiration" value={form.expiration} options={tokens.EXPIRATION_OPTIONS} onChange={(value) => set({ expiration: value as tokens.Expiration })} />
        {/* a choice card: tinted while checked */}
        <View className={`gap-1 rounded-lg border px-3 py-2 ${form.serviceAccount ? 'border-primary bg-primary/5' : 'border-border'}`}>
          <CheckRow label="Use a service account" checked={form.serviceAccount} onChange={(checked) => set(checked ? { serviceAccount: true, scopes: tokens.serviceAccountScopes(form.scopes) } : { serviceAccount: false })} />
          <OptionHint>For bots, such as a Discord bot. Changes show as made by this account, not by you. Tokens with the same name share one account.</OptionHint>
        </View>
        <View className="gap-4">
          <FieldLabel>Access</FieldLabel>
          {tokens.tokenResources(form.serviceAccount).map((resource) => {
            const level = tokens.accessLevel(resource, form.scopes)
            return (
              <View key={resource.name} className="gap-2">
                <OptionText title={resource.name} help={resource.hint} />
                <View accessibilityRole="radiogroup" accessibilityLabel={resource.name} className="flex-row flex-wrap gap-1.5">
                  {LEVELS.filter((option) => option.value !== 'manage' || resource.manage).map((option) => {
                    const available = tokens.levelAvailable(resource, option.value)
                    return (
                      <Button
                        key={option.value}
                        label={option.label}
                        size="sm"
                        variant={option.value === level ? 'primary' : 'outline'}
                        disabled={!available}
                        onPress={available ? () => set({ scopes: tokens.withAccessLevel(resource, form.scopes, option.value) }) : undefined}
                      />
                    )
                  })}
                </View>
                {resource.read === 'tasks:read' && tokens.hasTaskScope(form.scopes) ? (
                  <View className="border-l border-border pl-4">
                    <CheckRow label="All projects, including future ones" checked={form.allProjects} onChange={(allProjects) => set({ allProjects })} />
                    {form.allProjects
                      ? null
                      : activeProjects.map((project) => (
                          <CheckRow
                            key={project.id}
                            label={project.name}
                            checked={form.projectIds.includes(project.id)}
                            onChange={(checked) => set({ projectIds: checked ? [...form.projectIds, project.id] : form.projectIds.filter((id) => id !== project.id) })}
                          />
                        ))}
                    {!form.allProjects && projects.isPending ? <Note loading>Loading projects…</Note> : null}
                    {!form.allProjects && projects.data && activeProjects.length === 0 ? <Note>This workspace has no active projects.</Note> : null}
                  </View>
                ) : null}
              </View>
            )
          })}
        </View>
        {form.serviceAccount || !canManageWebhooks ? null : (
          <CheckRow
            label="Manage webhooks"
            hint="REST API only: lists, creates, changes and deletes the workspace's outgoing webhooks. Works only while you are a workspace owner or admin, and not with a token limited to some projects."
            checked={form.scopes.includes('webhooks:manage')}
            onChange={(checked) => set({ scopes: checked ? [...form.scopes, 'webhooks:manage'] : form.scopes.filter((scope) => scope !== 'webhooks:manage') })}
          />
        )}
        {create.isError ? <Note error>The API token could not be created. {errorMessage(create.error)}</Note> : null}
      </View>
    </Dialog>
  )
}
