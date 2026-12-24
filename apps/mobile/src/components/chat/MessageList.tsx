import { useQueryClient } from '@tanstack/react-query'
import { applyChatActions, applyChatEvents, chatQueryKeys } from '../../chat-cache'
import { router } from 'expo-router'
import { type ReactElement, useEffect, useMemo, useRef, useState } from 'react'
import { FlatList, Pressable, View } from 'react-native'

import { authorName, decodeMentions, hasReaction, isImage, type MessageAction, messageActions, type MessageRow, type Person, quickReactions, type ThreadPages, quoteJump, toggleReaction, upsertThreadMessage } from '../../data/chat'
import * as chat from '../../data/chat-api'
import { dayLabel } from '../../data/format'
import { copyText } from '../../data/copy'
import { markdownToText } from '../../data/markdown'
import { sheetAction } from '../../data/sheet-action'
import { markTaskIds } from '../../data/task-links'
import type { MessageRecord } from '../../data/orbit'
import { confirmAction, showError, useChatWrite, useCustomEmoji, useIsBlocked, useIsChatAdmin, useSetBlocked } from '../../hooks/chat'

import { messageLink, taskTitleFromMessage } from '../../data/forward'
import { useIsGuest, useOrbit } from '../../orbit-context'
import { useConversations, useMembers, usePeople, useProjects } from '../../queries'
import { type IconName, Spinner, Text } from '../../ui'
import { NewTaskDialog, type NewTaskDefaults } from '../NewTaskDialog'
import type { ComposerState, PendingMessage } from './Composer'
import { Emoji, EmojiPicker } from './EmojiPicker'
import { ForwardSheet } from './ForwardSheet'
import { ReceiptMark } from './ReceiptMark'
import { ImageGallery, type MessageHandlers, MessageItem } from './Message'
import { ReportSheet } from './Safety'
import { SelectTextSheet } from './SelectTextSheet'
import { ActionSheet, type SheetItem } from './Sheet'
import { useThreadMove } from './ThreadMoveSheets'

export type ListRow = MessageRow | { type: 'pending'; key: string; pending: PendingMessage }

/**
 * Names, pictures and shown text for message rows: members by id, mentions decoded, markdown flattened. `linked` keeps
 * the markdown (`MarkdownBlocks`) and marks the task identifiers of the projects the reader sees (a guest sees none).
 */
export function useMessageText() {
  const people = usePeople()
  const members = useMembers().data
  const conversations = useConversations()
  const channels: Person[] = useMemo(() => (conversations.data ?? []).map((item) => ({ id: item.id, name: item.name })), [conversations.data])
  const guest = useIsGuest()
  const projects = useProjects(!guest).data
  const taskKeys = useMemo(() => (projects ?? []).map((project) => project.key), [projects])
  const nameOf = (userId: string) => people.find((person) => person.id === userId)?.name ?? 'Unknown'
  return {
    nameOf,
    /** The name a message shows: an integration's message names the integration, not the member who set it up. */
    authorOf: (message: Parameters<typeof authorName>[0]) => authorName(message, nameOf),
    pictureOf: (userId: string) => members?.find((member) => member.user_id === userId)?.avatar_url ?? null,
    text: (body: string) => markdownToText(decodeMentions(body, people, channels)),
    /** The text Copy text and Select text give: mentions as names, links with their address. */
    copyable: (body: string) => markdownToText(decodeMentions(body, people, channels), { urls: true }),
    linked: (body: string) => decodeMentions(markTaskIds(body, taskKeys), people, channels, true),
  }
}

const ACTION_LOOK: Record<MessageAction, { label: string; icon: IconName; destructive?: boolean }> = {
  reply: { label: 'Reply', icon: 'reply' },
  thread: { label: 'Reply in thread', icon: 'messages2' },
  forward: { label: 'Forward', icon: 'forward' },
  link: { label: 'Copy link', icon: 'link2' },
  task: { label: 'Create task', icon: 'tasks' },
  copy: { label: 'Copy text', icon: 'copy' },
  select: { label: 'Select text', icon: 'text' },
  pin: { label: 'Pin', icon: 'pin' },
  unpin: { label: 'Unpin', icon: 'pinOff' },
  unread: { label: 'Mark as unread', icon: 'unread' },
  move: { label: 'Move to thread…', icon: 'messages2' },
  report: { label: 'Report', icon: 'flag' },
  block: { label: 'Block', icon: 'shieldCross', destructive: true },
  unblock: { label: 'Unblock', icon: 'unlock' },
  edit: { label: 'Edit', icon: 'edit' },
  delete: { label: 'Delete', icon: 'trash', destructive: true },
}

// Wait until the action sheet has slid away: iOS drops a focus while a Modal is still on screen, and the web's Modal
// takes the focus back.
const AFTER_SHEET = 350

