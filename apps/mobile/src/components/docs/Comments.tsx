import { useState } from 'react'
import { ScrollView, View } from 'react-native'
import { Modal } from '../../ui/Modal'
import { TextInput } from '../../ui/scaled'

import type { PageThread } from '../../data/docs-api'
import type { PageThreadSuggestion } from '@orbit/api/generated/types.gen'
import { canChangeComment, canDeleteThread, paragraphBlocks, visibleThreads } from '../../data/docs'
import { relativeAgo } from '../../data/format'
import { useAddComment, usePageThreads, useThreadAction } from '../../hooks/docs'
import { useOrbit } from '../../orbit-context'
import { useCommentMentionPeople, usePeople } from '../../queries'
import { errorMessage } from '../../session-context'
import { alpha, useTheme } from '../../theme'
import { Avatar, Button, IconButton, KeyboardSheetRoot, KeyboardView, LoadingView, PaneHeader, SafeAreaView, Spinner, Text, useAutoGrowMaxHeight } from '../../ui'
import { MarkdownBlocks } from '../chat/Markdown'
import { MentionSuggestions, useMentionField } from '../MentionSuggestions'
import { StopRunButton, useMayStopRun } from '../agentic/StopRun'
import { ActionSheet, PromptDialog, type PromptRequest, type SheetAction } from '../settings/Dialog'

/** Selected text of the page that a new comment is about (the editor's selection when Comment was tapped). */
export interface CommentQuote {
  from: number
  to: number
  text: string
}

/**
 * The page's comments panel at phone size: every thread with its comments, a reply field under each, and a new
 * comment at the bottom: on the selected text when the editor's Comment button opened the sheet (`quote`), else on
 * the whole page. Anyone resolves and reopens a thread; authors edit and delete their own comments, and a thread's
 * creator deletes the thread (the web's rules). An agent mentioned in a comment answers in its thread; its suggested
 * edits show with Accept / Reject (`onApplySuggestion`: the editor can make the edit; without it, only Reject).
 */
