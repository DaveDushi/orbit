import { describe, expect, test } from 'bun:test'
import type { Huddle, HuddleInvite } from './generated/types.gen'
import { outgoingCall, outgoingText, outgoingTitle, ringbackPattern, ringCue, watchOutgoing } from './huddleRing'

const ME = 'me'
const NOW = Date.parse('2026-12-29T12:00:00.000Z')
const at = (ms: number) => new Date(NOW + ms).toISOString()

function invite(user: string, patch: Partial<HuddleInvite> = {}): HuddleInvite {
  return { user_id: user, invited_by: ME, state: 'ringing', ring_until: at(30_000), rung: false, busy: false, ...patch }
}

function huddle(invites: HuddleInvite[], others: { user: string; audio?: boolean; joinedAgo?: number }[] = []): Huddle {
  return {
    id: 'h',
    conversation_id: 'c',
    started_by: ME,
    started_at: at(-1000),
    notes: null,
    voice: null,
    invites,
    participants: [
      { id: 'p-me', user_id: ME, joined_at: at(-1000), muted: false, agent: false, tracks: [{ id: 'a-me', kind: 'audio' }] },
      ...others.map((other) => ({ id: `p-${other.user}`, user_id: other.user, joined_at: at(-(other.joinedAgo ?? 0)), muted: false, agent: false, tracks: other.audio ? [{ id: `a-${other.user}`, kind: 'audio' as const }] : [] })),
    ],
  }
}

const names: Record<string, string> = { rachel: 'Rachel', tom: 'Tom', ann: 'Ann' }
const name = (id: string) => names[id] ?? 'Member'

