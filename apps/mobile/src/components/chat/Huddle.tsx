import type { HuddleRing } from '@orbit/api/generated/types.gen'
import { type HuddleParticipant, type HuddleQuality, qualityLabel, weakNotice } from '@orbit/api/huddle'
import { type ActiveCall, ringsNow } from '@orbit/api/huddleStore'
import { type OutgoingCall, outgoingText, outgoingTitle, personText, unanswered, waitsForAnswer } from '@orbit/api/huddleRing'
import { agentFirstName, peopleOf } from '@orbit/api/huddleVoice'
import { isPlaceholderEmail } from '@orbit/api/members'
import { useQuery } from '@tanstack/react-query'
import { router } from 'expo-router'
import { type ReactNode, useEffect, useRef, useState } from 'react'
import { Alert, Animated, Pressable, View } from 'react-native'

import { conversationTitle } from '../../data/chat'
import { declineHuddle, huddleAddable, huddlesKey, huddleStatusText, inviteToHuddle, listHuddles, ringingHuddle } from '../../data/huddles'
import type { ConversationRecord } from '../../data/orbit'
import { RoutePicker } from '../../../modules/orbit-call'
import { huddles, huddlesSupported, setSpeaker, useAudioRoute, useDeclinedNote, useHuddleCall } from '../../huddle'
import { answerThroughCallKit, declineThroughCallKit } from '../../callkit'
import { useNotesTranscription } from '../../huddle-notes'
import { askToStartNotes, NotesSheet, startNotes } from './HuddleNotes'
import { startVoice, useVoiceAvailable, VoiceRow } from './HuddleVoice'
import { MemberPicker } from './ChannelSheets'
import { FormSheet } from './Sheet'
import { useOrbit } from '../../orbit-context'
import { useConversations, useMembers, usePeople } from '../../queries'
import { donateCall } from '../../siri'
import { useTheme } from '../../theme'
import { Avatar, Button, Icon, IconButton, Text } from '../../ui'
import { HelpTip } from '../../ui/HelpTip'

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
  // the listening agent's seat is not a person (`.ai/huddle-voice.md`)
  const count = peopleOf(huddle).length
  const label = here ? 'Leave the huddle' : huddle ? `Join the huddle: ${count} ${count === 1 ? 'person' : 'people'}` : 'Start a huddle'
  return (
    <View className="flex-row items-center">
      <IconButton
        icon="headphones"
        label={label}
        size={32}
        iconSize={20}
        color={here || huddle ? colors.primary : colors.mutedForeground}
        onPress={() => {
          if (here) return void huddles(client).leave()
          // a call to one person: Siri suggests calling them again
          const person = conversation.kind === 'dm' && others.length === 1 ? members.find((member) => member.user_id === others[0]) : undefined
          if (person) donateCall(person.user_id, person.display_name)
          void huddles(client).join(workspaceId, conversation.id, user.id)
        }}
      />
      {count > 0 ? <Text className="font-noto-semibold text-[12px] text-primary -ml-1 mr-1">{count}</Text> : null}
    </View>
  )
}

/**
 * The huddle of this app: who is in it and who speaks, mute, speaker, add people and leave; and the card of a huddle
 * the person may join ("X is calling" with Join and Decline while it rings; the phone's ring sound comes with the push). Shown above the dock and under a conversation's header. Nothing while there is neither.
 */
