import { useQueryClient } from '@tanstack/react-query'
import { applyChatEvents } from '../../../chat-cache'
import { router, useLocalSearchParams } from 'expo-router'
import { useEffect, useMemo } from 'react'
import { Alert, Platform, View } from 'react-native'

import { Composer, useComposer } from '../../../components/chat/Composer'
import { MessageItem } from '../../../components/chat/Message'
import { type ListRow, MessageList, useMessageSheet } from '../../../components/chat/MessageList'
import { buildMessageRows, conversationTitle, dmWithUnavailableAgent } from '../../../data/chat'
import * as chat from '../../../data/chat-api'
import { useStopThreadAgents, useThreadAgentFollowers } from '../../../hooks/agent'
import { showError, useChatWrite, useFollowedThreads, useThread, useThreadFollowsRoot } from '../../../hooks/chat'
import { useOrbit } from '../../../orbit-context'
import { useConversations, usePeople } from '../../../queries'
import { useTheme } from '../../../theme'
import { ErrorView, IconButton, KeyboardView, LoadingView, SafeAreaView, Text } from '../../../ui'
import { ChatColorScope } from '../../../components/chat/ChatColorScope'

/**
 * A thread in full view, as the web's `/chat/:id/thread/:messageId` on a phone: the root, its replies, and a composer
 * that replies in the thread (and can also send to the conversation). The bell follows or unfollows it.
 */
export default function ThreadScreen() {
  return (
    <ChatColorScope surface="page">
      <ThreadScreenContent />
    </ChatColorScope>
  )
}

