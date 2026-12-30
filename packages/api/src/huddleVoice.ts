/**
 * The agent that listens in a huddle (`.ai/huddle-voice.md`), for the web and the iPhone app: its live events (it
 * thinks, it said something, it stopped because a person talked), what the huddle panel shows of it, and the text
 * that tells everybody in the call that it listens. Its voice is the audio track of its seat (`participant.agent`).
 */
import type { Huddle, HuddleParticipant, HuddleTip, HuddleVoiceUsage } from './generated/types.gen'

/** A live event of the listening agent (topic `huddle`). */
export interface HuddleVoiceEvent {
  type: 'huddle.voice'
  huddle_id: string
  agent_user_id: string
  /** quiet: it had nothing to say after "thinking". */
  kind: 'thinking' | 'said' | 'stopped' | 'quiet'
  text?: string
  turn_id?: string
}

/** A private tip of the person's own agent: the server sends it to that person only. */
export interface HuddleTipEvent {
  type: 'huddle.voice_tip'
  tip: HuddleTip
}

export function isVoiceEvent(event: unknown): event is HuddleVoiceEvent {
  return (event as { type?: unknown } | null)?.type === 'huddle.voice'
}

/** What the panel shows: whether the agent works on an answer, and its last words (newest last). */
export interface HuddleVoiceView {
  huddleId: string | null
  /** When the agent began an answer; `null`: it does not think. */
  thinkingAt: number | null
  said: { text: string; at: number; stopped: boolean }[]
  /** The person's own private tips in this huddle (newest last, at most 5). */
  tips: HuddleTip[]
}

export const EMPTY_VOICE: HuddleVoiceView = { huddleId: null, thinkingAt: null, said: [], tips: [] }

/** The view with tips added (from the list or a live event; a tip once). */
export function withTips(view: HuddleVoiceView, huddleId: string, tips: readonly HuddleTip[]): HuddleVoiceView {
  const current = view.huddleId === huddleId ? view : { ...EMPTY_VOICE, huddleId }
  const known = new Set(current.tips.map((tip) => tip.id))
  const added = tips.filter((tip) => tip.huddle_id === huddleId && !known.has(tip.id))
  if (added.length === 0) return current
  return { ...current, tips: [...current.tips, ...added].sort((a, b) => a.created_at.localeCompare(b.created_at)).slice(-5) }
}

/** An answer that takes longer than this is over (the server gives up after 60 s). */
const THINKING_MS = 60_000

/** The view after an event of the huddle `huddleId` (events of other huddles change nothing). */
export function withVoiceEvent(view: HuddleVoiceView, huddleId: string, event: HuddleVoiceEvent, now = Date.now()): HuddleVoiceView {
  if (event.huddle_id !== huddleId) return view
  const current = view.huddleId === huddleId ? view : { ...EMPTY_VOICE, huddleId }
  switch (event.kind) {
    case 'thinking':
      return { ...current, thinkingAt: now }
    case 'quiet':
      return { ...current, thinkingAt: null }
    case 'said':
      return { ...current, thinkingAt: null, said: [...current.said, { text: event.text ?? '', at: now, stopped: false }].slice(-5) }
    case 'stopped': {
      const said = current.said.map((line, i) => (i === current.said.length - 1 ? { ...line, stopped: true } : line))
      return { ...current, thinkingAt: null, said }
    }
  }
  return current
}

/** Whether the agent works on an answer now. */
export const voiceThinking = (view: HuddleVoiceView, now = Date.now()) => view.thinkingAt !== null && now - view.thinkingAt < THINKING_MS

/** The people of a huddle: the listening agent's seat is not one. */
export const peopleOf = (huddle: Huddle | null | undefined): HuddleParticipant[] => (huddle?.participants ?? []).filter((participant) => !participant.agent)

/** What everybody in the huddle reads while the agent listens. */
export const voiceNotice = (name: string) =>
  `${name}, the team's agent, is listening: what you say is turned into text for the shared notes (no audio is kept). ${name} speaks only when asked ("${name}, …") or with something useful, and knows only this call, this conversation and the web. Say "${name}, be quiet" for no comments, or turn ${name} off here.`

/** The text next to a person's private tips switch. */
export const TIPS_NOTE = 'Only you see these tips. They are never spoken and never in the shared notes.'

/** The mark in the huddle's header. */
export function voiceMark(huddle: Huddle | null | undefined, name: string): { text: string; detail: string | null } | null {
  const voice = huddle?.voice
  if (!voice) return null
  if (voice.state === 'paused') return { text: `${name} paused`, detail: voice.detail ?? null }
  return { text: voice.quiet ? `${name} listening · quiet` : `${name} listening`, detail: null }
}

/** The listening agent's first name (`nameOf`: a member's name by user id). */
export function agentFirstName(huddle: Huddle | null | undefined, nameOf: (userId: string) => string | undefined): string {
  const id = huddle?.voice?.agent_user_id ?? huddle?.participants.find((participant) => participant.agent)?.user_id
  const name = huddle?.voice?.agent_name || (id ? nameOf(id) : undefined) || 'Agent'
  return name.trim().split(/\s+/)[0] || 'Agent'
}

const dollars = (micros: number) => `$${(micros / 1_000_000).toFixed(2)}`

/** The month's use: "12 min of speech, 340 characters spoken: $0.12 of $10.00". */
export function voiceUsageText(usage: HuddleVoiceUsage, capCents: number): string {
  return `${Math.round(usage.audio_seconds / 60)} min of speech, ${usage.tts_chars} characters spoken: ${dollars(usage.cost_micros)} of ${dollars(capCents * 10_000)}`
}
