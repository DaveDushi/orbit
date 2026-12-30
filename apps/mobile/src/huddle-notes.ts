/**
 * Huddle notes on the iPhone (`.ai/huddle-notes.md`): while the person includes their voice, their microphone is
 * recorded in pieces of 10–20 s with expo-audio (M4A), next to the call, and each piece with speech goes to the
 * server, which transcribes it and keeps only the text; the file is deleted after. Off by default ("Include my
 * voice"): a second recorder next to WebRTC is not tested on a device yet, and the call must not suffer from it.
 */
import { outcomeOf, PieceQueue, pieceShouldEnd, SpeechMeter, type Piece } from '@orbit/api/huddleNotes'
import type { ActiveCall } from '@orbit/api/huddleStore'
import { requireOptionalNativeModule } from 'expo'
import type { AudioRecorder } from 'expo-audio'
import { File } from 'expo-file-system'
import { useEffect, useSyncExternalStore } from 'react'
import { Platform } from 'react-native'

import { onAccountChange } from './data/account-reset'
import { markNotesPresent, sendNotesAudio } from './data/huddles'
import type { OrbitClient } from './data/orbit'
import { levelOfDecibels } from './data/voice-note'
import { expoAudio } from './hooks/voice-note'

let included = false
let gaps = 0
const listeners = new Set<() => void>()
const notify = () => {
  for (const listener of listeners) listener()
}

export function setVoiceIncluded(value: boolean) {
  included = value
  notify()
}

let snapshot = { included, gaps }
export function useNotesLocal(): { included: boolean; gaps: number } {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    () => {
      if (snapshot.included !== included || snapshot.gaps !== gaps) snapshot = { included, gaps }
      return snapshot
    },
  )
}

onAccountChange(() => {
  included = false
  gaps = 0
  notify()
})

/** expo-audio's native recorder class (the package exports only a hook for it); null in a build without it. */
const native = Platform.OS === 'web' ? null : requireOptionalNativeModule<{ AudioRecorder: new (options: object) => AudioRecorder }>('ExpoAudio')

/** Whether this build can record pieces (expo-audio's native code). */
export const notesRecorderAvailable = () => expoAudio !== null && native !== null

const STEP_MS = 200
const TYPE = 'audio/mp4'

/** Records pieces until stopped and gives each one with speech to the queue. */
function startPhoneRecorder(send: (piece: Piece<string>) => Promise<number>, dropped: () => void): () => void {
  const audio = expoAudio
  if (!audio || !native) return () => {}
  const queue = new PieceQueue<string>(
    async (piece) => {
      const file = new File(piece.audio)
      try {
        return outcomeOf(await send(piece))
      } finally {
        if (file.exists) file.delete()
      }
    },
    undefined,
    (piece) => {
      const file = new File(piece.audio)
      if (file.exists) file.delete()
      dropped()
    },
  )
  let stopped = false
  let timer: ReturnType<typeof setInterval> | undefined
  const meter = new SpeechMeter()
  const options = {
    extension: '.m4a',
    sampleRate: 16_000,
    numberOfChannels: 1,
    bitRate: 32_000,
    isMeteringEnabled: true,
    outputFormat: audio.IOSOutputFormat.MPEG4AAC,
    audioQuality: audio.AudioQuality.MEDIUM,
  }
  const piece = async () => {
    if (stopped) return
    const recorder = new native.AudioRecorder(options)
    await recorder.prepareToRecordAsync()
    if (stopped) {
      recorder.release()
      return
    }
    recorder.record()
    const startedAt = Date.now()
    meter.reset()
    let ending = false
    const end = async () => {
      if (ending) return
      ending = true
      clearInterval(timer)
      const keep = meter.spoke
      const endedAt = Date.now()
      await recorder.stop().catch(() => {})
      const uri = recorder.uri
      recorder.release()
      if (uri && keep) queue.push({ audio: uri, type: TYPE, startedAt, endedAt })
      else if (uri) new File(uri).delete()
      void piece()
    }
    timer = setInterval(() => {
      if (stopped) return void end()
      meter.add(levelOfDecibels(recorder.getStatus().metering), STEP_MS)
      if (pieceShouldEnd(Date.now() - startedAt, meter.quietMs)) void end()
    }, STEP_MS)
  }
  void piece().catch(() => dropped())
  return () => {
    stopped = true
  }
}

/** Reads a piece's file and sends it. */
async function readAndSend(client: OrbitClient, workspaceId: string, huddleId: string, participantId: string, piece: Piece<string>): Promise<number> {
  const bytes = await new File(piece.audio).bytes()
  return sendNotesAudio(client, workspaceId, huddleId, participantId, { audio: bytes, type: piece.type, startedAt: piece.startedAt, endedAt: piece.endedAt })
}

/** The person's part of the huddle's notes while they are on: only with "Include my voice", not muted, connected. */
export function useNotesTranscription(client: OrbitClient, active: ActiveCall | null) {
  const local = useNotesLocal()
  const workspaceId = active?.workspaceId
  const huddleId = active?.state.huddle?.id
  const notesId = active?.state.huddle?.notes?.id
  const participantId = active?.state.participantId
  // While the agent listens, its live transcript has the person's words (`.ai/huddle-voice.md`): no pieces from here.
  const listening = active?.state.huddle?.voice?.state === 'on'
  const running = Boolean(active && notesId && participantId && active.state.status === 'connected' && !active.state.muted && local.included && !listening && notesRecorderAvailable())

  useEffect(() => {
    if (!workspaceId || !huddleId || !participantId || !notesId) return
    void markNotesPresent(client, workspaceId, huddleId, participantId).catch(() => {})
  }, [client, workspaceId, huddleId, participantId, notesId])

  useEffect(() => {
    if (!running || !workspaceId || !huddleId || !participantId) return
    return startPhoneRecorder(
      (piece) => readAndSend(client, workspaceId, huddleId, participantId, piece),
      () => {
        gaps++
        notify()
      },
    )
  }, [running, client, workspaceId, huddleId, participantId, notesId])
}