/**
 * The long-press sheet of a message and the reaction picker: quick reactions first, then the web's actions. Reactions
 * show at once and roll back when the server refuses them.
 */
export function useMessageSheet({ inThread, composer, loaded, onMarkedUnread }: { inThread: boolean; composer: ComposerState | null; loaded: readonly MessageRecord[]; onMarkedUnread?: () => void }) {
  const { user, workspaceId, client, session } = useOrbit()
  const queryClient = useQueryClient()
  const guest = useIsGuest()
  const moderator = useIsChatAdmin()
  const run = useChatWrite()
  const words = useMessageText()
  const [selected, setSelected] = useState<MessageRecord | null>(null)
  const conversations = useConversations().data
  const channelCreator = (message: MessageRecord) => {
    const conversation = conversations?.find((item) => item.id === message.conversation_id)
    return conversation !== undefined && conversation.kind !== 'dm' && conversation.created_by === user.id
  }
  const [picking, setPicking] = useState<MessageRecord | null>(null)
  const [afterSheet] = useState(sheetAction)
  const customEmoji = useCustomEmoji()
  const [forwarding, setForwarding] = useState<MessageRecord | null>(null)
  const [newTask, setNewTask] = useState<NewTaskDefaults | null>(null)
  const [reporting, setReporting] = useState<MessageRecord | null>(null)
  const [selecting, setSelecting] = useState<string | null>(null)
  const isBlocked = useIsBlocked()
  const setBlocked = useSetBlocked()
  const threadMove = useThreadMove(loaded, words)

  const put = (message: MessageRecord) => {
    applyChatActions(queryClient, workspaceId, [{ kind: 'upsert-message', conversationId: message.conversation_id, message }])
    const rootId = message.thread_root_id ?? message.id
    queryClient.setQueryData<ThreadPages>(chatQueryKeys.thread(workspaceId, rootId), (data) => data && upsertThreadMessage(data, message))
  }

  const react = (message: MessageRecord, emoji: string) => {
    const on = !hasReaction(message, emoji, user.id)
    put(toggleReaction(message, emoji, user.id))
    chat.react(client, workspaceId, message.id, emoji, on).then(
      ({ result, events }) => {
        applyChatEvents(queryClient, workspaceId, events)
        put(result)
      },
      (error) => {
        put(message)
        showError('Could not update the reaction', error)
      },
    )
  }

  const remove = async (message: MessageRecord) => {
    const confirmed = await confirmAction('Delete message?', message.reply_count > 0 ? 'The replies stay in the thread. This cannot be undone.' : 'This cannot be undone.', 'Delete')
    if (confirmed) await run('Could not delete the message', (client, workspaceId) => chat.deleteMessage(client, workspaceId, message.id))
  }

  /** The web's "Create task": the first line as the title, a link back to the message in the description. */
  const createTask = (message: MessageRecord) => {
    const source = conversations?.find((item) => item.id === message.conversation_id)
    const where = source && source.kind !== 'dm' ? `a message in #${source.name}` : 'a direct message'
    setNewTask({ title: taskTitleFromMessage(words.text(message.body)), description: `Created from [${where}](${messageLink(session.server, message)}).` })
  }

  const runAction = (action: MessageAction, message: MessageRecord) => {
    switch (action) {
      case 'reply':
        return composer?.reply(message, AFTER_SHEET)
      case 'thread':
        return router.push(`/chat/thread/${message.thread_root_id ?? message.id}`)
      case 'forward':
        return setForwarding(message)
      case 'link':
        return void copyText(messageLink(session.server, message), 'Link copied')
      case 'task':
        return createTask(message)
      case 'copy':
        return void copyText(words.copyable(message.body), 'Text copied')
      case 'select':
        return setSelecting(words.copyable(message.body))
      case 'pin':
      case 'unpin':
        return void run(action === 'pin' ? 'Could not pin the message' : 'Could not unpin the message', (client, workspaceId) => chat.setPinned(client, workspaceId, message.id, action === 'pin'))
      case 'unread':
        onMarkedUnread?.()
        return void run('Could not mark as unread', (client, workspaceId) => chat.markUnread(client, workspaceId, message.id))
      case 'move':
        return threadMove.open(message)
      case 'report':
        return setReporting(message)
      case 'block':
      case 'unblock':
        return void setBlocked({ id: message.author_id, name: words.nameOf(message.author_id) }, action === 'block')
      case 'edit':
        return composer?.edit(message, AFTER_SHEET)
      case 'delete':
        return void remove(message)
    }
  }

  const items: SheetItem[] = selected
    ? messageActions(selected, user.id, moderator, { inThread, canWrite: composer !== null, channelCreator: channelCreator(selected), canCreateTask: !guest, authorBlocked: isBlocked(selected.author_id), canMove: threadMove.canMove(selected) }).map((action) => ({ key: action, ...ACTION_LOOK[action], onPress: () => runAction(action, selected) }))
    : []
  const quick = quickReactions(loaded, user.id, customEmoji, 5)

  const sheet = (
    <>
      <ActionSheet
        visible={selected !== null}
        items={items}
        onClose={() => setSelected(null)}
        onClosed={afterSheet.closed}
        header={
          selected && !selected.deleted && selected.kind === 'message' ? (
            <QuickReactions
              emojis={quick}
              onReact={(emoji) => {
                react(selected, emoji)
                setSelected(null)
              }}
              onMore={() => {
                // the picker is a Modal too: iOS does not present it while this sheet is still closing, and its
                // invisible Modal then blocked every touch
                const message = selected
                afterSheet.hold(() => setPicking(message))
                setSelected(null)
              }}
            />
          ) : undefined
        }
      />
      <EmojiPicker visible={picking !== null} onPick={(emoji) => picking && react(picking, emoji)} onClose={() => setPicking(null)} />
      {forwarding ? <ForwardSheet message={forwarding} preview={words.text(forwarding.body)} onClose={() => setForwarding(null)} /> : null}
      {newTask ? <NewTaskDialog defaults={newTask} onClose={() => setNewTask(null)} /> : null}
      <ReportSheet message={reporting} onClose={() => setReporting(null)} />
      <SelectTextSheet text={selecting} onClose={() => setSelecting(null)} />
      {threadMove.sheets}
    </>
  )

  const handlers: MessageHandlers = {
    ...words,
    onLongPress: (message) => {
      if (message.kind === 'message') setSelected(message)
    },
    onReact: react,
    onSwipeReply: composer ? (message) => composer.reply(message) : undefined,
    onAddReaction: setPicking,
    onOpenThread: inThread ? undefined : (message) => router.push(`/chat/thread/${message.id}`),
    // `MessageList` scrolls to a loaded message itself; this loads around one that is not (or opens its thread)
    onOpenQuoted: (message) => {
      const jump = quoteJump(message, inThread)
      if (!jump) return
      if (jump.threadRootId) router.push(`/chat/thread/${jump.threadRootId}?message=${jump.messageId}`)
      else if (inThread) router.setParams({ message: jump.messageId })
      else router.setParams({ message: jump.messageId, m: undefined })
    },
    isBlocked,
  }

  return { sheet, handlers }
}

