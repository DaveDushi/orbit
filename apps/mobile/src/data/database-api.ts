/** The docs database reads over the generated SDK. No React; the view logic is in `@orbit/database`. */
import { getDatabase } from '@orbit/api/generated/sdk.gen'
import type { DatabaseDetail } from '@orbit/api/generated/types.gen'

import type { OrbitClient } from './orbit'

/** A database with its properties, own views and rows. Formulas and relative dates compute in the phone's zone. */
export async function database(client: OrbitClient, workspaceId: string, databaseId: string): Promise<DatabaseDetail> {
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  return (await getDatabase({ client, path: { workspace_id: workspaceId, database_id: databaseId }, query: { tz }, throwOnError: true })).data
}
