import { useEffect } from 'react'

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
