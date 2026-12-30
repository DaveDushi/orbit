import { describe, expect, test } from 'bun:test'
import type { Huddle } from './generated/types.gen'
import { agentFirstName, EMPTY_VOICE, peopleOf, withTips, voiceMark, voiceThinking, withVoiceEvent } from './huddleVoice'

const event = (kind: 'thinking' | 'said' | 'stopped', text?: string, huddle = 'h1') => ({ type: 'huddle.voice' as const, huddle_id: huddle, agent_user_id: 'donna', kind, text })

const huddle = (voice: Huddle['voice'], agent = true): Huddle => ({
  id: 'h1',
  conversation_id: 'c1',
  started_by: 'u1',
  started_at: '2026-12-30T10:00:00Z',
  notes: null,
  invites: [],
  voice,
  participants: [
    { id: 'p1', user_id: 'u1', joined_at: '2026-12-30T10:00:00Z', muted: false, agent: false, tracks: [] },
    { id: 'p2', user_id: 'donna', joined_at: '2026-12-30T10:00:01Z', muted: false, agent, tracks: [{ id: 't', kind: 'audio' }] },
  ],
})
const on = { driver_id: 'u1', agent_user_id: 'donna', agent_name: 'Donna Agent', state: 'on' as const, detail: null, quiet: false, started_at: '2026-12-30T10:00:00Z' }

describe('the listening agent', () => {
  test('thinks, says, stops; other huddles change nothing', () => {
    let view = withVoiceEvent(EMPTY_VOICE, 'h1', event('thinking'), 1000)
    expect(voiceThinking(view, 2000)).toBe(true)
    expect(voiceThinking(view, 70_000)).toBe(false)
    view = withVoiceEvent(view, 'h1', event('said', 'Paris.'), 3000)
    expect(view.thinkingAt).toBeNull()
    expect(view.said).toEqual([{ text: 'Paris.', at: 3000, stopped: false }])
    view = withVoiceEvent(view, 'h1', event('stopped'), 4000)
    expect(view.said[0].stopped).toBe(true)
    expect(withVoiceEvent(view, 'h1', event('said', 'x', 'h2'))).toBe(view)
    for (let i = 0; i < 7; i++) view = withVoiceEvent(view, 'h1', event('said', `${i}`))
    expect(view.said.map((line) => line.text)).toEqual(['2', '3', '4', '5', '6'])
  })

  test('the agent is no person, the mark says its state', () => {
    expect(peopleOf(huddle(on)).map((p) => p.id)).toEqual(['p1'])
    expect(voiceMark(huddle(on), 'Donna')).toEqual({ text: 'Donna listening', detail: null })
    expect(voiceMark(huddle({ ...on, quiet: true }), 'Donna')?.text).toBe('Donna listening · quiet')
    expect(voiceMark(huddle({ ...on, state: 'paused', detail: 'The limit.' }), 'Donna')).toEqual({ text: 'Donna paused', detail: 'The limit.' })
    expect(voiceMark(huddle(null), 'Donna')).toBeNull()
    expect(agentFirstName(huddle(on), () => undefined)).toBe('Donna')
    expect(agentFirstName(huddle({ ...on, agent_name: '' }), () => undefined)).toBe('Agent')
  })
})

describe('private tips', () => {
  test('a tip once, its huddle only, newest last, at most five; quiet ends thinking', () => {
    const tip = (n: number, huddle = 'h1') => ({ id: `t${n}`, huddle_id: huddle, text: `tip ${n}`, created_at: `2026-12-30T10:00:0${n}Z` })
    let view = withTips(EMPTY_VOICE, 'h1', [tip(2), tip(1)])
    expect(view.tips.map((t) => t.id)).toEqual(['t1', 't2'])
    view = withTips(view, 'h1', [tip(2), tip(3, 'h2')])
    expect(view.tips.map((t) => t.id)).toEqual(['t1', 't2'])
    for (let n = 3; n < 9; n++) view = withTips(view, 'h1', [tip(n)])
    expect(view.tips.map((t) => t.id)).toEqual(['t4', 't5', 't6', 't7', 't8'])
    const thinking = withVoiceEvent(view, 'h1', { type: 'huddle.voice', huddle_id: 'h1', agent_user_id: 'n', kind: 'thinking' }, 1)
    expect(withVoiceEvent(thinking, 'h1', { type: 'huddle.voice', huddle_id: 'h1', agent_user_id: 'n', kind: 'quiet' }).thinkingAt).toBeNull()
  })
})
