import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Alert, Platform, Pressable, View } from 'react-native'

import { applyChatEvents } from '../../chat-cache'
import type { MessageRecord } from '../../data/orbit'
import { canMoveMessage, moveToThread, movedLabel, suggestForThread, threadTargets, undoThreadMove } from '../../data/thread-move'
import { showError } from '../../hooks/chat'
import { useOrbit } from '../../orbit-context'
import { useTheme } from '../../theme'
import { Icon, Text } from '../../ui'
import { FormSheet } from './Sheet'

type Words = { authorOf: (message: MessageRecord) => string; text: (body: string) => string }

/** "Moved … to thread" with Undo, as a native alert (the web shows a toast). Resolves true for Undo. */
function askUndo(count: number): Promise<boolean> {
  const title = movedLabel(count)
  if (Platform.OS === 'web') return Promise.resolve(window.confirm(`${title}.\n\nUndo?`))
  return new Promise((resolve) =>
    Alert.alert(title, undefined, [
      { text: 'Undo', onPress: () => resolve(true) },
      { text: 'OK', style: 'cancel', onPress: () => resolve(false) },
    ]),
  )
}

/**
 * Move into thread on the iPhone (.ai/move-to-thread.md): the long-press sheet's "Move to thread…" lists the loaded
 * messages to move into; after the move an alert offers Undo, then a sheet shows the messages a cheap model found
 * related, all ticked, with "Select all". Nothing moves without a tap.
 */
export function useThreadMove(loaded: readonly MessageRecord[], words: Words) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const [moving, setMoving] = useState<MessageRecord | null>(null)
  const [review, setReview] = useState<{ root: MessageRecord; items: MessageRecord[] } | null>(null)

  const move = async (target: MessageRecord, messages: MessageRecord[], suggest: boolean) => {
    const conversationId = target.conversation_id
    const messageIds = messages.map((message) => message.id)
    let root: MessageRecord
    try {
      const written = await moveToThread(client, workspaceId, conversationId, target.thread_root_id ?? target.id, messageIds)
      applyChatEvents(queryClient, workspaceId, written.events)
      root = written.result
    } catch (error) {
      showError('Could not move the message', error)
      return false
    }
    const suggestions = suggest ? suggestForThread(client, workspaceId, root.id).catch(() => [] as MessageRecord[]) : Promise.resolve([])
    // the move sheet slides away first: iOS shows no alert over a closing Modal
    setMoving(null)
    await new Promise((resolve) => setTimeout(resolve, 400))
    if (await askUndo(messageIds.length)) {
      try {
        applyChatEvents(queryClient, workspaceId, (await undoThreadMove(client, workspaceId, conversationId, messageIds)).events)
      } catch (error) {
        showError('Could not undo the move', error)
      }
      return true
    }
    const items = await suggestions
    if (items.length > 0) setReview({ root, items })
    return true
  }

  const sheets = (
    <>
      {moving ? (
        <MoveToThreadSheet
          moving={moving}
          targets={threadTargets(loaded, [moving])}
          words={words}
          onPick={(target) => move(target, [moving], true)}
          onClose={() => setMoving(null)}
        />
      ) : null}
      {review ? <RelatedMessagesSheet items={review.items} words={words} onMove={(items) => move(review.root, items, false)} onClose={() => setReview(null)} /> : null}
    </>
  )

  return { canMove: canMoveMessage, open: setMoving, sheets }
}

function MessageLine({ message, words }: { message: MessageRecord; words: Words }) {
  return (
    <View className="flex-1 gap-0.5">
      <Text numberOfLines={1} className="font-noto-semibold text-[13px]">
        {words.authorOf(message)}
      </Text>
      <Text numberOfLines={2} className="text-[14px] leading-[19px] text-foreground/85">
        {words.text(message.body) || (message.sticker ? 'Sticker' : 'Sent a file')}
      </Text>
    </View>
  )
}

