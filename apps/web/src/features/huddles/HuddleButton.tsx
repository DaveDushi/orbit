import { Headphones } from 'reicon-react'
import { toast } from 'sonner'
import { Tip } from '@/components/common/Tip'
import { Toggle } from '@/components/ui/toggle'
import { useChatContext } from '@/features/chat/api/chatContext'
import type { Conversation } from '@/features/chat/api/types'
import { useMembers } from '@/features/workspaces/api'
import { useHuddles } from './api'
import { huddles as call, huddlesSupported, useHuddleCall } from './call'
import { peopleOf } from '@orbit/api/huddleVoice'

/**
 * The headphones button of a channel's or DM's header. No huddle: starts one. A live huddle: its count shows, and the
 * button joins it. In the huddle: pressed, and it leaves. Hidden while huddles are not set up, in the person's own
 * notes, in an archived channel, in a channel the person is not in, and in a DM with agents only (an agent has no
 * voice in a huddle).
 */
export function HuddleButton({ conversation }: { conversation: Conversation }) {
  const { workspaceId, currentUserId } = useChatContext()
  const huddles = useHuddles(workspaceId).data
  const people = useMembers(workspaceId).data ?? []
  // the button follows the tab's call: joined, left, ended
  useHuddleCall()
  const huddle = huddles?.items.find((item) => item.conversation_id === conversation.id)
  const others = conversation.memberIds.filter((id) => id !== currentUserId)
  const agentsOnly = conversation.kind === 'dm' && others.length > 0 && others.every((id) => people.find((person) => person.id === id)?.agent)
  if (!currentUserId || !huddles || (!huddles.enabled && !huddle) || conversation.archived || conversation.selfDm || agentsOnly) return null
  // a public channel the person only looks at: they join the channel first
  if (!conversation.memberIds.includes(currentUserId)) return null

  const here = call.isIn(workspaceId, conversation.id)
  const count = peopleOf(huddle).length
  const supported = huddlesSupported()
  const label = !supported
    ? 'This browser cannot make calls'
    : here
      ? 'Leave the huddle'
      : huddle
        ? `Join the huddle: ${count} ${count === 1 ? 'person' : 'people'}`
        : 'Start a huddle'
  return (
    <Tip label={label} side="bottom">
      <Toggle
        data-slot="huddle-button"
        data-live={huddle ? true : undefined}
        aria-label={label}
        pressed={here}
        disabled={!supported}
        onPressedChange={() => {
          if (here) void call.leave()
          else void call.join(workspaceId, conversation.id, currentUserId).catch(() => toast.error('The huddle could not be started.'))
        }}
        className="h-8 min-w-8 gap-1 px-1.5 text-muted-foreground aria-pressed:text-foreground data-live:text-primary"
      >
        <Headphones size={20} />
        {count > 0 ? <span className="text-xs font-semibold tabular-nums">{count}</span> : null}
      </Toggle>
    </Tip>
  )
}