export function HuddleBar() {
  const { client, workspaceId, user } = useOrbit()
  const { colors } = useTheme()
  const { active, invite, outgoing, reconnect, voice } = useHuddleCall()
  const people = usePeople()
  const conversations = useConversations().data
  const list = useHuddles().data
  const [joining, setJoining] = useState(false)
  const titleOf = (conversationId: string, inWorkspace: string) => {
    const conversation = inWorkspace === workspaceId ? conversations?.find((item) => item.id === conversationId) : undefined
    if (!conversation) return 'Huddle'
    const name = conversationTitle(conversation, people, user.id)
    return conversation.kind === 'dm' ? name : `#${name}`
  }
  const nameOfUser = (userId: string) => people.find((person) => person.id === userId)?.name ?? 'Somebody'
  const nameOf = (participant: HuddleParticipant) => people.find((person) => person.id === participant.user_id)?.name ?? 'Member'
  const [dismissed, setDismissed] = useState<readonly string[]>([])
  const [adding, setAdding] = useState(false)
  const [notesOpen, setNotesOpen] = useState(false)
  const declined = useDeclinedNote()
  const voiceAvailable = useVoiceAvailable(client, active?.workspaceId ?? workspaceId)
  // the person's part of the huddle's notes, while they are on
  useNotesTranscription(client, active && active.state.status !== 'ended' ? active : null)

  // the person's rings in this workspace, and the quiet cards of huddles they were asked into from outside
  const inCall = (conversationId: string) => active !== null && active.state.status !== 'ended' && active.workspaceId === workspaceId && active.state.conversationId === conversationId
  const ring = huddlesSupported() ? (list?.rings ?? []).find((item) => !dismissed.includes(item.huddle_id) && !inCall(item.conversation_id)) : undefined
  const ringing = useRingsNow(ring)
  // The ring shows here: the person who calls sees "Ringing".
  const ringingId = ringing ? ring?.huddle_id : undefined
  useEffect(() => {
    if (ringingId) void ringingHuddle(client, workspaceId, ringingId).catch(() => {})
  }, [client, workspaceId, ringingId])
  const linked = !ring && invite && invite.workspaceId === workspaceId && !inCall(invite.conversationId) ? list?.items.find((item) => item.conversation_id === invite.conversationId) : undefined
  const card =
    ring || linked ? (
      <View accessibilityRole="alert" className={`mx-2 mb-1 flex-row items-center gap-2 rounded-xl border bg-popover p-2 ${ringing ? 'border-primary' : 'border-border'}`}>
        {ring ? <Avatar id={ring.from_user_id} name={nameOfUser(ring.from_user_id)} size={32} /> : <Icon name="headphones" size={20} color={colors.primary} />}
        <View className="flex-1 min-w-0">
          <Text numberOfLines={1} className="text-[13px] leading-[18px]">
            {ring ? `${nameOfUser(ring.from_user_id)} ${ringing ? 'is calling' : 'invited you to a huddle'}` : `${nameOfUser(linked!.started_by)} started a huddle`}
          </Text>
          <Text numberOfLines={1} className="text-[11px] leading-[14px] text-muted-foreground">
            {titleOf(ring ? ring.conversation_id : linked!.conversation_id, workspaceId) === 'Huddle' ? 'Huddle' : `Huddle in ${titleOf(ring ? ring.conversation_id : linked!.conversation_id, workspaceId)}`}
          </Text>
        </View>
        <Button
          label={joining ? 'Joining…' : 'Join'}
          size="sm"
          disabled={joining}
          onPress={() => {
            setJoining(true)
            if (!ring) huddles(client).invite(null)
            void (async () => {
              // the phone's call screen shows this ring too: it is answered there, and its answer joins
              if (ring && (await answerThroughCallKit(ring.huddle_id))) return
              await huddles(client).join(workspaceId, ring ? ring.conversation_id : linked!.conversation_id, user.id, ring?.huddle_id)
            })()
              .catch(() => undefined)
              .finally(() => setJoining(false))
          }}
        />
        {ring ? (
          <Button
            label="Decline"
            size="sm"
            variant="outline"
            onPress={() => {
              setDismissed((ids) => [...ids, ring.huddle_id])
              // the phone's call screen shows this ring too: it ends there, and its decline tells the server
              void declineThroughCallKit(ring.huddle_id).then((done) => (done ? undefined : declineHuddle(client, workspaceId, ring.huddle_id)), () => undefined).catch(() => {})
            }}
          />
        ) : (
          <IconButton icon="close" label="Dismiss the huddle invitation" color={colors.mutedForeground} onPress={() => huddles(client).invite(null)} />
        )}
      </View>
    ) : null

  if (!active) return card

  const { call, state } = active
  if (state.status === 'ended') {
    return (
      <>
      {card}
      <View accessibilityRole="alert" className="mx-2 mb-1 flex-row items-center gap-2 rounded-xl border border-border bg-popover p-2">
        <Text className="flex-1 text-[13px] leading-[18px]">{state.notice ?? 'The huddle ended.'}</Text>
        {state.end === 'failed' ? <Button label="Rejoin" size="sm" variant="outline" onPress={() => void huddles(client).join(active.workspaceId, state.conversationId, user.id)} /> : null}
        <Button label="Close" size="sm" variant="ghost" onPress={() => huddles(client).dismiss()} />
      </View>
      </>
    )
  }

  const participants = state.huddle?.participants ?? []
  // "Calling Rachel…" until somebody answers, then the huddle; "Rachel declined" or "No answer" when nobody will
  const calling = outgoing && (waitsForAnswer(outgoing) || unanswered(outgoing)) ? outgoing : null
  return (
    <>
    {card}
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
              {/* the panel below says where a call that waits is */}
              {calling ? 'Huddle' : outgoing ? outgoingText(outgoing, nameOfUser) : huddleStatusText(state.status, peopleOf(state.huddle).length, state.microphoneError !== null, reconnect, nameOfUser)}
              {state.huddle?.notes ? ' · Notes on' : ''}
              {state.huddle?.voice?.state === 'on' ? ` · ${agentFirstName(state.huddle, (id) => people.find((person) => person.id === id)?.name)} listening` : ''}
            </Text>
          </View>
        </Pressable>
        <IconButton icon={state.muted ? 'micOff' : 'mic'} label={state.muted ? 'Unmute' : 'Mute'} size={32} iconSize={20} disabled={state.microphoneError !== null} color={state.muted ? colors.foreground : colors.mutedForeground} onPress={() => void call.setMuted(!state.muted)} />
        {calling ? null : (
          <>
            <IconButton
              icon="clipboardText"
              label={state.huddle?.notes ? 'Huddle notes' : 'Take notes'}
              size={32}
              iconSize={20}
              color={state.huddle?.notes ? colors.primary : colors.mutedForeground}
              onPress={() => (state.huddle?.notes ? setNotesOpen(true) : askToStartNotes(() => startNotes(client, active).then(() => setNotesOpen(true))))}
            />
            <IconButton icon="userAdd" label="Add people" size={32} iconSize={20} color={colors.mutedForeground} disabled={active.workspaceId !== workspaceId} onPress={() => setAdding(true)} />
            {state.huddle?.voice || !voiceAvailable ? null : <IconButton icon="magicStar" label="Let the agent listen" size={32} iconSize={20} color={colors.mutedForeground} onPress={() => void startVoice(client, active)} />}
          </>
        )}
        <IconButton icon="phoneHangup" label={calling && waitsForAnswer(calling) ? 'Cancel call' : 'Leave the huddle'} size={32} iconSize={20} color={colors.destructive} onPress={() => void huddles(client).leave()} />
      </View>
      {calling ? (
        <OutgoingPanel
          outgoing={calling}
          nameOf={nameOfUser}
          onMessage={() => {
            void huddles(client).leave()
            if (active.workspaceId === workspaceId) router.push(`/chat/${state.conversationId}`)
          }}
          onClose={() => void huddles(client).leave()}
        />
      ) : null}
      <View className={calling ? 'flex-row items-center justify-end gap-2' : 'flex-row items-center gap-2'}>
        {calling ? null : (
          <View accessibilityLabel="People in the huddle" className="flex-1 flex-row flex-wrap items-center gap-2">
            {participants.map((participant) => {
              const speaking = state.speaking.includes(participant.id)
              const quality = state.quality[participant.id]
              return (
                <View
                  key={participant.id}
                  accessibilityLabel={`${nameOf(participant)}${participant.muted ? ', muted' : ''}${speaking ? ', speaking' : ''}`}
                  className="rounded-full p-0.5 border-2"
                  // the ring of who speaks; the border keeps its room so the row does not move
                  style={{ borderColor: speaking ? colors.primary : 'transparent', opacity: participant.muted ? 0.6 : 1 }}
                >
                  <Avatar id={participant.user_id} name={nameOf(participant)} size={24} />
                  {quality && quality.level !== 'good' ? (
                    <View className="absolute -top-1 -right-1 rounded-sm bg-popover px-0.5 py-px">
                      <QualityBars quality={quality} mine={participant.id === state.participantId} />
                    </View>
                  ) : null}
                </View>
              )
            })}
          </View>
        )}
        <SpeakerButton />
      </View>
      {weakNotice(state, false) ? (
        <View accessibilityRole="text" className="flex-row items-center gap-2">
          {state.participantId && state.quality[state.participantId] ? <QualityBars quality={state.quality[state.participantId]!} mine /> : null}
          <Text className="flex-1 text-[12px] leading-[16px] text-amber-600">{weakNotice(state, false)}</Text>
        </View>
      ) : null}
      {calling ? null : <VoiceRow client={client} active={active} view={voice} nameOf={(id) => people.find((person) => person.id === id)?.name} />}
      {declined ? <Text className="text-[12px] leading-[16px] text-muted-foreground">{declined}</Text> : null}
      {state.microphoneError ? <Text className="text-[12px] leading-[16px] text-muted-foreground">{state.microphoneError}</Text> : null}
      {state.notice ? (
        <Pressable accessibilityRole="button" accessibilityLabel="Dismiss" onPress={() => call.clearNotice()}>
          <Text className="text-[12px] leading-[16px] text-muted-foreground">{state.notice}</Text>
        </Pressable>
      ) : null}
    </View>
    {adding ? <AddToHuddleSheet active={active} onClose={() => setAdding(false)} /> : null}
    {notesOpen && state.huddle?.notes ? <NotesSheet active={active} onClose={() => setNotesOpen(false)} /> : null}
    </>
  )
}

