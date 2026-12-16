import { latestOwnMessageId } from '@orbit/api/readReceipts'
import { useQueryClient } from '@tanstack/react-query'
import { applyChatEvents } from '../../chat-cache'
import { router, useLocalSearchParams } from 'expo-router'
import { useEffect, useMemo, useState } from 'react'
import { View } from 'react-native'

import { AddPeopleSheet } from '../../components/chat/ChannelSheets'
import { Composer, useComposer } from '../../components/chat/Composer'
import { ConversationOptions } from '../../components/chat/ConversationOptions'
import { HuddleBar, HuddleButton } from '../../components/chat/Huddle'
import { PinnedBar } from '../../components/chat/PinnedBar'
import { type ListRow, MessageList, useMessageSheet } from '../../components/chat/MessageList'
import { buildMessageRows, conversationPermissions, conversationTitle, dmWithUnavailableAgent, hasGuests, UNAVAILABLE_AGENT_NOTICE } from '../../data/chat'
import * as chat from '../../data/chat-api'
import { fullDate, timeOfDay } from '../../data/format'
import type { ConversationRecord } from '../../data/orbit'
import { useChatWrite, useIsChatAdmin, useMessages } from '../../hooks/chat'
import { huddles, huddlesSupported } from '../../huddle'
import { useItemVisit } from '../../hooks/search'
import { useIsGuest, useOrbit } from '../../orbit-context'
import { useReceipts } from '../../hooks/receipts'
import { useChatStates, useConversations, useMembers, usePeople } from '../../queries'
import { useTheme } from '../../theme'
import { Avatar, Button, ErrorView, Icon, IconButton, KeyboardView, LoadingView, SafeAreaView, Text } from '../../ui'
import { ChatColorScope } from '../../components/chat/ChatColorScope'

/**
 * A conversation on a phone, painted on the card surface like the web. `?message=` opens it around that message (a
 * search result) with the message marked; "Jump to present" goes back to the newest.
 */
export default function ConversationScreen() {
  return (
    <ChatColorScope surface="page">
      <ConversationScreenContent />
    </ChatColorScope>
  )
}

