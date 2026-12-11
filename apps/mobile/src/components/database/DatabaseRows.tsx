/**
 * A docs database on the phone, read-only: the view tabs, and each row of the chosen view (its filter and sorts, run on
 * the server a page at a time) as a card with its title and the view's shown properties. A tap opens the row as a page.
 * The web app edits the database.
 */
import { viewProblem } from '@orbit/database/errors'
import type { Database, Property, Row, ViewConfig, ViewContext } from '@orbit/database/types'
import { cellOf, displayText, parseRow } from '@orbit/database/values'
import { repairConfig, showsCards } from '@orbit/database/view'
import { router } from 'expo-router'
import { useMemo, useState } from 'react'
import { Pressable, View } from 'react-native'

import { useDatabase, useDatabaseRow, useViewContext, useViewRows } from '../../hooks/database'
import { Button, ErrorView, LoadingView, Text } from '../../ui'

const NO_PROPERTIES: Property[] = []

/** At most this many properties under a row's title. */
const MAX_SHOWN = 4

/** The properties a view shows after the title: a board's or gallery's card properties, else its visible columns. */
export function shownProperties(database: Database, type: Database['views'][number]['type'], config: ViewConfig): Property[] {
  const byId = new Map(database.properties.map((property) => [property.id, property]))
  const ids = showsCards(type) ? config.card_properties : config.columns.filter((column) => !column.hidden).map((column) => column.property_id)
  return ids.flatMap((id) => {
    const property = byId.get(id)
    return property && property.type !== 'title' ? [property] : []
  })
}

export function DatabaseRows({ databaseId }: { databaseId: string }) {
  const database = useDatabase(databaseId)
  const base = useViewContext()
  const [viewId, setViewId] = useState<string | null>(null)
  const data = database.data
  const view = data?.views.find((item) => item.id === viewId) ?? data?.views[0]
  const { query, rows, relatedPages, total } = useViewRows(databaseId, view?.id ?? null, data?.properties ?? NO_PROPERTIES)
  const ctx: ViewContext = useMemo(() => ({ ...base, relatedPages }), [base, relatedPages])
  const shown = useMemo(() => (data && view ? shownProperties(data, view.type, repairConfig(view, data.properties)).slice(0, MAX_SHOWN) : []), [data, view])
  const title = data?.properties.find((property) => property.type === 'title')

  if (!data) return database.isError ? <ErrorView error={database.error} onRetry={() => void database.refetch()} /> : <LoadingView />
  const problem = viewProblem(query.error)
  return (
    <View className="px-3 gap-2">
      {data.views.length > 1 ? (
        <View className="flex-row flex-wrap gap-1.5" accessibilityRole="tablist">
          {data.views.map((item) => {
            const selected = item.id === view?.id
            return (
              <Pressable
                key={item.id}
                accessibilityRole="tab"
                aria-selected={selected}
                onPress={() => setViewId(item.id)}
                className={`rounded-full px-3 py-1 ${selected ? 'bg-muted' : ''}`}
              >
                <Text className={`text-[13px] ${selected ? 'font-noto-medium text-foreground' : 'text-muted-foreground'}`}>{item.name}</Text>
              </Pressable>
            )
          })}
        </View>
      ) : null}
      {problem ? (
        <Text className="text-[13px] text-muted-foreground">{problem}</Text>
      ) : query.isError && rows.length === 0 ? (
        <ErrorView error={query.error} onRetry={() => void query.refetch()} />
      ) : query.isPending ? (
        <LoadingView />
      ) : (
        <>
          <Text className="text-[12px] text-muted-foreground">
            {total === 1 ? '1 row' : `${total.toLocaleString()} rows`} · Edit this database on the web.
          </Text>
          {rows.map((row) => (
            <RowCard key={row.id} row={row} title={title} shown={shown} ctx={ctx} />
          ))}
          {query.hasNextPage ? (
            <Button
              variant="secondary"
              label={`Show more (${(total - rows.length).toLocaleString()} left)`}
              loading={query.isFetchingNextPage}
              onPress={() => void query.fetchNextPage()}
            />
          ) : null}
        </>
      )}
    </View>
  )
}

function RowCard({ row, title, shown, ctx }: { row: Row; title: Property | undefined; shown: Property[]; ctx: ViewContext }) {
  const name = (title ? displayText(title, cellOf(row, title), ctx) : row.title).trim() || 'Untitled'
  const lines = shown.flatMap((property) => {
    const text = displayText(property, cellOf(row, property), ctx)
    return text ? [{ id: property.id, name: property.name, text }] : []
  })
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={name}
      onPress={() => router.push(`/docs/${row.id}`)}
      className="rounded-lg border border-border px-3 py-2.5 gap-1 active:bg-muted"
    >
      <Text numberOfLines={2} className="font-noto-medium text-[15px] text-foreground">
        {row.icon ? `${row.icon} ` : ''}
        {name}
      </Text>
      {lines.map((line) => (
        <Text key={line.id} numberOfLines={2} className="text-[13px] text-muted-foreground">
          {line.name}: <Text className="text-[13px] text-foreground">{line.text}</Text>
        </Text>
      ))}
    </Pressable>
  )
}

/** A row page's values, read-only, under its title. */
export function RowProperties({ databaseId, rowId }: { databaseId: string; rowId: string }) {
  const database = useDatabase(databaseId)
  const detail = useDatabaseRow(databaseId, rowId)
  const base = useViewContext()
  const data = database.data
  const ctx: ViewContext = useMemo(() => ({ ...base, relatedPages: detail.data?.related_pages }), [base, detail.data?.related_pages])
  const row = useMemo(() => (data && detail.data ? parseRow(detail.data.row, data.properties) : null), [data, detail.data])
  if (!data || !row) return null
  const lines = data.properties.flatMap((property) => {
    if (property.type === 'title') return []
    const text = displayText(property, cellOf(row, property), ctx)
    return [{ id: property.id, name: property.name, text }]
  })
  if (lines.length === 0) return null
  return (
    <View className="mb-4 gap-1.5" accessibilityLabel="Properties">
      {lines.map((line) => (
        <View key={line.id} className="flex-row gap-3">
          <Text numberOfLines={1} className="w-28 text-[13px] text-muted-foreground">
            {line.name}
          </Text>
          <Text className={`flex-1 text-[13px] ${line.text ? 'text-foreground' : 'text-muted-foreground'}`}>{line.text || 'Empty'}</Text>
        </View>
      ))}
    </View>
  )
}
