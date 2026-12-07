// fork-s8b-bridge-smoke.ts: the Jean bridge's own Orbit calls (lib.ts, unchanged) against a test server, never the live
// bridge or Jean. Run: JEAN_BRIDGE_HOME=<copy with orbit-mcp-url and secrets/orbit-agent-token (probe token)> bun this file.
import { orbitTool, orbitUpload, orbitDownload } from '/root/ops/jean-bridge/lib.ts'
import { writeFileSync, readFileSync } from 'node:fs'
const out: string[] = []
const first = await orbitTool('wait_for_messages', { timeout_seconds: 1, ack: [] })
const events = first?.events ?? []
out.push(`wait: ${events.length} events, kinds ${[...new Set(events.map((e: any) => e.type ?? e.kind))].join(',')}`)
const withFile = events.find((e: any) => (e.files ?? []).length)
const event = events[0]
await orbitTool('set_status', { conversation_id: event.conversation_id, state: 'working' })
out.push('set_status ok')
const dest = process.env.JEAN_BRIDGE_HOME + '/../dl.bin'
const n = await orbitDownload(withFile.files[0].file_id, dest)
out.push(`download ${withFile.files[0].name}: ${n} bytes`)
writeFileSync(process.env.JEAN_BRIDGE_HOME + '/../up.txt', 'reply from the bridge smoke\n')
const fileId = await orbitUpload(process.env.JEAN_BRIDGE_HOME + '/../up.txt')
out.push(`upload: ${fileId.length === 36}`)
const sent = await orbitTool('send_message', { conversation_id: event.conversation_id, text: 'bridge smoke on Go', file_ids: [fileId] })
out.push(`send: ${JSON.stringify(Object.keys(sent ?? {}))}`)
const acked = await orbitTool('wait_for_messages', { timeout_seconds: 1, ack: events.map((e: any) => e.event_id) })
out.push(`after ack: ${(acked?.events ?? []).length} events`)
console.log(out.join('\n'))
