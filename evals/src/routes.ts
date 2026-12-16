// Lists every HTTP operation of the OpenAPI contract (packages/api/src/generated/openapi.json), for the
// unauthenticated sweep of security-local.ts. Usage as a module: `routes()`; as a script it prints the list.
// (Until the Go cutover the list also came from the Rust router source; that scanner went with the Rust server.)
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

export type Route = { method: string; path: string; file: string }

const root = join(import.meta.dir, '../..')
const methods = ['get', 'post', 'put', 'patch', 'delete']

export function routes(): Route[] {
  const found = new Map<string, Route>()
  const openapi = JSON.parse(readFileSync(join(root, 'packages/api/src/generated/openapi.json'), 'utf8'))
  for (const [path, operations] of Object.entries<Record<string, unknown>>(openapi.paths)) {
    for (const verb of Object.keys(operations).filter((key) => methods.includes(key))) {
      found.set(`${verb.toUpperCase()} ${path}`, { method: verb.toUpperCase(), path, file: 'openapi.json' })
    }
  }
  return [...found.values()].sort((x, y) => x.path.localeCompare(y.path) || x.method.localeCompare(y.method))
}

// Routes that must answer without a session (they check a token, a signature or a password themselves).
const publicRoutes = [
  /^GET \/$/,
  /^GET \/\.well-known\//,
  /^GET \/health\//,
  /^(GET|POST) \/oauth\/(authorize|jwks|register|token|revoke)$/,
  /^GET \/api\/v1\/setup\/status$/,
  /^POST \/api\/v1\/setup\/complete$/,
  /^GET \/api\/v1\/auth\/options$/,
  /^POST \/api\/v1\/auth\/(login|login\/two-factor|passkey\/login\/(start|finish)|recovery\/(request|complete)|register\/(request|complete)|email-change\/confirm)$/,
  /^POST \/api\/v1\/workspaces\/invitations\/(preview|accept)$/,
  /^POST \/api\/v1\/(integrations\/(discord\/events|github\/webhook)|billing\/stripe\/webhook)$/,
  /^GET \/api\/v1\/integrations\/github\/manifest\/callback$/,
  /^GET \/api\/v1\/push\/key$/,
]

/** How the unauthenticated sweep counts the answer of a route to a request without a session. */
export function sweepVerdict(route: Pick<Route, 'method' | 'path'>, status: number): 'rate-limited' | 'error' | 'public' | 'open' | 'other-4xx' | 'refused' {
  if (status === 429) return 'rate-limited'
  if (status >= 500) return 'error'
  if (publicRoutes.some((pattern) => pattern.test(`${route.method} ${route.path}`))) return 'public'
  if (status < 400) return 'open'
  return status === 401 || status === 403 ? 'refused' : 'other-4xx'
}

if (import.meta.main) {
  const list = routes()
  for (const route of list) console.log(route.method.padEnd(6), route.path, ` (${route.file})`)
  console.log(`${list.length} routes`)
}