/**
 * The call the person made while it waits for an answer, as a phone shows it: the called people's avatars (they pulse
 * while it rings), "Calling Rachel…", and where each ring is; after it, "Rachel declined" or "No answer" with a
 * message and Close. Cancel call is the hang-up button above.
 */
function OutgoingPanel({ outgoing, nameOf, onMessage, onClose }: { outgoing: OutgoingCall; nameOf: (userId: string) => string; onMessage: () => void; onClose: () => void }) {
  const waiting = waitsForAnswer(outgoing)
  const many = outgoing.people.length > 1
  const text = outgoingText(outgoing, nameOf)
  return (
    <View accessibilityLiveRegion="polite" className="items-center gap-1.5 py-1">
      <View accessibilityLabel="People you call" className="flex-row flex-wrap justify-center gap-3">
        {outgoing.people.map((called) => (
          <View key={called.userId} className="items-center gap-1">
            <Pulse on={called.state === 'calling' || called.state === 'ringing' || called.state === 'busy'}>
              <Avatar id={called.userId} name={nameOf(called.userId)} size={many ? 36 : 48} />
            </Pulse>
            {many ? <Text className="text-[11px] leading-[14px] text-muted-foreground">{personText(called.state)}</Text> : null}
          </View>
        ))}
      </View>
      <Text className="font-noto-medium text-[13px] leading-[18px]">{outgoingTitle(outgoing, nameOf)}</Text>
      <Text className="text-[12px] leading-[16px] text-muted-foreground">{outgoing.phase === 'missed' ? `${text}. Leave a message?` : text}</Text>
      {waiting ? null : (
        <View className="flex-row gap-2 pt-1">
          <Button label="Send a message" size="sm" variant="outline" onPress={onMessage} />
          <Button label="Close" size="sm" variant="ghost" onPress={onClose} />
        </View>
      )}
    </View>
  )
}

