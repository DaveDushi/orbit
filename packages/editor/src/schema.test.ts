import { describe, expect, test } from 'bun:test'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { createEditorSchemas } from './schema'
import { schemaTable } from './schemaTable'

const SERVER_SCHEMA = join(import.meta.dir, '../../../server/internal/collab/doc/blocknote-schema.json')

describe('createEditorSchemas', () => {
  test.each([false, true])('any views give the schema the server converts with (own file view: %p)', (ownFile) => {
    const { pageEditorSchema } = createEditorSchemas({
      ...(ownFile ? { file: { render: () => null } } : {}),
      page: { render: () => null },
      driveFile: { render: () => null },
      database: { render: () => null },
      callout: { render: () => null },
      mention: { render: () => null },
      math: { render: () => null },
      codeBlock: { tokenClass: () => undefined },
    })
    expect(JSON.parse(JSON.stringify(schemaTable(pageEditorSchema)))).toEqual(JSON.parse(readFileSync(SERVER_SCHEMA, 'utf8')))
  })
})
