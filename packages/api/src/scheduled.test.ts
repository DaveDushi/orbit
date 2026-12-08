import { describe, expect, test } from 'bun:test'
import { heartbeatTimes, heartbeatWhy, toggleDay } from './scheduled'

describe('heartbeatTimes', () => {
  test('lists each beat from the first hour to the last, by the step', () => {
    expect(heartbeatTimes({ every_hours: 3, start_hour: 9, end_hour: 16, work_days_text: 'Sun–Thu' })).toBe('Sun–Thu at 9:00, 12:00 and 15:00')
    expect(heartbeatTimes({ every_hours: 1, start_hour: 9, end_hour: 9, work_days_text: 'every day' })).toBe('Every day at 9:00')
    expect(heartbeatTimes({ every_hours: 4, start_hour: 8, end_hour: 12, work_days_text: 'Mon–Fri' })).toBe('Mon–Fri at 8:00 and 12:00')
  })
})

describe('heartbeatWhy', () => {
  const beat = { source: 'default' as const, enabled: true, default_on: true, personal: true, team_pa: false }
  test('says who gives the person their check-ins and why', () => {
    expect(heartbeatWhy(beat)).toBe('On by default: your personal PA.')
    expect(heartbeatWhy({ ...beat, team_pa: true })).toContain('the Team PA gives you your personal check-ins')
    expect(heartbeatWhy({ ...beat, enabled: false, personal: false })).toBe('Off: another agent is your personal PA.')
    expect(heartbeatWhy({ ...beat, enabled: false, personal: false, team_pa: true })).toContain('checks in on the team')
    expect(heartbeatWhy({ ...beat, source: 'user', enabled: false })).toBe('Your choice.')
  })
})

describe('toggleDay', () => {
  test('adds and removes a day, sorted, and never leaves no day', () => {
    expect(toggleDay([1, 2, 3, 4, 5], 0)).toEqual([0, 1, 2, 3, 4, 5])
    expect(toggleDay([0, 1, 2, 3, 4, 5], 5)).toEqual([0, 1, 2, 3, 4])
    expect(toggleDay([3], 3)).toEqual([3])
  })
})