function ThreadScreenContent() {
  // `?message=`: a reply to show (a search result), loaded and highlighted
  const { id: rootId, message: target } = useLocalSearchParams<{ id: string; message?: string }>()
  const { client, workspaceId, user } = useOrbit()
  const queryClient = useQueryClient()
  const { colors } = useTheme()
  const people = usePeople()
  const conversations = useConversations()
  const followed = useFollowedThreads()
  const run = useChatWrite()
  const thread = useThread(rootId)

  const root = thread.data?.pages.at(-1)?.root
  const conversationId = root?.conversation_id ?? ''
  const conversation = conversations.data?.find((item) => item.id === conversationId)
  const replies = useMemo(() => thread.data?.pages.flatMap((page) => page.items) ?? [], [thread.data])
  // the thread loads its newest replies: older pages come until the reply to show is there (the root: all of them)
  const targetLoaded = !target || (target === rootId ? !thread.hasPreviousPage : replies.some((reply) => reply.id === target))
  const seeking = !targetLoaded && thread.hasPreviousPage && !thread.isFetchPreviousPageError
  useEffect(() => {
    if (seeking && !thread.isFetchingPreviousPage) void thread.fetchPreviousPage()
  }, [seeking, thread])
  const composer = useComposer(conversationId, rootId)
  const member = conversation?.member_ids.includes(user.id) ?? false
  // the composer shows: swipe, Reply and Edit quote or fill it
  const canWrite = member && conversation?.archived === false && !dmWithUnavailableAgent(conversation, people, user.id)
  const { sheet, handlers } = useMessageSheet({ inThread: true, composer: canWrite ? composer : null, loaded: replies })
  useThreadFollowsRoot(root)
  // agents that follow the thread answer replies without a mention; the header can stop them
  const agentsFollow = (useThreadAgentFollowers(rootId, root?.reply_count ?? 0).data?.length ?? 0) > 0
  const stopAgents = useStopThreadAgents(rootId)

  const state = followed.data?.find((item) => item.root.id === rootId)?.state ?? thread.data?.pages.at(-1)?.state ?? null
  const following = state?.following ?? false
  const unread = state?.unread_replies ?? 0
  const newestId = replies.at(-1)?.id
  useEffect(() => {
    if (!root || unread === 0) return
    chat.markThreadRead(client, workspaceId, rootId).then(
      ({ events }) => applyChatEvents(queryClient, workspaceId, events),
      () => undefined,
    )
  }, [client, newestId, queryClient, root, rootId, unread, workspaceId])

  const rows: ListRow[] = useMemo(
    () => [
      ...composer.pending
        .filter((item) => !replies.some((message) => message.nonce === item.nonce))
        .map((item): ListRow => ({ type: 'pending', key: item.nonce, pending: item }))
        .reverse(),
      ...buildMessageRows(replies).reverse(),
    ],
    [replies, composer.pending],
  )
  const title = conversation ? conversationTitle(conversation, people, user.id) : ''
  const where = conversation ? (conversation.kind === 'dm' ? title : `#${title}`) : ''

  return (
    <SafeAreaView edges={['top', 'left', 'right', 'bottom']} className="flex-1 bg-card">
      <View className="h-12 flex-row items-center gap-1 px-2">
        <IconButton icon="back" label="Back" size={32} iconSize={20} color={colors.mutedForeground} onPress={() => (router.canGoBack() ? router.back() : router.navigate(conversationId ? `/chat/${conversationId}` : '/chat'))} />
        <View className="flex-1 min-w-0">
          <Text numberOfLines={1} className="font-noto-semibold text-[14px] leading-[18px]">
            Thread
          </Text>
          {where ? (
            <Text numberOfLines={1} className="text-[12px] leading-[16px] text-muted-foreground">
              {where}
            </Text>
          ) : null}
        </View>
        <IconButton
          icon={following ? 'bell' : 'bellOff'}
          label={following ? 'Unfollow thread' : 'Follow thread'}
          size={32}
          iconSize={20}
          color={following ? colors.primary : colors.mutedForeground}
          disabled={!root}
          onPress={() => void run(following ? 'Could not unfollow the thread' : 'Could not follow the thread', (client, workspaceId) => chat.followThread(client, workspaceId, rootId, !following))}
        />
        {agentsFollow ? (
          <IconButton
            icon="pauseCircle"
            label="Stop agent replies in this thread"
            size={32}
            iconSize={20}
            color={colors.mutedForeground}
            disabled={stopAgents.isPending}
            onPress={() => {
              const stop = () => stopAgents.mutate(undefined, { onError: (error) => showError('Could not stop the agents', error) })
              const title = 'Stop agent replies in this thread?'
              const detail = 'Agents stop answering replies here until someone mentions one again.'
              if (Platform.OS === 'web') {
                if (window.confirm(`${title}\n\n${detail}`)) stop()
              } else Alert.alert(title, detail, [{ text: 'Cancel', style: 'cancel' }, { text: 'Stop', style: 'destructive', onPress: stop }])
            }}
          />
        ) : null}
        {conversationId ? <IconButton icon="chat" label={`Open ${where}`} size={32} iconSize={20} color={colors.mutedForeground} onPress={() => router.push(`/chat/${conversationId}?message=${rootId}`)} /> : null}
      </View>
      <KeyboardView className="flex-1">
        {!thread.data || !root || seeking ? (
          thread.isError ? (
            <ErrorView error={thread.error} onRetry={() => void thread.refetch()} />
          ) : (
            <LoadingView />
          )
        ) : (
          <MessageList
            rows={rows}
            handlers={handlers}
            highlightedId={target}
            startId={rootId}
            fromTop
            loadingOlder={thread.isFetchingPreviousPage}
            onOlder={() => {
              if (thread.hasPreviousPage && !thread.isFetchingPreviousPage) void thread.fetchPreviousPage()
            }}
            start={
              thread.hasPreviousPage ? undefined : (
                <View className="pt-2">
                  <MessageItem message={root} groupStart highlighted={target === rootId} handlers={handlers} />
                  <View className="flex-row items-center gap-2 px-3 pt-3 pb-1">
                    <Text className="font-noto-medium text-[12px] text-muted-foreground">
                      {root.reply_count} {root.reply_count === 1 ? 'reply' : 'replies'}
                    </Text>
                    <View className="flex-1 h-px bg-border" />
                  </View>
                </View>
              )
            }
          />
        )}
        {root && conversation && canWrite ? <Composer state={composer} placeholder="Reply…" nameOf={handlers.nameOf} alsoSendTo={conversation?.kind === 'dm' ? 'this conversation' : where} /> : null}
      </KeyboardView>
      {sheet}
    </SafeAreaView>
  )
}
