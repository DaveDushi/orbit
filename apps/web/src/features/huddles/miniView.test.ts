import { describe, expect, test } from 'bun:test'
import type { ActiveCall } from '@orbit/api/huddleStore'
import type { User } from '@/features/workspaces/models'
import { miniView } from './miniView'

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
})