function QuickReactions({ emojis, onReact, onMore }: { emojis: string[]; onReact: (emoji: string) => void; onMore: () => void }) {
  return (
    <View className="flex-row justify-around gap-2 px-2 pt-1 pb-3 border-b border-border">
      {emojis.map((emoji) => (
        <Pressable key={emoji} accessibilityRole="button" accessibilityLabel={`React with ${emoji}`} onPress={() => onReact(emoji)} className="size-11 items-center justify-center rounded-full bg-secondary active:bg-muted">
          <Emoji value={emoji} size={24} />
        </Pressable>
      ))}
      <Pressable accessibilityRole="button" accessibilityLabel="More reactions" onPress={onMore} className="size-11 items-center justify-center rounded-full bg-secondary active:bg-muted">
        <Text className="text-[20px] text-muted-foreground">+</Text>
      </Pressable>
    </View>
  )
}

function DayChip({ label }: { label: string }) {
  return (
    <View accessibilityRole="header" accessibilityLabel={label} className="items-center py-2">
      <View className="px-3 py-0.5 rounded-full border border-border bg-card">
        <Text className="font-noto-medium text-[12px] leading-[16px] text-muted-foreground">{label}</Text>
      </View>
    </View>
  )
}

/**
 * The messages, newest at the bottom (an inverted list: `rows` come newest first). Reaching the top loads older pages;
 * reaching the bottom loads newer ones when the list does not start at the present (a search result).
 */