describe('the caller side of a ring', () => {
  test('no outgoing call without an invitation of the person', () => {
    expect(outgoingCall(null, ME, NOW)).toBeNull()
    expect(outgoingCall(huddle([]), ME, NOW)).toBeNull()
    expect(outgoingCall(huddle([invite('rachel', { invited_by: 'tom' })]), ME, NOW)).toBeNull()
  })

  test('calling until a device took the ring, then ringing; busy rings too', () => {
    expect(outgoingCall(huddle([invite('rachel')]), ME, NOW)).toEqual({ phase: 'calling', people: [{ userId: 'rachel', state: 'calling' }], until: NOW + 30_000 })
    const rung = outgoingCall(huddle([invite('rachel', { rung: true })]), ME, NOW)!
    expect(rung.phase).toBe('ringing')
    expect(outgoingText(rung, name)).toBe('Ringing…')
    expect(outgoingTitle(rung, name)).toBe('Calling Rachel…')
    const busy = outgoingCall(huddle([invite('rachel', { busy: true })]), ME, NOW)!
    expect(busy.phase).toBe('ringing')
    expect(outgoingText(busy, name)).toBe('Rachel is in another call')
  })

  test('declined, no answer (also at the ring end before the server said so), do not disturb', () => {
    const declined = outgoingCall(huddle([invite('rachel', { state: 'declined' })]), ME, NOW)!
    expect([declined.phase, outgoingText(declined, name), outgoingTitle(declined, name)]).toEqual(['declined', 'Rachel declined', 'Rachel'])
    expect(outgoingCall(huddle([invite('rachel')]), ME, NOW + 30_000)?.phase).toBe('missed')
    expect(outgoingText(outgoingCall(huddle([invite('rachel', { state: 'missed' })]), ME, NOW)!, name)).toBe('No answer')
    expect(outgoingText(outgoingCall(huddle([invite('rachel', { state: 'quiet' })]), ME, NOW)!, name)).toBe('Rachel is not taking calls now')
    // several people: one declined, one missed: no answer
    const two = outgoingCall(huddle([invite('rachel', { state: 'declined' }), invite('tom', { state: 'missed' })]), ME, NOW)!
    expect([two.phase, outgoingTitle(two, name)]).toEqual(['missed', 'Rachel and Tom'])
    // one still rings: the call still rings
    expect(outgoingCall(huddle([invite('rachel', { state: 'declined' }), invite('tom', { rung: true })]), ME, NOW)?.phase).toBe('ringing')
    expect(outgoingTitle(outgoingCall(huddle([invite('rachel'), invite('tom'), invite('ann')]), ME, NOW)!, name)).toBe('Calling Rachel and 2 others…')
  })

  test('an answer: connecting until the sound is there, then no outgoing call; alone after an answer stays quiet', () => {
    const joined = [invite('rachel', { state: 'joined' })]
    expect(outgoingCall(huddle(joined, [{ user: 'rachel' }]), ME, NOW)?.phase).toBe('connecting')
    expect(outgoingCall(huddle(joined, [{ user: 'rachel', audio: true }]), ME, NOW)).toBeNull()
    // no microphone on her side: "Connecting…" does not stay
    expect(outgoingCall(huddle(joined, [{ user: 'rachel', joinedAgo: 11_000 }]), ME, NOW)).toBeNull()
    expect(outgoingCall(huddle(joined), ME, NOW)).toBeNull()
  })

  test('the cues: ringback while it waits, a chirp at the answer, beeps when nobody answers, stop at a hang-up', () => {
    const calling = outgoingCall(huddle([invite('rachel')]), ME, NOW)
    const ringing = outgoingCall(huddle([invite('rachel', { rung: true })]), ME, NOW)
    const connecting = outgoingCall(huddle([invite('rachel', { state: 'joined' })], [{ user: 'rachel' }]), ME, NOW)
    const declined = outgoingCall(huddle([invite('rachel', { state: 'declined' })]), ME, NOW)
    expect(ringCue(null, calling)).toBe('ringback')
    expect(ringCue(calling, ringing)).toBeNull()
    expect(ringCue(ringing, connecting)).toBe('connected')
    expect(ringCue(ringing, null)).toBe('connected')
    expect(ringCue(ringing, declined)).toBe('ended')
    expect(ringCue(declined, null)).toBeNull()
    expect(ringCue(null, null)).toBeNull()
  })

  test('the ringback of the person’s region', () => {
    expect(ringbackPattern('en-US')).toEqual({ frequencies: [440, 480], onMs: 2000, offMs: 4000 })
    expect(ringbackPattern('fr_CA')).toEqual({ frequencies: [440, 480], onMs: 2000, offMs: 4000 })
    expect(ringbackPattern('en-GB')).toEqual({ frequencies: [425], onMs: 1000, offMs: 4000 })
    expect(ringbackPattern(undefined)).toEqual({ frequencies: [425], onMs: 1000, offMs: 4000 })
  })

  test('the watch: the tone stops at the ring end without an event, and once at a stop', () => {
    let now = NOW
    let current: Huddle | null = huddle([invite('rachel', { rung: true })])
    const played: string[] = []
    const seen: (string | null)[] = []
    const watch = watchOutgoing({
      huddle: () => current,
      userId: ME,
      player: { play: (cue) => played.push(cue), stop: () => played.push('stop') },
      pattern: ringbackPattern('en-GB'),
      onChange: (outgoing) => seen.push(outgoing?.phase ?? null),
      now: () => now,
    })
    watch.check()
    watch.check()
    expect(played).toEqual(['ringback'])
    now += 30_000
    watch.check()
    expect(played).toEqual(['ringback', 'stop', 'ended'])
    expect(seen).toEqual(['ringing', 'missed'])
    watch.stop()
    expect(played).toHaveLength(3)

    played.length = 0
    current = huddle([invite('rachel')])
    now = NOW
    const again = watchOutgoing({ huddle: () => current, userId: ME, player: { play: (cue) => played.push(cue), stop: () => played.push('stop') }, pattern: ringbackPattern('en'), onChange: () => {}, now: () => now })
    again.check()
    again.stop()
    again.stop()
    again.check()
    expect(played).toEqual(['ringback', 'stop'])
  })
})

test('the listening agent in the huddle is no answer', () => {
  const ringing = huddle([{ user_id: 'rachel', invited_by: ME, state: 'ringing', ring_until: at(20_000), rung: true, busy: false }])
  const withAgent = { ...ringing, participants: [...ringing.participants, { id: 'p-donna', user_id: 'donna', joined_at: at(0), muted: false, agent: true, tracks: [{ id: 'a-donna', kind: 'audio' as const }] }] }
  expect(outgoingCall(withAgent, ME)?.phase).toBe(outgoingCall(ringing, ME)?.phase)
  expect(outgoingCall(withAgent, ME)).not.toBeNull()
})
