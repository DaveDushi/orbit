import { useMemo, useState } from 'react'
import { Platform, Pressable, View } from 'react-native'

import type { ChatFileRecord } from '../../data/chat-api'
import { formatVoiceDuration, playableOnPhone, waveformBars, VOICE_MAX_MS } from '../../data/voice-note'
import { useServerImage } from '../../hooks/chat'
import { expoAudio, playbackMode, type VoiceNoteRecorder } from '../../hooks/voice-note'
import { useTheme } from '../../theme'
import { Icon, IconButton, Spinner, Text } from '../../ui'

const BARS = 32
const SPEEDS = [1, 1.5, 2] as const

type Source = { uri: string; headers?: Record<string, string> }

/** The bars of a waveform; the played part in the accent colour. */
function Bars({ bars, progress, color }: { bars: readonly number[]; progress: number; color?: string }) {
  const { colors } = useTheme()
  return (
    <View className="h-7 flex-1 flex-row items-center gap-[2px]">
      {bars.map((bar, index) => (
        <View
          key={index}
          className="flex-1 rounded-full"
          style={{ height: `${Math.max(12, Math.round(bar * 100))}%`, backgroundColor: color ?? ((index + 0.5) / bars.length <= progress ? colors.primary : colors.mutedForeground), opacity: color || (index + 0.5) / bars.length <= progress ? 1 : 0.35 }}
        />
      ))}
    </View>
  )
}

/**
 * A voice note's player: play/pause, the waveform (tap to seek), the time and the speed (1×, 1.5×, 2×). The length
 * comes from the note; the source carries the bearer token.
 */
function VoicePlayer({ source, durationMs, waveform, label }: { source: Source; durationMs: number; waveform: readonly number[]; label: string }) {
  const audio = expoAudio!
  const player = audio.useAudioPlayer(source, { updateInterval: 200 })
  const status = audio.useAudioPlayerStatus(player)
  const [speed, setSpeed] = useState<(typeof SPEEDS)[number]>(1)
  const [width, setWidth] = useState(1)
  const total = Math.max(durationMs, 1)
  const position = status.currentTime * 1000
  const progress = Math.min(1, position / total)
  const bars = useMemo(() => waveformBars(waveform, BARS), [waveform])

  const toggle = async () => {
    if (status.playing) return player.pause()
    await playbackMode()
    if (status.didJustFinish || position >= total - 100) await player.seekTo(0)
    player.setPlaybackRate(speed)
    player.play()
  }

  return (
    <View className="flex-row items-center gap-2">
      <IconButton icon={status.playing ? 'pause' : 'play'} label={status.playing ? `Pause ${label}` : `Play ${label}`} size={36} iconSize={18} variant="primary" onPress={() => void toggle()} />
      <Pressable
        accessibilityRole="adjustable"
        accessibilityLabel={`Position in the ${label}`}
        accessibilityValue={{ text: `${formatVoiceDuration(position, false)} of ${formatVoiceDuration(total)}` }}
        accessibilityActions={[{ name: 'increment' }, { name: 'decrement' }]}
        onAccessibilityAction={(event) => void player.seekTo(Math.max(0, (position + (event.nativeEvent.actionName === 'increment' ? 5000 : -5000)) / 1000))}
        onLayout={(event) => setWidth(Math.max(1, event.nativeEvent.layout.width))}
        onPress={(event) => void player.seekTo(Math.max(0, Math.min(1, event.nativeEvent.locationX / width)) * (total / 1000))}
        className="flex-1"
      >
        <Bars bars={bars} progress={progress} />
      </Pressable>
      <Text className="text-[12px] text-muted-foreground" style={{ fontVariant: ['tabular-nums'] }}>
        {status.playing || position > 0 ? formatVoiceDuration(position, false) : formatVoiceDuration(total)}
      </Text>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`Playback speed ${speed}×`}
        hitSlop={6}
        onPress={() => {
          const next = SPEEDS[(SPEEDS.indexOf(speed) + 1) % SPEEDS.length]!
          setSpeed(next)
          player.setPlaybackRate(next)
        }}
        className="h-6 w-10 items-center justify-center rounded-md active:bg-muted"
      >
        <Text className="font-noto-medium text-[12px]">{speed}×</Text>
      </Pressable>
    </View>
  )
}

