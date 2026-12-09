/** Voice notes: recording one in the composer with expo-audio (M4A, AAC, mono), as the web records with MediaRecorder. */
import { requireOptionalNativeModule } from 'expo'
import { useEffect, useReducer, useRef } from 'react'
import { Alert, Linking, Platform } from 'react-native'

import { VOICE_MAX_MS, idleRecorder, levelOfDecibels, recorderReducer, waveformOf, type RecorderEvent, type RecorderState } from '../data/voice-note'

type ExpoAudio = typeof import('expo-audio')

/**
 * The native code ships with the build of 2026-12-11: older builds and Expo Go lack it. There the record button hides
 * and a voice note shows as a file, which opens in the system player.
 */
export const expoAudio: ExpoAudio | null =
  Platform.OS === 'web' || requireOptionalNativeModule('ExpoAudio') ? (require('expo-audio') as ExpoAudio) : null

/** Plays through the speaker also with the ring switch on silent, as a voice message app does. */
export function playbackMode() {
  return expoAudio?.setAudioModeAsync({ playsInSilentMode: true, allowsRecording: false }).catch(() => {})
}

export interface VoiceNoteRecorder {
  state: RecorderState
  /** The level now (0 to 1) and the levels so far, for the live waveform. */
  level: number
  levels: readonly number[]
  durationMs: number
  start: () => void
  stop: () => void
  cancel: () => void
  dispatch: (event: RecorderEvent) => void
}

function explainDenied() {
  const message = 'To record a voice note, allow Orbit to use the microphone in Settings.'
  if (Platform.OS === 'web') return window.alert(`Microphone access is off\n\n${message}`)
  Alert.alert('Microphone access is off', message, [{ text: 'Cancel', style: 'cancel' }, { text: 'Open Settings', onPress: () => void Linking.openSettings() }])
}

function useNativeRecorder(audio: ExpoAudio): VoiceNoteRecorder {
  const [state, dispatch] = useReducer(recorderReducer, idleRecorder)
  const recorder = audio.useAudioRecorder({
    extension: '.m4a',
    sampleRate: 44_100,
    numberOfChannels: 1,
    bitRate: 64_000,
    isMeteringEnabled: true,
    android: { outputFormat: 'mpeg4', audioEncoder: 'aac' },
    ios: { outputFormat: audio.IOSOutputFormat.MPEG4AAC, audioQuality: audio.AudioQuality.HIGH },
    web: { mimeType: 'audio/webm', bitsPerSecond: 64_000 },
  })
  const status = audio.useAudioRecorderState(recorder, 100)
  const levels = useRef<number[]>([])
  const recording = state.phase === 'recording'
  const level = recording ? levelOfDecibels(status.metering) : 0

  const finish = async (keep: boolean) => {
    const durationMs = Math.min(VOICE_MAX_MS, recorder.currentTime * 1000 || status.durationMillis)
    try {
      await recorder.stop()
    } catch {
      // stopped already
    }
    void playbackMode()
    if (!keep) return
    const uri = recorder.uri
    if (!uri) return dispatch({ type: 'failed', error: 'failed' })
    dispatch({ type: 'recorded', recording: { uri, durationMs, waveform: waveformOf(levels.current) } })
  }

  useEffect(() => {
    if (!recording || !status.isRecording) return
    levels.current.push(level)
    if (status.durationMillis >= VOICE_MAX_MS) {
      dispatch({ type: 'stop' })
      void finish(true)
    }
    // one sample for each status update (10 a second)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status.durationMillis])

  const start = async () => {
    dispatch({ type: 'start' })
    try {
      const permission = await audio.requestRecordingPermissionsAsync()
      if (!permission.granted) {
        dispatch({ type: 'failed', error: 'denied' })
        explainDenied()
        return
      }
      await audio.setAudioModeAsync({ allowsRecording: true, playsInSilentMode: true })
      await recorder.prepareToRecordAsync()
      levels.current = []
      recorder.record()
      dispatch({ type: 'started', at: Date.now() })
    } catch {
      dispatch({ type: 'failed', error: 'unavailable' })
    }
  }

  return {
    state,
    level,
    levels: levels.current,
    durationMs: recording ? status.durationMillis : 0,
    start: () => void start(),
    stop: () => {
      if (state.phase !== 'recording') return
      dispatch({ type: 'stop' })
      void finish(true)
    },
    cancel: () => {
      if (state.phase === 'recording' || state.phase === 'stopping') void finish(false)
      dispatch({ type: 'cancel' })
    },
    dispatch,
  }
}

function useNoRecorder(): VoiceNoteRecorder {
  const [state, dispatch] = useReducer(recorderReducer, idleRecorder)
  return { state, level: 0, levels: [], durationMs: 0, start: () => {}, stop: () => {}, cancel: () => {}, dispatch }
}

/** The composer's voice note recorder; without expo-audio it never starts (the button hides). */
export const useVoiceNoteRecorder: () => VoiceNoteRecorder = expoAudio ? () => useNativeRecorder(expoAudio!) : useNoRecorder
