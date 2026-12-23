import { useState } from 'react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { AGENT_BILLINGS, AGENT_DEFAULT_CHOICE as DEFAULT, ANSWER_LEVELS, DEFAULT_SANDBOX_HELP, FULL_ACCESS_HELP, FULL_ACCESS_TOOLS, MAX_AGENT_SUMMARY_CHARS, hasFullAccess, withFullAccess, agentAccessDraft, agentAccessInput, agentAccessLabel, agentRunStatusView, agentSummaryLine, type AgentBilling, type AgentProfile, type AgentProfiles, type AgentRunStatus, type AnswerLevel, type DefaultAgent } from '@orbit/api/agent'
import { ApiProblem } from '@orbit/api/problem'
import { selectionOf, toggleSection, withSelection } from '@orbit/api/selection'
import { ConfirmDeleteModal } from '@/components/common/ConfirmDeleteModal'
import { InfoTip } from '@/components/common/InfoTip'
import { Modal } from '@/components/common/Modal'
import { SettingsCard } from '@/components/common/SettingsCard'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useCurrentUser } from '@/features/auth/api'
import { useChatClient } from '@/features/chat/api/chatContext'
import { useOpenDm } from '@/features/chat/api/mutations'
import { dmErrorMessage } from '@/features/chat/components/dialogs/channelLib'
import { useChatNavigation } from '@/features/chat/useChatNavigation'
import { useConversations } from '@/features/chat/api/queries'
import { avatarImage } from '@/features/profile/avatarImage'
import { FieldGrid } from '@/features/settings/components/SettingsParts'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useAgentProfiles, useDeleteAgentProfile, useSaveAgentProfile, useSaveDefaultAgent, useStopAllAgentRuns } from './api'
import { sandboxDraft, sandboxInput, type SandboxDraft } from '@orbit/api/agentSandbox'
import { AgentAccessFields } from './AgentAccessFields'
import { ExternalAgentDialog } from './ExternalAgentDialog'
import { lastSeenLabel, scopesLabel } from './externalAgent'
import { SandboxFields } from './SandboxFields'
import { SANDBOX_TOOL, sandboxOff, useAgentSandbox, useSaveAgentSandbox } from './sandboxApi'

/** What the dialog edits: the default agent, a custom agent, an external agent, or a new one. */
type Editing = { kind: 'default'; agent: DefaultAgent } | { kind: 'custom'; agent: AgentProfile | null } | { kind: 'external'; agent: AgentProfile | null }

