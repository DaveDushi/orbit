import { router } from 'expo-router'
import { useState } from 'react'
import { Alert, Image, View } from 'react-native'
import { AGENT_BILLINGS, AGENT_DEFAULT_CHOICE as DEFAULT, ANSWER_LEVELS, DEFAULT_SANDBOX_HELP, FULL_ACCESS_HELP, MAX_AGENT_SUMMARY_CHARS, hasFullAccess, withFullAccess, agentAccessLabel, agentRunStatusView, agentSummaryLine, type AgentBilling, type AgentProfile, type AgentProfiles, type AgentRunStatus, type AnswerLevel } from '@orbit/api/agent'
import { sandboxDraft, sandboxInput, type SandboxDraft } from '@orbit/api/agentSandbox'
import { selectionOf, toggleSection, withSelection } from '@orbit/api/selection'

import { ConfirmDialog, type ConfirmRequest } from '../settings/Dialog'
import { CheckRow, SelectField } from '../settings/Fields'
import { Badge, FieldLabel, Note, OptionHint, Segmented, SettingsCard, SettingsRow, Toggle } from '../settings/Shell'
import { ProfilePicture } from '../settings/ProfilePicture'
import { FormSheet } from '../chat/Sheet'
import { agentChannelChoices, agentFormOf, agentNameValid, answerLevelLabel, channelsLabel, defaultAgentInput, problemDetail, servicesLabel, toolGroups, type AgentForm } from '../../data/agentic'
import type { UploadFile } from '../../data/account-api'
import { pickImage } from '../../hooks/account'
import { useChatWrite } from '../../hooks/chat'
import * as chat from '../../data/chat-api'
import { useAgentProfiles, useDeleteAgentProfile, useSaveAgentProfile, useSaveDefaultAgent, useStopAllAgentRuns } from '../../hooks/agent'
import { SANDBOX_TOOL, sandboxOff, useAgentSandbox, useSaveAgentSandbox } from '../../hooks/agentSandbox'
import { SandboxFields } from './AgentSandbox'
import { useOrbit } from '../../orbit-context'
import { useConversations, useMembers } from '../../queries'
import { errorMessage } from '../../session-context'
import { Button, Input, LabelTip, Text } from '../../ui'

/** What the sheet edits: the default agent, a custom agent, or a new one (`agent` null). */
type Editing = { kind: 'default' } | { kind: 'custom'; agent: AgentProfile | null }