function MoveToThreadSheet({ moving, targets, words, onPick, onClose }: { moving: MessageRecord; targets: MessageRecord[]; words: Words; onPick: (target: MessageRecord) => Promise<boolean>; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  return (
    <FormSheet visible title="Move to thread" description="The message becomes a reply in the thread of the message you choose." onClose={() => (busy ? undefined : onClose())}>
      <View className="border-l-4 border-muted-foreground/40 pl-3">
        <MessageLine message={moving} words={words} />
      </View>
      <View>
        {targets.length === 0 ? <Text className="text-[14px] p-2 text-muted-foreground">No messages to move into.</Text> : null}
        {targets.map((target) => (
          <Pressable
            key={target.id}
            accessibilityRole="button"
            accessibilityLabel={`${words.authorOf(target)}: ${words.text(target.body)}`}
            disabled={busy}
            onPress={() => {
              setBusy(true)
              void onPick(target).then(() => setBusy(false))
            }}
            className="flex-row items-center gap-2 px-2 py-2.5 rounded-md active:bg-muted/80"
          >
            <MessageLine message={target} words={words} />
          </Pressable>
        ))}
      </View>
    </FormSheet>
  )
}

/** A checkbox's box: ticked, partly (a dash: some ticked), or empty. */
function Tick({ checked, partly = false }: { checked: boolean; partly?: boolean }) {
  const { colors } = useTheme()
  const filled = checked || partly
  return (
    <View className={`size-4.5 rounded-[5px] border items-center justify-center ${filled ? 'border-primary bg-primary' : 'border-input'}`}>
      {checked ? <Icon name="check" size={12} color={colors.primaryForeground} /> : partly ? <View className="h-0.5 w-2 rounded-full bg-primary-foreground" /> : null}
    </View>
  )
}

function RelatedMessagesSheet({ items, words, onMove, onClose }: { items: MessageRecord[]; words: Words; onMove: (items: MessageRecord[]) => Promise<boolean>; onClose: () => void }) {
  const [unticked, setUnticked] = useState<ReadonlySet<string>>(() => new Set())
  const [busy, setBusy] = useState(false)
  const chosen = items.filter((item) => !unticked.has(item.id))
  return (
    <FormSheet
      visible
      title="Related messages"
      description="These messages look like part of the thread. Choose the ones to move into it."
      submitLabel={`Move ${chosen.length}`}
      canSubmit={chosen.length > 0}
      busy={busy}
      onSubmit={() => {
        setBusy(true)
        void onMove(chosen).then((moved) => {
          setBusy(false)
          if (moved) onClose()
        })
      }}
      onClose={() => (busy ? undefined : onClose())}
    >
      <View>
        {items.length > 1 ? (
          <Pressable
            accessibilityRole="checkbox"
            accessibilityState={{ checked: chosen.length === items.length }}
            onPress={() => setUnticked(chosen.length === items.length ? new Set(items.map((item) => item.id)) : new Set())}
            className="flex-row items-center gap-3 px-2 py-2.5 border-b border-border"
          >
            <Tick checked={chosen.length === items.length} partly={chosen.length > 0} />
            <Text className="font-noto-semibold text-[14px]">Select all</Text>
          </Pressable>
        ) : null}
        {items.map((item) => {
          const checked = !unticked.has(item.id)
          return (
            <Pressable
              key={item.id}
              accessibilityRole="checkbox"
              accessibilityState={{ checked }}
              accessibilityLabel={`${words.authorOf(item)}: ${words.text(item.body)}`}
              onPress={() =>
                setUnticked((current) => {
                  const next = new Set(current)
                  if (checked) next.add(item.id)
                  else next.delete(item.id)
                  return next
                })
              }
              className="flex-row items-center gap-3 px-2 py-2.5 rounded-md active:bg-muted/80"
            >
              <Tick checked={checked} />
              <MessageLine message={item} words={words} />
            </Pressable>
          )
        })}
      </View>
    </FormSheet>
  )
}