export function CommentsSheet({
  pageId,
  visible,
  onClose,
  privatePage = false,
  quote = null,
  onThreadCreated,
  onApplySuggestion,
}: {
  pageId: string
  visible: boolean
  onClose: () => void
  /** Only its owner sees the page: `@` offers agents only. */
  privatePage?: boolean
  quote?: CommentQuote | null
  /** A new thread on `quote` was created: the editor anchors it on that text. */
  onThreadCreated?: (thread: PageThread, quote: CommentQuote) => void
  onApplySuggestion?: (threadId: string, oldText: string, newText: string) => void
}) {
  const { colors } = useTheme()
  // 15px text at 1.45 line height, py-[7px] and the border
  const maxHeight = useAutoGrowMaxHeight(22, 16)
  const threads = usePageThreads(pageId)
  const add = useAddComment(pageId)
  const [text, setText] = useState('')
  const people = useCommentMentionPeople(privatePage)
  const mention = useMentionField({ text, setText, people })
  const list = visibleThreads(threads.data ?? [])
  const submit = () => {
    if (!text.trim()) return
    add.mutate(
      { text, quote: quote?.text },
      {
        onSuccess: (thread) => {
          setText('')
          if (thread && quote) onThreadCreated?.(thread, quote)
        },
      },
    )
  }
  return (
    <Modal visible={visible} animationType="slide" presentationStyle="pageSheet" onRequestClose={onClose}>
      <KeyboardSheetRoot>
        <SafeAreaView edges={['top', 'bottom', 'left', 'right']} className="flex-1 bg-background">
          <PaneHeader className="border-b border-border">
            <Text className="font-noto-medium text-[13.5px] flex-1 pl-1">Comments</Text>
            <IconButton icon="close" label="Close comments" color={alpha(colors.mutedForeground, 0.7)} onPress={onClose} />
          </PaneHeader>
          <KeyboardView className="flex-1">
            {!threads.data ? (
              threads.isError ? (
                <View className="p-4">
                  <Text className="text-[13px] text-destructive">Comments could not be loaded.</Text>
                </View>
              ) : (
                <LoadingView />
              )
            ) : (
              <ScrollView className="flex-1" contentContainerClassName="p-3 gap-3" keyboardShouldPersistTaps="handled">
                {list.length === 0 ? <Text className="text-[13px] p-1 text-muted-foreground">No comments yet.</Text> : null}
                {list.map((thread) => (
                  <ThreadCard key={thread.id} pageId={pageId} thread={thread} people={people} onApplySuggestion={onApplySuggestion} />
                ))}
              </ScrollView>
            )}
            {quote ? (
              <View className="border-t border-border px-3 pt-2" accessibilityLabel="Selected text">
                <Text numberOfLines={2} className="text-[12px] pl-2 border-l-2 border-amber-400 text-muted-foreground">
                  {quote.text}
                </Text>
              </View>
            ) : null}
            <View className={quote ? '' : 'border-t border-border'}>
              <MentionSuggestions query={mention.query} suggestions={mention.suggestions} onPick={mention.pick} className="mx-2 mt-2" />
            </View>
            <View className="flex-row items-end gap-2 p-3">
              <TextInput
                {...mention.inputProps}
                accessibilityLabel={quote ? 'Comment on the selected text' : 'Comment on this page'}
                placeholder={quote ? 'Comment on the selected text (@ an agent to ask it)' : 'Comment on this page'}
                placeholderTextColor={colors.mutedForeground}
                value={text}
                multiline
                style={{ maxHeight }}
                className="font-noto text-[15px] leading-[1.45] flex-1 min-h-9 px-2.5 py-[7px] rounded-lg border border-input text-foreground"
              />
              <Button label="Comment" loading={add.isPending} disabled={!text.trim()} onPress={submit} />
            </View>
            {add.isError ? <Text className="text-[12px] px-3 pb-2 text-destructive">{errorMessage(add.error)}</Text> : null}
          </KeyboardView>
        </SafeAreaView>
      </KeyboardSheetRoot>
    </Modal>
  )
}

