import { emailLine } from '@orbit/api/members'
import { useState } from 'react'
import { Pressable, Share, View } from 'react-native'
import { TextInput } from '../../../ui/scaled'

import { ActionSheet, ConfirmDialog, type ConfirmRequest, type SheetAction } from '../../../components/settings/Dialog'
import { ProfilePicture } from '../../../components/settings/ProfilePicture'
import { Badge, FieldLabel, Note, RowText, Segmented, SettingsCard, SettingsRow, SettingsShell, WORKSPACE_NAV } from '../../../components/settings/Shell'
import { filterMembers, type InviteRole, invitationProblem, type MemberAction, memberActions, roleLabel } from '../../../data/account-api'
import { copyText } from '../../../data/copy'
import { shortDate } from '../../../data/format'
import type { MemberRecord } from '../../../data/orbit'
import { useAuthOptions, useInvitations, useMemberWrites, useWorkspaceRoles } from '../../../hooks/account'
import { useOrbit } from '../../../orbit-context'
import { useConversations, useMembers } from '../../../queries'
import { errorMessage } from '../../../session-context'
import { alpha, useTheme } from '../../../theme'
import { Button, Icon, IconButton, Input, Text, LabelTip } from '../../../ui'

const INVITE_ROLES = [
  { value: 'member', label: 'Member' },
  { value: 'admin', label: 'Admin' },
  { value: 'guest', label: 'Guest' },
] as const

const ACTION_LABELS: Record<Exclude<MemberAction['kind'], 'role'>, string> = { customRole: 'Set custom role', transfer: 'Transfer ownership', suspend: 'Suspend member', resume: 'Resume member', remove: 'Remove member' }
const ACTION_ICONS = { role: 'userEdit', customRole: 'shieldUser', transfer: 'crown', suspend: 'lock', resume: 'unlock', remove: 'trash' } as const

