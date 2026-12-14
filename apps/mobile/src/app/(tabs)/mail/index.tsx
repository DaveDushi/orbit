import type { MailLabel } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { router, useLocalSearchParams } from 'expo-router'
import { type ReactElement, useMemo, useState } from 'react'
import { Alert, FlatList, Pressable, ScrollView, View } from 'react-native'

import { MenuButton } from '../../../components/Drawer'
import { ThreadRow } from '../../../components/mail/ThreadRow'
import { UndoSendBar } from '../../../components/mail/UndoSendBar'
import { ActionSheet, type SheetAction } from '../../../components/settings/Dialog'
import { fullDate, relativeTime, timeOfDay } from '../../../data/format'
import { mailKeys } from '../../../data/keys'
import { groupThreads, listFilter, type ListEntry, parseTab, SEARCH_OPERATORS, searchTerms, shownTabs, TAB_INFO, threadActions, type MailTab, type ThreadChange } from '../../../data/mail'
import * as mail from '../../../data/mail-api'
import type { MailDraft, MailOutboundItem, MailThreadSummary } from '../../../data/mail-api'
import { htmlToText, recipientSummary, splitSignature } from '../../../data/mail-compose'
import { outboxStatus } from '../../../data/mail-status'
import { confirmAction } from '../../../hooks/chat'
import { refreshSendViews, useDrafts, useMailCounts, useMailMe, useMailSearch, useOutbound, useSendPolicy, useStartDraft, useThreads, useUpdateThread } from '../../../hooks/mail'
import { useOrbit } from '../../../orbit-context'
import { errorMessage } from '../../../session-context'
import { alpha, useTheme } from '../../../theme'
import { Button, EmptyState, ErrorView, Icon, IconButton, LoadingView, PaneHeader, PickerSheet, PullRefresh, SafeAreaView, Spinner, Text } from '../../../ui'
import { TextInput } from '../../../ui/scaled'

/**
 * The web's mail page at phone size: the mailbox (all, or one personal or shared mailbox), the search box, the
 * folder and label tabs, and the list of the open tab. `mailbox` and `label` are route params, so a push link or Back
 * keeps them.
 */
