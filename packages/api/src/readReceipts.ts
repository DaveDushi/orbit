/**
 * Read receipts in DMs and group DMs, as in Microsoft Teams: under the user's own messages a small icon shows Sending,
 * Sent (stored), Delivered (a client of every other member received it) or Seen (every other member read it). The
 * server keeps two positions per member (the newest message delivered, the newest message seen), so a message is
 * delivered or seen when the position is at or after it (message ids sort by time). Channels have none. These
 * routes are not in the OpenAPI contract.
 */
import type { Client } from './generated/client/index'

export interface ReceiptRecord {
  user_id: string
  delivered_message_id: string | null
  delivered_at: number | null
  /** Null when that member or the caller has read receipts off. */
  seen_message_id: string | null
  seen_at: number | null
}

export interface Receipts {
  conversation_id: string
  /** A DM with someone else or a group DM. */
  enabled: boolean
  /** The caller has "Send read receipts" on, so they see Seen. */
  seen: boolean
  /** The other members. */
  members: ReceiptRecord[]
}

/** A `receipts` frame of the live socket: one member's positions moved. */
export interface ReceiptSignal {
  type: 'receipt'
  conversation_id: string
  receipt: ReceiptRecord
}

export type ReceiptStatus = 'sending' | 'sent' | 'delivered' | 'seen'

export interface ReceiptView {
  status: ReceiptStatus
  /** The other members who saw the message, with the time their seen position last moved. */
  seenBy: { userId: string; at: number | null }[]
  /** The other members. */
  total: number
}

const base = (workspaceId: string) => `/api/v1/workspaces/${workspaceId}/chat`

export async function readReceipts(client: Client, workspaceId: string, conversationId: string): Promise<Receipts> {
  const { data } = await client.get({ url: `${base(workspaceId)}/conversations/${conversationId}/receipts`, throwOnError: true })
  return data as Receipts
}

/** This client has every message of the user's DMs (it connected, or a message came on its socket). */
export async function markDelivered(client: Client, workspaceId: string): Promise<void> {
  await client.post({ url: `${base(workspaceId)}/delivered`, throwOnError: true })
}

export async function readReceiptsSetting(client: Client, workspaceId: string): Promise<boolean> {
  const { data } = await client.get({ url: `${base(workspaceId)}/read-receipts`, throwOnError: true })
  return (data as { enabled: boolean }).enabled
}

export async function saveReadReceiptsSetting(client: Client, workspaceId: string, enabled: boolean): Promise<boolean> {
  const { data } = await client.put({
    url: `${base(workspaceId)}/read-receipts`,
    body: { enabled },
    headers: { 'Content-Type': 'application/json' },
    throwOnError: true,
  })
  return (data as { enabled: boolean }).enabled
}

export function isReceiptSignal(value: unknown): value is ReceiptSignal {
  const signal = value as ReceiptSignal | null
  return signal?.type === 'receipt' && typeof signal.conversation_id === 'string' && typeof signal.receipt?.user_id === 'string'
}

const later = (a: string | null, b: string | null) => (a === null ? b : b === null ? a : a > b ? a : b)

/**
 * The receipts with a signal applied. Positions never move back, so an older signal that comes after a newer read
 * changes nothing; a member who turned receipts off sends a null seen position, which clears it.
 */
export function applyReceiptSignal(receipts: Receipts | undefined, signal: ReceiptSignal): Receipts | undefined {
  if (!receipts || receipts.conversation_id !== signal.conversation_id) return receipts
  const incoming = signal.receipt
  const old = receipts.members.find((member) => member.user_id === incoming.user_id)
  const merged: ReceiptRecord = old
    ? {
        user_id: incoming.user_id,
        delivered_message_id: later(old.delivered_message_id, incoming.delivered_message_id),
        delivered_at: incoming.delivered_message_id === null ? old.delivered_at : (incoming.delivered_at ?? old.delivered_at),
        seen_message_id: incoming.seen_message_id === null ? null : later(old.seen_message_id, incoming.seen_message_id),
        seen_at: incoming.seen_message_id === null ? null : (incoming.seen_at ?? old.seen_at),
      }
    : incoming
  const members = old
    ? receipts.members.map((member) => (member.user_id === incoming.user_id ? merged : member))
    : [...receipts.members, merged]
  return { ...receipts, members }
}

/** The status of one of the user's own messages. `null`: no receipts here. */
export function receiptView(
  message: { id: string; sendState?: 'sending' | 'failed' },
  receipts: Receipts | undefined,
): ReceiptView | null {
  if (!receipts?.enabled || receipts.members.length === 0) return null
  if (message.sendState === 'failed') return null
  const total = receipts.members.length
  if (message.sendState === 'sending') return { status: 'sending', seenBy: [], total }
  const seenBy = receipts.seen
    ? receipts.members
        .filter((member) => member.seen_message_id !== null && member.seen_message_id >= message.id)
        .map((member) => ({ userId: member.user_id, at: member.seen_at }))
    : []
  const delivered = receipts.members.every(
    (member) =>
      (member.delivered_message_id !== null && member.delivered_message_id >= message.id) ||
      (member.seen_message_id !== null && member.seen_message_id >= message.id),
  )
  const status: ReceiptStatus = seenBy.length === total ? 'seen' : delivered ? 'delivered' : 'sent'
  return { status, seenBy, total }
}

/**
 * The ids of the messages that always show their receipt: the last of each run of the user's own messages (as in
 * Teams). `messages` ascending; `own` tells the user's own plain messages (not a system row, a bot's or a deleted one).
 */
export function receiptRunEnds<T extends { id: string }>(messages: readonly T[], own: (message: T) => boolean): Set<string> {
  const ends = new Set<string>()
  messages.forEach((message, index) => {
    const next = messages[index + 1]
    if (own(message) && (next === undefined || !own(next))) ends.add(message.id)
  })
  return ends
}

export const RECEIPT_LABELS: Record<ReceiptStatus, string> = {
  sending: 'Sending',
  sent: 'Sent',
  delivered: 'Delivered',
  seen: 'Seen',
}

/**
 * The text of a receipt for its tooltip: "Seen", "Seen by 3 of 5: Ada 11:14, Bob 11:20", "Delivered". `name` and
 * `time` format a member and a time.
 */
export function receiptText(view: ReceiptView, name: (userId: string) => string, time: (at: number) => string): string {
  const label = RECEIPT_LABELS[view.status]
  if (view.total === 1) return view.status === 'seen' && view.seenBy[0]?.at != null ? `Seen ${time(view.seenBy[0].at)}` : label
  if (view.seenBy.length === 0) return label
  const who = view.seenBy.map((entry) => (entry.at === null ? name(entry.userId) : `${name(entry.userId)} ${time(entry.at)}`)).join(', ')
  if (view.status === 'seen') return `Seen by everyone: ${who}`
  return `${label}. Seen by ${view.seenBy.length} of ${view.total}: ${who}`
}