export function MessageList({
  rows,
  handlers,
  highlightedId,
  loadingOlder,
  loadingNewer,
  onOlder,
  onNewer,
  start,
  startId,
  end,
  fromTop = false,
}: {
  rows: readonly ListRow[]
  handlers: MessageHandlers
  highlightedId?: string
  loadingOlder: boolean
  loadingNewer?: boolean
  onOlder: () => void
  onNewer?: () => void
  /** Above the oldest message: the conversation start or the thread root. */
  start?: ReactElement
  /** The message that `start` shows (the thread root), so a jump to it scrolls to the top. */
  startId?: string
  /** Under the newest message. */
  end?: ReactElement
  /** A short list sits at the top (a thread), not at the composer. */
  fromTop?: boolean
}) {
  const list = useRef<FlatList<ListRow>>(null)
  const highlightIndex = highlightedId ? rows.findIndex((row) => row.type === 'message' && row.message.id === highlightedId) : -1
  // A new `highlightedId` while the list is open (a tapped quote, a pin): bring it into view. The one it opens with is
  // `initialScrollIndex`.
  const shown = useRef(highlightIndex > 0 ? highlightedId : undefined)
  useEffect(() => {
    if (!highlightedId || shown.current === highlightedId) return
    if (highlightIndex >= 0) list.current?.scrollToIndex({ index: highlightIndex, viewPosition: 0.5, animated: true })
    // the list is flipped: its end is the top, where `start` is
    else if (highlightedId === startId) setTimeout(() => list.current?.scrollToEnd({ animated: true }), 50)
    else return
    shown.current = highlightedId
  }, [highlightedId, highlightIndex, startId])
  // A quoted message that is already loaded: scroll to it and mark it for a moment.
  const [flash, setFlash] = useState<string | null>(null)
  useEffect(() => {
    if (!flash) return
    const timer = setTimeout(() => setFlash(null), 2000)
    return () => clearTimeout(timer)
  }, [flash])
  const newestPendingKey = rows.find((row) => row.type === 'pending')?.key
  const shownHandlers: MessageHandlers = {
    ...handlers,
    onOpenQuoted: handlers.onOpenQuoted
      ? (message) => {
          const index = rows.findIndex((row) => row.type === 'message' && row.message.id === message.reply_to_id)
          if (index >= 0) {
            list.current?.scrollToIndex({ index, viewPosition: 0.5, animated: true })
            setFlash(message.reply_to_id)
            return
          }
          // not loaded here: the screen loads around it (or opens its thread); the thread root is `start`
          handlers.onOpenQuoted?.(message)
          if (message.reply_to_id === startId && start) list.current?.scrollToEnd({ animated: true })
        }
      : undefined,
  }
  // The images the viewer swipes through: those of the loaded messages, oldest first (`rows` come newest first).
  const images = [...rows]
    .reverse()
    .flatMap((row) =>
      row.type === 'message' && !row.message.deleted && (row.message.bot || !handlers.isBlocked(row.message.author_id))
        ? row.message.attachments.filter((file) => isImage(file) && !file.deleted)
        : [],
    )
  return (
    <ImageGallery images={images}>
      <FlatList
        ref={list}
        inverted
        data={rows}
        extraData={flash}
        keyExtractor={(row) => row.key}
        keyboardShouldPersistTaps="handled"
        keyboardDismissMode="interactive"
        // the list is flipped: `flex-end` is the top of the screen
        contentContainerClassName={`pt-3 ${fromTop ? 'grow justify-end' : ''}`}
        initialScrollIndex={highlightIndex > 0 ? highlightIndex : undefined}
        onScrollToIndexFailed={({ index, averageItemLength }) => {
          list.current?.scrollToOffset({ offset: index * averageItemLength, animated: false })
          setTimeout(() => list.current?.scrollToIndex({ index, viewPosition: 0.5, animated: false }), 100)
        }}
        onEndReached={onOlder}
        onEndReachedThreshold={0.5}
        onStartReached={onNewer}
        onStartReachedThreshold={0.5}
        ListHeaderComponent={loadingNewer ? <View className="p-4"><Spinner /></View> : end}
        ListFooterComponent={loadingOlder ? <View className="p-4"><Spinner /></View> : start}
        renderItem={({ item }) => {
          if (item.type === 'day') return <DayChip label={dayLabel(item.at)} />
          // the list is inverted: the first pending row is the newest message, the only one with the Sending circle
          if (item.type === 'pending') return <PendingRow pending={item.pending} text={handlers.text} sending={handlers.receipts !== undefined && item.key === newestPendingKey} />
          return <MessageItem message={item.message} groupStart={item.groupStart} highlighted={item.message.id === highlightedId || item.message.id === flash} handlers={shownHandlers} />
        }}
      />
    </ImageGallery>
  )
}

/** `sending`: the conversation shows read receipts, so the row ends in the hollow "Sending" circle. */
function PendingRow({ pending, text, sending }: { pending: PendingMessage; text: (body: string) => string; sending: boolean }) {
  return (
    <View className="flex-row gap-2 pr-3 pl-12.5 py-0.5">
      <View className="flex-1 min-w-0 opacity-50">
        {pending.body ? <Text className="text-[14px] leading-[21px]">{text(pending.body)}</Text> : null}
        {pending.files > 0 ? <Text className="text-[12px] text-muted-foreground">Sending {pending.files === 1 ? '1 file' : `${pending.files} files`}…</Text> : null}
      </View>
      {sending ? <ReceiptMark view={{ status: 'sending', seenBy: [], total: 1 }} nameOf={() => ''} /> : null}
    </View>
  )
}
