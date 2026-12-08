import { describe, expect, test } from 'bun:test'
import { heartbeatTimes } from './scheduled'

describe('heartbeatTimes', () => {
  test('lists each beat from the first hour to the last, by the step', () => {
    expect(heartbeatTimes({ every_hours: 3, start_hour: 9, end_hour: 16, weekends: false })).toBe('Weekdays at 9:00, 12:00 and 15:00')
    expect(heartbeatTimes({ every_hours: 1, start_hour: 9, end_hour: 9, weekends: true })).toBe('Every day at 9:00')
    expect(heartbeatTimes({ every_hours: 4, start_hour: 8, end_hour: 12, weekends: false })).toBe('Weekdays at 8:00 and 12:00')
  })
})
