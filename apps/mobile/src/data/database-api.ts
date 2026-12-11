/** The docs database reads over the generated SDK. No React; the view logic is in `@orbit/database`. */
import { getDatabase, getDatabaseRow, queryDatabase } from '@orbit/api/generated/sdk.gen'
import type { DatabaseDetail, DatabaseQueryBody, DatabaseRowDetail, DatabaseRowPage } from '@orbit/api/generated/types.gen'

import type { OrbitClient } from './orbit'

/** Formulas and relative dates compute in the phone's zone. */
const phoneZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

const databasePath = (workspaceId: string, databaseId: string) => ({ workspace_id: workspaceId, database_id: databaseId })

/** A database with its properties, own views and templates, without rows (`rowPage` reads them). */
export async function database(client: OrbitClient, workspaceId: string, databaseId: string): Promise<DatabaseDetail> {
  return (await getDatabase({ client, path: databasePath(workspaceId, databaseId), query: { tz: phoneZone() }, throwOnError: true })).data
}

/** One page of the rows of a view (`POST …/query`): its filter and sorts run on the server. */
export async function rowPage(client: OrbitClient, workspaceId: string, databaseId: string, viewId: string, cursor: string | null): Promise<DatabaseRowPage> {
  const body: DatabaseQueryBody = { view_id: viewId, tz: phoneZone(), ...(cursor ? { cursor } : {}) }
  return (await queryDatabase({ client, path: databasePath(workspaceId, databaseId), body, throwOnError: true })).data
}

/** One live row with its computed values and related pages; a trashed row or a template is a 404. */
export async function row(client: OrbitClient, workspaceId: string, databaseId: string, rowId: string): Promise<DatabaseRowDetail> {
  return (await getDatabaseRow({ client, path: { ...databasePath(workspaceId, databaseId), row_id: rowId }, query: { tz: phoneZone() }, throwOnError: true })).data
}
