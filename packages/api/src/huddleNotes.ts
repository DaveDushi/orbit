/**
 * Huddle notes (`.ai/huddle-notes.md`), the parts the web and the iPhone app share: when a recorded piece of the
 * person's own microphone ends, whether it had speech, and the queue that sends the pieces to the server one at a
 * time. Each app records with its own recorder (MediaRecorder on the web, expo-audio on the iPhone).
 */
import type { HuddleNotesOn } from './generated/types.gen'

/** A piece ends in a pause after this long, and at the latest after `PIECE_MAX_MS`. */
export const PIECE_MIN_MS = 10_000
export const PIECE_MAX_MS = 20_000
/** How long a pause must be to end a piece there. */
export const PAUSE_MS = 600
/** A level (0 to 1, the peak of a short window) above this is speech; a piece needs `SPEECH_MS` of it to be sent. */
export const SPEECH_LEVEL = 0.04
export const SPEECH_MS = 400

/** Whether the piece that runs for `elapsedMs`, with a pause of `quietMs` now, ends now. */
export function pieceShouldEnd(elapsedMs: number, quietMs: number): boolean {
  return elapsedMs >= PIECE_MAX_MS || (elapsedMs >= PIECE_MIN_MS && quietMs >= PAUSE_MS)
}

/** Follows the level of the microphone during a piece: how long it was quiet up to now, and how much speech it had. */
export class SpeechMeter {
  quietMs = 0
  speechMs = 0

  /** One reading of the level, `stepMs` after the one before. */
  add(level: number, stepMs: number) {
    if (level >= SPEECH_LEVEL) {
      this.speechMs += stepMs
      this.quietMs = 0
    } else {
      this.quietMs += stepMs
    }
  }

  get spoke(): boolean {
    return this.speechMs >= SPEECH_MS
  }

  reset() {
    this.quietMs = 0
    this.speechMs = 0
  }
}

/** One piece to send: the audio, its type and the speaker's times (Unix milliseconds). */
export interface Piece<Audio> {
  audio: Audio
  type: string
  startedAt: number
  endedAt: number
}

/** How a send failed: `retry` (the server was busy, the network failed), `drop` (the piece was refused), `stop`. */
export type SendOutcome = 'sent' | 'retry' | 'drop' | 'stop'

/** At most this many pieces wait behind the one being sent; a new one beyond pushes out the oldest (a gap). */
export const QUEUE_MAX = 4
const RETRIES = 3

/**
 * Sends pieces one at a time, in order. A piece that the server could not take now is tried again (at most 3 times,
 * after 2, 4 and 8 s); `stop` (the notes or the huddle are over) empties the queue.
 */
export class PieceQueue<Audio> {
  private readonly waiting: Piece<Audio>[] = []
  private running = false
  private closed = false
  private readonly send: (piece: Piece<Audio>) => Promise<SendOutcome>
  private readonly wait: (ms: number) => Promise<void>
  /** Told about each piece the queue gives up (for a note in the bar). */
  private readonly dropped: (piece: Piece<Audio>) => void

  constructor(
    send: (piece: Piece<Audio>) => Promise<SendOutcome>,
    wait: (ms: number) => Promise<void> = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
    dropped: (piece: Piece<Audio>) => void = () => {},
  ) {
    this.send = send
    this.wait = wait
    this.dropped = dropped
  }

  get size(): number {
    return this.waiting.length
  }

  push(piece: Piece<Audio>) {
    if (this.closed) return
    this.waiting.push(piece)
    while (this.waiting.length > QUEUE_MAX) this.dropped(this.waiting.shift()!)
    void this.run()
  }

  close() {
    this.closed = true
    this.waiting.length = 0
  }

  private async run() {
    if (this.running) return
    this.running = true
    try {
      while (!this.closed && this.waiting.length > 0) {
        const piece = this.waiting.shift()!
        let outcome: SendOutcome = 'retry'
        for (let attempt = 0; attempt <= RETRIES && outcome === 'retry' && !this.closed; attempt++) {
          if (attempt > 0) await this.wait(2000 * 2 ** (attempt - 1))
          outcome = await this.send(piece).catch((): SendOutcome => 'retry')
        }
        if (outcome === 'stop') this.close()
        else if (outcome !== 'sent') this.dropped(piece)
      }
    } finally {
      this.running = false
    }
  }
}

/** The outcome of a send by the HTTP status of its answer. */
export function outcomeOf(status: number): SendOutcome {
  if (status >= 200 && status < 300) return 'sent'
  // gone (404), notes off (409): nothing more to send
  if (status === 404 || status === 409) return 'stop'
  if (status === 503 || status === 429 || status >= 500 || status === 0) return 'retry'
  return 'drop'
}

/** Shown to the person the first time they are in a huddle with notes on. */
export const NOTES_CONSENT =
  'Notes are on. What each person says is turned into text on their own device or on this server; no audio is kept. After the huddle an agent writes notes for the conversation. You can pause your own transcription.'

/** "Notes on" for the bar and the mini window. */
export function notesLabel(notes: HuddleNotesOn | null | undefined, paused: boolean): string | null {
  if (!notes) return null
  return paused ? 'Notes on · yours paused' : 'Notes on'
}

/** The id of huddle notes in the link of their "Huddle notes" message (`…/chat/huddle-notes/<id>`), or `null`. */
export function huddleNotesIdOf(body: string): string | null {
  if (!body.startsWith('📝 **Huddle notes**')) return null
  return /\/chat\/huddle-notes\/([0-9a-f-]{36})\b/.exec(body)?.[1] ?? null
}

/** The action items of an agent's notes (the lines of its "Action items" checklist), for "Create tasks". */
export function actionItemsOf(summary: string): string[] {
  const items: string[] = []
  let inside = false
  for (const line of summary.split('\n')) {
    const heading = /^\s*(?:#+\s*|\*\*)([^*:#]+?)(?:\*\*)?:?\s*(?:\*\*)?\s*$/.exec(line)
    if (heading) {
      inside = /action items/i.test(heading[1])
      continue
    }
    if (/^\s*\*\*[^*]+\*\*/.test(line)) inside = /^\s*\*\*\s*action items/i.test(line)
    const item = /^\s*[-*]\s*(?:\[[ xX]\]\s*)?(.+)$/.exec(line)
    if (inside && item) items.push(item[1].trim())
  }
  return items
}