/** Settings → Agentic → Agents: the default agent first, then the workspace's other agents. Owners and admins manage them. */
export function AgentsPage() {
  const { workspace } = useWorkspace()
  const profiles = useAgentProfiles(workspace.id)
  const remove = useDeleteAgentProfile(workspace.id)
  const [editing, setEditing] = useState<Editing | null>(null)
  const [deleting, setDeleting] = useState<AgentProfile | null>(null)
  // The emergency stop: `id` "default" for the default agent.
  const [stopping, setStopping] = useState<{ id: string; name: string } | null>(null)
  const data = profiles.data
  const agents = data?.agents ?? []
  const main = data?.default_agent
  const defaultName = main?.name ?? 'the default agent'

  return (
    <SettingsCard
      title="Agents"
      description={data && !data.can_manage
        ? `The agents you can use. Send one a direct message (Message), or @mention it in its channels. It works with your permissions only and asks for your yes before changes. An agent that runs on your own ChatGPT account needs your sign-in first (Connect).`
        : `${defaultName} and the workspace's other agents, each with its own name, instructions, tools, connected services, model and channels. People @mention one in its channels or send it a direct message. It works with their permissions only and asks for their yes before changes.`}
      actions={data?.can_manage ? (
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button size="sm" disabled={agents.length >= data.max_agents} />}>New agent</DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-auto min-w-56">
            <DropdownMenuItem onClick={() => setEditing({ kind: 'custom', agent: null })}>Agent run by Orbit</DropdownMenuItem>
            <DropdownMenuItem onClick={() => setEditing({ kind: 'external', agent: null })}>External agent (Claude Code, Codex, a server)</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    >
      {profiles.isPending ? null : profiles.isError || !data || !main ? (
        <p role="alert" className="text-sm text-destructive">The agents could not be loaded.</p>
      ) : (
        <ul className="-mx-2 flex flex-col">
          <li data-slot="agent-profile" data-default="" className="flex items-start gap-3 rounded-md px-2 py-3 not-last:border-b not-last:border-border">
            <UserAvatar user={{ name: main.name, color: 'var(--primary)', avatarUrl: main.avatar_url }} size={36} />
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium text-foreground">{main.name}</span>
                <Badge>Default</Badge>
                <RunStatusBadge status={main.run_status} />
                {data.can_manage ? (
                  <>
                    {main.billing === 'workspace' ? (main.run_status ? null : <Badge variant="secondary">Workspace pays</Badge>) : main.model ? <Badge variant="outline">{main.model}</Badge> : null}
                    <Badge variant="outline">{answerLevelLabel(main.answer_level)} answers</Badge>
                    {data.agent_sandbox ? <Badge variant={main.sandbox ? 'secondary' : 'outline'}>{main.sandbox ? 'Sandbox on' : 'Sandbox off'}</Badge> : null}
                  </>
                ) : null}
              </div>
              <SummaryLine text={agentSummaryLine(main)} />
              <p className="text-xs text-muted-foreground">Every channel and direct messages{data.can_manage ? ` · ${servicesLabel(data, main.integration_ids)}` : ''}</p>
            </div>
            <div className="flex shrink-0 gap-1">
              <AgentActions userId={main.user_id} name={main.name} status={main.run_status} />
              {data.can_manage ? (
                <>
                  <Button size="sm" variant="ghost" onClick={() => setEditing({ kind: 'default', agent: main })}>Edit</Button>
                  <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setStopping({ id: 'default', name: main.name })}>Stop all runs</Button>
                </>
              ) : null}
            </div>
          </li>
          {agents.map((agent) => (
            <li key={agent.id} data-slot="agent-profile" className="flex items-start gap-3 rounded-md px-2 py-3 not-last:border-b not-last:border-border">
              <UserAvatar user={{ name: agent.name, color: 'var(--primary)', avatarUrl: agent.avatar_url }} size={36} />
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                {agent.kind === 'external' && agent.external ? (
                  <>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium text-foreground">{agent.name}</span>
                      <Badge variant="secondary">External</Badge>
                      <Badge variant="outline">{scopesLabel(agent.external.scopes)}</Badge>
                      {agent.external.push_state === 'failing' ? <Badge variant="destructive">Push failing</Badge> : null}
                      {agent.selected_users_only ? <Badge variant="outline">Private</Badge> : null}
                    </div>
                    <p className="text-xs text-muted-foreground">{externalChannelsLabel(agent)} · {lastSeenLabel(agent.external.last_seen_at)}{data.can_manage ? ` · ${agentAccessLabel(agent)}` : ''}</p>
                  </>
                ) : (
                  <>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium text-foreground">{agent.name}</span>
                      <RunStatusBadge status={agent.run_status} />
                      {data.can_manage ? (
                        <>
                          <Badge variant="secondary">{agent.tools.length} tools</Badge>
                          {agent.billing === 'workspace' ? (agent.run_status ? null : <Badge variant="secondary">Workspace pays</Badge>) : agent.model ? <Badge variant="outline">{agent.model}</Badge> : null}
                          <Badge variant="outline">{answerLevelLabel(agent.answer_level)} answers</Badge>
                          {agent.tools.includes(SANDBOX_TOOL) ? <SandboxBadge agentId={agent.id} /> : null}
                          {hasFullAccess(agent.tools) ? <Badge variant="secondary">Full app access</Badge> : null}
                        </>
                      ) : null}
                      {agent.selected_users_only ? <Badge variant="outline">Private</Badge> : null}
                    </div>
                    <SummaryLine text={agentSummaryLine(agent)} />
                    <p className="text-xs text-muted-foreground">{channelsLabel(agent)}{data.can_manage ? ` · ${servicesLabel(data, agent.integration_ids)} · ${agentAccessLabel(agent)}` : ''}</p>
                  </>
                )}
              </div>
              <div className="flex shrink-0 gap-1">
                {agent.usable !== false && (agent.kind !== 'external' || agent.external?.allow_dms) ? <AgentActions userId={agent.user_id} name={agent.name} status={agent.run_status} /> : null}
                {data.can_manage ? (
                  <>
                    {agent.kind !== 'external' && agent.tools.includes(SANDBOX_TOOL) ? <Button size="sm" variant="ghost" render={<Link to={`/settings/agentic/agents/${agent.id}/internet`} />} nativeButton={false}>Internet access</Button> : null}
                    <Button size="sm" variant="ghost" onClick={() => setEditing({ kind: agent.kind === 'external' ? 'external' : 'custom', agent })}>Edit</Button>
                    {agent.kind !== 'external' ? <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setStopping({ id: agent.id, name: agent.name })}>Stop all runs</Button> : null}
                    <Button size="sm" variant="ghost" className="text-destructive" onClick={() => setDeleting(agent)}>Delete</Button>
                  </>
                ) : null}
              </div>
            </li>
          ))}
          {agents.length === 0 && data.can_manage ? <li className="px-2 py-3 text-sm text-muted-foreground">No other agents yet. Create one for a job, for example a blog writer that drafts Docs pages.</li> : null}
        </ul>
      )}
      {editing?.kind === 'external' ? (
        <ExternalAgentDialog key={editing.agent?.id ?? 'new'} agent={editing.agent} onSaved={(agent) => setEditing({ kind: 'external', agent })} onClose={() => setEditing(null)} />
      ) : editing && data ? <AgentDialog profiles={data} editing={editing} onClose={() => setEditing(null)} /> : null}
      {stopping ? <StopAllRunsModal workspaceId={workspace.id} agent={stopping} onClose={() => setStopping(null)} /> : null}
      {deleting ? (
        <ConfirmDeleteModal
          title={`Delete ${deleting.name}?`}
          description="Nobody can use it any more and its routines pause. Its messages and direct messages stay readable."
          onClose={() => setDeleting(null)}
          onConfirm={() =>
            remove.mutate(deleting.id, {
              onSuccess: () => setDeleting(null),
              onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The agent could not be deleted.'),
            })
          }
        />
      ) : null}
    </SettingsCard>
  )
}

