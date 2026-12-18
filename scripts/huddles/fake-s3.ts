#!/usr/bin/env bun
/**
 * A tiny S3 stand-in for end-to-end runs on a test instance (`notes-e2e.ts` saves huddle notes to Drive): it keeps
 * objects in memory by path and answers PUT, GET (with Range), HEAD and DELETE. It checks no signature: only for a
 * test instance on 127.0.0.1, never for real data.
 *
 *   FAKE_S3_PORT=4773 bun scripts/huddles/fake-s3.ts
 *   ORBIT_S3_ENDPOINT=http://127.0.0.1:4773 ORBIT_S3_BUCKET=e2e ORBIT_S3_ACCESS_KEY_ID=x ORBIT_S3_SECRET_ACCESS_KEY=x
 *     ORBIT_S3_PATH_STYLE=true orbit … serve
 */
const objects = new Map<string, { data: Uint8Array; type: string }>()
const port = Number(process.env.FAKE_S3_PORT ?? 4773)

Bun.serve({
  hostname: '127.0.0.1',
  port,
  async fetch(request) {
    const path = new URL(request.url).pathname
    if (request.method === 'PUT') {
      objects.set(path, { data: new Uint8Array(await request.arrayBuffer()), type: request.headers.get('content-type') ?? 'application/octet-stream' })
      return new Response(null, { status: 200, headers: { etag: `"${objects.size}"` } })
    }
    if (request.method === 'DELETE') {
      objects.delete(path)
      return new Response(null, { status: 204 })
    }
    const object = objects.get(path)
    if (!object) return new Response('<Error><Code>NoSuchKey</Code></Error>', { status: 404 })
    const headers = { 'content-type': object.type, 'content-length': String(object.data.length), 'accept-ranges': 'bytes', etag: '"1"' }
    if (request.method === 'HEAD') return new Response(null, { status: 200, headers })
    const range = /^bytes=(\d+)-(\d*)$/.exec(request.headers.get('range') ?? '')
    if (range) {
      const start = Number(range[1])
      const end = range[2] ? Math.min(Number(range[2]), object.data.length - 1) : object.data.length - 1
      return new Response(object.data.slice(start, end + 1), {
        status: 206,
        headers: { ...headers, 'content-length': String(end - start + 1), 'content-range': `bytes ${start}-${end}/${object.data.length}` },
      })
    }
    return new Response(object.data, { status: 200, headers })
  },
})
console.log(`fake S3 on http://127.0.0.1:${port}`)
