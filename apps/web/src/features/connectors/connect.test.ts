import { describe, expect, test } from 'bun:test'
import { googleTestMode, type Connector } from '@orbit/api/connectors'
import { nextOfBundle, startPath } from './connect'
import { nameFromUrl } from './CustomConnectorDialog'

const connector = (id: string, extra: Partial<Connector> = {}): Connector => ({
  id, slug: id, name: id, kind: 'mcp', catalog_id: 'cloudflare', connect_mode: 'team', auth_type: 'none', team: null,
  mine: null, usable: true, tool_count: 0, ...extra,
})
const signIn = { account: null, connected_at: 1, grant_expires_at: null, needs_reconnect: false }

describe('connect', () => {
  test('a bundle signs in to its next server that has no sign-in for that scope', () => {
    const api = connector('api', { team: signIn })
    const observability = connector('observability')
    const other = connector('other', { catalog_id: 'notion' })
    expect(nextOfBundle([api, observability, other], api, 'team')?.id).toBe('observability')
    expect(nextOfBundle([api, { ...observability, team: signIn }, other], api, 'team')).toBeUndefined()
    // a person's own sign-in counts for the personal scope only
    expect(nextOfBundle([api, { ...observability, team: signIn }], api, 'personal')?.id).toBe('observability')
    expect(nextOfBundle([connector('x', { catalog_id: null }), observability], connector('x', { catalog_id: null }), 'team')).toBeUndefined()
  })

  test('the start page names the workspace, the connector and the scope', () => {
    expect(startPath('w1', 'i1', 'personal')).toBe('/settings/connectors?workspace=w1&start=i1&scope=personal')
  })

  test('a custom connector is named from its address', () => {
    expect(nameFromUrl('https://mcp.example.com/mcp')).toBe('Example')
    expect(nameFromUrl('https://api.acme.io/v1/mcp')).toBe('Acme')
    expect(nameFromUrl('not a url')).toBe('')
  })

  test('a 7-day Google sign-in is Google test mode; a longer one or another service is not', () => {
    const day = 86_400_000
    const week = { ...signIn, connected_at: 1_000, grant_expires_at: 1_000 + 7 * day }
    expect(googleTestMode('google', week)).toBe(true)
    expect(googleTestMode('google', { ...week, grant_expires_at: 1_000 + 180 * day })).toBe(false)
    expect(googleTestMode('google', { ...week, grant_expires_at: null })).toBe(false)
    expect(googleTestMode(undefined, week)).toBe(false)
  })
})