/**
 * The emergency stop of an agent (owners and admins): every run of it in this workspace stops now, its queued messages
 * are dropped, and the audit log has it. Its routines and heartbeats stay on.
 */
function StopAllRunsModal({ workspaceId, agent, onClose }: { workspaceId: string; agent: { id: string; name: string }; onClose: () => void }) {
  const stop = useStopAllAgentRuns(workspaceId)
  return (
    <Modal title={`Stop all runs of ${agent.name}?`} onClose={onClose} className="sm:max-w-sm">
      <p className="text-sm leading-5 text-muted-foreground">
        Every run of {agent.name} in this workspace stops now, and messages that wait for it are dropped. Its routines and heartbeats stay on. People can ask it again at once.
      </p>
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />}>Cancel</DialogClose>
        <Button
          type="button"
          variant="destructive"
          disabled={stop.isPending}
          onClick={() =>
            stop.mutate(agent.id, {
              onSuccess: (stopped) => {
                toast.success(stopped === 0 ? `${agent.name} had no running runs.` : stopped === 1 ? `Stopped 1 run of ${agent.name}.` : `Stopped ${stopped} runs of ${agent.name}.`)
                onClose()
              },
              onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The runs could not be stopped.'),
            })
          }
        >
          Stop all runs
        </Button>
      </DialogFooter>
    </Modal>
  )
}

/** Whether the agent can run for the current user now (`agentRunStatusView`); nothing for an external agent. */
function RunStatusBadge({ status }: { status: AgentRunStatus | undefined }) {
  const view = agentRunStatusView(status)
  if (!view) return null
  return <Badge data-slot="agent-run-status" variant={view.blocked ? 'destructive' : 'secondary'}>{view.label}</Badge>
}

function SummaryLine({ text }: { text: string }) {
  return text ? <p className="line-clamp-2 text-sm text-muted-foreground">{text}</p> : null
}

