/**
 * The caller's side of a ring (`.ai/huddles.md`, "The caller's side of a ring"), shared by the web app (also in the
 * desktop web views) and the iPhone app: while the people the person called have not answered, the huddle shows
 * "Calling Rachel…" and plays a ringback tone, as a phone does; it stops when somebody answers, declines, the ring
 * runs out or the person hangs up. The state comes from the huddle's invitations (`Huddle.invites`), which the server
 * keeps current on the live socket.
 */
import type { Huddle } from './generated/types.gen'

/** Where one called person's ring is. */
export type RingPersonState = 'calling' | 'ringing' | 'busy' | 'unavailable' | 'declined' | 'missed'

/**
 * The call as its caller sees it. `calling`: no device of the called people took the ring yet; `ringing`: one did;
 * `connecting`: somebody answered and their sound is not there yet; `declined`, `missed`: nobody will answer.
 */
export type OutgoingPhase = 'calling' | 'ringing' | 'connecting' | 'declined' | 'missed'

export interface OutgoingCall {
  phase: OutgoingPhase
  /** The people the person called who are not in the huddle, in the order they were asked. */
  people: { userId: string; state: RingPersonState }[]
  /** When the last ring that still rings ends (ms), for a timer; `null` when none rings. */
  until: number | null
}

/** How long "Connecting…" shows for a person who answered and publishes no sound (no microphone). */
const CONNECTING_MS = 10_000

/**
 * The outgoing call of `userId` in `huddle`, or `null` when there is none: nobody was called by the person, or
 * somebody is in the huddle with them and can be heard, or an answered call goes on alone.
 */
export function outgoingCall(huddle: Huddle | null | undefined, userId: string, now = Date.now()): OutgoingCall | null {
  const invites = (huddle?.invites ?? []).filter((invite) => invite.invited_by === userId && invite.user_id !== userId)
  if (!huddle || invites.length === 0) return null
  // The listening agent's seat is no answer (`.ai/huddle-voice.md`).
  const others = huddle.participants.filter((participant) => participant.user_id !== userId && !participant.agent)
  if (others.length > 0) {
    const silent = others.every((participant) => !participant.tracks.some((track) => track.kind === 'audio'))
    const fresh = others.some((participant) => Date.parse(participant.joined_at) > now - CONNECTING_MS)
    return silent && fresh ? { phase: 'connecting', people: [], until: null } : null
  }
  // Somebody answered and left again: the huddle goes on, it does not ring again.
  if (invites.some((invite) => invite.state === 'joined')) return null
  let until: number | null = null
  const people = invites.map((invite) => {
    const end = Date.parse(invite.ring_until)
    let state: RingPersonState
    if (invite.state === 'ringing' && end > now) {
      state = invite.busy ? 'busy' : invite.rung ? 'ringing' : 'calling'
      until = Math.max(until ?? 0, end)
    } else if (invite.state === 'declined') state = 'declined'
    else if (invite.state === 'quiet') state = 'unavailable'
    else state = 'missed'
    return { userId: invite.user_id, state }
  })
  const pending = people.filter((person) => person.state === 'calling' || person.state === 'ringing' || person.state === 'busy')
  if (pending.length > 0) return { phase: pending.some((person) => person.state !== 'calling') ? 'ringing' : 'calling', people, until }
  return { phase: people.every((person) => person.state === 'declined') ? 'declined' : 'missed', people, until: null }
}

/** Whether the call still waits for an answer: the ringback plays and "Cancel call" shows. */
export const waitsForAnswer = (outgoing: OutgoingCall | null): boolean => outgoing?.phase === 'calling' || outgoing?.phase === 'ringing'

/** Whether nobody will answer: the call shows "Declined" or "No answer" and offers a message. */
export const unanswered = (outgoing: OutgoingCall | null): boolean => outgoing?.phase === 'declined' || outgoing?.phase === 'missed'

/**
 * A sound of the caller's side: `ringback` loops until `stop`; `connected` (a short chirp) and `ended` (three short
 * beeps, as a phone's "busy") play once.
 */
export type RingCue = 'ringback' | 'connected' | 'ended' | 'stop'

/**
 * What the speaker does when the call goes from `before` to `after`; `null`: nothing changes. The ringback plays while
 * the call waits for an answer (also "Calling…": the person hears that the call goes out).
 */