export default function MailScreen() {
  const params = useLocalSearchParams<{ tab?: string; mailbox?: string; label?: string }>()
  const tab = parseTab(params.tab)
  const { colors, scheme } = useTheme()
  const me = useMailMe()
  const counts = useMailCounts()
  const [unreadOnly, setUnreadOnly] = useState(false)
  const [typed, setTyped] = useState('')
  const [query, setQuery] = useState('')
  // the search box has the focus: empty, it lists the operators
  const [searchFocused, setSearchFocused] = useState(false)
  const [menu, setMenu] = useState<{ title?: string; actions: SheetAction[] } | null>(null)
  const [choosingMailbox, setChoosingMailbox] = useState(false)
  const update = useUpdateThread()
  const start = useStartDraft()
  const source = TAB_INFO[tab].source
  const searching = query.trim() !== ''
  const listed = listFilter(tab, { mailboxId: params.mailbox, labelId: params.label })
  const threadFilter = listed ? (unreadOnly ? { ...listed, unread: true } : listed) : {}
  const list = useThreads(threadFilter, !searching && listed !== null)
  // a search lists the newest first, or the most relevant
  const [relevant, setRelevant] = useState(false)
  const search = useMailSearch(query, relevant)
  // the words the results hold, marked in each row
  const terms = useMemo(() => (searching ? searchTerms(query) : undefined), [query, searching])
  const drafts = useDrafts()
  const outbox = useOutbound('outbox')
  const scheduled = useOutbound('scheduled', tab === 'scheduled')

  const mailboxes = me.data?.mailboxes ?? []
  const labels = useMemo(() => new Map((me.data?.labels ?? []).map((label): [string, MailLabel] => [label.id, label])), [me.data?.labels])
  const draftThreads = useMemo(() => new Set((drafts.data ?? []).flatMap((draft) => (draft.thread_id ? [draft.thread_id] : []))), [drafts.data])
  const showOutbox = (outbox.data?.length ?? 0) > 0 || tab === 'outbox'
  const mixed = mailboxes.length > 1 && !params.mailbox
  const mailboxName = (id: string) => (mixed ? mailboxes.find((mailbox) => mailbox.id === id)?.name : undefined)
  const inboxUnread = (mailboxId?: string) => (counts.data?.mailboxes ?? []).filter((entry) => !mailboxId || entry.mailbox_id === mailboxId).reduce((sum, entry) => sum + entry.inbox, 0)

  const resetSearch = () => {
    setQuery('')
    setTyped('')
    setUnreadOnly(false)
  }
  const selectTab = (next: MailTab) => {
    resetSearch()
    // a tab keeps the open mailbox and leaves the label, like the web's folders
    router.setParams({ tab: next === 'inbox' ? undefined : next, label: undefined })
  }
  const selectLabel = (labelId: string) => {
    resetSearch()
    router.setParams({ tab: undefined, label: labelId })
  }
  const change = (thread: MailThreadSummary, next: ThreadChange) =>
    update.mutate({ threadId: thread.id, change: next }, { onError: (error) => Alert.alert('The change could not be saved.', errorMessage(error)) })
  const rowMenu = (thread: MailThreadSummary) => {
    const actions = threadActions(thread.folder)
    setMenu({
      title: thread.subject || '(no subject)',
      actions: [
        { label: 'Reply', icon: 'reply', onPress: () => start.mutate({ mode: 'reply', threadId: thread.id }) },
        ...(actions.archive ? [{ label: actions.archive === 'archive' ? 'Archive' : 'Move to inbox', icon: actions.archive === 'archive' ? ('archive' as const) : ('directInbox' as const), onPress: () => change(thread, { folder: actions.archive === 'archive' ? 'archive' : 'inbox' }) }] : []),
        { label: thread.unread ? 'Mark as read' : 'Mark as unread', icon: thread.unread ? 'mail' : 'unread', onPress: () => change(thread, { read: thread.unread }) },
        { label: thread.starred ? 'Unstar' : 'Star', icon: 'star', onPress: () => change(thread, { starred: !thread.starred }) },
        ...(actions.spam ? [{ label: actions.spam === 'spam' ? 'Report spam' : 'Not spam', icon: 'shieldCross' as const, onPress: () => change(thread, { folder: actions.spam === 'spam' ? 'spam' : 'inbox' }) }] : []),
        actions.trash === 'trash'
          ? { label: 'Move to trash', icon: 'trash', destructive: true, onPress: () => change(thread, { folder: 'trash' }) }
          : { label: 'Restore', icon: 'undo', onPress: () => change(thread, { restore: true }) },
      ],
    })
  }

  const header = (title: string, onTitle?: () => void) => (
    <PaneHeader>
      <MenuButton />
      <Pressable accessibilityRole={onTitle ? 'button' : 'header'} accessibilityLabel={onTitle ? `Mailbox: ${title}` : title} accessibilityHint={onTitle ? 'Choose a mailbox' : undefined} disabled={!onTitle} onPress={onTitle} className="min-w-0 flex-1 flex-row items-center gap-1">
        <Text numberOfLines={1} className="shrink font-noto-semibold text-[13px]">
          {title}
        </Text>
        {onTitle ? <Icon name="chevronDown" size={13} color={alpha(colors.mutedForeground, 0.7)} /> : null}
      </Pressable>
      {onTitle ? <IconButton icon="edit" label="New message" size={32} iconSize={20} color={colors.mutedForeground} disabled={start.isPending} onPress={() => start.mutate({ mode: 'new' })} /> : null}
    </PaneHeader>
  )

  // no mailbox to read: an admin sets mail up on the web, a member asks for a mailbox
  if (me.data && mailboxes.length === 0) {
    return (
      <SafeAreaView edges={['top', 'left', 'right']} className="flex-1 bg-background">
        {header('Mail')}
        <EmptyState
          icon="mail"
          title={me.data.can_manage ? 'Set up mail' : 'No mailbox yet'}
          description={me.data.can_manage ? 'Add a domain and create mailboxes in Orbit on the web (Settings → Mail), and mail for your team arrives here.' : 'Ask an admin for a mailbox.'}
        />
      </SafeAreaView>
    )
  }
  if (!me.data) {
    return (
      <SafeAreaView edges={['top', 'left', 'right']} className="flex-1 bg-background">
        {header('Mail')}
        {me.isError ? <ErrorView error={me.error} onRetry={() => void me.refetch()} /> : <LoadingView />}
      </SafeAreaView>
    )
  }

  const label = params.label ? labels.get(params.label) : undefined
  const mailbox = params.mailbox ? mailboxes.find((entry) => entry.id === params.mailbox) : undefined
  const unreadCount =
    !searching && !params.label && (tab === 'inbox' || tab === 'spam')
      ? (counts.data?.mailboxes ?? []).filter((entry) => !params.mailbox || entry.mailbox_id === params.mailbox).reduce((sum, entry) => sum + entry[tab], 0)
      : 0
  const threadsShown = searching ? search : list
  const rows: MailThreadSummary[] = threadsShown.data ?? []
  const entries: ListEntry[] = groupThreads(rows, { sentView: tab === 'sent', grouped: !searching })
  const empty = searching
    ? { title: 'No results', description: 'Try other words, or fewer operators.' }
    : unreadOnly
      ? { title: 'No unread conversations', description: 'You have read everything here.' }
      : params.label
        ? { title: 'No conversations with this label', description: 'Add a label to a conversation to find it here.' }
        : TAB_INFO[tab].empty
  const showsThreads = searching || source.kind === 'threads' || Boolean(params.label)
  const sendQuery = params.label ? null : source.kind === 'drafts' ? drafts : source.kind === 'outbound' ? (source.view === 'outbox' ? outbox : scheduled) : null
  const chip = (key: string, text: string, active: boolean, onPress: () => void, dot?: string) => (
    <Pressable key={key} accessibilityRole="tab" aria-selected={active} onPress={onPress} className={`h-7 flex-row items-center gap-1.5 rounded-md px-2.5 ${active ? 'bg-primary/10' : 'active:bg-muted'}`}>
      {/* the label's own colour, from data */}
      {dot ? <View className="size-1.5 rounded-full" style={{ backgroundColor: dot }} /> : null}
      <Text className={`text-[13px] ${active ? 'text-primary' : 'text-muted-foreground'}`}>{text}</Text>
    </Pressable>
  )

  return (
    <SafeAreaView edges={['top', 'left', 'right']} className="flex-1 bg-background">
      {header(mailbox?.name ?? (mailboxes.length > 1 ? 'All mailboxes' : (mailboxes[0]?.name ?? 'Mail')), () => setChoosingMailbox(true))}
      <View className="border-b border-border px-3 py-2">
        <View className="h-8 flex-row items-center gap-2 rounded-lg border border-input pl-2.5 pr-1 dark:bg-input/30">
          <Icon name="search" size={14} color={colors.mutedForeground} />
          <TextInput
            value={typed}
            onChangeText={setTyped}
            onSubmitEditing={() => setQuery(typed)}
            placeholder="Search mail"
            placeholderTextColor={colors.mutedForeground}
            selectionColor={colors.primary}
            keyboardAppearance={scheme}
            returnKeyType="search"
            autoCapitalize="none"
            autoCorrect={false}
            accessibilityLabel="Search mail"
            onFocus={() => setSearchFocused(true)}
            onBlur={() => setSearchFocused(false)}
            className="flex-1 h-8 py-0 font-noto text-[16px] text-foreground"
          />
          {typed || query ? (
            <IconButton
              icon="close"
              label="Clear the search"
              onPress={() => {
                setTyped('')
                setQuery('')
              }}
            />
          ) : null}
        </View>
        {searchFocused && typed === '' ? (
          // the web's list of an empty box: a tap starts the query with the operator
          <View accessibilityLabel="Search operators" className="mt-1.5">
            {SEARCH_OPERATORS.map(([operator, hint]) => (
              <Pressable key={operator} accessibilityRole="button" accessibilityHint={hint} onPress={() => setTyped(operator.endsWith(':') ? operator : `${operator} `)} className="flex-row items-center gap-3 rounded-md px-1 py-1.5 active:bg-muted">
                <Text className="w-32 font-mono text-[12px] text-foreground">{operator}</Text>
                <Text numberOfLines={1} className="flex-1 text-[12px] text-muted-foreground">
                  {hint}
                </Text>
              </Pressable>
            ))}
          </View>
        ) : null}
      </View>
      {/* a fixed height: a horizontal ScrollView in a column grows to share the free height (react-native-web) */}
      <View className="h-10 border-b border-border">
      <ScrollView horizontal showsHorizontalScrollIndicator={false} keyboardShouldPersistTaps="handled" contentContainerClassName="items-center gap-1.5 px-3">
        {searching ? [false, true].map((option) => chip(String(option), option ? 'Relevant' : 'Newest', relevant === option, () => setRelevant(option))) : null}
        {shownTabs(showOutbox).map((entry) => chip(entry, TAB_INFO[entry].label, !searching && !params.label && entry === tab, () => selectTab(entry)))}
        {[...labels.values()].map((entry) => chip(`label:${entry.id}`, entry.name, !searching && params.label === entry.id, () => selectLabel(entry.id), entry.color))}
      </ScrollView>
      </View>
      {showsThreads && !searching ? (
        <View className="h-9 flex-row items-center gap-2 px-3">
          <Text className="flex-1 text-[12px] text-muted-foreground">{unreadCount > 0 ? `${unreadCount > 999 ? '999+' : unreadCount} unread` : ''}</Text>
          <View accessibilityRole="radiogroup" accessibilityLabel="Show" className="flex-row gap-1.5">
            {(['all', 'unread'] as const).map((value) => {
              const selected = (value === 'unread') === unreadOnly
              return (
                <Pressable key={value} accessibilityRole="radio" aria-checked={selected} onPress={() => setUnreadOnly(value === 'unread')} className={`h-6 justify-center rounded-md border border-input px-2 ${selected ? 'bg-muted' : 'active:bg-muted'}`}>
                  <Text className={`text-[12px] ${selected ? 'text-foreground' : 'text-muted-foreground'}`}>{value === 'all' ? 'All' : 'Unread'}</Text>
                </Pressable>
              )
            })}
          </View>
          <IconButton
            icon="more"
            label="List actions"
            color={alpha(colors.mutedForeground, 0.7)}
            onPress={() =>
              setMenu({
                actions: [{ label: 'Mark all shown as read', icon: 'checkCircle', disabled: !rows.some((thread) => thread.unread), onPress: () => rows.filter((thread) => thread.unread).forEach((thread) => change(thread, { read: true })) }],
              })
            }
          />
        </View>
      ) : null}
      <Notices mailboxes={mailboxes} />
      {showsThreads ? (
        !threadsShown.data ? (
          threadsShown.isError ? <ErrorView error={threadsShown.error} onRetry={() => void threadsShown.refetch()} /> : <LoadingView />
        ) : (
          <FlatList
            data={entries}
            keyExtractor={(entry) => entry.key}
            contentContainerClassName={entries.length === 0 ? 'grow' : undefined}
            keyboardShouldPersistTaps="handled"
            refreshControl={<PullRefresh onRefresh={() => Promise.all([threadsShown.refetch(), counts.refetch(), drafts.refetch()])} />}
            onEndReachedThreshold={0.5}
            onEndReached={() => {
              if (threadsShown.hasNextPage && !threadsShown.isFetchingNextPage) void threadsShown.fetchNextPage()
            }}
            ListFooterComponent={
              threadsShown.isFetchingNextPage ? (
                <View className="py-3">
                  <Spinner />
                </View>
              ) : undefined
            }
            ListEmptyComponent={<EmptyState icon={searching ? 'search' : params.label ? 'tag' : TAB_INFO[tab].icon} {...empty} />}
            renderItem={({ item }) =>
              item.kind === 'group' ? (
                <Text className="h-[30px] px-4 pb-1 pt-3 font-noto-medium text-[11px] uppercase tracking-wide text-muted-foreground">{item.label}</Text>
              ) : (
                <ThreadRow
                  thread={item.thread}
                  labels={labels}
                  sentView={tab === 'sent' && !searching && !params.label}
                  draft={draftThreads.has(item.thread.id)}
                  mailboxName={mailboxName(item.thread.mailbox_id)}
                  terms={terms}
                  onOpen={(thread) => router.push(`/mail/${thread.id}`)}
                  onStar={(thread) => change(thread, { starred: !thread.starred })}
                  onLongPress={rowMenu}
                  onChange={change}
                />
              )
            }
          />
        )
      ) : sendQuery && !sendQuery.data ? (
        sendQuery.isError ? <ErrorView error={sendQuery.error} onRetry={() => void sendQuery.refetch()} /> : <LoadingView />
      ) : source.kind === 'drafts' ? (
        <SendList
          items={[...(drafts.data ?? [])].filter((draft) => !params.mailbox || draft.mailbox_id === params.mailbox).sort((a, b) => b.updated_at.localeCompare(a.updated_at))}
          empty={TAB_INFO.drafts.empty}
          icon="edit"
          onRefresh={() => drafts.refetch()}
          render={(draft: MailDraft) => <DraftRow draft={draft} />}
        />
      ) : source.kind === 'outbound' ? (
        <SendList
          items={(source.view === 'outbox' ? outbox.data : scheduled.data) ?? []}
          empty={TAB_INFO[tab].empty}
          icon={TAB_INFO[tab].icon}
          onRefresh={() => (source.view === 'outbox' ? outbox.refetch() : scheduled.refetch())}
          render={(item: MailOutboundItem) => <OutboundRow item={item} scheduled={source.view === 'scheduled'} />}
        />
      ) : null}
      <UndoSendBar />
      <ActionSheet visible={menu !== null} title={menu?.title} actions={menu?.actions ?? []} onClose={() => setMenu(null)} />
      <PickerSheet
        visible={choosingMailbox}
        title="Mailboxes"
        options={[
          ...(mailboxes.length > 1 ? [{ key: '', label: 'All mailboxes', subtitle: unreadText(inboxUnread()), selected: !params.mailbox }] : []),
          ...mailboxes.map((entry) => ({
            key: entry.id,
            label: entry.name,
            subtitle: [entry.primary_address, entry.kind === 'shared' ? 'Shared' : null, unreadText(inboxUnread(entry.id))].filter(Boolean).join(' · '),
            selected: params.mailbox === entry.id || (mailboxes.length === 1 && !params.mailbox),
          })),
        ]}
        onSelect={(key) => {
          setChoosingMailbox(false)
          resetSearch()
          router.setParams({ mailbox: key || undefined })
        }}
        onClose={() => setChoosingMailbox(false)}
      />
    </SafeAreaView>
  )
}