function ThreadCard({
  pageId,
  thread,
  people: mentionable,
  onApplySuggestion,
}: {
  pageId: string
  thread: PageThread
  people: ReturnType<typeof useCommentMentionPeople>
  onApplySuggestion?: (threadId: string, oldText: string, newText: string) => void
}) {
  const { colors } = useTheme()
  const { user } = useOrbit()
  const people = usePeople()
  const reply = useAddComment(pageId)
  const act = useThreadAction(pageId)
  const [text, setText] = useState('')
  const mention = useMentionField({ text, setText, people: mentionable })
  const [menu, setMenu] = useState<SheetAction[] | null>(null)
  const [prompt, setPrompt] = useState<PromptRequest | null>(null)
  const nameOf = (id: string) => people.find((person) => person.id === id)?.name ?? 'Someone'
  const comments = thread.comments.filter((comment) => !comment.deleted_at)
  const muted = alpha(colors.mutedForeground, 0.7)
  const agentId = thread.agent_user_id ?? null
  const suggestions = thread.suggestions ?? []
  // comments and the agent's suggested edits, in the order they came
  const timeline = [
    ...comments.map((comment) => ({ at: Date.parse(comment.created_at), comment, suggestion: null })),
    ...suggestions.map((suggestion) => ({ at: Date.parse(suggestion.created_at), comment: null, suggestion })),
  ].sort((a, b) => a.at - b.at)
  const working = agentId !== null && thread.agent_working && comments[comments.length - 1]?.author_id !== agentId
  const mayStop = useMayStopRun(undefined)
  const accepted = thread.resolved && suggestions.some((suggestion) => suggestion.status === 'accepted' && suggestion.decided_by === thread.resolved_by)
  const decide = (suggestion: PageThreadSuggestion, accept: boolean) =>
    act.mutate(
      { kind: accept ? 'accept' : 'reject', threadId: thread.id, suggestionId: suggestion.id },
      { onSuccess: () => (accept ? onApplySuggestion?.(thread.id, suggestion.old_text, suggestion.new_text) : undefined) },
    )
  const commentMenu = (comment: PageThread['comments'][number]): SheetAction[] => [
    {
      label: 'Edit',
      icon: 'edit',
      onPress: () =>
        setPrompt({
          title: 'Edit comment',
          label: 'Comment',
          initial: comment.body_text.trim(),
          confirmLabel: 'Save',
          onSubmit: (value) => act.mutateAsync({ kind: 'edit', threadId: thread.id, commentId: comment.id, body: paragraphBlocks(value, undefined, people) }),
        }),
    },
    { label: 'Delete', icon: 'trash', destructive: true, onPress: () => act.mutate({ kind: 'delete-comment', threadId: thread.id, commentId: comment.id }) },
  ]
  return (
    <View className={`rounded-lg border border-border p-3 gap-2.5 ${thread.resolved ? 'opacity-75' : 'opacity-100'}`}>
      <View className="flex-row items-center gap-1 -mt-1 -mr-1.5">
        <Text className="flex-1 font-noto-medium text-[11px] text-muted-foreground">
          {thread.resolved ? (accepted && agentId ? `${nameOf(agentId)}’s suggestion accepted by ${nameOf(thread.resolved_by ?? '')}` : 'Resolved') : agentId ? `Agent · ${nameOf(agentId)}` : ''}
        </Text>
        <Button
          label={thread.resolved ? 'Reopen' : 'Resolve'}
          size="xs"
          variant="ghost"
          disabled={act.isPending}
          onPress={() => act.mutate({ kind: thread.resolved ? 'reopen' : 'resolve', threadId: thread.id })}
        />
        {canDeleteThread(thread, user.id) ? (
          <IconButton
            icon="more"
            label="Thread options"
            size={22}
            iconSize={13}
            color={muted}
            onPress={() => setMenu([{ label: 'Delete thread', icon: 'trash', destructive: true, onPress: () => act.mutate({ kind: 'delete-thread', threadId: thread.id }) }])}
          />
        ) : null}
      </View>
      {thread.quote.trim() ? (
        <Text numberOfLines={2} className="text-[12px] pl-2 border-l-2 border-primary text-muted-foreground">
          {thread.quote.trim()}
        </Text>
      ) : null}
      {timeline.map(({ comment, suggestion }) =>
        suggestion ? (
          <SuggestionRow key={suggestion.id} suggestion={suggestion} decidedBy={nameOf(suggestion.decided_by ?? '')} pending={suggestion.status === 'pending' && !thread.resolved} canAccept={Boolean(onApplySuggestion)} busy={act.isPending} onDecide={(accept) => decide(suggestion, accept)} />
        ) : (
        <View key={comment.id} className="flex-row gap-2">
          <Avatar id={comment.author_id} name={nameOf(comment.author_id)} size={24} />
          <View className="flex-1 gap-0.5">
            <View className="flex-row items-center">
              <Text className="flex-1 font-noto-medium text-[13px]">
                {nameOf(comment.author_id)} {comment.markdown != null || comment.author_id === agentId ? <Text className="font-noto-medium text-[10px] text-primary">AGENT </Text> : null}
                <Text className="text-[12px] text-muted-foreground">{relativeAgo(comment.created_at)}{comment.edited_at ? ' (edited)' : ''}</Text>
              </Text>
              {canChangeComment(comment, user.id) ? <IconButton icon="more" label="Comment options" size={22} iconSize={13} color={muted} onPress={() => setMenu(commentMenu(comment))} /> : null}
            </View>
            {comment.markdown != null ? (
              <MarkdownBlocks text={comment.markdown} className="text-[14px] leading-[20px] text-foreground" />
            ) : (
              <Text selectable className="text-[14px] leading-[20px]">
                {comment.body_text.trim()}
              </Text>
            )}
          </View>
        </View>
        ),
      )}
      {working && agentId ? (
        <View className="flex-row items-center gap-2">
          <Avatar id={agentId} name={nameOf(agentId)} size={24} />
          <Spinner />
          <Text accessibilityLabel={`${nameOf(agentId)} is working`} className="text-[13px] text-muted-foreground">{nameOf(agentId)} is working…</Text>
          {mayStop ? <StopRunButton target={{ page_thread_id: thread.id }} /> : null}
        </View>
      ) : null}
      {/* the agent's reply is there and its run still writes it: Stop under it */}
      {!working && agentId && thread.agent_working && !thread.resolved && mayStop ? (
        <View className="flex-row pl-8">
          <StopRunButton target={{ page_thread_id: thread.id }} />
        </View>
      ) : null}
      <MentionSuggestions query={mention.query} suggestions={mention.suggestions} onPick={mention.pick} className="-mx-1 rounded-md border border-border bg-popover" />
      <View className="flex-row items-center gap-2">
        <TextInput
          {...mention.inputProps}
          accessibilityLabel="Reply"
          placeholder="Reply…"
          placeholderTextColor={colors.mutedForeground}
          value={text}
          className="font-noto text-[14px] leading-[1.45] flex-1 h-8 px-2.5 py-0 rounded-md bg-muted text-foreground"
        />
        {text.trim() ? <Button label="Reply" size="sm" loading={reply.isPending} onPress={() => reply.mutate({ text, threadId: thread.id }, { onSuccess: () => setText('') })} /> : null}
      </View>
      {reply.isError || act.isError ? <Text className="text-[12px] text-destructive">{errorMessage(reply.error ?? act.error)}</Text> : null}
      <ActionSheet visible={menu !== null} actions={menu ?? []} onClose={() => setMenu(null)} />
      <PromptDialog request={prompt} onClose={() => setPrompt(null)} />
    </View>
  )
}

