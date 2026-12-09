import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { Pause, Play } from 'reicon-react'
import { Button } from '@/components/ui/button'
import { Tip } from '@/components/common/Tip'
import type { Attachment } from '../../api/types'
import { formatVoiceDuration, waveformBars } from '../../lib/voiceNote'

/** Bars of a player's waveform. */
const BARS = 40
const SPEEDS = [1, 1.5, 2] as const

/** The bars of a waveform: the played part in the accent colour. */
export function WaveformBars({ bars, progress = 0, className = '' }: { bars: readonly number[]; progress?: number; className?: string }) {
  return (
    <span aria-hidden className={`flex h-7 min-w-0 flex-1 items-center gap-[2px] ${className}`}>
      {bars.map((bar, index) => (
        <span
          key={index}
          data-played={(index + 0.5) / bars.length <= progress || undefined}
          className="w-[3px] min-w-[2px] shrink rounded-full bg-muted-foreground/35 data-played:bg-primary"
          style={{ height: `${Math.max(12, Math.round(bar * 100))}%` }}
        />
      ))}
    </span>
  )
}

/**
 * A voice note's player: play/pause, the waveform (click or drag to seek; arrow keys move 5 s), the time, and the
 * speed (1×, 1.5×, 2×). The length comes from the note, since a WebM recording often has none in its header.
 */
export function VoicePlayer({ src, durationMs, waveform, label = 'voice note' }: { src: string; durationMs: number; waveform: readonly number[]; label?: string }) {
  const audio = useRef<HTMLAudioElement>(null)
  const [playing, setPlaying] = useState(false)
  const [position, setPosition] = useState(0)
  const [speed, setSpeed] = useState<(typeof SPEEDS)[number]>(1)
  const [failed, setFailed] = useState(false)
  // The server's copy can arrive while the note plays: it takes over at the next pause, not in the middle.
  const [source, setSource] = useState(src)
  if (source !== src && !playing) {
    setSource(src)
    setFailed(false)
  }
  const total = Math.max(durationMs, 1)
  const progress = Math.min(1, position / total)
  const bars = waveformBars(waveform, BARS)

  useEffect(() => {
    if (audio.current) audio.current.playbackRate = speed
  }, [speed])

  function toggle() {
    const element = audio.current
    if (!element) return
    if (element.paused) {
      element.playbackRate = speed
      void element.play().catch(() => setFailed(true))
    } else element.pause()
  }

  function seekTo(fraction: number) {
    const element = audio.current
    if (!element) return
    const ms = Math.max(0, Math.min(1, fraction)) * total
    element.currentTime = ms / 1000
    setPosition(ms)
  }

  function seekPointer(event: PointerEvent<HTMLDivElement>) {
    if (event.type === 'pointermove' && event.buttons !== 1) return
    const box = event.currentTarget.getBoundingClientRect()
    seekTo((event.clientX - box.left) / box.width)
  }

  function seekKey(event: KeyboardEvent<HTMLDivElement>) {
    const step = 5000 / total
    if (event.key === 'ArrowRight') seekTo(progress + step)
    else if (event.key === 'ArrowLeft') seekTo(progress - step)
    else if (event.key === 'Home') seekTo(0)
    else if (event.key === 'End') seekTo(1)
    else return
    event.preventDefault()
  }

  return (
    <div data-slot="voice-player" className="flex w-full min-w-0 items-center gap-2">
      <audio
        ref={audio}
        src={source}
        preload="metadata"
        onPlay={() => setPlaying(true)}
        onPause={() => setPlaying(false)}
        onEnded={() => {
          setPlaying(false)
          setPosition(0)
        }}
        onTimeUpdate={(event) => setPosition(event.currentTarget.currentTime * 1000)}
        onError={() => setFailed(true)}
      />
      <Button
        type="button"
        size="icon"
        className="shrink-0 rounded-full"
        aria-label={playing ? `Pause ${label}` : `Play ${label}`}
        disabled={failed}
        onClick={toggle}
      >
        {playing ? <Pause className="size-4" /> : <Play className="size-4" />}
      </Button>
      <div
        role="slider"
        tabIndex={0}
        aria-label={`Position in the ${label}`}
        aria-valuemin={0}
        aria-valuemax={Math.round(total / 1000)}
        aria-valuenow={Math.round(position / 1000)}
        aria-valuetext={`${formatVoiceDuration(position, false)} of ${formatVoiceDuration(total)}`}
        className="flex min-w-0 flex-1 cursor-pointer touch-none items-center rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        onPointerDown={(event) => {
          event.currentTarget.setPointerCapture(event.pointerId)
          seekPointer(event)
        }}
        onPointerMove={seekPointer}
        onKeyDown={seekKey}
      >
        <WaveformBars bars={bars} progress={progress} />
      </div>
      <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
        {failed ? 'Cannot play' : playing || position > 0 ? formatVoiceDuration(position, false) : formatVoiceDuration(total)}
      </span>
      <Tip label="Playback speed">
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="w-10 shrink-0 tabular-nums"
          aria-label={`Playback speed ${speed}×`}
          onClick={() => setSpeed(SPEEDS[(SPEEDS.indexOf(speed) + 1) % SPEEDS.length])}
        >
          {speed}×
        </Button>
      </Tip>
    </div>
  )
}

/** A voice note in a message: the player, and the transcript under it (collapsed). */
export function VoiceNotePlayer({ attachment }: { attachment: Attachment }) {
  const voice = attachment.voice
  const [open, setOpen] = useState(false)
  if (!voice) return null
  if (attachment.deleted) {
    return <p className="text-muted-foreground italic">Voice note was deleted</p>
  }
  const transcript = voice.transcriptStatus === 'ready' && voice.transcript ? voice.transcript : null
  return (
    <div data-slot="voice-note" className="flex w-full max-w-[420px] flex-col gap-1 rounded-lg border border-border bg-muted/30 px-2 py-1.5">
      <VoicePlayer src={voice.playUrl} durationMs={voice.durationMs} waveform={voice.waveform} />
      {transcript ? (
        <div className="px-1">
          <Button type="button" variant="link" size="xs" className="h-auto px-0 text-xs text-muted-foreground" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? 'Hide transcript' : 'Show transcript'}
          </Button>
          {open ? <p data-slot="voice-transcript" className="pb-1 text-sm whitespace-pre-wrap">{transcript}</p> : null}
        </div>
      ) : voice.transcriptStatus === 'pending' ? (
        <p className="px-1 text-xs text-muted-foreground">Transcribing…</p>
      ) : voice.transcriptStatus === 'ready' ? (
        <p className="px-1 text-xs text-muted-foreground">No words in this voice note</p>
      ) : null}
    </div>
  )
}
