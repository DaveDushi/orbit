import { describe, expect, test } from 'bun:test'
import type { HuddleCallState } from './huddle'
import { reconnectOf, reconnectText, watchReconnect, type ReconnectView } from './huddleReconnect'
import type { RingbackPlayer } from './huddleRing'

type State = Pick<HuddleCallState, 'status' | 'peersReconnecting' | 'end'>
const connected: State = { status: 'connected', peersReconnecting: [], end: null }
const lost: State = { status: 'reconnecting', peersReconnecting: [], end: null }
const annaLost: State = { status: 'connected', peersReconnecting: ['anna'], end: null }

function watch() {
  const played: string[] = []
  const views: (ReconnectView | null)[] = []
  const player: RingbackPlayer = { play: (cue) => void played.push(cue), stop: () => void played.push('stop') }
  const watcher = watchReconnect({ player, onChange: (view) => views.push(view), debounceMs: 20 })
  return { played, views, watcher }
}
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))

describe('reconnect cue', () => {
  test('a blip shorter than the debounce has no cue', async () => {
    const { played, views, watcher } = watch()
    watcher.update(connected)
    watcher.update(lost)
    await wait(5)
    watcher.update(connected)
    await wait(30)
    expect(played).toEqual([])
    expect(views).toEqual([])
  })

  test('a lost connection beeps after the debounce, stops at once with the chirp when it is back', async () => {
    const { played, views, watcher } = watch()
    watcher.update(lost)
    await wait(30)
    expect(played).toEqual(['reconnecting'])
    expect(views).toEqual([{ who: 'self', userIds: [] }])
    watcher.update(lost)
    expect(played).toEqual(['reconnecting'])
    watcher.update(connected)
    expect(played).toEqual(['reconnecting', 'connected'])
    expect(views.at(-1)).toBeNull()
  })

  test('another person reconnecting: their names, the same tone; who is lost can change without a new sound', async () => {
    const { played, views, watcher } = watch()
    watcher.update(annaLost)
    await wait(30)
    expect(views).toEqual([{ who: 'peer', userIds: ['anna'] }])
    watcher.update(lost)
    expect(views.at(-1)).toEqual({ who: 'self', userIds: [] })
    expect(played).toEqual(['reconnecting'])
    watcher.update(connected)
    expect(played).toEqual(['reconnecting', 'connected'])
  })

  test('a call that gives up plays the end beeps; a Leave is silent', async () => {
    const dropped = watch()
    dropped.watcher.update(lost)
    await wait(30)
    dropped.watcher.update({ status: 'ended', peersReconnecting: [], end: 'failed' })
    expect(dropped.played).toEqual(['reconnecting', 'ended'])
    expect(dropped.views.at(-1)).toBeNull()
    // after the end nothing plays any more
    dropped.watcher.update(lost)
    await wait(30)
    expect(dropped.played).toEqual(['reconnecting', 'ended'])

    const left = watch()
    left.watcher.update(lost)
    await wait(30)
    left.watcher.update({ status: 'ended', peersReconnecting: [], end: 'left' })
    expect(left.played).toEqual(['reconnecting', 'stop'])
  })

  test('a failed first join (nothing shown) does not beep; quiet (the call rings out) has no cue', async () => {
    const first = watch()
    first.watcher.update({ status: 'joining', peersReconnecting: [], end: null })
    first.watcher.update({ status: 'ended', peersReconnecting: [], end: 'failed' })
    expect(first.played).toEqual([])

    const ringing = watch()
    ringing.watcher.update(lost, true)
    await wait(30)
    expect(ringing.played).toEqual([])
  })

  test('the status line', () => {
    const name = (id: string) => ({ anna: 'Anna', tom: 'Tom', eve: 'Eve' })[id] ?? 'Member'
    expect(reconnectText({ who: 'self', userIds: [] }, name)).toBe('Reconnecting…')
    expect(reconnectText({ who: 'peer', userIds: ['anna'] }, name)).toBe('Anna is reconnecting…')
    expect(reconnectText({ who: 'peer', userIds: ['anna', 'tom'] }, name)).toBe('Anna and Tom are reconnecting…')
    expect(reconnectText({ who: 'peer', userIds: ['anna', 'tom', 'eve'] }, name)).toBe('Anna and 2 others are reconnecting…')
    expect(reconnectOf({ status: 'joining', peersReconnecting: ['anna'] })).toBeNull()
  })
})