const STALE_TEXT = 'The text changed since the suggestion. Ask the agent again.'

/** An agent's suggested edit: the old text struck, the new text, and Accept / Reject while it waits. */
function SuggestionRow({
  suggestion,
  decidedBy,
  pending,
  canAccept,
  busy,
  onDecide,
}: {
  suggestion: PageThreadSuggestion
  decidedBy: string
  pending: boolean
  canAccept: boolean
  busy: boolean
  onDecide: (accept: boolean) => void
}) {
  const status =
    suggestion.status === 'accepted'
      ? `Accepted by ${decidedBy}: the page is updated.`
      : suggestion.status === 'rejected'
        ? `Rejected by ${decidedBy}: the page did not change.`
        : suggestion.status === 'stale'
          ? STALE_TEXT
          : suggestion.status === 'replaced'
            ? 'Replaced by a newer suggestion.'
            : null
  return (
    <View className="ml-8 gap-2" accessibilityLabel="Suggested edit">
      <View className="rounded-md border border-border bg-muted p-2 gap-1">
        <Text className="font-noto-medium text-[10px] text-muted-foreground">SUGGESTED EDIT</Text>
        <Text className="text-[14px] leading-[20px]">
          <Text className="line-through text-red-500">{suggestion.old_text}</Text> <Text className="text-green-600">{suggestion.new_text}</Text>
        </Text>
        {suggestion.rationale ? <Text className="text-[12px] text-muted-foreground">{suggestion.rationale}</Text> : null}
      </View>
      {pending ? (
        <View className="flex-row items-center gap-2">
          {canAccept ? <Button label="Accept" size="sm" disabled={busy} onPress={() => onDecide(true)} /> : <Text className="flex-1 text-[12px] text-muted-foreground">Open the page in the editor to accept.</Text>}
          <Button label="Reject" size="sm" variant="outline" disabled={busy} onPress={() => onDecide(false)} />
        </View>
      ) : status ? (
        <Text className="text-[12px] text-muted-foreground">{status}</Text>
      ) : null}
    </View>
  )
}