function ConversationScreenContent() {
  // `?m=` is the web's form ("Copy link", a link that opens the app)
  const params = useLocalSearchParams<{ id: string; message?: string; m?: string; huddle?: string }>()
  const { id } = params
  const around = params.message ?? params.m
  const { client, workspaceId, user } = useOrbit()
  // A notification of a new huddle opens the conversation with the Join card: the microphone opens only after the tap.
  const askedIn = params.huddle === 'join'
  useEffect(() => {
    if (!askedIn) return
    if (huddlesSupported()) huddles(client).invite({ workspaceId, conversationId: id })
    router.setParams({ huddle: undefined })
  }, [askedIn, client, id, workspaceId])
  useItemVisit('conversation', id)
  const queryClient = useQueryClient()
  const { colors } = useTheme()
  const guest = useIsGuest()
  const people = usePeople()
  const members = useMembers().data
  const conversations = useConversations()
  const states = useChatStates()
  const admin = useIsChatAdmin()
  const run = useChatWrite()
  const [options, setOptions] = useState(false)
  const [addPeople, setAddPeople] = useState(false)
  /** After "Mark as unread" the open conversation stops reading itself until a new message arrives. */
  const [readPausedAt, setReadPausedAt] = useState<string | null>(null)

  const messages = useMessages(id, around)
  const composer = useComposer(id, null)
  const conversation = conversations.data?.find((item) => item.id === id)
  const loaded = useMemo(() => messages.data?.pages.flatMap((page) => page.items) ?? [], [messages.data])
  const member = conversation?.member_ids.includes(user.id) ?? false
  // the composer shows: swipe, Reply and Edit quote or fill it
  const canWrite = member && conversation?.archived === false && !dmWithUnavailableAgent(conversation, people, user.id)
  const { sheet, handlers: sheetHandlers } = useMessageSheet({ inThread: false, composer: canWrite ? composer : null, loaded, onMarkedUnread: () => setReadPausedAt(loaded.at(-1)?.id ?? '') })
  // Read receipts (DMs and group DMs): only the user's latest own message shows Sent, Delivered or Seen; while one is
  // still sending, that pending row shows the Sending circle instead.
  const receipts = useReceipts(id, conversation?.kind === 'dm' && !conversation.self_dm).data
  const latestOwnId = useMemo(
    () => latestOwnMessageId(loaded, (message) => message.kind === 'message' && !message.deleted && !message.bot && message.author_id === user.id),
    [loaded, user.id],
  )
  const handlers = receipts?.enabled ? { ...sheetHandlers, receipts: { data: receipts, messageId: composer.pending.length > 0 ? null : latestOwnId } } : sheetHandlers
  const rows: ListRow[] = useMemo(
    () => [
      ...composer.pending
        // the live echo can arrive before the response: then the message is already in the list
        .filter((item) => !loaded.some((message) => message.nonce === item.nonce))
        .map((item): ListRow => ({ type: 'pending', key: item.nonce, pending: item }))
        .reverse(),
      ...buildMessageRows(loaded).reverse(),
    ],
    [loaded, composer.pending],
  )

  // Read up to the newest message when the conversation opens and whenever a new one arrives while it is open.
  const atPresent = messages.data !== undefined && !messages.hasNextPage
  const newestId = atPresent ? loaded.at(-1)?.id : undefined
  const lastReadId = states.data?.find((state) => state.conversation_id === id)?.last_read_message_id
  useEffect(() => {
    if (!newestId || newestId === lastReadId || newestId === readPausedAt) return
    chat.markRead(client, workspaceId, id).then(
      ({ events }) => applyChatEvents(queryClient, workspaceId, events),
      () => undefined,
    )
  }, [client, id, lastReadId, newestId, queryClient, readPausedAt, workspaceId])

  const name = conversation ? conversationTitle(conversation, people, user.id) : ''
  const dmPeer = conversation?.kind === 'dm' ? (conversation.member_ids.find((member) => member !== user.id) ?? user.id) : null
  const placeholder = conversation ? `Message ${conversation.kind === 'dm' ? name : `#${name}`}` : 'Message'
  const permissions = conversation ? conversationPermissions(conversation, user.id, admin) : null
  const back = () => (router.canGoBack() ? router.back() : router.navigate('/chat'))

  return (
    <SafeAreaView edges={['top', 'left', 'right', 'bottom']} className="flex-1 bg-card">
      <View className="h-12 flex-row items-center gap-1 px-2">
        <IconButton icon="back" label="Back to chat" size={32} iconSize={20} color={colors.mutedForeground} onPress={back} />
        <View className="flex-1 flex-row items-center gap-2 min-w-0">
          {dmPeer ? <Avatar id={dmPeer} name={name} size={20} /> : <Icon name={conversation?.kind === 'private' ? 'lock' : 'hashtag'} size={18} color={colors.mutedForeground} />}
          <Text numberOfLines={1} className="font-noto-semibold text-[14px] shrink">
            {name}
          </Text>
        </View>
        <View className="flex-row gap-0.5">
          {conversation && member ? <HuddleButton conversation={conversation} /> : null}
          <IconButton icon="search" label="Search" size={32} iconSize={20} color={colors.mutedForeground} onPress={() => router.push(`/chat/${id}/search`)} />
          <IconButton icon="people" label="Members" size={32} iconSize={20} color={colors.mutedForeground} onPress={() => router.push(`/chat/${id}/members`)} />
          <IconButton icon="more" label={`Options for ${name}`} size={32} iconSize={20} color={colors.mutedForeground} disabled={!conversation} onPress={() => setOptions(true)} />
        </View>
      </View>
      {conversation ? <PinnedBar key={id} conversationId={id} /> : null}
      {/* the huddle of this app, or the Join card of the huddle a notification named */}
      <HuddleBar />
      <KeyboardView className="flex-1">
        {!messages.data ? (
          messages.isError ? (
            <ErrorView error={messages.error} onRetry={() => void messages.refetch()} />
          ) : (
            <LoadingView />
          )
        ) : (
          <MessageList
            rows={rows}
            handlers={handlers}
            highlightedId={around}
            loadingOlder={messages.isFetchingPreviousPage}
            loadingNewer={messages.isFetchingNextPage}
            onOlder={() => {
              if (messages.hasPreviousPage && !messages.isFetchingPreviousPage) void messages.fetchPreviousPage()
            }}
            onNewer={() => {
              if (messages.hasNextPage && !messages.isFetchingNextPage) void messages.fetchNextPage()
            }}
            start={
              !messages.hasPreviousPage && conversation ? (
                <ConversationStart conversation={conversation} title={name} creator={handlers.nameOf(conversation.created_by)} hasGuests={hasGuests(conversation, members ?? [])} onAddPeople={permissions?.canAddPeople && !guest ? () => setAddPeople(true) : undefined} />
              ) : undefined
            }
          />
        )}
        {around ? (
          <View className="items-center pt-1.5">
            <Button label="Jump to present" size="sm" variant="secondary" icon="arrowDown" onPress={() => router.setParams({ message: undefined, m: undefined })} />
          </View>
        ) : null}
        {!conversation ? null : conversation.archived ? (
          <Notice text="This channel is archived. Its messages stay searchable." />
        ) : dmWithUnavailableAgent(conversation, people, user.id) ? (
          <Notice text={UNAVAILABLE_AGENT_NOTICE} />
        ) : member ? (
          <Composer state={composer} placeholder={placeholder} nameOf={handlers.nameOf} />
        ) : (
          <View className="m-2 p-3 gap-2 items-center rounded-lg border border-border">
            <Text className="text-[14px] text-muted-foreground">You are viewing #{conversation.name}.</Text>
            <Button label="Join channel" onPress={() => void run('Could not join the channel', (client, workspaceId) => chat.joinChannel(client, workspaceId, conversation.id))} />
          </View>
        )}
      </KeyboardView>
      {sheet}
      {conversation ? <ConversationOptions conversation={conversation} title={name} placement="header" visible={options} onClose={() => setOptions(false)} /> : null}
      {addPeople && conversation ? <AddPeopleSheet conversation={conversation} onClose={() => setAddPeople(false)} /> : null}
    </SafeAreaView>
  )
}