const unreadText = (count: number) => (count > 0 ? `${count > 999 ? '999+' : count} unread` : undefined)

/** Over the list: sending is paused (owners and admins), or a mailbox is suspended. */
function Notices({ mailboxes }: { mailboxes: { status: string; name: string; primary_address?: string | null }[] }) {
  const { colors } = useTheme()
  const policy = useSendPolicy()
  const suspended = mailboxes.filter((mailbox) => mailbox.status === 'suspended')
  const notices: { key: string; title: string; text: string }[] = []
  if (policy.data?.paused_at) {
    notices.push({ key: 'paused', title: 'Sending is paused for this workspace', text: `${policy.data.pause_reason ? `${policy.data.pause_reason} ` : ''}New messages wait in the Outbox. Ask the instance admin to resume sending.` })
  }
  if (suspended.length > 0) {
    const [first] = suspended
    const one = suspended.length === 1
    notices.push({
      key: 'suspended',
      title: one ? `${first!.name} is suspended` : `${suspended.length} mailboxes are suspended`,
      text: `${one && first!.primary_address ? `New mail to ${first!.primary_address} is refused.` : 'New mail to them is refused.'} The mail already here stays readable.`,
    })
  }
  if (notices.length === 0) return null
  return (
    <View className="gap-2 p-3">
      {notices.map((notice) => (
        <View key={notice.key} accessibilityRole="alert" className="flex-row gap-2.5 rounded-lg border border-border bg-card px-3 py-2.5">
          <Icon name="pauseCircle" size={16} color={colors.foreground} />
          <View className="flex-1 gap-0.5">
            <Text className="font-noto-medium text-[13px] leading-[18px]">{notice.title}</Text>
            <Text className="text-[13px] leading-[18px] text-muted-foreground">{notice.text}</Text>
          </View>
        </View>
      ))}
    </View>
  )
}

