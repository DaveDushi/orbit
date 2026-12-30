import { type ReactNode, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { Fullscreen, Gear, Headphones, UserAdd, Maximize, Mic, MicOff, Minimize, PhoneHangup, ScreenShare, Video, VideoOff, Xmark } from 'reicon-react'
import { toast } from 'sonner'
import type { HuddleRing } from '@orbit/api/generated/types.gen'
import { type HuddleParticipant, type HuddleQuality, weakNotice } from '@orbit/api/huddle'
import type { ReconnectView } from '@orbit/api/huddleReconnect'
import { ringsNow } from '@orbit/api/huddleStore'
import { agentFirstName, type HuddleVoiceView, peopleOf } from '@orbit/api/huddleVoice'
import { type OutgoingCall, outgoingText, outgoingTitle, personText, unanswered, waitsForAnswer } from '@orbit/api/huddleRing'
import { ApiProblem } from '@orbit/api/problem'
import { Tip } from '@/components/common/Tip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useCurrentUser } from '@/features/auth/api'
import { useConversation } from '@/features/chat/api/queries'
import { conversationPath } from '@/features/chat/chatRoutes'
import { MemberPicker } from '@/features/chat/components/dialogs/MemberPicker'
import { conversationTitle } from '@/features/chat/lib/sidebar'
import { useMembers } from '@/features/workspaces/api'
import { isPickable, type User } from '@/features/workspaces/models'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { declineHuddle, inviteToHuddle, ringingHuddle, useConversationHuddle, useHuddles } from './api'
import { HuddleMini } from './HuddleMini'
import { ControlButton, HuddleHeader, HuddleTile, QualityMark } from './HuddleParts'
import { statusText } from './miniView'
import { TrackVideo } from './TrackVideo'
import { NotesButton, NotesMark, NotesNotice, NotesPanel } from './HuddleNotes'
import { VoiceMenuItem, VoiceNotice, VoicePanel } from './HuddleVoice'
import { useNotesTranscription } from './notes'
import { useRingtone } from './ringtone'
import { type ActiveCall, cameraBlocked, chooseDevice, chosenDevice, type DeviceKind, huddles, useHuddleCall, useSpeaker } from './call'

/**
 * The huddle of this tab, on every page: the audio of the others, a small bar that floats over the app (who is in the
 * huddle, who speaks, mute, camera, screen, devices, leave) and can be moved, its expanded view with the pictures, and
 * the "Join" card of a huddle the person is asked into. Mounted once in the app shell.
 */
export function HuddleDock() {
  const { active, invite, expanded, outgoing, reconnect, voice } = useHuddleCall()
  const [dockRef, dockStyle, onDragStart] = useDragged()
  const workspaceId = useWorkspace().workspace.id
  const [dismissed, setDismissed] = useState<readonly string[]>([])
  useHuddleLink()
  // the person's part of the huddle's notes, while they are on
  useNotesTranscription(active && active.state.status !== 'ended' ? active : null)
  const inCall = (conversationId: string) => active !== null && active.state.status !== 'ended' && active.workspaceId === workspaceId && active.state.conversationId === conversationId
  // the rings of this workspace, and the quiet cards of huddles the person was asked into from outside
  const rings = (useHuddles(workspaceId).data?.rings ?? []).filter((ring) => !dismissed.includes(ring.huddle_id) && !inCall(ring.conversation_id))
  const link = invite && !inCall(invite.conversationId) && !rings.some((ring) => ring.conversation_id === invite.conversationId) ? invite : null
  if (!active && !link && rings.length === 0) return null
  return (
    <>
      {active ? <RemoteAudio active={active} /> : null}
      <div
        data-slot="huddle-dock"
        ref={dockRef}
        style={dockStyle}
        className="fixed right-4 bottom-24 z-40 flex max-w-[calc(100vw-1rem)] flex-col items-end gap-2 max-[899px]:inset-x-2 max-[899px]:bottom-[calc(5rem+env(safe-area-inset-bottom,0px))] max-[899px]:items-stretch"
      >
        {rings.map((ring) => (
          <InviteCard key={ring.huddle_id} workspaceId={workspaceId} conversationId={ring.conversation_id} ring={ring} onDismiss={() => setDismissed((ids) => [...ids, ring.huddle_id])} />
        ))}
        {link ? <InviteCard workspaceId={link.workspaceId} conversationId={link.conversationId} onDismiss={() => huddles.invite(null)} /> : null}
        {active ? <HuddleBar active={active} expanded={expanded} outgoing={outgoing} reconnect={reconnect} voice={voice} onDragStart={onDragStart} /> : null}
      </div>
    </>
  )
}

/** In place of the huddle bar when it stopped working (an error boundary in the app shell): leave, or reload the page. */
export function HuddleDockError() {
  return (
    <div role="alert" className="fixed right-4 bottom-24 z-40 flex items-center gap-2 rounded-lg border bg-popover py-2 pr-2 pl-4 text-[0.8125rem] text-popover-foreground shadow-lg">
      The huddle bar stopped working.
      <Button size="sm" variant="ghost" onClick={() => void huddles.leave()}>
        Leave
      </Button>
      <Button size="sm" variant="outline" onClick={() => window.location.reload()}>
        Reload
      </Button>
    </div>
  )
}

/**
 * A notification's link (`/chat/<conversation>?huddle=join`) shows the Join card of that conversation's huddle, and the
 * mark leaves the address, so a reload does not ask again.
 */
function useHuddleLink() {
  const location = useLocation()
  const navigate = useNavigate()
  const workspaceId = useWorkspace().workspace.id
  useEffect(() => {
    const query = new URLSearchParams(location.search)
    const [, root, conversationId] = location.pathname.split('/')
    if (root !== 'chat' || !conversationId || query.get('huddle') !== 'join') return
    // another workspace's link: the app switches first and comes here again
    const linked = query.get('workspace')
    if (linked && linked !== workspaceId) return
    huddles.invite({ workspaceId, conversationId })
    query.delete('huddle')
    const rest = query.toString()
    void navigate({ pathname: location.pathname, search: rest ? `?${rest}` : '' }, { replace: true })
  }, [location.pathname, location.search, navigate, workspaceId])
}

/** Lets the dock be moved with its header: the offset from its place stays for the tab's life. Not on a phone. */
function useDragged() {
  const ref = useRef<HTMLDivElement>(null)
  const [offset, setOffset] = useState({ x: 0, y: 0 })
  const onPointerDown = (event: ReactPointerEvent) => {
    if (event.button !== 0 || window.matchMedia('(max-width: 899px)').matches || (event.target as HTMLElement).closest('button, a')) return
    const element = ref.current
    if (!element) return
    event.preventDefault()
    const start = { x: event.clientX - offset.x, y: event.clientY - offset.y }
    const box = element.getBoundingClientRect()
    // how far the dock can still go to each side, from where it is now
    const room = { left: -box.left + offset.x, right: window.innerWidth - box.right + offset.x, top: -box.top + offset.y, bottom: window.innerHeight - box.bottom + offset.y }
    const move = (moved: PointerEvent) =>
      setOffset({
        x: Math.min(Math.max(moved.clientX - start.x, room.left), room.right),
        y: Math.min(Math.max(moved.clientY - start.y, room.top), room.bottom),
      })
    const stop = () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', stop)
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', stop)
  }
  return [ref, offset.x || offset.y ? { translate: `${offset.x}px ${offset.y}px` } : undefined, onPointerDown] as const
}

/** Plays every pulled microphone. An element for each track, so one that ends does not stop the others. */
function RemoteAudio({ active }: { active: ActiveCall }) {
  const speaker = useSpeaker()
  return (
    <div hidden>
      {Object.entries(active.state.remote).map(([participantId, tracks]) => (tracks.audio ? <TrackAudio key={`${participantId}:${tracks.audio.id}`} track={tracks.audio} speaker={speaker} /> : null))}
    </div>
  )
}

function TrackAudio({ track, speaker }: { track: MediaStreamTrack; speaker: string | undefined }) {
  const ref = useRef<HTMLAudioElement>(null)
  useEffect(() => {
    const element = ref.current
    if (!element) return
    element.srcObject = new MediaStream([track])
    void element.play().catch(() => {})
    return () => {
      element.srcObject = null
    }
  }, [track])
  useEffect(() => {
    const element = ref.current as (HTMLAudioElement & { setSinkId?: (id: string) => Promise<void> }) | null
    void element?.setSinkId?.(speaker ?? '').catch(() => {})
  }, [speaker])
  return <audio ref={ref} autoPlay data-slot="huddle-audio" />
}

/**
 * The card of a huddle the person may join. A ring ("X is calling") has a ringtone and Decline, and goes when the
 * person answers on any device, declines, after 30 seconds or when the caller leaves. A person from outside the
 * conversation keeps a quiet card after the ring: it is their way into the huddle. A notification's link shows the
 * same card without a ring. Nothing opens the microphone before the click on Join.
 */
function InviteCard({ workspaceId, conversationId, ring, onDismiss }: { workspaceId: string; conversationId: string; ring?: HuddleRing; onDismiss: () => void }) {
  const user = useCurrentUser().data
  const people = useMembers(workspaceId).data ?? []
  const conversation = useConversation(conversationId).data
  const linked = useConversationHuddle(workspaceId, conversationId)
  const [joining, setJoining] = useState(false)
  const ringing = useRingsNow(ring)
  useRingtone(ringing && !joining)
  // The ring shows here: the person who calls sees "Ringing".
  const ringingId = ringing ? ring?.huddle_id : undefined
  useEffect(() => {
    if (ringingId) void ringingHuddle(workspaceId, ringingId).catch(() => {})
  }, [workspaceId, ringingId])
  // the huddle ended, or it is not known yet (the list loads): nothing to join
  if ((!ring && !linked) || !user) return null
  const caller = people.find((person) => person.id === (ring ? ring.from_user_id : linked?.started_by))
  const title = conversation ? (conversation.kind === 'dm' ? conversationTitle(conversation, people, user.id) : `#${conversation.name}`) : null
  const name = <span className="font-medium">{caller?.name ?? 'Somebody'}</span>
  return (
    <section
      data-slot="huddle-invite"
      data-ringing={ringing || undefined}
      role={ringing ? 'alertdialog' : undefined}
      aria-label={ringing ? `${caller?.name ?? 'Somebody'} is calling` : 'Huddle invitation'}
      className="flex w-[23rem] items-center gap-3 rounded-xl border bg-popover p-3 text-popover-foreground shadow-lg data-ringing:border-primary max-[899px]:w-auto"
    >
      {ring ? (
        <span className="flex shrink-0 rounded-full data-ringing:animate-pulse" data-ringing={ringing || undefined}>
          <UserAvatar user={caller} name={caller?.name ?? 'Member'} size={36} />
        </span>
      ) : (
        <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary">
          <Headphones size={20} />
        </span>
      )}
      <p className="min-w-0 flex-1 text-[0.8125rem] leading-[1.125rem]">
        {ringing ? <>{name} is calling</> : ring ? <>{name} invited you to a huddle</> : <>{name} started a huddle</>}
        <span className="block truncate text-xs text-muted-foreground">{conversation?.kind === 'dm' ? 'Huddle' : title ? `Huddle in ${title}` : 'Huddle'}</span>
      </p>
      <Button
        size="sm"
        disabled={joining}
        onClick={() => {
          setJoining(true)
          void huddles.join(workspaceId, conversationId, user.id, ring?.huddle_id).finally(() => setJoining(false))
          if (!ring) onDismiss()
        }}
      >
        {joining ? 'Joining…' : 'Join'}
      </Button>
      {ring ? (
        <Button
          size="sm"
          variant="outline"
          onClick={() => {
            onDismiss()
            void declineHuddle(workspaceId, ring.huddle_id).catch(() => {})
          }}
        >
          Decline
        </Button>
      ) : (
        <Tip label="Dismiss">
          <Button variant="ghost" size="icon-sm" aria-label="Dismiss the huddle invitation" className="text-muted-foreground" onClick={onDismiss}>
            <Xmark />
          </Button>
        </Tip>
      )}
    </section>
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

/** Add people: workspace members who are not in the huddle; each gets a ring. Only people, no agents. */
function AddPeopleDialog({ active, onClose }: { active: ActiveCall; onClose: () => void }) {
  const people = useMembers(active.workspaceId).data ?? []
  const [selectedIds, setSelectedIds] = useState<string[]>([])
  const [sending, setSending] = useState(false)
  const { huddle, participantId } = active.state
  const inHuddle = new Set(huddle?.participants.map((participant) => participant.user_id))
  const choices = people.filter((person) => isPickable(person) && !person.agent && !inHuddle.has(person.id))
  const submit = async () => {
    if (!huddle || !participantId || selectedIds.length === 0) return
    setSending(true)
    try {
      await inviteToHuddle(active.workspaceId, huddle.id, participantId, selectedIds)
      toast(selectedIds.length === 1 ? 'Calling 1 person…' : `Calling ${selectedIds.length} people…`)
      onClose()
    } catch (error) {
      toast.error(error instanceof ApiProblem && error.status !== 422 ? error.detail : 'These people could not be added. A guest can only join a huddle of a channel they are in.')
    } finally {
      setSending(false)
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Add people to the huddle</DialogTitle>
          <DialogDescription>They get a call. A person who is not in this conversation joins the huddle only and sees none of its messages.</DialogDescription>
        </DialogHeader>
        <form
          className="grid gap-4"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <MemberPicker autoFocus label="People to add" people={choices} selectedIds={selectedIds} onChange={setSelectedIds} />
          <div className="flex justify-end gap-2">
            <Button type="button" variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={sending || selectedIds.length === 0 || selectedIds.length > 15}>
              {sending ? 'Calling…' : 'Call'}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** An avatar of a participant: a ring while they speak, a crossed microphone when they are muted. */
/** A person in the small bar; a link that is not good shows its bars in a corner. */
function ParticipantAvatar({ participant, person, speaking, size, quality, mine }: { participant: HuddleParticipant; person: User | undefined; speaking: boolean; size: number; quality?: HuddleQuality; mine: boolean }) {
  return (
    <span
      data-slot="huddle-participant"
      data-speaking={speaking || undefined}
      data-agent={participant.agent || undefined}
      className="relative inline-flex shrink-0 rounded-full ring-2 ring-transparent ring-offset-2 ring-offset-popover transition-shadow duration-150 data-speaking:ring-primary"
    >
      <UserAvatar user={person} name={person?.name ?? 'Member'} size={size} />
      {participant.muted ? (
        <span className="absolute -right-1 -bottom-1 flex size-4 items-center justify-center rounded-full bg-popover text-muted-foreground">
          <MicOff className="size-3" aria-label="Muted" />
        </span>
      ) : null}
      {quality && quality.level !== 'good' ? (
        <span className="absolute -top-1 -right-1 flex rounded-sm bg-popover px-0.5 py-px">
          <QualityMark quality={quality} mine={mine} tip={false} />
        </span>
      ) : null}
    </span>
  )
}

function HuddleBar({ active, expanded, outgoing, reconnect, voice, onDragStart }: { active: ActiveCall; expanded: boolean; outgoing: OutgoingCall | null; reconnect: ReconnectView | null; voice: HuddleVoiceView; onDragStart: (event: ReactPointerEvent) => void }) {
  const { call, state, workspaceId } = active
  const user = useCurrentUser().data
  const people = useMembers(workspaceId).data ?? []
  const current = useWorkspace().workspace.id
  // names of another workspace's conversation are not loaded here: the bar says "Huddle"
  const conversation = useConversation(current === workspaceId ? state.conversationId : null).data
  const title = conversation && user ? (conversation.kind === 'dm' ? conversationTitle(conversation, people, user.id) : `#${conversation.name}`) : 'Huddle'
  const participants = state.huddle?.participants ?? []
  const person = (participant: HuddleParticipant) => people.find((candidate) => candidate.id === participant.user_id)
  const [adding, setAdding] = useState(false)
  const [notesOpen, setNotesOpen] = useState(false)
  const notesOn = Boolean(state.huddle?.notes)
  const voiceOn = state.huddle?.voice?.state === 'on'
  // a shared screen gets the room it needs: text in a small box is not readable
  const screens = participants.some((participant) => participant.tracks.some((track) => track.kind === 'screen'))
  const pictures = participants.some((participant) => participant.tracks.some((track) => track.kind !== 'audio'))
  const nameOf = (userId: string) => people.find((candidate) => candidate.id === userId)?.name ?? 'Member'
  // "Calling Rachel…" until somebody answers, then the huddle; "Rachel declined" or "No answer" when nobody will
  const calling = outgoing && (waitsForAnswer(outgoing) || unanswered(outgoing)) ? outgoing : null
  // the listening agent's seat is not a person (`.ai/huddle-voice.md`)
  const status = outgoing ? outgoingText(outgoing, nameOf) : statusText(active, peopleOf(state.huddle).length, reconnect, nameOf)
  const miniStatus = [status, notesOn ? 'Notes on' : '', voiceOn ? `${agentFirstName(state.huddle, nameOf)} listening` : ''].filter(Boolean).join(' · ')

  if (state.status === 'ended') {
    return (
      <section data-slot="huddle-bar" role="status" className="flex w-80 items-center gap-3 rounded-xl border bg-popover p-3 text-[0.8125rem] leading-[1.125rem] text-popover-foreground shadow-lg max-[899px]:w-auto">
        <p className="min-w-0 flex-1">{state.notice ?? 'The huddle ended.'}</p>
        {state.end === 'failed' && user ? (
          <Button size="sm" variant="outline" onClick={() => void huddles.join(workspaceId, state.conversationId, user.id)}>
            Rejoin
          </Button>
        ) : null}
        <Button size="sm" variant="ghost" onClick={huddles.dismiss}>
          Close
        </Button>
      </section>
    )
  }

  return (
    <section
      data-slot="huddle-bar"
      data-reconnect={reconnect?.who}
      data-expanded={expanded || undefined}
      data-screens={screens || undefined}
      aria-label={`Huddle in ${title}`}
      className="flex w-80 flex-col gap-3 rounded-xl border bg-popover p-3 text-popover-foreground shadow-lg data-expanded:w-[min(46rem,calc(100vw-2rem))] data-expanded:data-screens:w-[min(90rem,calc(100vw-2rem))] max-[899px]:w-auto max-[899px]:data-expanded:w-auto"
    >
      <HuddleHeader
        className="cursor-grab active:cursor-grabbing max-[899px]:cursor-default"
        onPointerDown={onDragStart}
        // the panel below says where the call is
        status={calling ? '' : status}
        title={
          <Link to={conversationPath(state.conversationId)} className="min-w-0 truncate rounded-sm text-[0.8125rem] font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring/50">
            {title}
          </Link>
        }
      >
        <NotesMark active={active} />
      </HuddleHeader>

      {calling ? (
        <OutgoingPanel outgoing={calling} people={people} />
      ) : expanded ? (
        <Stage active={active} people={people} />
      ) : (
        <ul aria-label="People in the huddle" className="flex flex-wrap items-center gap-3 px-0.5">
          {participants.map((participant) => (
            <li key={participant.id} className="flex">
              <Tip label={person(participant)?.name ?? 'Member'} side="top">
                <span tabIndex={0} className="flex rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring/50">
                  <ParticipantAvatar participant={participant} person={person(participant)} speaking={state.speaking.includes(participant.id)} size={28} quality={state.quality[participant.id]} mine={participant.id === state.participantId} />
                </span>
              </Tip>
            </li>
          ))}
        </ul>
      )}

      {state.microphoneError ? (
        <p role="alert" className="flex items-center gap-2 text-xs text-muted-foreground">
          <span className="min-w-0 flex-1">{state.microphoneError}</span>
          <Button size="xs" variant="outline" onClick={() => void call.setMicrophone(chosenDevice('microphone'))}>
            Try again
          </Button>
        </p>
      ) : null}
      {state.notice ? (
        <p role="alert" className="flex items-center gap-2 text-xs text-muted-foreground">
          <span className="min-w-0 flex-1">{state.notice}</span>
          <Button size="xs" variant="ghost" onClick={() => call.clearNotice()}>
            OK
          </Button>
        </p>
      ) : null}

      <WeakNotice active={active} expanded={expanded} />
      <NotesNotice active={active} />
      <VoiceNotice active={active} people={people} />

      <div className="flex items-center gap-1">
        {/* The mini window's button keeps its place, so the window stays open when the call is answered. */}
        {calling ? (
          waitsForAnswer(calling) ? <OutgoingControls active={active} /> : null
        ) : (
          <>
            <ControlButton label={state.muted ? 'Unmute' : 'Mute'} pressed={state.muted} disabled={Boolean(state.microphoneError)} onClick={() => void call.setMuted(!state.muted)}>
              {state.muted ? <MicOff size={20} /> : <Mic size={20} />}
            </ControlButton>
            <ControlButton
              label={state.camera ? 'Turn the camera off' : 'Turn the camera on'}
              pressed={state.camera}
              onClick={() => {
                const blocked = state.camera ? null : cameraBlocked()
                if (blocked) toast(blocked)
                else void call.setCamera(!state.camera)
              }}
            >
              {state.camera ? <Video size={20} /> : <VideoOff size={20} />}
            </ControlButton>
            <ControlButton label={state.screen ? 'Stop sharing your screen' : 'Share your screen'} pressed={state.screen} onClick={() => void call.setScreen(!state.screen)}>
              <ScreenShare size={20} />
            </ControlButton>
            <ControlButton label="Add people" onClick={() => setAdding(true)}>
              <UserAdd size={20} />
            </ControlButton>
            <NotesButton active={active} open={notesOpen} onOpen={setNotesOpen} />
            <DeviceMenu extra={<VoiceMenuItem active={active} />} />
            <ControlButton label={expanded ? 'Show the small bar' : pictures ? 'Show cameras and screens' : 'Show the large view'} onClick={() => huddles.setExpanded(!expanded)}>
              <span className="relative flex">
                {expanded ? <Minimize size={20} /> : <Maximize size={20} />}
                {pictures && !expanded ? <span data-slot="huddle-pictures" className="absolute -top-1 -right-1 size-2 rounded-full bg-primary" /> : null}
              </span>
            </ControlButton>
          </>
        )}
        <HuddleMini active={active} title={title} status={miniStatus} people={people} outgoing={calling} />
        {calling ? (
          <OutgoingEnd active={active} outgoing={calling} />
        ) : (
          <span className="ml-auto">
            <ControlButton label="Leave the huddle" danger onClick={() => void huddles.leave()}>
              <PhoneHangup size={20} />
            </ControlButton>
          </span>
        )}
      </div>
      {notesOpen && notesOn ? <NotesPanel active={active} people={people} /> : null}
      {state.huddle?.voice ? <VoicePanel active={active} people={people} view={voice} /> : null}
      {adding ? <AddPeopleDialog active={active} onClose={() => setAdding(false)} /> : null}
    </section>
  )
}

/**
 * The call the person made while it waits for an answer, as a phone shows it: the called people's avatars (they pulse
 * while it rings), "Calling Rachel…" and where each ring is; after it, "Rachel declined" or "No answer".
 */
function OutgoingPanel({ outgoing, people }: { outgoing: OutgoingCall; people: readonly User[] }) {
  const nameOf = (userId: string) => people.find((candidate) => candidate.id === userId)?.name ?? 'Member'
  const many = outgoing.people.length > 1
  const text = outgoingText(outgoing, nameOf)
  return (
    <div data-slot="huddle-outgoing" data-phase={outgoing.phase} className="flex flex-col items-center gap-2 py-2 text-center">
      <ul aria-label="People you call" className="flex flex-wrap justify-center gap-3">
        {outgoing.people.map((called) => {
          const person = people.find((candidate) => candidate.id === called.userId)
          const rings = called.state === 'calling' || called.state === 'ringing' || called.state === 'busy'
          return (
            <li key={called.userId} className="flex flex-col items-center gap-1">
              <span className="relative flex rounded-full">
                {rings ? <span aria-hidden className="absolute inset-0 animate-ping rounded-full bg-primary/30" /> : null}
                <UserAvatar user={person} name={person?.name ?? 'Member'} size={many ? 40 : 56} />
              </span>
              {many ? <span className="max-w-20 truncate text-xs text-muted-foreground">{personText(called.state)}</span> : null}
            </li>
          )
        })}
      </ul>
      <p className="text-[0.8125rem] leading-[1.125rem] font-medium">{outgoingTitle(outgoing, nameOf)}</p>
      <p className="text-xs text-muted-foreground">{outgoing.phase === 'missed' ? `${text}. Leave a message?` : text}</p>
    </div>
  )
}

/** While it rings: mute and the devices. */
function OutgoingControls({ active }: { active: ActiveCall }) {
  const { call, state } = active
  return (
    <>
      <ControlButton label={state.muted ? 'Unmute' : 'Mute'} pressed={state.muted} disabled={Boolean(state.microphoneError)} onClick={() => void call.setMuted(!state.muted)}>
        {state.muted ? <MicOff size={20} /> : <Mic size={20} />}
      </ControlButton>
      <DeviceMenu />
    </>
  )
}

/** While it rings: Cancel call. When nobody answers: a message in the conversation, or close. */
function OutgoingEnd({ active, outgoing }: { active: ActiveCall; outgoing: OutgoingCall }) {
  const navigate = useNavigate()
  if (waitsForAnswer(outgoing)) {
    return (
      <Button variant="destructive" size="sm" className="ml-auto" onClick={() => void huddles.leave()}>
        <PhoneHangup />
        Cancel call
      </Button>
    )
  }
  return (
    <span className="ml-auto flex items-center gap-2">
      <Button
        variant="outline"
        size="sm"
        onClick={() => {
          void huddles.leave()
          void navigate(conversationPath(active.state.conversationId))
        }}
      >
        Send a message
      </Button>
      <Button size="sm" variant="ghost" onClick={() => void huddles.leave()}>
        Close
      </Button>
    </span>
  )
}

/** The person's own link is weak: the bars and what the call does about it (the others' video waits). */
function WeakNotice({ active, expanded }: { active: ActiveCall; expanded: boolean }) {
  const { state } = active
  const text = weakNotice(state, expanded)
  const own = state.participantId ? state.quality[state.participantId] : undefined
  if (!text) return null
  return (
    <p data-slot="huddle-weak" role="status" className="flex items-center gap-2 text-xs text-amber-700 dark:text-amber-400">
      {own ? <QualityMark quality={own} mine /> : null}
      <span className="min-w-0 flex-1">{text}</span>
    </p>
  )
}

/** The expanded view: each shared screen large, then a tile for each person (their camera, or their avatar). */
function Stage({ active, people }: { active: ActiveCall; people: readonly User[] }) {
  const { state } = active
  const participants = state.huddle?.participants ?? []
  const mine = (participant: HuddleParticipant) => participant.id === state.participantId
  const person = (participant: HuddleParticipant) => people.find((candidate) => candidate.id === participant.user_id)
  const track = (participant: HuddleParticipant, kind: 'video' | 'screen') => (mine(participant) ? state.local[kind] : state.remote[participant.id]?.[kind])
  const screens = participants.flatMap((participant) => {
    const screen = track(participant, 'screen')
    return screen ? [{ participant, screen }] : []
  })
  return (
    <div data-slot="huddle-stage" data-screens={screens.length > 0 || undefined} className="-m-0.5 flex max-h-[min(34rem,calc(100svh-14rem))] flex-col gap-2 overflow-y-auto p-0.5 data-screens:max-h-[calc(100svh-13rem)]">
      {screens.map(({ participant, screen }) => (
        <figure key={participant.id} className="group/screen relative aspect-video w-full shrink-0 overflow-hidden rounded-lg bg-black">
          <TrackVideo track={screen} />
          <Tip label="Full screen" side="left">
            <Button
              type="button"
              variant="secondary"
              size="icon-sm"
              aria-label="Show this screen on the full screen"
              className="absolute top-1.5 right-1.5 opacity-80 hover-fine:opacity-0 hover-fine:group-hover/screen:opacity-100 hover-fine:focus-visible:opacity-100"
              onClick={(event) => void event.currentTarget.closest('figure')?.requestFullscreen?.().catch(() => {})}
            >
              <Fullscreen />
            </Button>
          </Tip>
          <figcaption className="absolute bottom-1.5 left-1.5 rounded-md bg-black/60 px-1.5 py-0.5 text-xs text-white">{mine(participant) ? 'Your screen' : `${person(participant)?.name ?? 'Member'}’s screen`}</figcaption>
        </figure>
      ))}
      <ul aria-label="People in the huddle" className="grid grid-cols-[repeat(auto-fill,minmax(9.5rem,1fr))] gap-2">
        {participants.map((participant) => {
          const camera = track(participant, 'video')
          const speaking = state.speaking.includes(participant.id)
          return (
            <li key={participant.id} className="flex">
              <HuddleTile
                person={person(participant)}
                label={mine(participant) ? 'You' : (person(participant)?.name ?? 'Member')}
                track={camera}
                mirrored={mine(participant)}
                muted={participant.muted}
                speaking={speaking}
                quality={state.quality[participant.id]}
                mine={mine(participant)}
                className="aspect-video w-full"
              />
            </li>
          )
        })}
      </ul>
    </div>
  )
}

const DEVICE_GROUPS: { kind: DeviceKind; input: MediaDeviceKind; label: string }[] = [
  { kind: 'microphone', input: 'audioinput', label: 'Microphone' },
  { kind: 'speaker', input: 'audiooutput', label: 'Speaker' },
  { kind: 'camera', input: 'videoinput', label: 'Camera' },
]
const canChooseSpeaker = () => typeof HTMLMediaElement !== 'undefined' && 'setSinkId' in HTMLMediaElement.prototype

/** Microphone, speaker and camera of the huddle. The list is read when the menu opens and when a device comes or goes. */
function DeviceMenu({ extra }: { extra?: ReactNode }) {
  const [open, setOpen] = useState(false)
  const [devices, setDevices] = useState<MediaDeviceInfo[]>([])
  const [, setChosen] = useState(0)
  useEffect(() => {
    if (!open) return
    let current = true
    const read = () =>
      void navigator.mediaDevices
        .enumerateDevices()
        .then((list) => current && setDevices(list))
        .catch(() => {})
    read()
    navigator.mediaDevices.addEventListener('devicechange', read)
    return () => {
      current = false
      navigator.mediaDevices.removeEventListener('devicechange', read)
    }
  }, [open])
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <Tip label="Microphone, speaker and camera" side="top">
        <DropdownMenuTrigger render={<Button type="button" variant="ghost" size="icon" className="text-muted-foreground" aria-label="Microphone, speaker and camera" />}>
          <Gear size={20} />
        </DropdownMenuTrigger>
      </Tip>
      <DropdownMenuContent side="top" align="start" className="w-72">
        {DEVICE_GROUPS.filter((group) => group.kind !== 'speaker' || canChooseSpeaker()).map((group, index) => {
          // a browser lists a device without its name until the person allowed its kind once
          const list = devices.filter((device) => device.kind === group.input && device.deviceId && device.deviceId !== 'default')
          return (
            <div key={group.kind}>
              {index > 0 ? <DropdownMenuSeparator /> : null}
              <DropdownMenuLabel>{group.label}</DropdownMenuLabel>
              <DropdownMenuRadioGroup
                value={chosenDevice(group.kind) ?? ''}
                onValueChange={(value) => {
                  chooseDevice(group.kind, value || undefined)
                  setChosen((count) => count + 1)
                }}
              >
                <DropdownMenuRadioItem value="">System default</DropdownMenuRadioItem>
                {list.map((device, position) => (
                  <DropdownMenuRadioItem key={device.deviceId} value={device.deviceId}>
                    <span className="truncate">{device.label || `${group.label} ${position + 1}`}</span>
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </div>
          )
        })}
        {extra}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