function Notice({ text }: { text: string }) {
  return (
    <View className="m-2 p-3 rounded-lg bg-muted">
      <Text className="text-[13px] text-center text-muted-foreground">{text}</Text>
    </View>
  )
}

/** The block above the first message: who made the channel and when, and "Add people" for those who may. */
function ConversationStart({ conversation, title, creator, hasGuests, onAddPeople }: { conversation: ConversationRecord; title: string; creator: string; hasGuests: boolean; onAddPeople?: () => void }) {
  if (conversation.kind === 'dm') {
    return (
      <View className="px-3 pt-8 pb-4">
        <Text className="font-noto-semibold text-[16px] leading-[24px]">{conversation.self_dm ? 'This is your space' : `This is the start of your conversation with ${title}`}</Text>
      </View>
    )
  }
  return (
    <View className="px-3 pt-8 pb-4 gap-1 items-start">
      <Text className="font-noto-semibold text-[16px] leading-[24px]">This is the start of #{title}</Text>
      {conversation.topic ? <Text className="text-[14px] text-muted-foreground">{conversation.topic}</Text> : null}
      <Text className="text-[12px] leading-[16px] text-muted-foreground">
        Created by <Text className="font-noto-medium text-[12px] leading-[16px] text-foreground/85">{creator}</Text> on {fullDate(conversation.created_at)}, {timeOfDay(conversation.created_at)}
      </Text>
      {/* the web shows "Has guests" in the header; the phone's header has no room, so the start says it */}
      {hasGuests ? <Text className="text-[12px] leading-[16px] text-muted-foreground">This channel has guests: people from outside the workspace.</Text> : null}
      {onAddPeople ? (
        <View className="mt-2">
          <Button label="Add people" variant="outline" size="sm" icon="userAdd" onPress={onAddPeople} />
        </View>
      ) : null}
    </View>
  )
}
