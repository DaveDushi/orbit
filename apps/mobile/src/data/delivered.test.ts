import { describe, expect, test } from 'bun:test'

import { deliveredScheduler } from './delivered'

describe('deliveredScheduler', () => {
  test('one call for several messages, and a new one after it went', async () => {
    let calls = 0
    const delivered = deliveredScheduler(async () => {
      calls++
    }, 10)
    delivered.schedule()
    delivered.schedule()
    delivered.schedule()
    await new Promise((resolve) => setTimeout(resolve, 30))
    expect(calls).toBe(1)
    delivered.schedule()
    await new Promise((resolve) => setTimeout(resolve, 30))
    expect(calls).toBe(2)
  })

  test('cancel drops the waiting call, and a failed call is quiet', async () => {
    let calls = 0
    const delivered = deliveredScheduler(async () => {
      calls++
      throw new Error('offline')
    }, 10)
    delivered.schedule()
    delivered.cancel()
    await new Promise((resolve) => setTimeout(resolve, 30))
    expect(calls).toBe(0)
    delivered.schedule()
    await new Promise((resolve) => setTimeout(resolve, 30))
    expect(calls).toBe(1)
  })
})