/** Its child grows and shrinks a little, again and again, while `on`: a call that rings. */
function Pulse({ on, children }: { on: boolean; children: ReactNode }) {
  const scale = useRef(new Animated.Value(1)).current
  useEffect(() => {
    if (!on) {
      scale.setValue(1)
      return
    }
    const loop = Animated.loop(
      Animated.sequence([
        Animated.timing(scale, { toValue: 1.12, duration: 600, useNativeDriver: true }),
        Animated.timing(scale, { toValue: 1, duration: 600, useNativeDriver: true }),
      ]),
    )
    loop.start()
    return () => loop.stop()
  }, [on, scale])
  return <Animated.View style={{ transform: [{ scale }] }}>{children}</Animated.View>
}

const BAR_COUNT = { good: 3, fair: 2, poor: 1 }

/** A link's quality as three bars (green, amber, red); a tap shows its numbers. */
function QualityBars({ quality, mine }: { quality: HuddleQuality; mine: boolean }) {
  const { colors } = useTheme()
  const color = { good: '#10b981', fair: '#f59e0b', poor: colors.destructive }[quality.level]
  return (
    <HelpTip text={qualityLabel(quality, mine)} label={qualityLabel(quality, mine)}>
      <View className="h-2.5 flex-row items-end gap-px">
        {[1, 2, 3].map((bar) => (
          <View key={bar} style={{ width: 3, height: `${bar * 33}%`, borderRadius: 1, backgroundColor: color, opacity: bar <= BAR_COUNT[quality.level] ? 1 : 0.3 }} />
        ))}
      </View>
    </HelpTip>
  )
}

