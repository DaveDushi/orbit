import { expect, test } from 'bun:test'
import { createOrbitClient } from './client'
import { downloadChatFile, me, setupStatus } from './generated/sdk.gen'

function recordingFetch(response: () => Response) {
  const requests: Request[] = []
  const fetch = async (request: Request) => {
    requests.push(request)
    return response()
  }
  return { requests, fetch }
}

test('sends the bearer token and contract header on every request', async () => {
  let token = 'token-one'
  const { requests, fetch } = recordingFetch(() => Response.json({ complete: true }))
  const client = createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, token: () => token })

  await setupStatus({ client })
  token = 'token-two'
  await setupStatus({ client })

  expect(requests.map((request) => request.url)).toEqual([
    'https://orbit.example.test/api/v1/setup/status',
    'https://orbit.example.test/api/v1/setup/status',
  ])
  expect(requests.map((request) => request.headers.get('authorization'))).toEqual([
    'Bearer token-one',
    'Bearer token-two',
  ])
  expect(requests.map((request) => request.headers.get('x-orbit-contract'))).toEqual(['orbit-api-v1', 'orbit-api-v1'])
})

test('omits the Authorization header when there is no token', async () => {
  const { requests, fetch } = recordingFetch(() => Response.json({ complete: true }))
  const client = createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, token: () => null })

  await setupStatus({ client })

  expect(requests[0]?.headers.get('authorization')).toBeNull()
})

test('reports an expired session once and rejects with the problem', async () => {
  let unauthorized = 0
  const { fetch } = recordingFetch(() =>
    Response.json(
      {
        type: 'https://docs.orbit.dev/problems/authentication-required',
        title: 'Authentication required',
        status: 401,
        code: 'authentication_required',
        detail: 'A valid session is required.',
        instance: '/api/v1/auth/me',
        request_id: 'request-one',
      },
      { status: 401, headers: { 'content-type': 'application/problem+json' } },
    ),
  )
  const client = createOrbitClient({
    baseUrl: 'https://orbit.example.test',
    fetch,
    token: () => 'stale-token',
    onUnauthorized: () => unauthorized++,
  })

  await expect(me({ client, throwOnError: true })).rejects.toMatchObject({
    status: 401,
    code: 'authentication_required',
    detail: 'A valid session is required.',
  })
  expect(unauthorized).toBe(1)
})

/** An answer as fetch gives it after following redirects: `url` is where the body came from. */
const answerFrom = (url: string, answer: Response) => {
  Object.defineProperty(answer, 'url', { value: url })
  return answer
}

test('rejects an answer that a proxy redirected to another origin', async () => {
  const fetch = async () => answerFrom('https://team.cloudflareaccess.com/cdn-cgi/access/login/orbit.example.test', new Response('<html>Sign in</html>', { headers: { 'content-type': 'text/html' } }))
  const client = createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, token: () => null })

  await expect(setupStatus({ client, throwOnError: true })).rejects.toMatchObject({ status: 502, code: 'proxy_redirect' })
})

test('accepts an answer from the same origin', async () => {
  const fetch = async () => answerFrom('https://orbit.example.test/api/v1/setup/status', Response.json({ complete: true }))
  const client = createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, token: () => null })

  expect((await setupStatus({ client, throwOnError: true })).data).toEqual({ complete: true })
})

test('accepts a chat file that Orbit redirected to the Drive bucket', async () => {
  const fetch = async () => answerFrom('https://bucket.example.net/files/object?X-Amz-Signature=x', new Response('bytes', { headers: { 'content-type': 'application/octet-stream' } }))
  const client = createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, token: () => null })

  const { response } = await downloadChatFile({ client, path: { workspace_id: 'w1', file_id: 'f1' }, parseAs: 'text', throwOnError: true })
  expect(response.status).toBe(200)
  expect(await setupStatus({ client: createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, token: () => null }) })).toMatchObject({ error: { code: 'proxy_redirect' } })
})

test('sends the extra headers with every request', async () => {
  const { requests, fetch } = recordingFetch(() => Response.json({ complete: true }))
  const client = createOrbitClient({ baseUrl: 'https://orbit.example.test', fetch, headers: { 'CF-Access-Client-Id': 'id.access', 'CF-Access-Client-Secret': 'secret' } })

  await setupStatus({ client })
  expect(requests[0]?.headers.get('cf-access-client-id')).toBe('id.access')
  expect(requests[0]?.headers.get('cf-access-client-secret')).toBe('secret')
  expect(requests[0]?.headers.get('x-orbit-contract')).not.toBeNull()
})