/** The web's Agentic → Agents: the default agent first, then the others. Every member reads them; owners and admins manage them. */
export function AgentsCard() {
  const profiles = useAgentProfiles()
  const remove = useDeleteAgentProfile()
  const stopAll = useStopAllAgentRuns()
  // The emergency stop: every run of the agent here stops, its waiting messages are dropped; routines stay on.
  const askStopAll = (id: string, name: string) =>
    setConfirm({
      title: `Stop all runs of ${name}?`,
      description: `Every run of ${name} in this workspace stops now, and messages that wait for it are dropped. Its routines and heartbeats stay on. People can ask it again at once.`,
      confirmLabel: 'Stop all runs',
      danger: true,
      onConfirm: () =>
        stopAll.mutate(id, {
          onSuccess: (stopped) => Alert.alert('Runs stopped', stopped === 0 ? `${name} had no running runs.` : stopped === 1 ? `Stopped 1 run of ${name}.` : `Stopped ${stopped} runs of ${name}.`),
        }),
    })
  const [editing, setEditing] = useState<Editing | null>(null)
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  const data = profiles.data
  const agents = data?.agents ?? []
  const main = data?.default_agent
  const defaultName = main?.name ?? 'the default agent'

  return (
    <SettingsCard
      title="Agents"
      description={data && !data.can_manage
        ? 'The agents you can use. Send one a direct message (Message), or @mention it in its channels. It works with your permissions only and asks for your yes before changes. An agent that runs on your own ChatGPT account needs your sign-in first (Connect).'
        : `${defaultName} and the workspace's other agents, each with its own name, instructions, tools, connected services, model and channels. People @mention one in its channels or send it a direct message. It works with their permissions only and asks for their yes before changes.`}
      actions={data?.can_manage ? <Button label="New agent" size="sm" disabled={agents.length >= data.max_agents} onPress={() => setEditing({ kind: 'custom', agent: null })} /> : null}
      flush
    >
      {profiles.isPending ? <View className="p-4"><Note loading>Loading the agents…</Note></View> : null}
      {profiles.isError ? (
        <View className="p-4 gap-2 items-start">
          <Note error>The agents could not be loaded.</Note>
          <Button label="Retry" variant="ghost" onPress={() => void profiles.refetch()} />
        </View>
      ) : null}
      {data && main ? (
        <>
          <AgentRow first id={main.user_id} name={main.name} avatarUrl={main.avatar_url} badges={[{ label: 'Default' }, ...runBadge(main.run_status), ...(data.can_manage ? [...(main.billing === 'workspace' ? (main.run_status ? [] : [{ label: 'Workspace pays', secondary: true }]) : main.model ? [{ label: main.model, outline: true }] : []), { label: `${answerLevelLabel(main.answer_level)} answers`, outline: true }, ...(data.agent_sandbox ? [main.sandbox ? { label: 'Sandbox on', secondary: true } : { label: 'Sandbox off', outline: true }] : [])] : [])]} line={`Every channel and direct messages${data.can_manage ? ` · ${servicesLabel(data, main.integration_ids)}` : ''}`} summary={agentSummaryLine(main)}>
            <View className="flex-row flex-wrap justify-end">
              <AgentActions userId={main.user_id} name={main.name} status={main.run_status} />
              {data.can_manage ? (
                <>
                  <Button label="Edit" variant="ghost" size="sm" onPress={() => setEditing({ kind: 'default' })} />
                  <Button label="Stop all runs" variant="ghost" size="sm" onPress={() => askStopAll('default', main.name)} />
                </>
              ) : null}
            </View>
          </AgentRow>
          {agents.map((agent) => (
            <AgentRow key={agent.id} id={agent.user_id} name={agent.name} avatarUrl={agent.avatar_url} badges={[...(agent.kind === 'external' ? [{ label: 'External', secondary: true }, ...(agent.external?.push_state === 'failing' ? [{ label: 'Push failing', outline: true }] : [])] : [...runBadge(agent.run_status), ...(data.can_manage ? [{ label: `${agent.tools.length} tools`, secondary: true }, ...(hasFullAccess(agent.tools) ? [{ label: 'Full app access', secondary: true }] : []), ...(agent.billing === 'workspace' ? (agent.run_status ? [] : [{ label: 'Workspace pays', secondary: true }]) : agent.model ? [{ label: agent.model, outline: true }] : []), { label: `${answerLevelLabel(agent.answer_level)} answers`, outline: true }] : [])]), ...(agent.selected_users_only ? [{ label: 'Private', outline: true }] : [])]} line={`${agent.kind === 'external' ? `${channelsLabel(agent)}${agent.external?.allow_dms ? ' and direct messages' : ''} · run outside Orbit` : `${channelsLabel(agent)}${data.can_manage ? ` · ${servicesLabel(data, agent.integration_ids)}` : ''}`}${data.can_manage ? ` · ${agentAccessLabel(agent)}` : ''}`} summary={agentSummaryLine(agent)}>
              <View className="flex-row flex-wrap justify-end">
                {agent.usable !== false && (agent.kind !== 'external' || agent.external?.allow_dms) ? <AgentActions userId={agent.user_id} name={agent.name} status={agent.run_status} /> : null}
                {data.can_manage ? (
                  <>
                    {agent.tools.includes(SANDBOX_TOOL) ? <SandboxBadge agentId={agent.id} /> : null}
                    {agent.tools.includes(SANDBOX_TOOL) ? <Button label="Internet access" variant="ghost" size="sm" onPress={() => openInternet(agent.id)} /> : null}
                    <Button label="Edit" variant="ghost" size="sm" onPress={() => setEditing({ kind: 'custom', agent })} />
                    {agent.kind !== 'external' ? <Button label="Stop all runs" variant="ghost" size="sm" onPress={() => askStopAll(agent.id, agent.name)} /> : null}
                    <Button
                      label="Delete"
                      variant="ghost"
                      size="sm"
                      onPress={() =>
                        setConfirm({
                          title: `Delete ${agent.name}?`,
                          description: 'Nobody can use it any more and its routines pause. Its messages and direct messages stay readable.',
                          confirmLabel: 'Delete',
                          danger: true,
                          onConfirm: () => remove.mutate(agent.id),
                        })
                      }
                    />
                  </>
                ) : null}
              </View>
            </AgentRow>
          ))}
          {agents.length === 0 && data.can_manage ? (
            <SettingsRow>
              <Note>No other agents yet. Create one for a job, for example a blog writer that drafts Docs pages.</Note>
            </SettingsRow>
          ) : null}
          {remove.isError ? <View className="p-4"><Note error>{problemDetail(remove.error, 'The agent could not be deleted.')}</Note></View> : null}
          {stopAll.isError ? <View className="p-4"><Note error>{problemDetail(stopAll.error, 'The runs could not be stopped.')}</Note></View> : null}
        </>
      ) : null}
      {editing && data ? <AgentSheet profiles={data} editing={editing} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
    </SettingsCard>
  )
}

/** On the Agents tab: the agent's Internet access (rules, pending requests, log). */
const openInternet = (agentId: string) => router.setParams({ tab: 'agents', agent: agentId })

/** "Sandbox on" or "off" in front of an agent's buttons; nothing when the server has no sandbox. */
function SandboxBadge({ agentId }: { agentId: string }) {
  const sandbox = useAgentSandbox(agentId)
  if (!sandbox.data) return null
  return (
    <View className="justify-center pr-1">
      <Badge label={sandbox.data.settings.enabled ? 'Sandbox on' : 'Sandbox off'} tone={sandbox.data.settings.enabled ? 'secondary' : 'outline'} />
    </View>
  )
}

type RowBadge = { label: string; outline?: boolean; secondary?: boolean; destructive?: boolean }

/** Whether the agent can run for the person now, as a badge (`agentRunStatusView`); none for an external agent. */
function runBadge(status: AgentRunStatus | undefined): RowBadge[] {
  const view = agentRunStatusView(status)
  return view ? [{ label: view.label, ...(view.blocked ? { destructive: true } : { secondary: true }) }] : []
}

/** Connect (the ChatGPT sign-in on the You tab) when the person must sign in first, and Message: their DM with it. */
function AgentActions({ userId, name, status }: { userId: string; name: string; status: AgentRunStatus | undefined }) {
  const run = useChatWrite()
  const message = async () => {
    const dm = await run(`Could not open the conversation with ${name}`, (client, workspaceId) => chat.openDm(client, workspaceId, [userId]))
    if (dm) router.push(`/chat/${dm.id}`)
  }
  return (
    <>
      {agentRunStatusView(status)?.connect ? <Button label="Connect" variant="outline" size="sm" onPress={() => router.setParams({ tab: 'you' })} /> : null}
      <Button label="Message" variant="ghost" size="sm" onPress={() => void message()} />
    </>
  )
}

function AgentRow({ first = false, id, name, avatarUrl, badges, line, summary, children }: { first?: boolean; id: string; name: string; avatarUrl: string | null; badges: RowBadge[]; line: string; summary: string; children?: React.ReactNode }) {
  return (
    <View className={`px-4 py-3 gap-2 border-border ${first ? '' : 'border-t'}`}>
      <View className="flex-row items-start gap-3">
        <ProfilePicture id={id} name={name} url={avatarUrl} size={36} />
        <View className="flex-1 min-w-0 gap-1">
          <View className="flex-row flex-wrap items-center gap-1.5">
            <Text className="font-noto-medium text-[14px]">{name}</Text>
            {badges.map((badge, index) => <Badge key={index} label={badge.label} tone={badge.outline ? 'outline' : badge.secondary ? 'secondary' : badge.destructive ? 'destructive' : 'primary'} />)}
          </View>
          {summary ? <Text numberOfLines={2} className="text-[13px] text-muted-foreground">{summary}</Text> : null}
          <Text className="text-[12px] text-muted-foreground">{line}</Text>
        </View>
      </View>
      {children ? <View className="flex-row justify-end">{children}</View> : null}
    </View>
  )
}

const toggled = (list: string[], item: string, on: boolean) => (on ? [...list, item] : list.filter((own) => own !== item))

/** A section's checkbox: checked, unchecked or mixed. A tap ticks all of the section, or none when all are ticked. */
function SectionCheck({ label, name, selected, items, onChange }: { label: string; name?: string; selected: string[]; items: string[]; onChange: (next: string[]) => void }) {
  const state = selectionOf(selected, items)
  return <CheckRow header label={label} name={name} checked={state === 'all'} mixed={state === 'some'} onChange={() => onChange(toggleSection(selected, items))} />
}

/** Create or edit one agent, or edit the default agent. The avatar is uploaded after the agent is saved. */
function AgentSheet({ profiles, editing, onClose }: { profiles: AgentProfiles; editing: Editing; onClose: () => void }) {
  const { user } = useOrbit()
  const saveCustom = useSaveAgentProfile()
  const saveDefault = useSaveDefaultAgent()
  const save = editing.kind === 'default' ? saveDefault : saveCustom
  const isDefault = editing.kind === 'default'
  const custom = editing.kind === 'custom' ? editing.agent : null
  // An external agent's sheet has its name, avatar, channels and direct messages; the web card has the rest.
  const external = custom?.kind === 'external'
  const main = profiles.default_agent
  const channels = agentChannelChoices(useConversations().data ?? [], user.id)
  // The default agent's name and avatar are the installation's.
  const canRename = !isDefault || main.can_rename
  const [form, setForm] = useState<AgentForm>(() => agentFormOf(custom, isDefault ? main : undefined, user.id))
  const set = (change: Partial<AgentForm>) => {
    save.reset()
    setForm((current) => ({ ...current, ...change }))
  }
  // `undefined`: the avatar stays; `null`: removed.
  const [avatar, setAvatar] = useState<UploadFile | null | undefined>(undefined)
  const [avatarError, setAvatarError] = useState<string | null>(null)
  const savedAvatar = isDefault ? main.avatar_url : (custom?.avatar_url ?? null)
  const localUri = avatar ? (avatar as { uri?: string }).uri : undefined
  const models = [{ value: DEFAULT, label: 'Default (the Default model below)' }, ...(profiles.models?.models ?? []).map((option) => ({ value: option.id, label: option.name }))]
  if (form.model !== DEFAULT && !models.some((option) => option.value === form.model)) models.push({ value: form.model, label: form.model })
  const levels = [{ value: DEFAULT, label: 'Default' }, ...profiles.thinking_levels.map((level) => ({ value: level, label: level }))]
  const title = isDefault ? `Edit ${main.name}` : custom ? `Edit ${custom.name}` : 'New agent'
  // The sandbox settings of a saved custom agent; `sandboxEdit` stays null until they change.
  const sandbox = useAgentSandbox(custom?.id ?? null)
  const saveSandbox = useSaveAgentSandbox(custom?.id ?? '')
  const [sandboxEdit, setSandboxEdit] = useState<SandboxDraft | null>(null)
  const [defaultSandbox, setDefaultSandbox] = useState(isDefault && main.sandbox === true)
  const sandboxShown = !isDefault && form.tools.includes(SANDBOX_TOOL) && !(sandbox.isError && sandboxOff(sandbox.error))
  const sandboxValues = sandboxEdit && sandboxShown ? sandboxInput(sandboxEdit) : undefined
  const busy = save.isPending || saveSandbox.isPending
  const groups = toolGroups(profiles.tools)
  const toolNames = groups.flatMap(([, tools]) => tools.map((tool) => tool.name))
  const toolsOn = toolNames.filter((tool) => form.tools.includes(tool)).length
  const serviceIds = profiles.integrations.map((integration) => integration.id)
  const channelIds = channels.map((channel) => channel.id)

  const chooseAvatar = () => {
    setAvatarError(null)
    pickImage({ square: true, maxBytes: 512 * 1024 })
      .then((file) => file && setAvatar(file))
      .catch((error: unknown) => setAvatarError(errorMessage(error)))
  }

  const submit = () => {
    const done = { onSuccess: onClose }
    const sandboxChanged = profiles.agent_sandbox && defaultSandbox !== (main.sandbox === true)
    if (isDefault) saveDefault.mutate({ input: { ...defaultAgentInput(form, main.name), ...(sandboxChanged ? { sandbox: defaultSandbox } : {}) }, avatar }, done)
    else saveCustom.mutate({ agent: custom, form, avatar }, { onSuccess: () => (sandboxValues ? saveSandbox.mutate(sandboxValues, done) : onClose()) })
  }

  return (
    <FormSheet visible title={title} submitLabel={custom || isDefault ? 'Save' : 'Create'} canSubmit={agentNameValid(form.name) && !busy && sandboxValues !== null && (isDefault || !form.selectedOnly || form.userIds.length > 0)} busy={busy} onSubmit={submit} onClose={onClose}>
      <View className="flex-row items-center gap-3">
        {localUri ? <Image accessibilityLabel="New avatar" source={{ uri: localUri }} className="rounded-full" style={{ width: 48, height: 48 }} /> : <ProfilePicture id={isDefault ? main.user_id : (custom?.user_id ?? 'new')} name={form.name || '?'} url={avatar === null ? null : savedAvatar} size={48} />}
        {canRename ? (
          <View className="flex-row flex-wrap gap-2">
            <Button label="Upload avatar" variant="outline" size="sm" onPress={chooseAvatar} />
            {avatar || (avatar === undefined && savedAvatar) ? <Button label="Remove" variant="ghost" size="sm" onPress={() => setAvatar(null)} /> : null}
          </View>
        ) : null}
      </View>
      {avatarError ? <Note error>{avatarError}</Note> : null}
      <Input
        label="Name"
        required
        value={form.name}
        maxLength={40}
        editable={canRename}
        onChangeText={(name) => set({ name })}
        description={`Its @handle in chat. 2 to 40 characters: letters, digits, single spaces and - _ . ' It cannot be anyone else's name.${isDefault ? (canRename ? ' The name and avatar are the same in every workspace; mentions and earlier messages show the new name.' : ' The name and avatar are the same in every workspace, so only an installation administrator changes them.') : ''}`}
      />
      {external ? null : (
        <>
        <Input
          label="Short description"
          value={form.summary}
          maxLength={MAX_AGENT_SUMMARY_CHARS}
          placeholder="What this agent does, in one line"
          onChangeText={(summary) => set({ summary: summary.replace(/[\r\n\t]+/g, ' ') })}
          help="One line that members see in Agentic → Agents: what this agent does, for example “Finds facts in Docs and Drive and cites the page.”"
        />
        <Input
          label="Instructions"
          multiline
          fullHeight
          value={form.instructions}
          maxLength={profiles.max_instructions_chars}
          onChangeText={(instructions) => set({ instructions })}
          description={`Its role, tone and how it works${isDefault ? ' in this workspace, besides the team instructions (Agentic → Workspace) that every agent follows' : ''}. Orbit's own rules stay: it acts with the person's permissions and asks before changes.`}
        />
        {isDefault ? null : (
          <View className="flex-row items-center justify-between gap-3">
            <LabelTip label="Full app access" text={FULL_ACCESS_HELP} className="text-[14px]" />
            <Toggle label="Full app access" value={hasFullAccess(form.tools)} onChange={(on) => set({ tools: withFullAccess(form.tools, on) })} />
          </View>
        )}
        {isDefault ? null : (
          <View className="gap-2">
            <FieldLabel>Tools</FieldLabel>
            <OptionHint>Orbit refuses every tool that is not ticked, whatever the instructions say.</OptionHint>
            <View className="flex-row flex-wrap items-center gap-2">
              <Button label="Select all" size="sm" variant="outline" disabled={toolsOn === toolNames.length} onPress={() => set({ tools: withSelection(form.tools, toolNames, true) })} />
              <Button label="Clear all" size="sm" variant="outline" disabled={toolsOn === 0} onPress={() => set({ tools: withSelection(form.tools, toolNames, false) })} />
              <Text accessibilityLiveRegion="polite" className="text-[12px] text-muted-foreground">{toolsOn} of {toolNames.length} tools ticked</Text>
            </View>
            {groups.map(([group, tools]) => (
              <View key={group} className="gap-0.5">
                <View className="mt-2">
                  <SectionCheck label={group} name={`${group} (all tools of the group)`} selected={form.tools} items={tools.map((tool) => tool.name)} onChange={(next) => set({ tools: next })} />
                </View>
                {tools.map((tool) => <CheckRow key={tool.name} mono label={tool.name} hint={tool.writes ? 'writes' : undefined} checked={form.tools.includes(tool.name)} onChange={(on) => set({ tools: toggled(form.tools, tool.name, on) })} />)}
              </View>
            ))}
          </View>
        )}
        {isDefault && profiles.agent_sandbox ? (
          <View className="gap-2">
            <FieldLabel>Sandbox</FieldLabel>
            <View className="flex-row items-center justify-between gap-3">
              <LabelTip label="Code sandbox" text={DEFAULT_SANDBOX_HELP} className="text-[14px]" />
              <Toggle label="Code sandbox" value={defaultSandbox} onChange={setDefaultSandbox} />
            </View>
          </View>
        ) : null}
        {sandboxShown ? (
          !custom ? (
            <OptionHint>Sandbox: create the agent first, then turn its sandbox on here.</OptionHint>
          ) : sandbox.data ? (
            <SandboxFields
              sandbox={sandbox.data}
              draft={sandboxEdit ?? sandboxDraft(sandbox.data)}
              onChange={setSandboxEdit}
              onOpenInternet={() => {
                onClose()
                openInternet(custom.id)
              }}
            />
          ) : sandbox.isError ? (
            <View className="gap-2 items-start">
              <Note error>The sandbox settings could not be loaded.</Note>
              <Button label="Retry" variant="ghost" size="sm" onPress={() => void sandbox.refetch()} />
            </View>
          ) : null
        ) : null}
        {sandboxValues === null ? <Note error>Check the sandbox limits: whole minutes, 5 to 120 to stop, no negative numbers.</Note> : null}
        {saveSandbox.isError ? <Note error>{problemDetail(saveSandbox.error, 'The sandbox settings could not be saved.')}</Note> : null}
        <View className="gap-2">
          <FieldLabel>Connected services</FieldLabel>
          {profiles.integrations.length === 0 ? (
            <OptionHint>No connected services yet. Owners and admins add them in Agentic → Workspace on the web.</OptionHint>
          ) : (
            <>
              <SectionCheck label="All connected services" selected={form.services} items={serviceIds} onChange={(services) => set({ services })} />
              {profiles.integrations.map((integration) => <CheckRow key={integration.id} label={integration.name} hint={integration.kind === 'mcp' ? 'MCP server' : 'HTTP API'} checked={form.services.includes(integration.id)} onChange={(on) => set({ services: toggled(form.services, integration.id, on) })} />)}
              <OptionHint>
                Orbit refuses every service that is not ticked, and each service's role rule still applies.{' '}
                {isDefault ? `A service added later is on for ${main.name} until you untick it.` : 'A service added later is off for this agent until you tick it.'}
              </OptionHint>
            </>
          )}
        </View>
        <View className="gap-2">
          <LabelTip
            label="Who pays"
            text={`${AGENT_BILLINGS.map((option) => `${option.label}: ${option.help}`).join(' ')} Either way the agent acts only with the access of the person who asks, and that person approves its changes.`}
          />
          <Segmented<AgentBilling> label="Who pays" value={form.billing} options={AGENT_BILLINGS} onChange={(billing) => set({ billing })} />
          {form.billing === 'workspace' ? <OptionHint>{profiles.workspace_model ? `Runs on ${profiles.workspace_model.name} with the workspace's key.` : 'No workspace key is set yet: add it in Agentic → Workspace first.'}</OptionHint> : null}
        </View>
        {form.billing === 'workspace' ? null : <SelectField label="Model" value={form.model} options={models} onChange={(model) => set({ model })} description={profiles.models ? undefined : 'The agent service is offline, so only the default model can be chosen now.'} />}
        <SelectField label="Thinking level" value={form.thinking} options={levels} onChange={(thinking) => set({ thinking })} />
        <View className="gap-2">
          <FieldLabel>Answer level</FieldLabel>
          <Segmented<AnswerLevel> label="Answer level" value={form.answerLevel} options={ANSWER_LEVELS} onChange={(answerLevel) => set({ answerLevel })} />
          <OptionHint>How much it thinks and writes, for everyone who uses it. {ANSWER_LEVELS.find((option) => option.value === form.answerLevel)?.help}</OptionHint>
        </View>
        </>
      )}
      {isDefault ? (
        <OptionHint>{main.name} works in every channel and direct message, and cannot be deleted.</OptionHint>
      ) : (
        <View className="gap-2">
          <FieldLabel>Channels</FieldLabel>
          {external ? null : (
            <View className="flex-row items-center justify-between">
              <Text className="text-[14px]">Every channel</Text>
              <Toggle label="Every channel" value={form.allChannels} onChange={(allChannels) => set({ allChannels })} />
            </View>
          )}
          {(form.allChannels && !external) || channels.length === 0 ? null : <SectionCheck label="All channels listed" selected={form.channelIds} items={channelIds} onChange={(next) => set({ channelIds: next })} />}
          {form.allChannels && !external ? null : channels.map((channel) => <CheckRow key={channel.id} label={`#${channel.name}`} checked={form.channelIds.includes(channel.id)} onChange={(on) => set({ channelIds: toggled(form.channelIds, channel.id, on) })} />)}
          {external ? (
            <>
              <View className="flex-row items-center justify-between">
                <Text className="text-[14px]">Allow direct messages</Text>
                <Toggle label="Allow direct messages" value={form.allowDms} onChange={(allowDms) => set({ allowDms })} />
              </View>
              <OptionHint>It runs outside Orbit and works only in the ticked channels. Its permissions, projects, Push URL and tokens are on its card on the web.</OptionHint>
            </>
          ) : (
            <OptionHint>Direct messages with it always work. A mention in another channel gets no answer there: the agent tells the person in a direct message.</OptionHint>
          )}
        </View>
      )}
      {isDefault ? null : <AccessFields form={form} me={user.id} onChange={set} />}
      {save.isError ? <Note error>{problemDetail(save.error, 'The agent could not be saved.')}</Note> : null}
    </FormSheet>
  )
}

/** The web's `AgentAccessFields`: "Who can use this agent", everyone in the workspace or the ticked people. */
function AccessFields({ form, me, onChange }: { form: AgentForm; me: string; onChange: (change: Partial<AgentForm>) => void }) {
  // People only: no guests (they never use agents), no agents (placeholder address), no suspended accounts.
  const people = (useMembers().data ?? [])
    .filter((member) => member.role !== 'guest' && !member.suspended_at && !/\.invalid$/i.test(member.email))
    .sort((a, b) => a.display_name.localeCompare(b.display_name))
  const onlyMe = form.selectedOnly && form.userIds.length === 1 && form.userIds[0] === me
  return (
    <View className="gap-2">
      <LabelTip
        label="Who can use this agent"
        text="People not on the list do not see it in mentions, new messages or pickers. Orbit refuses their direct messages, mentions and tasks for it. Owners and admins still edit this card, but they use the agent only when they are on the list."
      />
      <Segmented<'everyone' | 'selected'>
        label="Who can use this agent"
        value={form.selectedOnly ? 'selected' : 'everyone'}
        options={[{ value: 'everyone', label: 'Everyone' }, { value: 'selected', label: 'Only selected people' }]}
        onChange={(value) => onChange({ selectedOnly: value === 'selected' })}
      />
      {onlyMe ? null : <View className="flex-row"><Button label="Only me" size="sm" variant="outline" onPress={() => onChange({ selectedOnly: true, userIds: [me] })} /></View>}
      {form.selectedOnly ? (
        <>
          {people.map((person) => <CheckRow key={person.user_id} label={person.display_name} hint={person.user_id === me ? 'you' : undefined} checked={form.userIds.includes(person.user_id)} onChange={(on) => onChange({ userIds: toggled(form.userIds, person.user_id, on) })} />)}
          {form.userIds.length === 0 ? <Note error>Tick at least one person.</Note> : null}
        </>
      ) : null}
    </View>
  )
}
