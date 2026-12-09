import { describe, expect, test } from 'bun:test'
import {
  VOICE_MAX_MS,
  encodeWaveform,
  fitLevels,
  formatVoiceDuration,
  idleRecorder,
  pickRecorderType,
  recordedDuration,
  recorderReducer,
  voiceErrorOf,
  voiceFileName,
  waveformBars,
  waveformOf,
  type RecorderEvent,
  type RecorderState,
  type Recording,
} from './voiceNote'

const recording = (durationMs: number): Recording => ({ blob: new Blob(['x']), type: 'audio/webm', durationMs, waveform: [0, 255] })
const run = (events: RecorderEvent[], from: RecorderState = idleRecorder) => events.reduce(recorderReducer, from)

describe('the recorder', () => {
  test('goes from start to preview to sent', () => {
    const preview = run([{ type: 'start' }, { type: 'started', at: 1000 }, { type: 'stop' }, { type: 'recorded', recording: recording(4200) }])
    expect(preview).toEqual({ phase: 'preview', recording: recording(4200) })
    const sending = recorderReducer(preview, { type: 'send' })
    expect(sending.phase).toBe('sending')
    // A failed upload goes back to the preview with the same recording; a sent one ends.
    expect(recorderReducer(sending, { type: 'sendFailed' })).toEqual(preview)
    expect(recorderReducer(sending, { type: 'sent' })).toEqual(idleRecorder)
  })

  test('cancels from any step but sending, and re-records from the preview', () => {
    for (const state of [run([{ type: 'start' }]), run([{ type: 'start' }, { type: 'started', at: 1 }])]) {
      expect(recorderReducer(state, { type: 'cancel' })).toEqual(idleRecorder)
    }
    const preview = run([{ type: 'start' }, { type: 'started', at: 1 }, { type: 'recorded', recording: recording(2000) }])
    expect(recorderReducer(preview, { type: 'start' })).toEqual({ phase: 'starting' })
    const sending = recorderReducer(preview, { type: 'send' })
    expect(recorderReducer(sending, { type: 'cancel' })).toBe(sending)
  })

  test('drops a slip and says why it stopped', () => {
    expect(run([{ type: 'start' }, { type: 'started', at: 1 }, { type: 'recorded', recording: recording(300) }])).toEqual({ phase: 'idle', tooShort: true })
    expect(run([{ type: 'start' }, { type: 'failed', error: 'denied' }])).toEqual({ phase: 'idle', error: 'denied' })
    // Late events of a finished recorder change nothing.
    expect(run([{ type: 'started', at: 5 }, { type: 'stop' }, { type: 'recorded', recording: recording(2000) }])).toEqual(idleRecorder)
  })

  test('counts at most five minutes', () => {
    expect(recordedDuration(1000, 4500)).toBe(3500)
    expect(recordedDuration(0, VOICE_MAX_MS + 900)).toBe(VOICE_MAX_MS)
    expect(recordedDuration(10, 5)).toBe(0)
  })
})

describe('formats', () => {
  test('picks AAC first, then Opus, else the browser default', () => {
    expect(pickRecorderType((type) => type.startsWith('audio/'))).toBe('audio/mp4;codecs=mp4a.40.2')
    expect(pickRecorderType((type) => type.includes('webm'))).toBe('audio/webm;codecs=opus')
    expect(pickRecorderType((type) => type === 'audio/ogg;codecs=opus')).toBe('audio/ogg;codecs=opus')
    expect(pickRecorderType(() => false)).toBe('')
    expect(pickRecorderType(() => {
      throw new Error('no')
    })).toBe('')
  })

  test('names the file by its type', () => {
    expect(voiceFileName('audio/mp4;codecs=mp4a.40.2')).toBe('Voice note.m4a')
    expect(voiceFileName('audio/ogg; codecs=opus')).toBe('Voice note.ogg')
    expect(voiceFileName('audio/webm;codecs=opus')).toBe('Voice note.webm')
    expect(voiceFileName('')).toBe('Voice note.webm')
  })

  test('shows m:ss', () => {
    expect(formatVoiceDuration(42_400)).toBe('0:42')
    expect(formatVoiceDuration(42_600)).toBe('0:43')
    expect(formatVoiceDuration(42_600, false)).toBe('0:42')
    expect(formatVoiceDuration(300_000)).toBe('5:00')
    expect(formatVoiceDuration(-5)).toBe('0:00')
  })

  test('maps errors by name', () => {
    expect(voiceErrorOf(new DOMException('x', 'NotAllowedError'))).toBe('denied')
    expect(voiceErrorOf(new DOMException('x', 'NotFoundError'))).toBe('no-microphone')
    expect(voiceErrorOf(new DOMException('x', 'NotReadableError'))).toBe('busy')
    expect(voiceErrorOf(new TypeError('x'))).toBe('unsupported')
    expect(voiceErrorOf('what')).toBe('failed')
  })
})

describe('the waveform', () => {
  test('keeps the loudest level of each part', () => {
    expect(fitLevels([0.1, 0.9, 0.2, 0.3, 0.5, 0.4], 3)).toEqual([0.9, 0.3, 0.5])
    // Fewer levels than bars are stretched.
    expect(fitLevels([0.2, 0.8], 4)).toEqual([0.2, 0.2, 0.8, 0.8])
    expect(fitLevels([], 4)).toEqual([])
  })

  test('scales to 0..255 with at most 64 bars, and silence stays flat', () => {
    const levels = Array.from({ length: 640 }, (_, i) => (i % 10) / 20)
    const waveform = waveformOf(levels)
    expect(waveform).toHaveLength(64)
    expect(Math.max(...waveform)).toBe(255)
    expect(waveformOf([0.1, 0.05])).toEqual([255, 128])
    expect(waveformOf([0, 0.001, 0])).toEqual([0, 0, 0])
    expect(waveformOf([])).toEqual([])
  })

  test('draws bars from 0 to 1, flat without levels', () => {
    expect(waveformBars([0, 255, 51], 3)).toEqual([0, 1, 0.2])
    expect(waveformBars([], 2)).toEqual([0, 0])
  })

  test('encodes as unpadded base64url, one byte a level', () => {
    expect(encodeWaveform([0, 127, 128])).toBe('AH-A')
    expect(encodeWaveform([255, 255])).toBe('__8')
    expect(encodeWaveform(Array(100).fill(1))).toHaveLength(86)
    expect(encodeWaveform([300, -4])).toBe('_wA')
  })
})
