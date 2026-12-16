import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

// The screen loads react-native, so this reads its source. The drawer opens a favourite view with router.navigate,
// which can reuse the mounted screen: without a key per view id, the first view's unsaved draft stays (upstream a97bab5b).
describe('saved view screen', () => {
  test('remounts its state for each view id', () => {
    const source = readFileSync(join(import.meta.dir, '../app/(tabs)/tasks/views/[id].tsx'), 'utf8')
    expect(source).toMatch(/<ViewPane key=\{id\} id=\{id\} \/>/)
    expect(source.slice(source.indexOf('export default function ViewScreen'), source.indexOf('function ViewPane'))).not.toContain('useState')
  })
})