/** The web's Members page: search, the members with their roles and Manage menu, then invitations. */
export default function MembersScreen() {
  const { workspace, user } = useOrbit()
  const { colors } = useTheme()
  const members = useMembers()
  const canManage = workspace.permissions.includes('members.manage')
  const canManageRoles = workspace.permissions.includes('roles.manage')
  const roles = useWorkspaceRoles(canManageRoles)
  const writes = useMemberWrites()
  const [search, setSearch] = useState('')
  const [managing, setManaging] = useState<MemberRecord | null>(null)
  const [assigning, setAssigning] = useState<MemberRecord | null>(null)
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  // An agent whose card does not list you is not shown (its messages still show its name).
  const list = filterMembers((members.data ?? []).filter((member) => !member.agent_unavailable), search)
  const writeError = [writes.changeRole, writes.setCustomRole, writes.remove, writes.transfer, writes.suspension].find((write) => write.isError)?.error

  const run = (member: MemberRecord, action: MemberAction) => {
    if (action.kind === 'role') writes.changeRole.mutate({ member, role: action.role })
    else if (action.kind === 'customRole') setAssigning(member)
    else if (action.kind === 'transfer')
      setConfirm({ title: `Transfer ownership of ${workspace.name} to ${member.display_name}?`, confirmLabel: 'Transfer ownership', danger: true, onConfirm: () => writes.transfer.mutate(member) })
    else if (action.kind === 'suspend')
      setConfirm({
        title: `Suspend ${member.display_name}?`,
        description: 'They are signed out at once on the web, desktop and iPhone, and cannot sign in until you resume them. Their API tokens, MCP connections and push notifications end. Their data and password stay.',
        confirmLabel: 'Suspend member',
        danger: true,
        onConfirm: () => writes.suspension.mutate({ member, suspended: true }),
      })
    else if (action.kind === 'resume')
      setConfirm({
        title: `Resume ${member.display_name}?`,
        description: 'They can sign in again with the same password. Their old sessions and API tokens stay ended.',
        confirmLabel: 'Resume member',
        onConfirm: () => writes.suspension.mutate({ member, suspended: false }),
      })
    else setConfirm({ title: `Remove ${member.display_name}?`, description: 'They lose access to this workspace.', confirmLabel: 'Remove member', danger: true, onConfirm: () => writes.remove.mutate(member) })
  }
  const sheet: SheetAction[] = managing
    ? memberActions(managing, user.id, canManageRoles).map((action) => ({
        label: action.kind === 'role' ? (managing.role === 'guest' ? 'Convert to member' : `Make ${action.role}`) : ACTION_LABELS[action.kind],
        icon: ACTION_ICONS[action.kind],
        destructive: action.kind === 'remove' || action.kind === 'suspend',
        onPress: () => run(managing, action),
      }))
    : []
  // the custom roles to pick from, the current one checked, then taking it away
  const roleItems = roles.data?.items ?? []
  const roleSheet: SheetAction[] = assigning
    ? [
        ...(roleItems.length === 0
          ? [{ label: roles.isPending ? 'Loading roles…' : roles.isError ? 'Roles could not be loaded.' : 'No custom roles yet', detail: roles.isPending || roles.isError ? undefined : 'Create one in Roles.', disabled: true, onPress: () => {} }]
          : []),
        ...(assigning.can_hold_custom_role ? roleItems : []).map((role): SheetAction => ({
          label: role.name,
          icon: assigning.custom_role?.id === role.id ? 'checkCircle' : 'circle',
          onPress: () => writes.setCustomRole.mutate({ member: assigning, roleId: role.id }),
        })),
        ...(assigning.custom_role ? [{ label: 'Remove custom role', icon: 'close', destructive: true, onPress: () => writes.setCustomRole.mutate({ member: assigning, roleId: null }) } satisfies SheetAction] : []),
      ]
    : []

  return (
    <SettingsShell title="Settings" nav={WORKSPACE_NAV} refreshing={members.isRefetching} onRefresh={() => void members.refetch()}>
      <SettingsCard title="Members" flush>
        <View className="p-3 border-b border-border">
          <View className="h-8 flex-row items-center gap-2 px-2.5 rounded-lg border border-input">
            <Icon name="search" size={14} color={alpha(colors.mutedForeground, 0.7)} />
            <TextInput
              accessibilityLabel="Search members"
              placeholder="Search members"
              placeholderTextColor={colors.mutedForeground}
              value={search}
              onChangeText={setSearch}
              autoCapitalize="none"
              autoCorrect={false}
              className="font-noto text-[14px] leading-[1.45] flex-1 py-0 text-foreground"
            />
            {search ? <IconButton icon="close" label="Clear search" size={22} iconSize={12} color={colors.mutedForeground} onPress={() => setSearch('')} /> : null}
          </View>
        </View>
        {members.isPending ? <View className="p-4"><Note loading>Loading workspace members…</Note></View> : null}
        {members.isError ? <View className="p-4"><Note error>Workspace members could not be loaded.</Note></View> : null}
        {members.data && list.length === 0 ? <View className="p-4"><Note>No matching members. Try a different name, email address, or role.</Note></View> : null}
        {list.map((member, index) => {
          const actions = memberActions(member, user.id, canManageRoles)
          return (
            <SettingsRow key={member.id} first={index === 0}>
              <ProfilePicture id={member.user_id} name={member.display_name} url={member.avatar_url} size={28} />
              <RowText
                title={member.display_name}
                subtitle={emailLine(member.email, member.display_name)}
                badges={
                  <>
                    {member.user_id === user.id ? <Badge label="You" /> : null}
                    {member.suspended_at ? <Badge label="Suspended" tone="destructive" /> : null}
                  </>
                }
              />
              <View className="items-end gap-1">
                <Badge label={roleLabel(member.role)} tone="secondary" />
                {member.custom_role ? <Badge label={member.custom_role.name} tone="outline" /> : null}
              </View>
              {actions.length > 0 ? <Button label="Manage" size="sm" variant="outline" onPress={() => setManaging(member)} /> : null}
            </SettingsRow>
          )
        })}
        {writeError ? <View className="p-4"><Note error>{errorMessage(writeError)}</Note></View> : null}
      </SettingsCard>

      {canManage ? <Invite /> : null}
      {canManage ? <PendingInvitations /> : null}

      <ActionSheet visible={managing !== null} title={managing?.display_name} actions={sheet} onClose={() => setManaging(null)} />
      <ActionSheet visible={assigning !== null} title={assigning ? `Custom role of ${assigning.display_name}` : undefined} actions={roleSheet} onClose={() => setAssigning(null)} />
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
    </SettingsShell>
  )
}

