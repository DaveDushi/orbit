import { useMutation, useQueryClient } from '@tanstack/react-query'
import { type Href, router } from 'expo-router'
import { useState } from 'react'
import { Alert, FlatList, Pressable, RefreshControl, View } from 'react-native'

import { MenuButton } from '../../components/Drawer'
import { relativeTime } from '../../data/format'
import { isMention, notificationActor, notificationCopy, notificationLine, notificationTarget } from '../../data/inbox'
import { keys } from '../../data/keys'
import * as api from '../../data/orbit'
import type { NotificationRecord } from '../../data/orbit'
import { ActionSheet } from '../../components/chat/Sheet'
import { useOrbit } from '../../orbit-context'
import { useNotifications, usePages, usePeople } from '../../queries'
import { errorMessage } from '../../session-context'
import { useTheme } from '../../theme'
import { Avatar, Button, CountBadge, EmptyState, ErrorView, HeaderTitle, Icon, LoadingView, PaneHeader, SafeAreaView, Text } from '../../ui'

type Tab = 'all' | 'unread' | 'mentions'
const TABS: { value: Tab; label: string }[] = [
  { value: 'all', label: 'All' },
  { value: 'unread', label: 'Unread' },
  { value: 'mentions', label: 'Mentions' },
]

/** The web's Activity page: underline tabs and 56px rows. */
export default function ActivityScreen() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const { colors } = useTheme()
  const [tab, setTab] = useState<Tab>('all')
  const notifications = useNotifications()
  const people = usePeople()
  const pages = usePages()
  // both the list and the unread list live under this prefix
  const refreshInbox = () => queryClient.invalidateQueries({ queryKey: ['notifications', workspaceId] })

  const [menuFor, setMenuFor] = useState<NotificationRecord | null>(null)
  // the row turns read at once and comes back if the server refuses
  const markRead = useMutation({
    mutationFn: (id: string) => api.markNotificationRead(client, workspaceId, id),
    onMutate: async (id: string) => {
      await queryClient.cancelQueries({ queryKey: keys.notifications(workspaceId) })
      const before = queryClient.getQueriesData<NotificationRecord[]>({ queryKey: keys.notifications(workspaceId) })
      const now = new Date().toISOString()
      queryClient.setQueriesData<NotificationRecord[]>({ queryKey: keys.notifications(workspaceId) }, (list) => (Array.isArray(list) ? list.map((item) => (item.id === id ? { ...item, read_at: now } : item)) : list))
      return { before }
    },
    onError: (error, _id, context) => {
      for (const [key, data] of context?.before ?? []) queryClient.setQueryData(key, data)
      Alert.alert('Could not mark as read', errorMessage(error))
    },
    onSettled: refreshInbox,
  })
  const markAll = useMutation({
    mutationFn: () => api.markAllNotificationsRead(client, workspaceId),
    onSettled: refreshInbox,
    onError: (error) => Alert.alert('Could not mark all read', errorMessage(error)),
  })
  const all = notifications.data ?? []
  const unreadCount = all.filter((item) => !item.read_at).length
  const items = all.filter((item) => (tab === 'unread' ? !item.read_at : tab === 'mentions' ? isMention(item) : true))

  return (
    <SafeAreaView edges={['top', 'left', 'right']} className="flex-1 bg-background">
      <PaneHeader className="px-3">
        <MenuButton />
        <HeaderTitle>Activity</HeaderTitle>
        {unreadCount > 0 ? <CountBadge count={unreadCount} /> : null}
        <View className="flex-1" />
        <Button label={markAll.isPending ? 'Marking…' : 'Mark all read'} variant="ghost" disabled={unreadCount === 0 || markAll.isPending} onPress={() => markAll.mutate()} />
      </PaneHeader>
      <View accessibilityRole="tablist" className="min-h-10 flex-row items-end gap-1.5 px-3 border-b border-border">
        {TABS.map((item) => {
          const selected = item.value === tab
          return (
            <Pressable
              key={item.value}
              accessibilityRole="tab"
              accessibilityState={{ selected }}
              onPress={() => setTab(item.value)}
              className="h-[33px] justify-start pt-[5px]"
            >
              <Text className={`font-noto-medium text-[13px] px-2.5 ${selected ? 'text-foreground' : 'text-muted-foreground'}`}>{item.label}</Text>
              <View className={`absolute left-0 right-0 -bottom-px h-0.5 ${selected ? 'bg-foreground' : ''}`} />
            </Pressable>
          )
        })}
      </View>
      {!notifications.data ? (
        notifications.isError ? (
          <ErrorView error={notifications.error} onRetry={() => void notifications.refetch()} />
        ) : (
          <LoadingView />
        )
      ) : (
        <FlatList
          data={items}
          keyExtractor={(item) => item.id}
          contentContainerClassName={items.length === 0 ? 'grow' : undefined}
          refreshControl={<RefreshControl refreshing={notifications.isRefetching} onRefresh={() => void notifications.refetch()} tintColor={colors.mutedForeground} />}
          ListEmptyComponent={<EmptyState icon="inbox" title="You're all caught up" description="Assignments, mentions and tasks you follow appear here." />}
          renderItem={({ item }) => {
            const actor = notificationActor(item, people)
            const page = item.page_id ? pages.data?.find((entry) => entry.id === item.page_id) : undefined
            const copy = notificationCopy(item, page?.title, actor?.name)
            const unread = !item.read_at
            return (
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={`${unread ? 'Unread. ' : ''}${copy.title}`}
                onPress={() => {
                  if (unread) markRead.mutate(item.id)
                  const target = notificationTarget(item)
                  if (target) router.push(target as Href)
                }}
                // the web's hover "Mark as read": a long press on a phone
                onLongPress={unread ? () => setMenuFor(item) : undefined}
                accessibilityActions={unread ? [{ name: 'markRead', label: 'Mark as read' }] : undefined}
                onAccessibilityAction={(event) => {
                  if (event.nativeEvent.actionName === 'markRead') markRead.mutate(item.id)
                }}
                className="min-h-14 flex-row items-center gap-2.5 px-3 py-1.5 border-b border-border active:bg-muted"
              >
                <View className="w-2 items-center">{unread ? <View accessibilityLabel="Unread" className="size-2 rounded-full bg-primary" /> : null}</View>
                {actor?.id ? (
                  <Avatar id={actor.id} name={actor.name} size={28} />
                ) : item.kind.startsWith('github_') ? (
                  // who acted on GitHub has no Orbit account: a code glyph
                  <View className="size-7 rounded-full items-center justify-center bg-muted">
                    <Icon name="code" size={16} color={colors.mutedForeground} />
                  </View>
                ) : (
                  <View className="size-7 rounded-full items-center justify-center bg-muted">
                    <Text className="text-[14px] leading-[20px] text-muted-foreground">{(actor?.name ?? '?').charAt(0).toUpperCase()}</Text>
                  </View>
                )}
                <View className="flex-1 min-w-0 gap-0.5">
                  <Text numberOfLines={1} className={`text-[13px] leading-[18.5px] ${unread ? 'font-noto-semibold' : ''}`}>
                    {copy.title}
                  </Text>
                  <Text numberOfLines={1} className="text-[12px] leading-[16px] text-muted-foreground/70">
                    {notificationLine(item, copy.body, actor?.name)}
                  </Text>
                </View>
                <Text className="text-[12px] leading-[16px] text-muted-foreground/70">{relativeTime(item.created_at)}</Text>
              </Pressable>
            )
          }}
        />
      )}
      <ActionSheet
        visible={menuFor !== null}
        items={menuFor ? [{ key: 'read', label: 'Mark as read', icon: 'check', onPress: () => markRead.mutate(menuFor.id) }] : []}
        onClose={() => setMenuFor(null)}
      />
    </SafeAreaView>
  )
}