/** Connect (the ChatGPT sign-in on the You tab) when the person must sign in first, and Message: their DM with it. */
function AgentActions({ userId, name, status }: { userId: string; name: string; status: AgentRunStatus | undefined }) {
  const client = useChatClient()
  const openDm = useOpenDm()
  const { openConversation } = useChatNavigation()
  return (
    <>
      {agentRunStatusView(status)?.connect ? <Button size="sm" variant="outline" render={<Link to="/settings/agentic" />} nativeButton={false}>Connect</Button> : null}
      {client ? (
        <Button
          size="sm"
          variant="ghost"
          disabled={openDm.isPending}
          onClick={() =>
            openDm.mutate([userId], {
              onSuccess: (dm) => openConversation(dm.id),
              onError: (error) => toast.error(dmErrorMessage(error, `Could not open the conversation with ${name}. Try again.`)),
            })
          }
        >
          Message
        </Button>
      ) : null}
    </>
  )
}

function externalChannelsLabel(agent: AgentProfile): string {
  const dms = agent.external?.allow_dms ? ' and direct messages' : ''
  if (agent.channels.length === 0) return dms ? 'Direct messages only' : 'No channels'
  return `${agent.channels.map((channel) => `#${channel.name}`).join(', ')}${dms}`
}

/** "Sandbox on" or "off" beside an agent that has the sandbox tool; nothing when the server has no sandbox. */
function SandboxBadge({ agentId }: { agentId: string }) {
  const { workspace } = useWorkspace()
  const sandbox = useAgentSandbox(workspace.id, agentId)
  if (!sandbox.data) return null
  return <Badge variant={sandbox.data.settings.enabled ? 'secondary' : 'outline'}>{sandbox.data.settings.enabled ? 'Sandbox on' : 'Sandbox off'}</Badge>
}

const answerLevelLabel = (level: AnswerLevel) => ANSWER_LEVELS.find((option) => option.value === level)?.label ?? 'Normal'

function channelsLabel(agent: AgentProfile): string {
  if (agent.all_channels) return 'Every channel and direct messages'
  if (agent.channels.length === 0) return 'Direct messages only'
  return `${agent.channels.map((channel) => `#${channel.name}`).join(', ')} and direct messages`
}

/** How many of the workspace's connected services the agent may use (owners and admins see them). */
function servicesLabel(profiles: AgentProfiles, ids: string[]): string {
  if (!profiles.can_manage || profiles.integrations.length === 0) return 'No connected services'
  const on = profiles.integrations.filter((integration) => ids.includes(integration.id)).length
  if (on === profiles.integrations.length) return 'All connected services'
  return on === 0 ? 'No connected services' : `${on} of ${profiles.integrations.length} connected services`
}

/** The tool that calls connected services: on exactly when a service is ticked, so it is not in the tool list. */
const INTEGRATION_TOOL = 'use_integration'

/** The tools by group, in the server's order; full app access is its own switch. */
function toolGroups(profiles: AgentProfiles) {
  const groups = new Map<string, AgentProfiles['tools']>()
  for (const tool of profiles.tools) {
    if (tool.name !== INTEGRATION_TOOL && !FULL_ACCESS_TOOLS.includes(tool.name)) groups.set(tool.group, [...(groups.get(tool.group) ?? []), tool])
  }
  return [...groups.entries()]
}

/** A section's checkbox: checked, unchecked or mixed. A click ticks all of the section, or none when all are ticked. */
function SectionCheck({ label, more, selected, items, onToggle }: { label: string; more?: string; selected: string[]; items: string[]; onToggle: () => void }) {
  const state = selectionOf(selected, items)
  return (
    <label className="flex items-center gap-2 text-xs font-medium text-muted-foreground">
      <Checkbox checked={state === 'all'} indeterminate={state === 'some'} onCheckedChange={onToggle} />
      {label}
      {more ? <span className="sr-only"> {more}</span> : null}
    </label>
  )
}

