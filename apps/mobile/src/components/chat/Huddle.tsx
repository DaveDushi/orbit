import type { HuddleParticipant } from '@orbit/api/huddle'
import { isPlaceholderEmail } from '@orbit/api/members'
import { useQuery } from '@tanstack/react-query'
import { router } from 'expo-router'
import { useState } from 'react'
import { Pressable, View } from 'react-native'

import { conversationTitle } from '../../data/chat'
import { huddlesKey, huddleStatusText, listHuddles } from '../../data/huddles'
import type { ConversationRecord } from '../../data/orbit'
import { huddles, huddlesSupported, setSpeaker, useHuddleCall, useSpeaker } from '../../huddle'
import { useOrbit } from '../../orbit-context'
import { useConversations, useMembers, usePeople } from '../../queries'
import { useTheme } from '../../theme'
import { Avatar, Button, Icon, IconButton, Text } from '../../ui'

/** The live huddles of the conversations the user can read, and whether huddles are set up. Kept current by `live.ts`. */
export function useHuddles() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: huddlesKey(workspaceId), queryFn: () => listHuddles(client, workspaceId), staleTime: Infinity })
}

/**
 * The headphones button of a conversation's header, as on the web: it starts a huddle, joins the live one (its count
 * shows), or leaves the one the app is in. Hidden while huddles are not set up, in a build without the native code, in
 * the person's own notes, in an archived channel and in a DM with agents only.
 */
export function HuddleButton({ conversation }: { conversation: ConversationRecord }) {
  const { client, workspaceId, user } = useOrbit()
  const { colors } = useTheme()
  const members = useMembers().data ?? []
  const list = useHuddles().data
  // the button follows the app's call: joined, left, ended
  const { active } = useHuddleCall()
  const huddle = list?.items.find((item) => item.conversation_id === conversation.id)
  const others = conversation.member_ids.filter((id) => id !== user.id)
  // an agent (its address is a placeholder) has no voice in a huddle
  const agentsOnly = conversation.kind === 'dm' && others.length > 0 && others.every((id) => isPlaceholderEmail(members.find((member) => member.user_id === id)?.email ?? ''))
  if (!huddlesSupported() || !list || (!list.enabled && !huddle) || conversation.archived || conversation.self_dm || agentsOnly) return null
  const here = active !== null && active.state.status !== 'ended' && active.workspaceId === workspaceId && active.state.conversationId === conversation.id
  const count = huddle?.participants.length ?? 0
  const label = here ? 'Leave the huddle' : huddle ? `Join the huddle: ${count} ${count === 1 ? 'person' : 'people'}` : 'Start a huddle'
  return (
    <View className="flex-row items-center">
      <IconButton
        icon="headphones"
        label={label}
        size={32}
        iconSize={20}
        color={here || huddle ? colors.primary : colors.mutedForeground}
        onPress={() => void (here ? huddles(client).leave() : huddles(client).join(workspaceId, conversation.id, user.id))}
      />
      {count > 0 ? <Text className="font-noto-semibold text-[12px] text-primary -ml-1 mr-1">{count}</Text> : null}
    </View>
  )
}

/**
 * The huddle of this app: who is in it and who speaks, mute, speaker and leave; or the card that asks the person into a
 * huddle. Shown above the dock and under a conversation's header. Nothing while there is neither.
 */
