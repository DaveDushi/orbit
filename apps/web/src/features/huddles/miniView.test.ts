import { describe, expect, test } from 'bun:test'
import type { ActiveCall } from '@orbit/api/huddleStore'
import type { User } from '@/features/workspaces/models'
import { miniFocus, miniView, nextSpeaker } from './miniView'

const participant = (id: string, userId: string, muted = false) => ({ id, user_id: userId, muted, tracks: [] })

describe('miniView', () => {
  test('names the people, marks who speaks and who is muted, and calls the person "You"', () => {
    const active = {
      state: {
        muted: true,
        camera: false,
        participantId: 'p1',
        speaking: ['p2'],
        huddle: { participants: [participant('p1', 'u1', true), participant('p2', 'u2'), participant('p3', 'u-gone')] },
      },
    } as unknown as ActiveCall
    const people = [{ id: 'u1', name: 'Dana' }, { id: 'u2', name: 'Ada Lovelace' }] as User[]
    expect(miniView(active, '#launch', '3 people', people)).toEqual({
      title: '#launch',
      status: '3 people',
      muted: true,
      camera: false,
      people: [
        { name: 'You', speaking: false, muted: true },
        { name: 'Ada Lovelace', speaking: true, muted: false },
        { name: 'Member', speaking: false, muted: false },
      ],
    })
  })

  const track = (id: string) => ({ id }) as unknown as MediaStreamTrack
  const call = (state: Record<string, unknown>) =>
    ({
      state: {
        participantId: 'p1',
        speaking: [],
        remote: {},
        local: {},
        huddle: { participants: [participant('p1', 'u1'), participant('p2', 'u2'), participant('p3', 'u3')] },
        ...state,
      },
    }) as unknown as ActiveCall

  test('a screen of the others wins over a camera and the speaker', () => {
    const active = call({ remote: { p2: { video: track('cam2') }, p3: { screen: track('screen3') } }, local: { video: track('mine') } })
    expect(miniFocus(active, 'p2')).toEqual({ focus: { participantId: 'p3', userId: 'u3', kind: 'screen', track: track('screen3'), mine: false }, self: track('mine') })
  })

  test('the own screen is not shown back: the speaker comes large', () => {
    const active = call({ local: { screen: track('my-screen') }, remote: { p3: { video: track('cam3') } } })
    expect(miniFocus(active, 'p2').focus).toEqual({ participantId: 'p2', userId: 'u2', kind: 'avatar', track: undefined, mine: false })
  })

  test('without a speaker the first camera of the others, else the first of the others, alone the person', () => {
    expect(miniFocus(call({ remote: { p3: { video: track('cam3') } } }), null).focus?.participantId).toBe('p3')
    expect(miniFocus(call({}), null).focus?.participantId).toBe('p2')
    const alone = call({ local: { video: track('mine') }, huddle: { participants: [participant('p1', 'u1')] } })
    expect(miniFocus(alone, null)).toEqual({ focus: { participantId: 'p1', userId: 'u1', kind: 'video', track: track('mine'), mine: true }, self: undefined })
  })

  test('the last speaker stays until another one of the others speaks; the own voice does not move it', () => {
    expect(nextSpeaker(null, call({ speaking: ['p1', 'p3'] }))).toBe('p3')
    expect(nextSpeaker('p3', call({ speaking: ['p1'] }))).toBe('p3')
    expect(nextSpeaker('p3', call({ speaking: ['p2', 'p3'] }))).toBe('p3')
    expect(nextSpeaker('p3', call({ speaking: ['p2'] }))).toBe('p2')
    expect(nextSpeaker('p9', call({ speaking: [] })), 'a speaker who left').toBeNull()
  })
})
