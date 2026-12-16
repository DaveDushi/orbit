import type { HuddleNotesSegmentInput } from '@orbit/api/generated/types.gen'
import { outcomeOf, PieceQueue, type SendOutcome } from '@orbit/api/huddleNotes'
import { ApiProblem } from '@orbit/api/problem'
import { type Recognition, speechRecognition } from '@/features/chat/components/composer/voiceInput'
import { inDesktopApp } from '@/lib/desktopApp'

/**
 * Huddle notes in the Windows desktop app 0.1.27+ (`.ai/huddle-notes.md`): the app's own Whisper model transcribes
 * the person's microphone on the computer (`apps/desktop/.../speech.rs`), and only the text goes to Orbit. The app's
 * recognizer says so with `orbitHuddle`, and gives each part's start and end time. An older app uses the web path.
 */

interface HuddleRecognition extends Recognition {
  onresult: ((event: { results: ArrayLike<{ isFinal: boolean; 0?: { transcript: string }; orbitStart?: number; orbitEnd?: number }> }) => void) | null
}

/** Whether this is the desktop app with a recognizer for huddle notes. */
export function desktopHuddleSpeech(): boolean {
  const Speech = speechRecognition() as (ReturnType<typeof speechRecognition> & { orbitHuddle?: boolean }) | null
  return inDesktopApp && Speech?.orbitHuddle === true
}

const iso = (ms: number) => new Date(ms).toISOString()

/**
 * Runs the app's recognizer until stopped (again after an end it did not ask for) and sends each part's text. The
 * returned stop lets the last part come.
 */
export function startDesktopTranscription(send: (segments: HuddleNotesSegmentInput[]) => Promise<void>, dropped: () => void): () => void {
  const Speech = speechRecognition()
  if (!Speech) return () => {}
  const queue = new PieceQueue<HuddleNotesSegmentInput[]>(
    async (piece): Promise<SendOutcome> => {
      try {
        await send(piece.audio)
        return 'sent'
      } catch (error) {
        return error instanceof ApiProblem ? outcomeOf(error.status) : 'retry'
      }
    },
    undefined,
    dropped,
  )
  let stopped = false
  let recognition: HuddleRecognition | null = null
  let restart: ReturnType<typeof setTimeout> | undefined
  const start = () => {
    const current = new Speech() as HuddleRecognition
    recognition = current
    let seen = 0
    current.lang = navigator.language
    current.continuous = true
    current.interimResults = false
    current.onresult = (event) => {
      for (let i = seen; i < event.results.length; i++) {
        const result = event.results[i]
        const text = result[0]?.transcript.trim()
        if (!result.isFinal || !text) continue
        const endedAt = result.orbitEnd ?? Date.now()
        const startedAt = Math.min(result.orbitStart ?? endedAt - 5000, endedAt)
        queue.push({ audio: [{ text: text.slice(0, 4000), started_at: iso(startedAt), ended_at: iso(endedAt) }], type: 'text', startedAt, endedAt })
      }
      seen = event.results.length
    }
    current.onerror = () => {}
    current.onend = () => {
      if (!stopped && recognition === current) restart = setTimeout(start, 1000)
    }
    current.start()
  }
  start()
  return () => {
    stopped = true
    clearTimeout(restart)
    recognition?.stop()
  }
}