export function HuddleBar() {
  const { client, workspaceId, user } = useOrbit()
  const { colors } = useTheme()
  const { active, invite } = useHuddleCall()
  const people = usePeople()
  const conversations = useConversations().data
  const list = useHuddles().data
  const speaker = useSpeaker()
  const [joining, setJoining] = useState(false)
  const titleOf = (conversationId: string, inWorkspace: string) => {
    const conversation = inWorkspace === workspaceId ? conversations?.find((item) => item.id === conversationId) : undefined
    if (!conversation) return 'Huddle'
    const name = conversationTitle(conversation, people, user.id)
    return conversation.kind === 'dm' ? name : `#${name}`
  }
  const nameOf = (participant: HuddleParticipant) => people.find((person) => person.id === participant.user_id)?.name ?? 'Member'

  if (!active) {
    const invited = invite && invite.workspaceId === workspaceId ? list?.items.find((item) => item.conversation_id === invite.conversationId) : undefined
    if (!invite || !invited) return null
    const starter = people.find((person) => person.id === invited.started_by)?.name ?? 'Somebody'
    return (
      <View accessibilityRole="alert" className="mx-2 mb-1 flex-row items-center gap-2 rounded-xl border border-border bg-popover p-2">
        <Icon name="headphones" size={20} color={colors.primary} />
        <Text numberOfLines={2} className="flex-1 text-[13px] leading-[18px]">
          {starter} started a huddle in {titleOf(invite.conversationId, invite.workspaceId)}
        </Text>
        <Button
          label={joining ? 'Joining…' : 'Join'}
          size="sm"
          disabled={joining}
          onPress={() => {
            setJoining(true)
            void huddles(client)
              .join(invite.workspaceId, invite.conversationId, user.id)
              .finally(() => setJoining(false))
          }}
        />
        <IconButton icon="close" label="Dismiss the huddle invitation" color={colors.mutedForeground} onPress={() => huddles(client).invite(null)} />
      </View>
    )
  }

  const { call, state } = active
  if (state.status === 'ended') {
    return (
      <View accessibilityRole="alert" className="mx-2 mb-1 flex-row items-center gap-2 rounded-xl border border-border bg-popover p-2">
        <Text className="flex-1 text-[13px] leading-[18px]">{state.notice ?? 'The huddle ended.'}</Text>
        {state.end === 'failed' ? <Button label="Try again" size="sm" variant="outline" onPress={() => void huddles(client).join(active.workspaceId, state.conversationId, user.id)} /> : null}
        <Button label="Close" size="sm" variant="ghost" onPress={() => huddles(client).dismiss()} />
      </View>
    )
  }

  const participants = state.huddle?.participants ?? []
  return (
    <View accessibilityLabel={`Huddle in ${titleOf(state.conversationId, active.workspaceId)}`} className="mx-2 mb-1 gap-2 rounded-xl border border-border bg-popover p-2">
      <View className="flex-row items-center gap-2">
        <Pressable
          accessibilityRole="link"
          accessibilityLabel={`Open ${titleOf(state.conversationId, active.workspaceId)}`}
          className="flex-1 flex-row items-center gap-2 min-w-0"
          disabled={active.workspaceId !== workspaceId}
          onPress={() => router.push(`/chat/${state.conversationId}`)}
        >
          <Icon name="headphones" size={18} color={colors.primary} />
          <View className="flex-1 min-w-0">
            <Text numberOfLines={1} className="font-noto-medium text-[13px] leading-[18px]">
              {titleOf(state.conversationId, active.workspaceId)}
            </Text>
            <Text numberOfLines={1} className="text-[11px] leading-[14px] text-muted-foreground">
              {huddleStatusText(state.status, participants.length, state.microphoneError !== null)}
            </Text>
          </View>
        </Pressable>
        <IconButton icon={state.muted ? 'micOff' : 'mic'} label={state.muted ? 'Unmute' : 'Mute'} size={32} iconSize={20} disabled={state.microphoneError !== null} color={state.muted ? colors.foreground : colors.mutedForeground} onPress={() => void call.setMuted(!state.muted)} />
        <IconButton icon="volume" label={speaker ? 'Use the earpiece' : 'Use the speaker'} size={32} iconSize={20} color={speaker ? colors.foreground : colors.mutedForeground} onPress={() => setSpeaker(!speaker)} />
        <IconButton icon="phoneHangup" label="Leave the huddle" size={32} iconSize={20} color={colors.destructive} onPress={() => void huddles(client).leave()} />
      </View>
      <View accessibilityLabel="People in the huddle" className="flex-row flex-wrap items-center gap-2">
        {participants.map((participant) => {
          const speaking = state.speaking.includes(participant.id)
          return (
            <View
              key={participant.id}
              accessibilityLabel={`${nameOf(participant)}${participant.muted ? ', muted' : ''}${speaking ? ', speaking' : ''}`}
              className="rounded-full p-0.5 border-2"
              // the ring of who speaks; the border keeps its room so the row does not move
              style={{ borderColor: speaking ? colors.primary : 'transparent', opacity: participant.muted ? 0.6 : 1 }}
            >
              <Avatar id={participant.user_id} name={nameOf(participant)} size={24} />
            </View>
          )
        })}
      </View>
      {state.microphoneError ? <Text className="text-[12px] leading-[16px] text-muted-foreground">{state.microphoneError}</Text> : null}
      {state.notice ? (
        <Pressable accessibilityRole="button" accessibilityLabel="Dismiss" onPress={() => call.clearNotice()}>
          <Text className="text-[12px] leading-[16px] text-muted-foreground">{state.notice}</Text>
        </Pressable>
      ) : null}
    </View>
  )
}