function Invite() {
  const { workspace } = useOrbit()
  const { invite } = useMemberWrites()
  const emailEnabled = useAuthOptions().data?.email_enabled ?? false
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<InviteRole>('member')
  const [channelIds, setChannelIds] = useState<string[]>([])
  const [problem, setProblem] = useState<string | null>(null)
  // The role is the one the link was issued with, not the role picked since.
  const [link, setLink] = useState<{ url: string; role: InviteRole } | null>(null)
  const [sent, setSent] = useState<string | null>(null)
  const send = (delivery: 'manual' | 'smtp') => {
    const address = email.trim()
    if (!address) return
    setSent(null)
    const reason = invitationProblem(role, channelIds)
    setProblem(reason)
    if (reason) return
    invite.mutate(
      { email: address, role, channelIds, delivery },
      {
        onSuccess: ({ url }) => {
          if (delivery === 'manual') setLink(url ? { url, role } : null)
          else {
            setLink(null)
            setEmail('')
            setSent(`Invitation sent to ${address}`)
          }
        },
      },
    )
  }
  // only owners and admins make admins: a custom role that manages members cannot (the server refuses)
  const inviteRoles = INVITE_ROLES.filter((option) => workspace.role !== 'member' || option.value !== 'admin')
  return (
    <SettingsCard
      title="Invite a member"
      description="Create a reusable invitation link or deliver it by email."
      actions={
        <>
          <Button label="Send email" icon="bell" variant="outline" disabled={!emailEnabled || invite.isPending || !email.trim()} onPress={() => send('smtp')} />
          <Button label="Generate link" icon="plus" disabled={invite.isPending || !email.trim()} onPress={() => send('manual')} />
        </>
      }
    >
      <View className="gap-4">
        <Input label="Email address" required value={email} onChangeText={setEmail} placeholder="teammate@example.com" keyboardType="email-address" autoCapitalize="none" autoCorrect={false} autoComplete="email" />
        <Segmented label="Role" value={role} options={inviteRoles} onChange={setRole} />
        {role === 'guest' ? <GuestChannels value={channelIds} onChange={setChannelIds} /> : null}
        {problem ? <Note error>{problem}</Note> : null}
        {!emailEnabled ? <Note>Email delivery is not configured. Share the invitation link instead.</Note> : null}
        {link ? (
          <View className="gap-2">
            <Input label={`Invitation link (${roleLabel(link.role)})`} value={link.url} editable={false} selectTextOnFocus />
            <View className="flex-row gap-2">
              <Button label="Copy link" icon="copy" variant="outline" onPress={() => void copyText(link.url, 'Link copied')} />
              <Button label="Share link" icon="send" variant="outline" onPress={() => void Share.share({ message: link.url })} />
            </View>
          </View>
        ) : null}
        {sent ? <Note>{sent}</Note> : null}
        {invite.isError ? <Note error>{errorMessage(invite.error)}</Note> : null}
      </View>
    </SettingsCard>
  )
}

/** The private channels a guest joins: the open private channels the admin is in. */
function GuestChannels({ value, onChange }: { value: readonly string[]; onChange: (ids: string[]) => void }) {
  const { colors } = useTheme()
  const conversations = useConversations()
  const channels = (conversations.data ?? [])
    .filter((conversation) => conversation.kind === 'private' && !conversation.archived)
    .sort((a, b) => a.name.localeCompare(b.name))
  return (
    <View className="gap-1.5">
      <LabelTip label="Channels" text="A guest sees only these private channels and the people in them." />
      {conversations.isPending ? <Note>Loading channels…</Note> : null}
      {conversations.isError && !conversations.data ? (
        <View className="flex-row items-center gap-2">
          <Note error>Channels could not be loaded.</Note>
          <Button label="Retry" variant="outline" size="sm" disabled={conversations.isFetching} onPress={() => void conversations.refetch()} />
        </View>
      ) : null}
      {conversations.data && channels.length === 0 ? <Note>You are in no private channel. Make one in Chat first.</Note> : null}
      {channels.map((channel) => {
        const checked = value.includes(channel.id)
        return (
          <Pressable
            key={channel.id}
            accessibilityRole="checkbox"
            accessibilityState={{ checked }}
            accessibilityLabel={channel.name}
            onPress={() => onChange(checked ? value.filter((id) => id !== channel.id) : [...value, channel.id])}
            className="h-10 flex-row items-center gap-2 rounded-md border border-border px-3 active:bg-muted"
          >
            <Icon name={checked ? 'checkCircle' : 'circle'} size={18} color={checked ? colors.primary : colors.mutedForeground} />
            <Icon name="lock" size={14} color={colors.mutedForeground} />
            <Text numberOfLines={1} className="flex-1 text-[14px]">{channel.name}</Text>
          </Pressable>
        )
      })}
    </View>
  )
}

function PendingInvitations() {
  const invitations = useInvitations(true)
  const { revokeInvitation } = useMemberWrites()
  if (invitations.isPending) return <SettingsCard title="Pending invitations"><Note loading>Loading invitations…</Note></SettingsCard>
  if (invitations.isError) return <SettingsCard title="Pending invitations"><Note error>Invitations could not be loaded.</Note></SettingsCard>
  if (invitations.data.length === 0) return null
  return (
    <SettingsCard title="Pending invitations" description="Invitation links that have not been accepted." flush>
      {invitations.data.map((invitation, index) => (
        <SettingsRow key={invitation.id} first={index === 0}>
          <RowText title={invitation.email} subtitle={`Expires ${shortDate(invitation.expires_at)}`} />
          <Badge label={roleLabel(invitation.role)} tone="secondary" />
          <Button label="Revoke" variant="ghost" size="sm" disabled={revokeInvitation.isPending} onPress={() => revokeInvitation.mutate(invitation.id)} />
        </SettingsRow>
      ))}
      {revokeInvitation.isError ? <View className="p-4"><Note error>Invitation revocation failed. {errorMessage(revokeInvitation.error)}</Note></View> : null}
    </SettingsCard>
  )
}
