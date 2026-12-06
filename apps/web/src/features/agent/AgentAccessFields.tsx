import type { AgentAccessDraft } from '@orbit/api/agent'
import { TitleTip } from '@/components/common/TitleTip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useCurrentUser } from '@/features/auth/api'
import { useMembers } from '@/features/workspaces/api'
import { useWorkspace } from '@/features/workspaces/workspaceContext'

/** "Who can use this agent" on an agent's card (internal and external): everyone in the workspace, or the ticked people. */
export function AgentAccessFields({ value, onChange }: { value: AgentAccessDraft; onChange: (value: AgentAccessDraft) => void }) {
  const { workspace } = useWorkspace()
  const me = useCurrentUser().data?.id
  // People only: no guests (they never use agents), no agents, no suspended accounts.
  const people = (useMembers(workspace.id).data ?? []).filter((member) => !member.agent && member.role !== 'Guest' && !member.suspended)
  const toggle = (id: string, on: boolean) => onChange({ ...value, userIds: on ? [...value.userIds, id] : value.userIds.filter((own) => own !== id) })
  const onlyMe = value.selectedOnly && value.userIds.length === 1 && value.userIds[0] === me
  return (
    <fieldset className="flex flex-col gap-2" data-slot="agent-access">
      <legend className="mb-1 text-sm font-medium text-foreground">
        <TitleTip
          as="h4"
          title="Who can use this agent"
          text="People not on the list do not see it in mentions, new messages or pickers. Orbit refuses their direct messages, mentions and tasks for it. Owners and admins still edit this card, but they use the agent only when they are on the list."
        />
      </legend>
      <div className="flex flex-wrap items-center gap-2">
        <ToggleGroup
          aria-label="Who can use this agent"
          variant="outline"
          value={[value.selectedOnly ? 'selected' : 'everyone']}
          onValueChange={(next: string[]) => {
            if (next[0]) onChange({ ...value, selectedOnly: next[0] === 'selected' })
          }}
        >
          <ToggleGroupItem value="everyone" className="px-3">Everyone in the workspace</ToggleGroupItem>
          <ToggleGroupItem value="selected" className="px-3">Only selected people</ToggleGroupItem>
        </ToggleGroup>
        {me && !onlyMe ? <Button type="button" size="xs" variant="outline" onClick={() => onChange({ selectedOnly: true, userIds: [me] })}>Only me</Button> : null}
      </div>
      {value.selectedOnly ? (
        <>
          <div className="grid grid-cols-1 gap-1.5 min-[700px]:grid-cols-2">
            {people.map((person) => (
              <label key={person.id} className="flex items-center gap-2 text-sm text-foreground">
                <Checkbox checked={value.userIds.includes(person.id)} onCheckedChange={(on) => toggle(person.id, on)} />
                <UserAvatar user={person} size={16} />
                {person.name}
                {person.id === me ? <span className="text-[0.6875rem] text-muted-foreground">you</span> : null}
              </label>
            ))}
          </div>
          {value.userIds.length === 0 ? <p role="alert" className="text-xs text-destructive">Tick at least one person.</p> : null}
        </>
      ) : null}
    </fieldset>
  )
}