/** Create or edit one agent, or edit the default agent. The avatar is uploaded after the agent is saved. */
function AgentDialog({ profiles, editing, onClose }: { profiles: AgentProfiles; editing: Exclude<Editing, { kind: 'external' }>; onClose: () => void }) {
  const { workspace } = useWorkspace()
  const saveCustom = useSaveAgentProfile(workspace.id)
  const saveDefault = useSaveDefaultAgent(workspace.id)
  const saveSandbox = useSaveAgentSandbox(workspace.id, editing.kind === 'custom' ? (editing.agent?.id ?? '') : '')
  const save = editing.kind === 'default' ? saveDefault : saveCustom
  const me = useCurrentUser().data?.id
  const channels = (useConversations().data ?? []).filter((conversation) => conversation.kind !== 'dm' && !conversation.archived && (conversation.kind === 'public' || conversation.isMember))
  const isDefault = editing.kind === 'default'
  const custom = editing.kind === 'custom' ? editing.agent : null
  const agent = editing.agent
  // The default agent's name and avatar are the installation's.
  const canRename = editing.kind === 'custom' || editing.agent.can_rename
  const [name, setName] = useState(agent?.name ?? '')
  const [instructions, setInstructions] = useState(agent?.instructions ?? '')
  const [summary, setSummary] = useState(agent?.summary ?? '')
  const [tools, setTools] = useState<string[]>((custom?.tools ?? []).filter((tool) => tool !== INTEGRATION_TOOL))
  const [services, setServices] = useState<string[]>(agent?.integration_ids ?? [])
  const [model, setModel] = useState(agent?.model ?? DEFAULT)
  const [thinking, setThinking] = useState(agent?.thinking ?? DEFAULT)
  const [answerLevel, setAnswerLevel] = useState<AnswerLevel>(agent?.answer_level ?? 'normal')
  const [billing, setBilling] = useState<AgentBilling>(agent?.billing ?? 'personal')
  const [defaultSandbox, setDefaultSandbox] = useState(editing.kind === 'default' && editing.agent.sandbox === true)
  const [allChannels, setAllChannels] = useState(custom?.all_channels ?? false)
  const [channelIds, setChannelIds] = useState<string[]>(custom?.channels.map((channel) => channel.id) ?? [])
  const [access, setAccess] = useState(() => agentAccessDraft(custom, me))
  const [avatar, setAvatar] = useState<{ blob: Blob; url: string } | null | undefined>(undefined)
  const models = [{ value: DEFAULT, label: 'Default (the Default model below)' }, ...(profiles.models?.models ?? []).map((option) => ({ value: option.id, label: option.name }))]
  if (agent?.model && !models.some((option) => option.value === agent.model)) models.push({ value: agent.model, label: agent.model })
  const levels = [{ value: DEFAULT, label: 'Default' }, ...profiles.thinking_levels.map((level) => ({ value: level, label: level }))]
  const toggle = (list: string[], item: string, on: boolean) => (on ? [...list, item] : list.filter((own) => own !== item))
  const groups = toolGroups(profiles)
  const toolNames = groups.flatMap(([, items]) => items.map((tool) => tool.name))
  const toolsOn = toolNames.filter((tool) => tools.includes(tool)).length
  const serviceIds = profiles.integrations.map((integration) => integration.id)
  const channelChoices = channels.map((channel) => channel.id)
  const avatarUrl = avatar === undefined ? agent?.avatar_url : (avatar?.url ?? null)
  // The sandbox settings of a saved custom agent; `sandboxEdit` is null until they change.
  const sandbox = useAgentSandbox(workspace.id, custom?.id ?? null)
  const [sandboxEdit, setSandboxEdit] = useState<SandboxDraft | null>(null)
  const sandboxShown = tools.includes(SANDBOX_TOOL) && !(sandbox.isError && sandboxOff(sandbox.error))
  const sandboxValues = sandboxEdit && sandboxShown ? sandboxInput(sandboxEdit) : undefined

  async function pickAvatar(file: File | undefined) {
    if (!file) return
    try {
      const blob = await avatarImage(file)
      setAvatar({ blob, url: URL.createObjectURL(blob) })
    } catch {
      toast.error('This image cannot be used. Pick a PNG, JPEG or WebP image.')
    }
  }

  function submit(event: React.FormEvent) {
    event.preventDefault()
    const choice = { instructions, summary: summary.trim(), model: model === DEFAULT ? null : model, thinking: thinking === DEFAULT ? null : thinking, answer_level: answerLevel, billing, integration_ids: services }
    const done = { onSuccess: (saved: { name: string }) => { toast(`${saved.name} saved`); onClose() } }
    if (sandboxValues === null) return
    const newAvatar = avatar === undefined ? undefined : (avatar?.blob ?? null)
    if (editing.kind === 'default') {
      const renamed = name.trim() !== editing.agent.name
      const sandboxChanged = profiles.agent_sandbox && defaultSandbox !== (editing.agent.sandbox === true)
      saveDefault.mutate({ input: { ...choice, ...(renamed ? { name: name.trim() } : {}), ...(sandboxChanged ? { sandbox: defaultSandbox } : {}) }, avatar: newAvatar }, done)
      return
    }
    saveCustom.mutate(
      {
        id: custom?.id ?? null,
        input: {
          ...choice,
          name: name.trim(),
          tools: services.length ? [...tools, INTEGRATION_TOOL] : tools,
          all_channels: allChannels,
          channel_ids: channelIds,
          ...agentAccessInput(access.selectedOnly, access.userIds),
        },
        avatar: newAvatar,
      },
      {
        onSuccess: (saved) => {
          if (!sandboxValues) return done.onSuccess(saved)
          saveSandbox.mutate(sandboxValues, {
            onSuccess: () => done.onSuccess(saved),
            onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The sandbox settings could not be saved.'),
          })
        },
      },
    )
  }

  return (
    <Modal title={agent ? `Edit ${agent.name}` : 'New agent'} onClose={onClose} className="sm:max-w-2xl">
      <form id="agent-profile-form" onSubmit={submit} className="flex max-h-[70vh] flex-col gap-5 overflow-y-auto pr-1">
        <div className="flex items-center gap-3">
          <UserAvatar user={{ name: name || '?', color: 'var(--primary)', avatarUrl }} size={48} />
          {canRename ? (
            <div className="flex flex-wrap gap-2">
              <Button type="button" size="sm" variant="outline" render={<label />} nativeButton={false}>
                Upload avatar
                <input type="file" accept="image/png,image/jpeg,image/webp" className="sr-only" onChange={(event) => void pickAvatar(event.target.files?.[0])} />
              </Button>
              {avatarUrl ? <Button type="button" size="sm" variant="ghost" onClick={() => setAvatar(null)}>Remove</Button> : null}
            </div>
          ) : null}
        </div>
        <Field>
          <FieldLabel htmlFor="agent-profile-name">Name</FieldLabel>
          <Input id="agent-profile-name" required maxLength={40} disabled={!canRename} value={name} onChange={(event) => { save.reset(); setName(event.target.value) }} />
          <FieldDescription>
            Its @handle in chat. 2 to 40 characters: letters, digits, single spaces and - _ . ' It cannot be anyone else's name.
            {isDefault ? (canRename ? ' The name and avatar are the same in every workspace; mentions and earlier messages show the new name.' : ' The name and avatar are the same in every workspace, so only an installation administrator changes them.') : ''}
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor="agent-profile-summary">Short description <InfoTip text="One line that members see in Agentic → Agents: what this agent does, for example “Finds facts in Docs and Drive and cites the page.”" /></FieldLabel>
          <Input id="agent-profile-summary" maxLength={MAX_AGENT_SUMMARY_CHARS} placeholder="What this agent does, in one line" value={summary} onChange={(event) => setSummary(event.target.value.replace(/[\r\n\t]+/g, ' '))} />
        </Field>
        <Field>
          <FieldLabel htmlFor="agent-profile-instructions">Instructions</FieldLabel>
          <Textarea id="agent-profile-instructions" className="max-h-[50dvh] min-h-32" maxLength={profiles.max_instructions_chars} value={instructions} onChange={(event) => setInstructions(event.target.value)} />
          <FieldDescription>
            Its role, tone and how it works{isDefault ? ' in this workspace, besides the team instructions (Agentic → Workspace) that every agent follows' : ''}. Orbit's own rules stay: it acts with the person's permissions and asks before changes.
          </FieldDescription>
        </Field>
        {isDefault && profiles.agent_sandbox ? (
          <fieldset data-slot="agent-sandbox" className="flex flex-col gap-2">
            <legend className="mb-1 text-sm font-medium text-foreground">Sandbox</legend>
            <label className="flex items-center gap-2 text-sm text-foreground">
              <Switch checked={defaultSandbox} onCheckedChange={setDefaultSandbox} />
              Code sandbox <InfoTip text={DEFAULT_SANDBOX_HELP} />
            </label>
          </fieldset>
        ) : null}
        {isDefault ? null : (
          <label className="flex items-center gap-2 text-sm text-foreground" data-slot="agent-full-access">
            <Switch checked={hasFullAccess(tools)} onCheckedChange={(on) => setTools((list) => withFullAccess(list, on))} />
            Full app access <InfoTip text={FULL_ACCESS_HELP} />
          </label>
        )}
        {isDefault ? null : <fieldset className="flex flex-col gap-3">
          <legend className="mb-1 text-sm font-medium text-foreground">Tools</legend>
          <p className="-mt-1 text-xs text-muted-foreground">Orbit refuses every tool that is not ticked, whatever the instructions say.</p>
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" size="xs" variant="outline" disabled={toolsOn === toolNames.length} onClick={() => setTools((list) => withSelection(list, toolNames, true))}>Select all</Button>
            <Button type="button" size="xs" variant="outline" disabled={toolsOn === 0} onClick={() => setTools((list) => withSelection(list, toolNames, false))}>Clear all</Button>
            <span className="text-xs text-muted-foreground" aria-live="polite">{toolsOn} of {toolNames.length} tools ticked</span>
          </div>
          <div className="grid grid-cols-1 gap-4 min-[700px]:grid-cols-2">
            {groups.map(([group, items]) => (
              <div key={group} className="flex flex-col gap-1.5">
                <SectionCheck label={group} more="(all tools of the group)" selected={tools} items={items.map((tool) => tool.name)} onToggle={() => setTools((list) => toggleSection(list, items.map((tool) => tool.name)))} />
                {items.map((tool) => (
                  <label key={tool.name} className="flex items-center gap-2 text-sm text-foreground">
                    <Checkbox checked={tools.includes(tool.name)} onCheckedChange={(on) => setTools((list) => toggle(list, tool.name, on))} />
                    <span className="font-mono text-xs">{tool.name}</span>
                    {tool.writes ? <span className="text-[0.6875rem] text-muted-foreground">writes</span> : null}
                  </label>
                ))}
              </div>
            ))}
          </div>
        </fieldset>}
        {sandboxShown ? (
          !custom ? (
            <p className="text-xs text-muted-foreground">Sandbox: create the agent first, then turn its sandbox on here.</p>
          ) : sandbox.data ? (
            <SandboxFields agentId={custom.id} sandbox={sandbox.data} draft={sandboxEdit ?? sandboxDraft(sandbox.data)} onChange={setSandboxEdit} />
          ) : sandbox.isError ? (
            <p role="alert" className="text-sm text-destructive">
              The sandbox settings could not be loaded.{' '}
              <Button type="button" variant="link" size="xs" className="h-auto px-0" onClick={() => void sandbox.refetch()}>Retry</Button>
            </p>
          ) : null
        ) : null}
        {sandboxValues === null ? <p role="alert" className="text-sm text-destructive">Check the sandbox limits: whole minutes, 5 to 120 to stop, no negative numbers.</p> : null}
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-sm font-medium text-foreground">Connected services</legend>
          {profiles.integrations.length === 0 ? (
            <p className="text-xs text-muted-foreground">No connected services yet. Owners and admins add them in Agentic → Workspace.</p>
          ) : (
            <>
              <SectionCheck label="All connected services" selected={services} items={serviceIds} onToggle={() => setServices((list) => toggleSection(list, serviceIds))} />
              <div className="grid grid-cols-1 gap-1.5 min-[700px]:grid-cols-2">
                {profiles.integrations.map((integration) => (
                  <label key={integration.id} className="flex items-center gap-2 text-sm text-foreground">
                    <Checkbox checked={services.includes(integration.id)} onCheckedChange={(on) => setServices((list) => toggle(list, integration.id, on))} />
                    {integration.name}
                    <span className="text-[0.6875rem] text-muted-foreground">{integration.kind === 'mcp' ? 'MCP server' : 'HTTP API'}</span>
                  </label>
                ))}
              </div>
              <p className="text-xs text-muted-foreground">
                Orbit refuses every service that is not ticked, and each service's role rule still applies.{' '}
                {isDefault ? `A service added later is on for ${agent?.name ?? 'the default agent'} until you untick it.` : 'A service added later is off for this agent until you tick it.'}
              </p>
            </>
          )}
        </fieldset>
        <Field>
          <FieldLabel id="agent-profile-billing">
            Who pays <InfoTip text={`${AGENT_BILLINGS.map((option) => `${option.label}: ${option.help}`).join(' ')} Either way the agent acts only with the access of the person who asks, and that person approves its changes.`} />
          </FieldLabel>
          <ToggleGroup
            aria-labelledby="agent-profile-billing"
            variant="outline"
            value={[billing]}
            onValueChange={(value: string[]) => {
              const next = value[0] as AgentBilling | undefined
              if (next) setBilling(next)
            }}
          >
            {AGENT_BILLINGS.map((option) => <ToggleGroupItem key={option.value} value={option.value} className="px-3">{option.label}</ToggleGroupItem>)}
          </ToggleGroup>
          {billing === 'workspace' ? (
            <FieldDescription>{profiles.workspace_model ? `Runs on ${profiles.workspace_model.name} with the workspace's key.` : 'No workspace key is set yet: add it in Agentic → Workspace first.'}</FieldDescription>
          ) : null}
        </Field>
        <FieldGrid>
          {billing === 'workspace' ? null : <Field>
            <FieldLabel htmlFor="agent-profile-model">Model</FieldLabel>
            <Select items={models} value={model} onValueChange={(value) => setModel(value ?? DEFAULT)}>
              <SelectTrigger id="agent-profile-model"><SelectValue /></SelectTrigger>
              <SelectContent>
                {models.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
            {profiles.models ? null : <FieldDescription>The agent service is offline, so only the default model can be chosen now.</FieldDescription>}
          </Field>}
          <Field>
            <FieldLabel htmlFor="agent-profile-thinking">Thinking level</FieldLabel>
            <Select items={levels} value={thinking} onValueChange={(value) => setThinking(value ?? DEFAULT)}>
              <SelectTrigger id="agent-profile-thinking"><SelectValue /></SelectTrigger>
              <SelectContent>
                {levels.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
          </Field>
        </FieldGrid>
        <Field>
          <FieldLabel id="agent-profile-answer-level">Answer level</FieldLabel>
          <ToggleGroup
            aria-labelledby="agent-profile-answer-level"
            variant="outline"
            value={[answerLevel]}
            onValueChange={(value: string[]) => {
              const next = value[0] as AnswerLevel | undefined
              if (next) setAnswerLevel(next)
            }}
          >
            {ANSWER_LEVELS.map((option) => <ToggleGroupItem key={option.value} value={option.value} className="px-3">{option.label}</ToggleGroupItem>)}
          </ToggleGroup>
          <FieldDescription>How much it thinks and writes, for everyone who uses it. {ANSWER_LEVELS.find((option) => option.value === answerLevel)?.help}</FieldDescription>
        </Field>
        {isDefault ? <p className="text-xs text-muted-foreground">{agent?.name} works in every channel and direct message, and cannot be deleted.</p> : <fieldset className="flex flex-col gap-2">
          <legend className="mb-1 text-sm font-medium text-foreground">Channels</legend>
          <label className="flex items-center gap-2 text-sm text-foreground">
            <Switch checked={allChannels} onCheckedChange={setAllChannels} />
            Every channel
          </label>
          {allChannels || channels.length === 0 ? null : <SectionCheck label="All channels listed" selected={channelIds} items={channelChoices} onToggle={() => setChannelIds((list) => toggleSection(list, channelChoices))} />}
          {allChannels ? null : (
            <div className="grid grid-cols-1 gap-1.5 min-[700px]:grid-cols-2">
              {channels.map((channel) => (
                <label key={channel.id} className="flex items-center gap-2 text-sm text-foreground">
                  <Checkbox checked={channelIds.includes(channel.id)} onCheckedChange={(on) => setChannelIds((list) => toggle(list, channel.id, on))} />
                  #{channel.name}
                </label>
              ))}
            </div>
          )}
          <p className="text-xs text-muted-foreground">Direct messages with it always work. A mention in another channel gets no answer there: the agent tells the person in a direct message.</p>
        </fieldset>}
        {isDefault ? null : <AgentAccessFields value={access} onChange={setAccess} />}
        {save.isError ? <p role="alert" className="text-sm text-destructive">{save.error instanceof ApiProblem ? save.error.detail : 'The agent could not be saved.'}</p> : null}
      </form>
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />}>Cancel</DialogClose>
        <Button type="submit" form="agent-profile-form" disabled={save.isPending || saveSandbox.isPending || name.trim().length < 2 || sandboxValues === null || (!isDefault && access.selectedOnly && access.userIds.length === 0)}>{save.isPending || saveSandbox.isPending ? 'Saving…' : agent ? 'Save' : 'Create agent'}</Button>
      </DialogFooter>
    </Modal>
  )
}