function SendList<T extends { id: string }>({ items, empty, icon, onRefresh, render }: { items: T[]; empty: { title: string; description: string }; icon: (typeof TAB_INFO)[MailTab]['icon']; onRefresh: () => Promise<unknown>; render: (item: T) => ReactElement }) {
  return (
    <FlatList
      data={items}
      keyExtractor={(item) => item.id}
      contentContainerClassName={items.length === 0 ? 'grow' : undefined}
      refreshControl={<PullRefresh onRefresh={onRefresh} />}
      ListEmptyComponent={<EmptyState icon={icon} {...empty} />}
      renderItem={({ item }) => render(item)}
    />
  )
}

/** A draft: a tap continues it, the bin deletes it. */
function DraftRow({ draft }: { draft: MailDraft }) {
  const { client, workspaceId } = useOrbit()
  const { colors } = useTheme()
  const queryClient = useQueryClient()
  const remove = useMutation({ mutationFn: () => mail.removeDraft(client, workspaceId, draft.id), onSettled: () => refreshSendViews(queryClient, workspaceId) })
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`Draft: ${draft.subject || '(no subject)'}`}
      onPress={() => {
        // the list follows the live topic: its copy is the newest one
        queryClient.setQueryData(mailKeys.draft(workspaceId, draft.id), draft)
        router.push({ pathname: '/mail/compose', params: { draft: draft.id } })
      }}
      className="flex-row items-start gap-2 border-b border-border px-3 py-2.5 active:bg-muted"
    >
      <View className="flex-1 min-w-0 gap-0.5">
        <View className="flex-row items-baseline gap-2">
          <Text className="font-noto-semibold text-[13px] text-destructive">Draft</Text>
          <Text numberOfLines={1} className="shrink text-[13px]">
            {recipientSummary(draft.to, draft.cc, draft.bcc)}
          </Text>
          <View className="flex-1" />
          <Text className="text-[12px] text-muted-foreground/70">{relativeTime(draft.updated_at)}</Text>
        </View>
        <Text numberOfLines={1} className="text-[13px]">
          {draft.subject || '(no subject)'}
        </Text>
        <Text numberOfLines={1} className="text-[12px] text-muted-foreground/70">
          {htmlToText(splitSignature(draft.body_html).body).replace(/\s+/g, ' ') || ' '}
        </Text>
      </View>
      <IconButton
        icon="trash"
        label="Delete draft"
        color={alpha(colors.mutedForeground, 0.7)}
        disabled={remove.isPending}
        onPress={async () => {
          if (!(await confirmAction('Delete this draft?', 'Its text and files are deleted.', 'Delete'))) return
          remove.mutate(undefined, { onError: (error) => Alert.alert('The draft could not be deleted.', errorMessage(error)) })
        }}
      />
    </Pressable>
  )
}