export function ringCue(before: OutgoingCall | null, after: OutgoingCall | null): RingCue | null {
  const was = waitsForAnswer(before)
  const is = waitsForAnswer(after)
  if (is) return was ? null : 'ringback'
  if (!was) return null
  if (unanswered(after)) return 'ended'
  if (after?.phase === 'connecting' || after === null) return 'connected'
  return 'stop'
}

/** A sound the player plays: the ring's cues, and `reconnecting` (soft beeps that loop, `./huddleReconnect`). */
export type ToneCue = Exclude<RingCue, 'stop'> | 'reconnecting'

/** The sound of the platform: Web Audio in a browser, the phone's call audio on the iPhone. */
export interface RingbackPlayer {
  play(cue: ToneCue, pattern: RingbackPattern): void
  stop(): void
}

/** A ringback tone: its frequencies (played together), then the time on and the time off. */
export interface RingbackPattern {
  frequencies: readonly number[]
  onMs: number
  offMs: number
}

/**
 * The ringback the person knows from their phone: North America's 440 + 480 Hz, 2 s on and 4 s off; elsewhere the
 * European (ITU-T E.180) 425 Hz, 1 s on and 4 s off. `locale`: the device's language tag, e.g. `en-US`.
 */
export function ringbackPattern(locale: string | undefined): RingbackPattern {
  const region = (locale ?? '').split(/[-_]/)[1]?.toUpperCase()
  if (region === 'US' || region === 'CA') return { frequencies: [440, 480], onMs: 2000, offMs: 4000 }
  return { frequencies: [425], onMs: 1000, offMs: 4000 }
}

/** The status line of the call: "Calling…", "Ringing…", "Rachel declined", "No answer", "Connecting…". */
export function outgoingText(outgoing: OutgoingCall, name: (userId: string) => string): string {
  const [first] = outgoing.people
  const one = outgoing.people.length === 1 && first ? name(first.userId) : null
  switch (outgoing.phase) {
    case 'connecting':
      return 'Connecting…'
    case 'calling':
      return 'Calling…'
    case 'ringing':
      return one && first?.state === 'busy' ? `${one} is in another call` : 'Ringing…'
    case 'declined':
      return one ? `${one} declined` : 'Declined'
    case 'missed':
      return one && first?.state === 'unavailable' ? `${one} is not taking calls now` : 'No answer'
  }
}

/** The call's title: "Calling Rachel…", "Calling Rachel and Tom…", or after the call the name alone. */
export function outgoingTitle(outgoing: OutgoingCall, name: (userId: string) => string): string {
  const names = outgoing.people.map((person) => name(person.userId))
  const list = names.length <= 2 ? names.join(' and ') : `${names[0]} and ${names.length - 1} others`
  return waitsForAnswer(outgoing) ? `Calling ${list}…` : list
}

/** A person's line under their avatar while the call rings. */
export function personText(state: RingPersonState): string {
  return { calling: 'Calling…', ringing: 'Ringing', busy: 'In another call', unavailable: 'Not taking calls', declined: 'Declined', missed: 'No answer' }[state]
}

/**
 * Follows the outgoing call: computes it from the call's huddle at each change and once a second while it rings (a
 * ring runs out without an event), plays the cues, and tells `onChange`. `stop` silences it.
 */
export function watchOutgoing(options: {
  huddle: () => Huddle | null
  userId: string
  player: RingbackPlayer | undefined
  pattern: RingbackPattern
  onChange: (outgoing: OutgoingCall | null) => void
  now?: () => number
}): { check: () => void; stop: () => void } {
  const now = options.now ?? Date.now
  let current: OutgoingCall | null = null
  let timer: ReturnType<typeof setInterval> | undefined
  let stopped = false
  const check = () => {
    if (stopped) return
    const next = outgoingCall(options.huddle(), options.userId, now())
    const cue = ringCue(current, next)
    if (cue === 'stop') options.player?.stop()
    else if (cue) {
      if (cue !== 'ringback') options.player?.stop()
      options.player?.play(cue, options.pattern)
    }
    const changed = JSON.stringify(next) !== JSON.stringify(current)
    current = next
    if (waitsForAnswer(next) && !timer) timer = setInterval(check, 1000)
    else if (!waitsForAnswer(next) && timer) {
      clearInterval(timer)
      timer = undefined
    }
    if (changed) options.onChange(next)
  }
  return {
    check,
    stop: () => {
      if (stopped) return
      stopped = true
      if (timer) clearInterval(timer)
      if (waitsForAnswer(current)) options.player?.stop()
      current = null
    },
  }
}
