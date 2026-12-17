import { createClient } from './generated/client/index'
import { CONTRACT_ID } from './generated/contract'
import { ApiProblem, isPaymentRequired, parseProblem } from './problem'

export interface OrbitClientOptions {
  baseUrl: string
  credentials?: RequestCredentials
  /** Sent on every request, as a proxy in front of the server needs them (a Cloudflare Access service token). */
  headers?: Record<string, string>
  /** Read on every request, so a token that changes after sign-in is picked up. */
  token?: () => string | null | undefined
  fetch?: (request: Request) => Promise<Response>
  onUnauthorized?: () => void
  /** Orbit Cloud refused a write: the workspace is read-only or at a trial limit. */
  onPaymentRequired?: (detail: string) => void
}

export function createOrbitClient(options: OrbitClientOptions) {
  const client = createClient({
    baseUrl: options.baseUrl,
    credentials: options.credentials,
    fetch: options.fetch as typeof globalThis.fetch,
    headers: { ...options.headers, 'X-Orbit-Contract': CONTRACT_ID },
  })

  const { token } = options
  if (token) {
    client.interceptors.request.use((request) => {
      const value = token()
      if (value) request.headers.set('Authorization', `Bearer ${value}`)
      return request
    })
  }

  client.interceptors.response.use(async (response, request) => {
    if (leftTheServer(request, response)) throw proxyProblem(request)
    if (response.ok) return response
    const problem = await parseProblem(response)
    if (problem.status === 401 && problem.code === 'authentication_required') {
      options.onUnauthorized?.()
    }
    if (isPaymentRequired(problem)) options.onPaymentRequired?.(problem.detail)
    throw problem
  })
  return client
}

/**
 * The routes that may answer with a redirect to the Drive bucket (another origin) on purpose: a chat file kept in Drive,
 * a preview output and a public share's download. Their answers are the file's bytes, not Orbit's JSON.
 */
const OBJECT_ROUTES = [
  /\/api\/v1\/workspaces\/[^/]+\/chat\/files\/[^/]+(\/preview\/[^/]+)?$/,
  /\/api\/v1\/workspaces\/[^/]+\/drive\/nodes\/[^/]+\/preview\/[^/]+$/,
  /\/api\/v1\/public\/drive\/shares\/[^/]+\/download$/,
]

/**
 * Orbit never redirects an API call to another origin, except a file route to the bucket. When another answer comes
 * from another origin, a proxy in front of the server (such as Cloudflare Access) sent the request to its own sign-in
 * page, and the body is that page, not Orbit's JSON.
 */
function leftTheServer(request: Request, response: Response): boolean {
  if (!response.url) return false
  const sent = new URL(request.url)
  if (new URL(response.url).origin === sent.origin) return false
  return !OBJECT_ROUTES.some((route) => route.test(sent.pathname))
}

function proxyProblem(request: Request): ApiProblem {
  return new ApiProblem({
    type: 'about:blank',
    title: 'Blocked by a proxy',
    status: 502,
    code: 'proxy_redirect',
    detail:
      'A proxy in front of this server (for example Cloudflare Access) sent the request to its own sign-in page. Add a Cloudflare Access service token for this server, or let /api/ through without the proxy sign-in.',
    instance: new URL(request.url).pathname,
    request_id: 'unknown',
  })
}
