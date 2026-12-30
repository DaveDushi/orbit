import { useEffect } from 'react'
import type { RingbackPlayer } from '@orbit/api/huddleRing'

/**
 * The ring of an incoming huddle: two soft notes, then a pause, made with Web Audio (no sound file, so the page's
 * content policy has nothing to load). A browser plays it only after the person used the page once; before that it
 * stays silent, and the card and the system notification still show.
 */
export function startRingtone(): () => void {
  const Context = window.AudioContext ?? (window as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!Context) return () => {}
  let context: AudioContext
  try {
    context = new Context()
  } catch {
    return () => {}
  }
  const gain = context.createGain()
  gain.gain.value = 0
  gain.connect(context.destination)
  const note = (frequency: number, at: number, seconds: number) => {
    const oscillator = context.createOscillator()
    oscillator.type = 'sine'
    oscillator.frequency.value = frequency
    oscillator.connect(gain)
    gain.gain.setValueAtTime(0, at)
    gain.gain.linearRampToValueAtTime(0.18, at + 0.03)
    gain.gain.linearRampToValueAtTime(0, at + seconds)
    oscillator.start(at)
    oscillator.stop(at + seconds + 0.02)
  }
  const ring = () => {
    const at = context.currentTime + 0.05
    note(659.25, at, 0.35)
    note(783.99, at + 0.4, 0.5)
  }
  void context.resume().catch(() => {})
  ring()
  const timer = setInterval(ring, 2000)
  return () => {
    clearInterval(timer)
    void context.close().catch(() => {})
  }
}

/** Rings while `ringing` is true. */
export function useRingtone(ringing: boolean) {
  useEffect(() => (ringing ? startRingtone() : undefined), [ringing])
}

/**
 * The caller's side of a ring (`@orbit/api/huddleRing`): the ringback while the called people have not answered, a
 * chirp at the answer, three short beeps when nobody answers. Also the reconnect cue (`@orbit/api/huddleReconnect`):
 * soft beeps while the call is lost, the chirp when it is back, the three beeps when it dropped. Web Audio on this device only, never sent to the call.
 * The person clicked to call, so the browser lets it play. `data-huddle-tone` on the page names what plays and the
 * audio context's state (the e2e reads it).
 */
export function createRingbackPlayer(): RingbackPlayer {
  let context: AudioContext | null = null
  let timer: ReturnType<typeof setInterval> | undefined
  const mark = (cue: string) => {
    if (cue) document.documentElement.dataset.huddleTone = `${cue}:${context?.state ?? 'none'}`
    else delete document.documentElement.dataset.huddleTone
  }
  const open = (): AudioContext | null => {
    const Context = window.AudioContext ?? (window as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
    if (!Context) return null
    try {
      return new Context()
    } catch {
      return null
    }
  }
  /** One burst of the frequencies together, from `at` for `seconds`, with soft edges. */
  const burst = (audio: AudioContext, frequencies: readonly number[], at: number, seconds: number, level = 0.12) => {
    const gain = audio.createGain()
    gain.gain.setValueAtTime(0, at)
    gain.gain.linearRampToValueAtTime(level, at + 0.02)
    gain.gain.setValueAtTime(level, at + seconds - 0.02)
    gain.gain.linearRampToValueAtTime(0, at + seconds)
    gain.connect(audio.destination)
    for (const frequency of frequencies) {
      const oscillator = audio.createOscillator()
      oscillator.type = 'sine'
      oscillator.frequency.value = frequency
      oscillator.connect(gain)
      oscillator.start(at)
      oscillator.stop(at + seconds + 0.02)
    }
  }
  const stop = () => {
    clearInterval(timer)
    timer = undefined
    const closing = context
    context = null
    // after the last burst's soft edge
    if (closing) setTimeout(() => void closing.close().catch(() => {}), 400)
    mark('')
  }
  return {
    play(cue, pattern) {
      stop()
      const audio = open()
      if (!audio) return
      context = audio
      if (cue === 'ringback' || cue === 'reconnecting') {
        // the reconnect beeps are softer than the ringback: the person may still hear somebody else
        const level = cue === 'reconnecting' ? 0.06 : 0.12
        const ring = () => burst(audio, pattern.frequencies, audio.currentTime + 0.05, pattern.onMs / 1000, level)
        ring()
        timer = setInterval(ring, pattern.onMs + pattern.offMs)
      } else if (cue === 'connected') {
        burst(audio, [880], audio.currentTime + 0.02, 0.09, 0.1)
        burst(audio, [1320], audio.currentTime + 0.13, 0.12, 0.1)
      } else {
        for (let beep = 0; beep < 3; beep += 1) burst(audio, [480, 620], audio.currentTime + 0.05 + beep * 0.5, 0.25, 0.1)
      }
      mark(cue)
      void audio.resume().then(() => context === audio && mark(cue), () => {})
      // a one-off sound closes its context when it is over
      if (cue !== 'ringback' && cue !== 'reconnecting') setTimeout(() => context === audio && stop(), 1800)
    },
    stop,
  }
}

/**
 * The listening agent joined the huddle (`.ai/huddle-voice.md`): three rising soft notes, for everybody in the call.
 * Silent when the browser does not allow sound yet (the mark and the notice still show).
 */
export function playVoiceChime() {
  const Context = window.AudioContext ?? (window as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!Context) return
  let context: AudioContext
  try {
    context = new Context()
  } catch {
    return
  }
  const at = context.currentTime + 0.05
  ;[523.25, 659.25, 783.99].forEach((frequency, i) => {
    const gain = context.createGain()
    gain.connect(context.destination)
    const oscillator = context.createOscillator()
    oscillator.type = 'sine'
    oscillator.frequency.value = frequency
    oscillator.connect(gain)
    const start = at + i * 0.14
    gain.gain.setValueAtTime(0, start)
    gain.gain.linearRampToValueAtTime(0.12, start + 0.02)
    gain.gain.linearRampToValueAtTime(0, start + 0.3)
    oscillator.start(start)
    oscillator.stop(start + 0.32)
  })
  document.documentElement.dataset.huddleVoiceChime = String(Date.now())
  setTimeout(() => void context.close().catch(() => {}), 1200)
}