/**
 * Where the huddle's sound plays, as a labelled button: Speaker (on, the default) or Phone (the earpiece); with
 * headphones, a Bluetooth device or a car, its name. A tap switches between the loudspeaker and the earpiece (or the
 * device); the system's route picker beside it chooses any output, and the call screen's speaker button is the same
 * switch. Builds before 2026-12-18 have the button without the picker.
 */
function SpeakerButton() {
  const { colors } = useTheme()
  const route = useAudioRoute()
  const device = route.output === 'bluetooth' || route.output === 'headphones' || route.output === 'car' || route.output === 'other'
  const on = route.output === 'speaker'
  const label = on ? 'Speaker' : device ? route.name || 'Headphones' : 'Phone'
  return (
    <View className="flex-row items-center gap-1">
      <Pressable
        accessibilityRole="switch"
        accessibilityState={{ checked: on }}
        accessibilityLabel={on ? 'Speaker on. Tap for the phone’s earpiece' : 'Speaker off. Tap for the loudspeaker'}
        className={`h-8 max-w-[150px] flex-row items-center gap-1.5 rounded-full border px-3 ${on ? 'border-primary bg-primary/10' : 'border-border'}`}
        onPress={() => setSpeaker(!on)}
      >
        <Icon name={on ? 'volume' : device ? 'headphones' : 'phone'} size={16} color={on ? colors.primary : colors.foreground} />
        <Text numberOfLines={1} className={`font-noto-medium text-[12px] leading-[16px] ${on ? 'text-primary' : ''}`}>
          {label}
        </Text>
      </Pressable>
      {RoutePicker ? <RoutePicker accessibilityLabel="Choose where the sound plays" color={colors.mutedForeground} activeColor={colors.primary} style={{ width: 32, height: 32 }} /> : null}
    </View>
  )
}

/** Whether the ring rings now; it turns false by itself at the ring's end time, also when no event says so. */
function useRingsNow(ring: HuddleRing | undefined): boolean {
  const [, setTick] = useState(0)
  const until = ring?.ringing ? Date.parse(ring.ring_until) : 0
  useEffect(() => {
    const wait = until - Date.now()
    if (wait <= 0) return
    const timer = setTimeout(() => setTick((tick) => tick + 1), wait + 50)
    return () => clearTimeout(timer)
  }, [until])
  return ring !== undefined && ringsNow(ring)
}

/** Add people: workspace members who are not in the huddle; each gets a call. */
function AddToHuddleSheet({ active, onClose }: { active: ActiveCall; onClose: () => void }) {
  const { client } = useOrbit()
  const members = useMembers().data ?? []
  const [selectedIds, setSelectedIds] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const { huddle, participantId } = active.state
  const people = huddleAddable(members, huddle?.participants.map((participant) => participant.user_id) ?? []).map((member) => ({ id: member.user_id, name: member.display_name }))
  const submit = async () => {
    if (!huddle || !participantId) return
    setBusy(true)
    try {
      await inviteToHuddle(client, active.workspaceId, huddle.id, participantId, selectedIds)
      onClose()
    } catch {
      Alert.alert('Could not add people', 'A guest can only join a huddle of a channel they are in.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <FormSheet
      visible
      title="Add people to the huddle"
      description="They get a call. A person who is not in this conversation joins the huddle only and sees none of its messages."
      submitLabel={selectedIds.length > 1 ? `Call ${selectedIds.length}` : 'Call'}
      canSubmit={selectedIds.length > 0 && selectedIds.length <= 15}
      busy={busy}
      onSubmit={() => void submit()}
      onClose={onClose}
    >
      <MemberPicker autoFocus people={people} selectedIds={selectedIds} onChange={setSelectedIds} />
    </FormSheet>
  )
}
