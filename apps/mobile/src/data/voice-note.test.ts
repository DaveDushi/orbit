import { describe, expect, test } from 'bun:test'

import {
  encodeWaveform,
  fitLevels,
  formatVoiceDuration,
  idleRecorder,
  levelOfDecibels,
  playableOnPhone,
  recorderReducer,
  voiceNoticeLine,
  waveformBars,
  waveformOf,
  type RecorderEvent,
  type RecorderState,
  type Recording,
} from './voice-note'

const recording = (durationMs: number): Recording => ({ uri: 'file:///note.m4a', durationMs, waveform: [0, 255] })
const run = (events: RecorderEvent[], from: RecorderState = idleRecorder) => events.reduce(recorderReducer, from)

describe('the recorder', () => {
  test('goes from start to preview to sent, and back to the preview when the upload fails', () => {
    const preview = run([{ type: 'start' }, { type: 'started', at: 1 }, { type: 'stop' }, { type: 'recorded', recording: recording(3000) }])
    expect(preview).toEqual({ phase: 'preview', recording: recording(3000) })
    const sending = recorderReducer(preview, { type: 'send' })
    expect(recorderReducer(sending, { type: 'sendFailed' })).toEqual(preview)
    expect(recorderReducer(sending, { type: 'sent' })).toEqual(idleRecorder)
    expect(recorderReducer(sending, { type: 'cancel' })).toBe(sending)
  })

  test('drops a slip, says why it stopped, and ignores late events', () => {
    expect(run([{ type: 'start' }, { type: 'started', at: 1 }, { type: 'recorded', recording: recording(200) }])).toEqual({ phase: 'idle', tooShort: true })
    expect(run([{ type: 'start' }, { type: 'failed', error: 'denied' }])).toEqual({ phase: 'idle', error: 'denied' })
    expect(run([{ type: 'recorded', recording: recording(3000) }])).toEqual(idleRecorder)
    expect(run([{ type: 'start' }, { type: 'cancel' }, { type: 'started', at: 5 }])).toEqual(idleRecorder)
  })
})

describe('the waveform and the length', () => {
  test('maps iOS metering to levels', () => {
    expect(levelOfDecibels(-160)).toBe(0)
    expect(levelOfDecibels(-30)).toBe(0.5)
    expect(levelOfDecibels(0)).toBe(1)
    expect(levelOfDecibels(undefined)).toBe(0)
  })

  test('scales, fits and encodes as the web does', () => {
    expect(fitLevels([0.1, 0.9, 0.2, 0.3, 0.5, 0.4], 3)).toEqual([0.9, 0.3, 0.5])
    expect(waveformOf([0.1, 0.05])).toEqual([255, 128])
    expect(waveformOf(Array.from({ length: 500 }, (_, i) => i / 500))).toHaveLength(64)
    expect(waveformBars([0, 255, 51], 3)).toEqual([0, 1, 0.2])
    expect(encodeWaveform([0, 127, 128])).toBe('AH-A')
    expect(encodeWaveform([255, 255])).toBe('__8')
    expect(encodeWaveform([255])).toBe('_w')
    expect(encodeWaveform(Array(100).fill(1))).toHaveLength(86)
  })

  test('shows m:ss, and a notice line with the transcript start', () => {
    expect(formatVoiceDuration(42_400)).toBe('0:42')
    expect(formatVoiceDuration(59_999, false)).toBe('0:59')
    expect(voiceNoticeLine({ duration_ms: 42_400, transcript: null })).toBe('🎤 Voice note (0:42)')
    expect(voiceNoticeLine({ duration_ms: 1000, transcript: ' Ship  it\n now ' })).toBe('🎤 Voice note (0:01): Ship it now')
  })

  test('plays AAC now and waits for the copy of a browser recording', () => {
    expect(playableOnPhone('audio/mp4')).toBe(true)
    expect(playableOnPhone('audio/webm')).toBe(false)
    expect(playableOnPhone('audio/ogg')).toBe(false)
  })
})
