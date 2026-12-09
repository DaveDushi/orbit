// Voice notes (docs/chat-voice-notes.md): the pure parts of recording one in the composer. The recorder's steps, the
// waveform sent with the upload, the length shown, and the format each browser records.

/** The longest voice note: the recorder stops by itself at 5 minutes. */
export const VOICE_MAX_MS = 5 * 60 * 1000
/** A shorter recording is a slip, not a note: it is dropped. */
export const VOICE_MIN_MS = 700
/** Levels sent with the upload (the server keeps at most 64). */
export const WAVEFORM_LEVELS = 64

/**
 * What MediaRecorder is asked for, best first: AAC in MP4 plays on every client, also in the iPhone app (Safari, and
 * Chrome and Edge where the system has an encoder); Opus in WebM or Ogg elsewhere (Firefox, Chrome on Linux), which
 * the server copies to M4A for iPhones.
 */
export const RECORDER_TYPES = ['audio/mp4;codecs=mp4a.40.2', 'audio/mp4', 'audio/webm;codecs=opus', 'audio/ogg;codecs=opus', 'audio/webm']

/** The first type the browser records; '' lets it choose. */
export function pickRecorderType(isTypeSupported: (type: string) => boolean): string {
  return RECORDER_TYPES.find((type) => {
    try {
      return isTypeSupported(type)
    } catch {
      return false
    }
  }) ?? ''
}

/** The file name of a recording, by the type the recorder made. */
export function voiceFileName(type: string): string {
  const base = type.split(';')[0].trim().toLowerCase()
  if (base === 'audio/mp4' || base === 'video/mp4') return 'Voice note.m4a'
  if (base === 'audio/ogg') return 'Voice note.ogg'
  return 'Voice note.webm'
}

/** `m:ss`. Whole seconds: rounded for a note's length, cut for a running timer. */
export function formatVoiceDuration(ms: number, round = true): string {
  const total = Math.max(0, round ? Math.round(ms / 1000) : Math.floor(ms / 1000))
  return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, '0')}`
}

/**
 * `count` bars from levels (any length, 0 to 1 or 0 to 255): the loudest level of each part. Fewer levels than bars
 * are stretched, so a short note fills its width too. Empty for no levels.
 */
export function fitLevels(levels: readonly number[], count: number): number[] {
  if (levels.length === 0 || count <= 0) return []
  const bars: number[] = []
  for (let i = 0; i < count; i++) {
    const from = Math.floor((i * levels.length) / count)
    const to = Math.max(from + 1, Math.floor(((i + 1) * levels.length) / count))
    let peak = 0
    for (let j = from; j < to && j < levels.length; j++) peak = Math.max(peak, levels[j])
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
 * The waveform of a recording from the levels measured while it ran (0 to 1): at most 64 bars from 0 to 255, the
 * loudest at 255, so quiet speakers get a readable shape. Silence stays flat.
 */
export function waveformOf(levels: readonly number[]): number[] {
  const bars = fitLevels(levels, Math.min(WAVEFORM_LEVELS, levels.length))
  const peak = Math.max(0, ...bars)
  if (peak < 0.01) return bars.map(() => 0)
  return bars.map((bar) => Math.max(0, Math.min(255, Math.round((bar / peak) * 255))))
}

/** Unpadded base64url of one byte for each level: the upload's `voice_waveform`. */
export function encodeWaveform(levels: readonly number[]): string {
  let binary = ''
  for (const level of levels.slice(0, WAVEFORM_LEVELS)) binary += String.fromCharCode(Math.max(0, Math.min(255, Math.round(level))))
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

/** Why recording could not start or go on. */
export type VoiceError = 'denied' | 'no-microphone' | 'busy' | 'unsupported' | 'failed'

/** The error of a failed `getUserMedia` or `MediaRecorder`, by its DOMException name. */
export function voiceErrorOf(error: unknown): VoiceError {
  const name = error instanceof Error || (typeof error === 'object' && error !== null && 'name' in error) ? String((error as { name: unknown }).name) : ''
  if (name === 'NotAllowedError' || name === 'SecurityError' || name === 'PermissionDeniedError') return 'denied'
  if (name === 'NotFoundError' || name === 'OverconstrainedError' || name === 'DevicesNotFoundError') return 'no-microphone'
  if (name === 'NotReadableError' || name === 'AbortError' || name === 'TrackStartError') return 'busy'
  if (name === 'NotSupportedError' || name === 'TypeError') return 'unsupported'
  return 'failed'
}

/** What to tell the person, and what to do about it. */
export function voiceErrorText(error: VoiceError, desktopApp = false): string {
  switch (error) {
    case 'denied':
      return desktopApp
        ? 'Orbit may not use the microphone. Allow it in the system settings (Windows: Privacy & security → Microphone; Mac: Privacy & Security → Microphone), then try again.'
        : "The browser blocked the microphone. Allow it in the site settings (the icon left of the address), then try again."
    case 'no-microphone':
      return 'No microphone was found. Connect one, then try again.'
    case 'busy':
      return 'The microphone is in use by another app, or the system stopped it. Close the other app, then try again.'
    case 'unsupported':
      return 'This browser cannot record voice notes. Use a current Chrome, Edge, Firefox or Safari, or the Orbit app.'
    default:
      return 'The recording failed. Try again.'
  }
}

/** A finished recording, before it is sent. */
export interface Recording {
  blob: Blob
  type: string
  durationMs: number
  /** 0 to 255, at most 64. */
  waveform: number[]
}

/**
 * The recorder's steps: idle → starting (asking for the microphone) → recording → preview (play, re-record, send) →
 * sending → idle. Cancel and Delete go back to idle from any step; an error stops it and says why.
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

/** The length of a recording: the recorder's own timer, never more than the limit. */
export function recordedDuration(startedAt: number, stoppedAt: number): number {
  return Math.max(0, Math.min(VOICE_MAX_MS, stoppedAt - startedAt))
}