/** A message that waits to go: when it goes or why it waits; Cancel send brings it back as a draft. */
function OutboundRow({ item, scheduled }: { item: MailOutboundItem; scheduled: boolean }) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const status = outboxStatus(item, new Date())
  const text = scheduled && !item.hold_reason && new Date(item.release_at) > new Date() ? `Sends ${fullDate(item.release_at)}, ${timeOfDay(item.release_at)}` : status.text
  const cancel = useMutation({
    mutationFn: () => mail.cancelOutbound(client, workspaceId, item.id),
    onSuccess: (draft) => {
      queryClient.setQueryData(mailKeys.draft(workspaceId, draft.id), draft)
      router.push({ pathname: '/mail/compose', params: { draft: draft.id } })
    },
    onError: (error) => Alert.alert(error instanceof ApiProblem && error.code === 'already_sent' ? 'Too late: the message was already sent.' : 'The message could not be cancelled.', error instanceof ApiProblem && error.code === 'already_sent' ? undefined : errorMessage(error)),
    onSettled: () => refreshSendViews(queryClient, workspaceId),
  })
  return (
    <View className="flex-row items-start gap-2 border-b border-border px-3 py-2.5">
      <View className="flex-1 min-w-0 gap-0.5">
        <Text numberOfLines={1} className="text-[13px]">
          {recipientSummary(item.to, [], [])}
        </Text>
        <Text numberOfLines={1} className="text-[13px]">
          {item.subject || '(no subject)'}
        </Text>
        <Text className={`text-[12px] ${status.problem ? 'text-destructive' : 'text-muted-foreground/70'}`}>{text}</Text>
      </View>
      {status.canCancel ? <Button label="Cancel send" variant="outline" size="xs" loading={cancel.isPending} onPress={() => cancel.mutate()} /> : null}
    </View>
  )
}
