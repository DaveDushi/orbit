import { useEffect, useSyncExternalStore } from 'react'
import type { HuddleNotes } from '@orbit/api/generated/types.gen'
import { outcomeOf, PieceQueue, pieceShouldEnd, SpeechMeter, type Piece } from '@orbit/api/huddleNotes'
import { addHuddleNotesSegments, sendHuddleNotesAudio } from './api'
import type { ActiveCall } from './call'
import { desktopHuddleSpeech, startDesktopTranscription } from './notesDesktop'

/**
 * Huddle notes on this browser (`.ai/huddle-notes.md`): the person's own microphone is recorded in pieces of 10–20 s
 * (MediaRecorder), cut in a pause, and each piece with speech goes to the server, which transcribes it and keeps only
 * the text. The Windows desktop app transcribes on the computer instead (`notesDesktop.ts`).
 */

/** The person paused their own transcription (this tab). */
let paused = false
/** The person saw the text about notes (this browser). */
const CONSENT_KEY = 'orbit:huddle-notes:consent'
let consented = readConsent()
/** Pieces that never reached the server in this huddle (a gap in the transcript). */
let gaps = 0
const listeners = new Set<() => void>()
const notify = () => {
  for (const listener of listeners) listener()
}

function readConsent(): boolean {
  try {
    return localStorage.getItem(CONSENT_KEY) === '1'
  } catch {
    return false
  }
}

export function setNotesPaused(value: boolean) {
  paused = value
  notify()
}

export function acceptNotes() {
  consented = true
  try {
    localStorage.setItem(CONSENT_KEY, '1')
  } catch {
    // private mode: asked again next time
  }
  notify()
}

export interface NotesLocal {
  paused: boolean
  consented: boolean
  gaps: number
}

let snapshot: NotesLocal = { paused, consented, gaps }

export function useNotesLocal(): NotesLocal {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    () => {
      if (snapshot.paused !== paused || snapshot.consented !== consented || snapshot.gaps !== gaps) snapshot = { paused, consented, gaps }
      return snapshot
    },
  )
}

const RECORDER_TYPES = ['audio/webm;codecs=opus', 'audio/ogg;codecs=opus', 'audio/mp4']

/** The recorder's type on this browser; `null` where nothing records audio. */
export function recorderType(): string | null {
  if (typeof MediaRecorder !== 'function') return null
  return RECORDER_TYPES.find((type) => MediaRecorder.isTypeSupported(type)) ?? null
}

const STEP_MS = 100

/**
 * Records `track` in pieces and gives each piece with speech to `send` (in order, one at a time, again when the
 * server is busy). The returned stop ends the piece that runs (it is sent when it had speech).
 */
export function startNotesRecorder(track: MediaStreamTrack, send: (piece: Piece<Blob>) => Promise<number>, dropped: () => void): () => void {
  const type = recorderType()
  if (!type || typeof AudioContext !== 'function') return () => {}
  // a clone of its own: stopping it does not stop the call's microphone
  const own = track.clone()
  const stream = new MediaStream([own])
  const context = new AudioContext()
  void context.resume().catch(() => {})
  const analyser = context.createAnalyser()
  analyser.fftSize = 1024
  context.createMediaStreamSource(stream).connect(analyser)
  const samples = new Float32Array(analyser.fftSize)
  const queue = new PieceQueue<Blob>(async (piece) => outcomeOf(await send(piece)), undefined, dropped)
  const meter = new SpeechMeter()
  let recorder: MediaRecorder | null = null
  let startedAt = 0
  let lastStep = 0
  let stopped = false

  const begin = () => {
    const current = new MediaRecorder(stream, { mimeType: type, audioBitsPerSecond: 32_000 })
    const chunks: Blob[] = []
    current.ondataavailable = (event) => {
      if (event.data.size > 0) chunks.push(event.data)
    }
    recorder = current
    startedAt = Date.now()
    meter.reset()
    current.start()
    return chunks
  }
  let chunks = begin()

  const end = () => {
    const current = recorder
    if (!current || current.state === 'inactive') return
    const keep = meter.spoke
    const piece = { startedAt, endedAt: Date.now() }
    const own = chunks
    current.onstop = () => {
      if (keep && own.length > 0) queue.push({ audio: new Blob(own, { type }), type, ...piece })
    }
    current.stop()
    if (!stopped) chunks = begin()
  }

  const timer = setInterval(() => {
    const now = Date.now()
    const step = lastStep ? Math.min(now - lastStep, 1000) : STEP_MS
    lastStep = now
    analyser.getFloatTimeDomainData(samples)
    let peak = 0
    for (const sample of samples) peak = Math.max(peak, Math.abs(sample))
    meter.add(peak, step)
    if (pieceShouldEnd(now - startedAt, meter.quietMs)) end()
  }, STEP_MS)

  return () => {
    if (stopped) return
    stopped = true
    clearInterval(timer)
    end()
    // the recorder's last data comes after stop: the clone ends a moment later
    setTimeout(() => {
      own.stop()
      void context.close().catch(() => {})
    }, 500)
  }
}

/**
 * Takes this person's part of the notes while they are on in the call's huddle: not while muted, paused, or before the
 * call is connected. Marks the person as present once per notes.
 */
export function useNotesTranscription(active: ActiveCall | null) {
  const local = useNotesLocal()
  const workspaceId = active?.workspaceId
  const huddleId = active?.state.huddle?.id
  const notesId = active?.state.huddle?.notes?.id
  const participantId = active?.state.participantId
  const call = active?.call
  // While the agent listens, its live transcript has the person's words (`.ai/huddle-voice.md`): no pieces from here.
  const listening = active?.state.huddle?.voice?.state === 'on'
  const running = Boolean(active && notesId && participantId && active.state.status === 'connected' && !active.state.muted && !local.paused && !listening)

  useEffect(() => {
    if (!workspaceId || !huddleId || !participantId || !notesId) return
    void addHuddleNotesSegments(workspaceId, huddleId, participantId, []).catch(() => {})
  }, [workspaceId, huddleId, participantId, notesId])

  useEffect(() => {
    gaps = 0
    notify()
  }, [notesId])

  useEffect(() => {
    if (!running || !workspaceId || !huddleId || !participantId || !call) return
    const dropped = () => {
      gaps++
      notify()
    }
    if (desktopHuddleSpeech()) return startDesktopTranscription((segments) => addHuddleNotesSegments(workspaceId, huddleId, participantId, segments), dropped)
    const track = call.microphone()
    if (!track) return
    return startNotesRecorder(track, (piece) => sendHuddleNotesAudio(workspaceId, huddleId, participantId, piece), dropped)
  }, [running, workspaceId, huddleId, participantId, notesId, call])
}

/** The page of huddle notes: their transcript. */
export const huddleNotesPath = (notesId: string) => `/chat/huddle-notes/${notesId}`

/** Minutes between the start and the end of the notes. */
export function notesMinutes(notes: Pick<HuddleNotes, 'started_at' | 'ended_at'>): number | null {
  return notes.ended_at ? Math.max(1, Math.round((Date.parse(notes.ended_at) - Date.parse(notes.started_at)) / 60_000)) : null
}
