import { describe, expect, test } from 'bun:test'
import { routes, sweepVerdict } from './routes'

describe('routes', () => {
  test('the contract gives the sweep its routes, with their methods', () => {
    const list = routes()
    expect(list.length).toBeGreaterThan(100)
    expect(list.some((route) => route.method === 'POST' && route.path === '/api/v1/auth/login')).toBe(true)
    expect(list.every((route) => route.path.startsWith('/'))).toBe(true)
  })

  test('the sweep flags a protected or planted route that answers without a session', () => {
    expect(sweepVerdict({ method: 'GET', path: '/api/public/v1/workspaces/{workspace_id}/leak' }, 200)).toBe('open')
    expect(sweepVerdict({ method: 'GET', path: '/api/public/v1/me' }, 200)).toBe('open')
    expect(sweepVerdict({ method: 'GET', path: '/api/public/v1/me' }, 401)).toBe('refused')
    expect(sweepVerdict({ method: 'POST', path: '/api/v1/auth/login' }, 200)).toBe('public')
    expect(sweepVerdict({ method: 'GET', path: '/api/v1/admin/users' }, 404)).toBe('other-4xx')
  })
})