/** A voice note in a message: the player and the transcript under it (collapsed). Without expo-audio: null. */
export function VoiceNoteCard({ file }: { file: ChatFileRecord }) {
  const image = useServerImage()
  const [open, setOpen] = useState(false)
  const voice = file.voice
  const source = useMemo(() => (voice ? image(voice.play_url) : null), [voice?.play_url])
  if (!voice || !expoAudio || !source) return null
  if (file.deleted) return <Text className="text-muted-foreground italic">Voice note was deleted</Text>
  // a browser's WebM or Ogg recording plays here once the server's M4A copy is ready
  const playable = Platform.OS === 'web' || playableOnPhone(voice.play_mime)
  const transcript = voice.transcript_status === 'ready' && voice.transcript ? voice.transcript : null
  return (
    <View className="max-w-105 gap-1 rounded-lg border border-border bg-muted/30 px-2 py-1.5">
      {playable ? (
        <VoicePlayer key={source.uri} source={source} durationMs={voice.duration_ms} waveform={voice.waveform} label="voice note" />
      ) : (
        <View className="h-9 flex-row items-center gap-2 px-1">
          <Spinner />
          <Text className="text-[13px] text-muted-foreground">Preparing the voice note ({formatVoiceDuration(voice.duration_ms)})…</Text>
        </View>
      )}
      {transcript ? (
        <View className="px-1">
          <Pressable accessibilityRole="button" accessibilityState={{ expanded: open }} hitSlop={6} onPress={() => setOpen(!open)}>
            <Text className="text-[12px] text-muted-foreground underline">{open ? 'Hide transcript' : 'Show transcript'}</Text>
          </Pressable>
          {open ? <Text selectable className="pt-1 pb-1 text-[14px]">{transcript}</Text> : null}
        </View>
      ) : voice.transcript_status === 'pending' ? (
        <Text className="px-1 text-[12px] text-muted-foreground">Transcribing…</Text>
      ) : voice.transcript_status === 'ready' ? (
        <Text className="px-1 text-[12px] text-muted-foreground">No words in this voice note</Text>
      ) : null}
    </View>
  )
}

/** The button that starts a voice note; it shows while the composer is empty. */
export function VoiceNoteButton({ onPress }: { onPress: () => void }) {
  if (!expoAudio) return null
  return <IconButton icon="recordAudio" label="Record a voice note" size={32} iconSize={20} onPress={onPress} />
}

/**
 * The composer while a voice note is recorded or checked, in place of the field and its buttons: while recording a
 * red dot, the time, the live waveform, Cancel and Stop; then the player, Delete, Record again and Send.
 */
export function VoiceNoteBar({ recorder, onSend }: { recorder: VoiceNoteRecorder; onSend: () => void }) {
  const { colors } = useTheme()
  const { state } = recorder
  const preview = state.phase === 'preview' || state.phase === 'sending' ? state.recording : null
  const live = recorder.levels.slice(-BARS)
  const liveBars = [...Array<number>(Math.max(0, BARS - live.length)).fill(0), ...live]
  return (
    <View className="min-h-12 flex-row items-center gap-1.5 p-1.5">
      <IconButton icon="trash" label={preview ? 'Delete voice note' : 'Cancel recording'} size={32} iconSize={20} disabled={state.phase === 'sending'} onPress={recorder.cancel} />
      {state.phase === 'starting' ? (
        <Text className="flex-1 text-[14px] text-muted-foreground">Waiting for the microphone…</Text>
      ) : state.phase === 'recording' || state.phase === 'stopping' ? (
        <>
          <View accessibilityLabel="Recording" className="size-2.5 rounded-full bg-destructive" />
          <Text className="text-[12px]" style={{ fontVariant: ['tabular-nums'] }}>
            <Text className="font-noto-medium text-[12px]">{formatVoiceDuration(recorder.durationMs, false)}</Text>
            <Text className="text-[12px] text-muted-foreground"> / {formatVoiceDuration(VOICE_MAX_MS)}</Text>
          </Text>
          <Bars bars={liveBars} progress={0} color={colors.destructive} />
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Stop recording"
            disabled={state.phase === 'stopping'}
            onPress={recorder.stop}
            className="size-9 items-center justify-center rounded-full bg-destructive"
          >
            <View className="size-3 rounded-[3px] bg-white" />
          </Pressable>
        </>
      ) : preview ? (
        <>
          <View className="flex-1">
            <VoicePlayer key={preview.uri} source={{ uri: preview.uri }} durationMs={preview.durationMs} waveform={preview.waveform} label="recording" />
          </View>
          <IconButton icon="refresh" label="Record again" size={32} iconSize={20} disabled={state.phase === 'sending'} onPress={recorder.start} />
          {state.phase === 'sending' ? (
            <View className="size-8 items-center justify-center">
              <Spinner />
            </View>
          ) : (
            <Pressable accessibilityRole="button" accessibilityLabel="Send voice note" hitSlop={4} onPress={onSend} className="size-8 items-center justify-center rounded-lg active:bg-muted">
              <Icon name="send" size={20} color={colors.foreground} />
            </Pressable>
          )}
        </>
      ) : null}
    </View>
  )
}
