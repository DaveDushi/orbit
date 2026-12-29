import { describe, expect, test } from 'bun:test'
import { catalogAbilities, catalogEntryFor, connectionFor, connectorLogo, connectorState, type CatalogEntry, type Connector } from './connectors'

const now = 1_800_000_000_000
const day = 86_400_000
const signIn = (extra: object = {}) => ({ account: 'a@b.c', connected_at: now - day, grant_expires_at: null, needs_reconnect: false, ...extra })
const connector = (extra: Partial<Connector>): Connector => ({
  id: 'i1', slug: 'crm', name: 'CRM', kind: 'mcp', catalog_id: null, connect_mode: 'team', auth_type: 'none', team: null,
  mine: null, usable: true, tool_count: 2, ...extra,
})

describe('connectors', () => {
  test('the sign-in of a person’s requests follows the connect mode, like the server', () => {
    const team = signIn({ account: 'team' })
    const mine = signIn({ account: 'me' })
    expect(connectionFor(connector({ connect_mode: 'team', team, mine }))).toEqual({ scope: 'team', connection: team })
    expect(connectionFor(connector({ connect_mode: 'personal', team }))).toEqual({ scope: 'personal', connection: null })
    expect(connectionFor(connector({ connect_mode: 'either', team, mine }))).toEqual({ scope: 'personal', connection: mine })
    expect(connectionFor(connector({ connect_mode: 'either', team }))).toEqual({ scope: 'team', connection: team })
    expect(connectionFor(connector({ connect_mode: 'either' }))).toEqual({ scope: 'personal', connection: null })
  })

  test('state: ready, connected, ending within 14 days, signed out, not connected', () => {
    expect(connectorState(connector({ kind: 'http' }), now)).toBe('ready')
    expect(connectorState(connector({ auth_type: 'header' }), now)).toBe('ready')
    expect(connectorState(connector({}), now)).toBe('not_connected')
    expect(connectorState(connector({ team: signIn() }), now)).toBe('connected')
    expect(connectorState(connector({ team: signIn({ grant_expires_at: now + 9 * day }) }), now)).toBe('ending')
    expect(connectorState(connector({ team: signIn({ needs_reconnect: true }) }), now)).toBe('signed_out')
    expect(connectorState(connector({ connect_mode: 'personal', team: signIn() }), now)).toBe('not_connected')
  })

  test('logo: the brand of a catalog entry, else the first letter', () => {
    expect(connectorLogo('shopify', 'Shopify')).toBe('shopify')
    expect(connectorLogo('klaviyo', 'Klaviyo')).toBe('letter:K')
    expect(connectorLogo(null, ' crm')).toBe('letter:C')
  })

  test('catalog entry: its own, else the same name', () => {
    const entry = (id: string, name: string) => ({ id, name }) as CatalogEntry
    const catalog = [entry('tiktok', 'TikTok Social'), entry('shopify', 'Shopify')]
    expect(catalogEntryFor(catalog, 'shopify', 'My store')?.id).toBe('shopify')
    expect(catalogEntryFor(catalog, null, ' tiktok social ')?.id).toBe('tiktok')
    expect(catalogEntryFor(catalog, null, 'CRM')).toBeUndefined()
    expect(catalogEntryFor(undefined, 'shopify', 'Shopify')).toBeUndefined()
  })

  test('the Connect card line copes with an entry that only reads (Google Analytics: no asks)', () => {
    expect(catalogAbilities({ reads: ['Run reports', 'Read realtime users'], asks: [] })).toBe('Can: run reports · It only reads')
    expect(catalogAbilities({ reads: ['Read issues'], asks: ['Change issues'] })).toBe('Can: read issues · Asks you first: change issues')
    expect(catalogAbilities({ reads: [], asks: ['Change issues'] })).toBe('Asks you first: change issues')
    expect(catalogAbilities({ reads: [], asks: [] })).toBeNull()
    // an older server's null lists
    expect(catalogAbilities({ reads: null as unknown as string[], asks: null as unknown as string[] })).toBeNull()
  })
})
