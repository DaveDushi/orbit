import { expect, test } from 'bun:test'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

// The fork has no lint run: this test keeps the rule of upstream's eslint `no-restricted-imports` (Modal from src/ui/Modal).
test("no screen imports React Native's portrait-only Modal", () => {
  const root = join(import.meta.dir, '..')
  const offenders = readdirSync(root, { recursive: true, encoding: 'utf8' })
    .filter((file) => /\.tsx?$/.test(file) && !file.endsWith('.test.ts') && file !== join('ui', 'Modal.tsx'))
    .filter((file) => /import \{[^}]*\bModal\b[^}]*\} from 'react-native'/.test(readFileSync(join(root, file), 'utf8')))
  expect(offenders).toEqual([])
})
