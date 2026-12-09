import { useEffect, useReducer, useRef, useState } from 'react'
import {
  VOICE_MAX_MS,
  idleRecorder,
  pickRecorderType,
  recordedDuration,
  recorderReducer,
  voiceErrorOf,
  waveformOf,
  type RecorderState,
} from '../../lib/voiceNote'
import { levelStore, type LevelStore } from './useVoiceInput'

/** The level is measured this often (ms): the meter and the waveform. */
const LEVEL_EVERY = 50

interface Session {
  stream: MediaStream
  recorder: MediaRecorder
  context: AudioContext | null
  timer: ReturnType<typeof setInterval> | null
  startedAt: number
  stoppedAt: number
  levels: number[]
  cancelled: boolean
}

export interface VoiceRecorder {
  state: RecorderState
  /** The microphone's level while it records, 0 to 1. */
  level: LevelStore
  /** The levels measured so far (the live waveform), 0 to 1. */
  levels: () => number[]
  start: () => void
  stop: () => void
  /** Cancel (while recording) and Delete (in the preview). */
  cancel: () => void
  dispatch: (event: Parameters<typeof recorderReducer>[1]) => void
}

/**
 * A voice note recorder: MediaRecorder on the microphone, in the best type the browser records (AAC in MP4, else Opus),
 * with the level measured on the side for the meter and the waveform. Stops by itself at 5 minutes. Leaving the
 * composer cancels it and frees the microphone.
 */
export function useVoiceRecorder(): VoiceRecorder {
  const [state, dispatch] = useReducer(recorderReducer, idleRecorder)
  const [level] = useState(levelStore)
  const session = useRef<Session | null>(null)
  // A start that is still waiting for the microphone when the person cancels.
  const pending = useRef(0)

  function release(current: Session) {
    if (current.timer) clearInterval(current.timer)
    current.timer = null
    for (const track of current.stream.getTracks()) track.stop()
    void current.context?.close().catch(() => {})
    current.context = null
    level.set(-1)
  }

  async function start() {
    if (session.current) return
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
      dispatch({ type: 'failed', error: 'unsupported' })
      return
    }
    dispatch({ type: 'start' })
    const attempt = ++pending.current
    let stream: MediaStream
    try {
      stream = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } })
    } catch (error) {
      if (attempt === pending.current) dispatch({ type: 'failed', error: voiceErrorOf(error) })
      return
    }
    if (attempt !== pending.current) {
      for (const track of stream.getTracks()) track.stop()
      return
    }
    const type = pickRecorderType((candidate) => MediaRecorder.isTypeSupported(candidate))
    let recorder: MediaRecorder
    try {
      recorder = new MediaRecorder(stream, { ...(type ? { mimeType: type } : {}), audioBitsPerSecond: 64_000 })
    } catch (error) {
      for (const track of stream.getTracks()) track.stop()
      dispatch({ type: 'failed', error: voiceErrorOf(error) })
      return
    }
    const current: Session = { stream, recorder, context: null, timer: null, startedAt: Date.now(), stoppedAt: 0, levels: [], cancelled: false }
    session.current = current
    const chunks: Blob[] = []
    recorder.ondataavailable = (event) => {
      if (event.data.size > 0) chunks.push(event.data)
    }
    recorder.onstop = () => {
      release(current)
      if (session.current === current) session.current = null
      if (current.cancelled) return
      const blobType = recorder.mimeType || type || chunks[0]?.type || 'audio/webm'
      dispatch({
        type: 'recorded',
        recording: {
          blob: new Blob(chunks, { type: blobType }),
          type: blobType,
          durationMs: recordedDuration(current.startedAt, current.stoppedAt || Date.now()),
          waveform: waveformOf(current.levels),
        },
      })
    }
    recorder.onerror = () => {
      current.cancelled = true
      release(current)
      if (session.current === current) session.current = null
      dispatch({ type: 'failed', error: 'failed' })
    }
    // The level on the side: an analyser on the same stream. Without Web Audio the note still records.
    try {
      const context = new AudioContext()
      const analyser = context.createAnalyser()
      analyser.fftSize = 1024
      context.createMediaStreamSource(stream).connect(analyser)
      current.context = context
      const samples = new Float32Array(analyser.fftSize)
      current.timer = setInterval(() => {
        analyser.getFloatTimeDomainData(samples)
        let sum = 0
        for (const sample of samples) sum += sample * sample
        const rms = Math.sqrt(sum / samples.length)
        current.levels.push(rms)
        // Speech is mostly below 0.25 RMS: the meter spreads it over its bars.
        level.set(Math.min(1, rms * 4))
        if (Date.now() - current.startedAt >= VOICE_MAX_MS) stop()
      }, LEVEL_EVERY)
    } catch {
      current.timer = setInterval(() => {
        if (Date.now() - current.startedAt >= VOICE_MAX_MS) stop()
      }, 250)
    }
    recorder.start(1000)
    current.startedAt = Date.now()
    dispatch({ type: 'started', at: current.startedAt })
  }

  function stop() {
    const current = session.current
    if (!current || current.recorder.state === 'inactive') return
    current.stoppedAt = Date.now()
    dispatch({ type: 'stop' })
    current.recorder.stop()
  }

  function cancel() {
    pending.current++
    const current = session.current
    if (current) {
      current.cancelled = true
      session.current = null
      if (current.recorder.state !== 'inactive') current.recorder.stop()
      release(current)
    }
    dispatch({ type: 'cancel' })
  }

  useEffect(
    () => () => {
      pending.current++
      const current = session.current
      if (!current) return
      current.cancelled = true
      if (current.recorder.state !== 'inactive') current.recorder.stop()
      release(current)
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  )

  return { state, level, levels: () => session.current?.levels ?? [], start: () => void start(), stop, cancel, dispatch }
}
