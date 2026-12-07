import { describe, expect, test } from 'bun:test'
import { usageByPerson, type WorkspaceModelUsage } from './agent'

const row = (user: string, agent: string, cost: number, requests = 1): WorkspaceModelUsage => ({
  user_id: user, user_name: user.toUpperCase(), agent_user_id: agent, agent_name: agent, model: 'claude-opus-5-5', requests,
  input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cost_usd: cost,
})

describe('usageByPerson', () => {
  test('adds each person\'s agents together, most cost first, in cents', () => {
    const people = usageByPerson([row('ann', 'writer', 0.1), row('bob', 'writer', 0.5, 3), row('ann', 'donna', 0.2, 2)])
    expect(people).toEqual([
      { user_id: 'bob', user_name: 'BOB', cost_usd: 0.5, requests: 3 },
      { user_id: 'ann', user_name: 'ANN', cost_usd: 0.3, requests: 3 },
    ])
  })
})
