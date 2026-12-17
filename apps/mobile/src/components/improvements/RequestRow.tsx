import type { ImprovementRequest, ImprovementStatus } from '@orbit/api/improvements'
import type { ReactNode } from 'react'
import { Image, View } from 'react-native'

import { useOrbit } from '../../orbit-context'
import { Text } from '../../ui'
import { Badge, type BadgeTone } from '../settings/Shell'
import { sessionHeaders } from '../../data/accounts'

const STATUS: Record<ImprovementStatus, { label: string; tone: BadgeTone }> = {
  pending_approval: { label: 'Waits for approval', tone: 'outline' },
  new: { label: 'New', tone: 'outline' },
  building: { label: 'Building', tone: 'secondary' },
  review: { label: 'In review', tone: 'secondary' },
  live: { label: 'Live', tone: 'primary' },
  declined: { label: 'Declined', tone: 'destructive' },
}

const date = (value: string) => new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

/** One "Suggest a change" request (the web's `RequestRow`). The text and the note are untrusted: plain text only. */
export function RequestRow({ request, first, showAuthor = false, children }: { request: ImprovementRequest; first: boolean; showAuthor?: boolean; children?: ReactNode }) {
  const { session } = useOrbit()
  const status = STATUS[request.status]
  return (
    <View className={`gap-2 px-4 py-3 ${first ? '' : 'border-t border-border'}`}>
      <View className="flex-row items-start gap-3">
        <Text selectable className="flex-1 text-[13px]">{request.text}</Text>
        <Badge label={request.category === 'bug' ? 'Bug' : 'Idea'} tone="outline" />
        <Badge label={status.label} tone={status.tone} />
      </View>
      {request.screenshot ? (
        // the image needs the session (bearer token), as task attachments do
        <Image
          source={{ uri: `${session.server}${request.screenshot.url}`, headers: sessionHeaders(session) }}
          accessibilityLabel="Screenshot sent with the request"
          resizeMode="contain"
          className="h-40 w-full rounded-md border border-border"
        />
      ) : null}
      {request.note || request.link ? (
        <View className="gap-1 rounded-md bg-muted/50 px-3 py-2">
          {request.note ? <Text selectable className="text-[12px] text-muted-foreground"><Text className="font-noto-medium text-[12px] text-foreground">Note: </Text>{request.note}</Text> : null}
          {request.link ? <Text selectable numberOfLines={1} className="font-mono text-[12px] text-muted-foreground">{request.link}</Text> : null}
        </View>
      ) : null}
      <Text className="text-[12px] text-muted-foreground">
        {showAuthor ? `${request.author.name} · ` : ''}Sent {date(request.created_at)}
        {request.updated_at !== request.created_at ? ` · Updated ${date(request.updated_at)}` : ''} · {request.context.path} · {request.context.viewport}
      </Text>
      {children}
    </View>
  )
}
