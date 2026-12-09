import { useEffect, useMemo, useState, useSyncExternalStore } from 'react'
import { RecordAudio, Refresh, Send2, Trash } from 'reicon-react'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { Tip } from '@/components/common/Tip'
import { VOICE_MAX_MS, fitLevels, formatVoiceDuration } from '../../lib/voiceNote'
import { VoicePlayer, WaveformBars } from '../messages/VoiceNotePlayer'
import type { VoiceRecorder } from './useVoiceRecorder'

/** The button that starts a voice note; it shows while the composer is empty. */
export function VoiceNoteButton({ onStart, disabled = false }: { onStart: () => void; disabled?: boolean }) {
  return (
    <Tip label="Record a voice note">
      <Button type="button" variant="ghost" size="icon" aria-label="Record a voice note" disabled={disabled} onClick={onStart}>
        <RecordAudio className="size-5" />
      </Button>
    </Tip>
  )
}

/** The time since the recording started, and the limit. */
function Elapsed({ since }: { since: number }) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 200)
    return () => clearInterval(timer)
  }, [])
  return (
    <span className="shrink-0 text-xs tabular-nums">
      <span className="font-medium text-foreground">{formatVoiceDuration(now - since, false)}</span>
      <span className="text-muted-foreground"> / {formatVoiceDuration(VOICE_MAX_MS)}</span>
    </span>
  )
}

/** The live waveform: the last levels, newest on the right, redrawn with the level meter. */
function LiveWaveform({ recorder }: { recorder: VoiceRecorder }) {
  const level = useSyncExternalStore(recorder.level.subscribe, recorder.level.get)
  const levels = recorder.levels()
  const bars = useMemo(() => {
    const last = levels.slice(-48).map((value) => Math.min(1, value * 4))
    return [...Array<number>(Math.max(0, 48 - last.length)).fill(0), ...fitLevels(last, last.length)]
    // the level changes ten times a second; the levels array grows with it
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [level, levels.length])
  return <WaveformBars bars={bars} className="[&>span]:bg-destructive/70" />
}

/**
 * The composer while a voice note is recorded or checked, in place of the text field: while recording a red dot, the
 * time, the live waveform, Cancel and Stop; then the player, Delete, Record again and Send. Esc cancels.
 */
export function VoiceNoteBar({ recorder, onSend }: { recorder: VoiceRecorder; onSend: () => void }) {
  const { state } = recorder
  const preview = state.phase === 'preview' || state.phase === 'sending' ? state.recording : null
  const url = useMemo(() => (preview ? URL.createObjectURL(preview.blob) : null), [preview])
  useEffect(() => () => {
    if (url) URL.revokeObjectURL(url)
  }, [url])

  return (
    <div
      data-slot="voice-note-bar"
      data-phase={state.phase}
      className="flex min-h-12 items-center gap-2 p-1.5"
      onKeyDown={(event) => {
        if (event.key !== 'Escape' || state.phase === 'sending' || state.phase === 'preview') return
        event.stopPropagation()
        recorder.cancel()
      }}
    >
      <Tip label={preview ? 'Delete voice note' : 'Cancel'}>
        <Button type="button" variant="ghost" size="icon" aria-label={preview ? 'Delete voice note' : 'Cancel recording'} disabled={state.phase === 'sending'} onClick={recorder.cancel}>
          <Trash className="size-5" />
        </Button>
      </Tip>
      {state.phase === 'starting' ? (
        <span role="status" className="flex-1 text-sm text-muted-foreground">
          Waiting for the microphone…
        </span>
      ) : state.phase === 'recording' || state.phase === 'stopping' ? (
        <>
          <span role="status" className="flex shrink-0 items-center gap-1.5">
            <span aria-hidden className="size-2.5 rounded-full bg-destructive motion-safe:animate-pulse" />
            <span className="sr-only">Recording</span>
          </span>
          <Elapsed since={state.startedAt} />
          <LiveWaveform recorder={recorder} />
          <Tip label="Stop recording">
            <Button
              type="button"
              size="icon"
              className="shrink-0 rounded-full bg-destructive text-white hover:bg-destructive/90 dark:hover:bg-destructive/90"
              aria-label="Stop recording"
              autoFocus
              disabled={state.phase === 'stopping'}
              onClick={recorder.stop}
            >
              <span aria-hidden className="size-3 rounded-[3px] bg-current" />
            </Button>
          </Tip>
        </>
      ) : preview && url ? (
        <>
          <div className="min-w-0 flex-1">
            <VoicePlayer src={url} durationMs={preview.durationMs} waveform={preview.waveform} label="recording" />
          </div>
          <Tip label="Record again">
            <Button type="button" variant="ghost" size="icon" aria-label="Record again" disabled={state.phase === 'sending'} onClick={recorder.start}>
              <Refresh className="size-5" />
            </Button>
          </Tip>
          <Tip label="Send voice note">
            <Button type="button" size="icon" aria-label="Send voice note" disabled={state.phase === 'sending'} onClick={onSend}>
              {state.phase === 'sending' ? <Spinner className="size-4" /> : <Send2 className="size-5" />}
            </Button>
          </Tip>
        </>
      ) : null}
    </div>
  )
}
