/**
 * Voice notes (docs/chat-voice-notes.md): the pure parts of recording one in the composer, as on the web
 * (`apps/web/src/features/chat/lib/voiceNote.ts`). The iPhone records M4A (AAC), which every client plays.
 */

/** The longest voice note: the recorder stops by itself at 5 minutes. */
export const VOICE_MAX_MS = 5 * 60 * 1000
/** A shorter recording is a slip, not a note: it is dropped. */
export const VOICE_MIN_MS = 700
/** Levels sent with the upload (the server keeps at most 64). */
export const WAVEFORM_LEVELS = 64

/** `m:ss`. Whole seconds: rounded for a note's length, cut for a running timer. */
export function formatVoiceDuration(ms: number, round = true): string {
  const total = Math.max(0, round ? Math.round(ms / 1000) : Math.floor(ms / 1000))
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, '0')}`
}

/** `count` bars from levels: the loudest level of each part; fewer levels than bars are stretched. */
export function fitLevels(levels: readonly number[], count: number): number[] {
  if (levels.length === 0 || count <= 0) return []
  const bars: number[] = []
  for (let i = 0; i < count; i++) {
    const from = Math.floor((i * levels.length) / count)
    const to = Math.max(from + 1, Math.floor(((i + 1) * levels.length) / count))
    let peak = 0
    for (let j = from; j < to && j < levels.length; j++) peak = Math.max(peak, levels[j]!)
    bars.push(peak)
  }
  return bars
}

/** `count` bars from 0 to 1 for a waveform of 0..255 levels; a flat line for none. */
export function waveformBars(waveform: readonly number[], count: number): number[] {
  const bars = fitLevels(waveform, count)
  return bars.length > 0 ? bars.map((level) => level / 255) : Array<number>(count).fill(0)
}

/**
 * The level (0 to 1) of iOS metering in decibels (-160 silence to 0 full scale): speech is mostly between -50 and
 * -10 dB, which this spreads over the range.
 */
export function levelOfDecibels(db: number | undefined): number {
  if (db === undefined || !Number.isFinite(db)) return 0
  return Math.max(0, Math.min(1, (db + 55) / 50))
}

/** The waveform of a recording from its levels (0 to 1): at most 64 bars from 0 to 255, the loudest at 255. */
export function waveformOf(levels: readonly number[]): number[] {
  const bars = fitLevels(levels, Math.min(WAVEFORM_LEVELS, levels.length))
  const peak = Math.max(0, ...bars)
  if (peak < 0.01) return bars.map(() => 0)
  return bars.map((bar) => Math.max(0, Math.min(255, Math.round((bar / peak) * 255))))
}

const BASE64URL = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'

/** Unpadded base64url of one byte for each level: the upload's `voice_waveform` (no `btoa` in Hermes builds). */
export function encodeWaveform(levels: readonly number[]): string {
  const bytes = levels.slice(0, WAVEFORM_LEVELS).map((level) => Math.max(0, Math.min(255, Math.round(level))))
  let out = ''
  for (let i = 0; i < bytes.length; i += 3) {
    const [a, b, c] = [bytes[i]!, bytes[i + 1], bytes[i + 2]]
    const n = (a << 16) | ((b ?? 0) << 8) | (c ?? 0)
    out += BASE64URL[(n >> 18) & 63]! + BASE64URL[(n >> 12) & 63]!
    if (b !== undefined) out += BASE64URL[(n >> 6) & 63]!
    if (c !== undefined) out += BASE64URL[n & 63]!
  }
  return out
}

/** A finished recording, before it is sent. */
export interface Recording {
  uri: string
  durationMs: number
  /** 0 to 255, at most 64. */
  waveform: number[]
}

export type VoiceError = 'denied' | 'unavailable' | 'failed'

/**
 * The recorder's steps, as on the web: idle → starting (asking for the microphone) → recording → preview (play,
 * record again, send) → sending → idle. Cancel and Delete go back to idle from any step but sending.
 */
export type RecorderState =
  | { phase: 'idle'; error?: VoiceError; tooShort?: boolean }
  | { phase: 'starting' }
  | { phase: 'recording'; startedAt: number }
  | { phase: 'stopping'; startedAt: number }
  | { phase: 'preview'; recording: Recording }
  | { phase: 'sending'; recording: Recording }

export type RecorderEvent =
  | { type: 'start' }
  | { type: 'started'; at: number }
  | { type: 'stop' }
  | { type: 'recorded'; recording: Recording }
  | { type: 'failed'; error: VoiceError }
  | { type: 'cancel' }
  | { type: 'send' }
  | { type: 'sent' }
  | { type: 'sendFailed' }

export const idleRecorder: RecorderState = { phase: 'idle' }

export function recorderReducer(state: RecorderState, event: RecorderEvent): RecorderState {
  switch (event.type) {
    case 'start':
      return state.phase === 'idle' || state.phase === 'preview' ? { phase: 'starting' } : state
    case 'started':
      return state.phase === 'starting' ? { phase: 'recording', startedAt: event.at } : state
    case 'stop':
      return state.phase === 'recording' ? { phase: 'stopping', startedAt: state.startedAt } : state
    case 'recorded':
      if (state.phase !== 'recording' && state.phase !== 'stopping') return state
      return event.recording.durationMs < VOICE_MIN_MS ? { phase: 'idle', tooShort: true } : { phase: 'preview', recording: event.recording }
    case 'failed':
      return state.phase === 'idle' || state.phase === 'preview' || state.phase === 'sending' ? state : { phase: 'idle', error: event.error }
    case 'cancel':
      return state.phase === 'sending' ? state : idleRecorder
    case 'send':
      return state.phase === 'preview' ? { phase: 'sending', recording: state.recording } : state
    case 'sent':
      return state.phase === 'sending' ? idleRecorder : state
    case 'sendFailed':
      return state.phase === 'sending' ? { phase: 'preview', recording: state.recording } : state
  }
}

/**
 * Whether this iPhone plays the note now: an M4A (AAC) note or its copy. A WebM or Ogg recording from a browser waits
 * for the server's copy (AVPlayer cannot play them).
 */
export function playableOnPhone(playMime: string): boolean {
  return playMime === 'audio/mp4' || playMime === 'audio/mpeg'
}

/** "🎤 Voice note (0:42)", and the start of the transcript when it is ready (inbox and previews). */
export function voiceNoticeLine(voice: { duration_ms: number; transcript: string | null }): string {
  const line = `🎤 Voice note (${formatVoiceDuration(voice.duration_ms)})`
  const words = voice.transcript?.trim().replace(/\s+/g, ' ')
  return words ? `${line}: ${words.length > 120 ? `${words.slice(0, 119)}…` : words}` : line
}
