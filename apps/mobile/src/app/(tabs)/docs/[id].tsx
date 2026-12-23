import { collabStatusLabel, type CollabProblem, type CollabState } from '@orbit/editor/collab/session'
import { proxiedImageUrl } from '@orbit/editor/outsideUrl'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { router, useLocalSearchParams } from 'expo-router'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Image, RefreshControl, ScrollView, View } from 'react-native'
import { TextInput } from '../../../ui/scaled'

import { type CommentQuote, CommentsSheet } from '../../../components/docs/Comments'
import { DatabaseRows, RowProperties } from '../../../components/database/DatabaseRows'
import { HistorySheet } from '../../../components/docs/HistorySheet'
import { openFile } from '../../../components/tasks/files'
import { LinkedTasksSection } from '../../../components/tasks/sections'
import { EditorToolbar } from '../../../components/docs/EditorToolbar'
import { IconDialog } from '../../../components/docs/IconDialog'
import { EditorView, useCaretFollow } from '../../../components/docs/EditorView'
import type { PageEditorRef } from '../../../components/docs/PageEditor.dom'
import { ActionSheet, ConfirmDialog, type ConfirmRequest, PromptDialog, type PromptRequest, type SheetAction } from '../../../components/settings/Dialog'
import { descendantsOf, pageTitle, spaceKeyOf, spaceMove, trashPrompt, validCoverUrl, visibleThreads } from '../../../data/docs'
import { exportUrl, lockPage, moveDocPage, restoreVersion } from '../../../data/docs-api'
import { keys } from '../../../data/keys'
import * as api from '../../../data/orbit'
import { BLOCK_KINDS, type BlockKind, type EditorCommand, type FormatState, IDLE_FORMAT, PROBLEM_RESPONSES, type ProblemResponse } from '../../../data/page-editor'
import { pickImage } from '../../../hooks/account'
import { useServerImage } from '../../../hooks/chat'
import { useLinkedTasks } from '../../../hooks/tasks'
import { useDuplicatePage, useFavorites, usePageThreads, useSavePage, useToggleFavorite, useTrashPage, useUploadPageImage } from '../../../hooks/docs'
import { useOrbit } from '../../../orbit-context'
import { usePages, useStatuses, useTeamspaces } from '../../../queries'
import { usePublishPageItem } from '../../../components/AskDonna'
import { errorMessage } from '../../../session-context'
import { alpha, useTheme } from '../../../theme'
import { Button, CountBadge, ErrorView, Icon, IconButton, KeyboardView, LoadingView, PaneHeader, SafeAreaView, Text } from '../../../ui'
import { sessionHeaders } from '../../../data/accounts'

/**
 * A page: its cover, icon and title (native), and its body in the page editor (BlockNote in a web view), which
 * co-edits the page live with everyone else. A formatting bar sits above the keyboard while the body has focus.
 */
export default function DocScreen() {
  const { id } = useLocalSearchParams<{ id: string }>()
  const { client, workspaceId, session } = useOrbit()
  const serverImage = useServerImage()
  const { colors } = useTheme()
  const page = useQuery({ queryKey: keys.page(workspaceId, id), queryFn: () => api.page(client, workspaceId, id) })
  usePublishPageItem('doc', id, page.data?.title)
  const linkedTasks = useLinkedTasks(id)
  const statuses = useStatuses()
  const pages = usePages()
  const favorites = useFavorites()
  const threads = usePageThreads(id)
  const save = useSavePage(id)
  const uploadImage = useUploadPageImage(id)
  const toggleFavorite = useToggleFavorite()
  const trash = useTrashPage()
  const duplicate = useDuplicatePage()
  const teamspaces = useTeamspaces()
  const queryClient = useQueryClient()
  const [historyOpen, setHistoryOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [title, setTitle] = useState<string | null>(null)
  const [menu, setMenu] = useState<SheetAction[] | null>(null)
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  const [prompt, setPrompt] = useState<PromptRequest | null>(null)
  const [choosingIcon, setChoosingIcon] = useState(false)
  const [commentsOpen, setCommentsOpen] = useState(false)
  // the selected text a new comment is about (the toolbar's Comment); null: a comment on the whole page
  const [commentQuote, setCommentQuote] = useState<CommentQuote | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const muted = alpha(colors.mutedForeground, 0.7)
  const favorite = (favorites.data ?? []).includes(id)
  const openThreads = visibleThreads(threads.data ?? []).filter((thread) => !thread.resolved).length
  const locked = Boolean(page.data?.locked_at)
  /** A database page has no body: the phone shows its rows, read-only. */
  const isDatabase = page.data?.kind === 'database'
  const failed = (what: string) => (error: unknown) => setNotice(`${what} ${errorMessage(error)}`)

  const editor = useRef<PageEditorRef>(null)
  const [format, setFormat] = useState<FormatState>(IDLE_FORMAT)
  const [choosingBlock, setChoosingBlock] = useState(false)
  const [sync, setSync] = useState<CollabState | null>(null)
  const [problem, setProblem] = useState<ProblemResponse | null>(null)
  const [generation, setGeneration] = useState(0)
  const caret = useCaretFollow(format)
  const editable = !locked && !problem?.readOnly
  // agents' pending suggested edits, shown inline; a new object only when they change (every prop crosses the bridge)
  const pendingKey = JSON.stringify(
    (threads.data ?? []).flatMap((thread) => (thread.resolved ? [] : (thread.suggestions ?? []).filter((item) => item.status === 'pending').map((item) => [thread.id, item.old_text, item.new_text]))),
  )
  const suggestions = useMemo(
    () => Object.fromEntries((JSON.parse(pendingKey) as [string, string, string][]).map(([threadId, oldText, newText]) => [threadId, { oldText, newText }])),
    [pendingKey],
  )
  const editorReady = editable && Boolean(sync?.ready) && !isDatabase

  const run = (command: EditorCommand) => editor.current?.run(command)
  const addImage = () =>
    pickImage({ square: false }).then(
      async (file) => {
        if (!file) return
        const url = await uploadImage.mutateAsync(file)
        run({ type: 'image', url, name: (file as { name?: string }).name ?? 'image' })
      },
      failed('Could not read the image.'),
    ).catch(failed('Could not upload the image.'))

  const onProblem = (next: CollabProblem) => {
    const response = PROBLEM_RESPONSES[next]
    setProblem(response.notice || response.readOnly || response.stop ? response : null)
    if (!response.refetch) return
    void page.refetch().then(() => {
      if (!response.reconnect) return
      if (!response.readOnly) setProblem(null)
      setGeneration((value) => value + 1)
    })
  }
  // The socket handshake keeps failing: the page may be gone or out of reach.
  const onProbe = () =>
    void page.refetch().then(({ error }) => {
      const status = (error as { status?: unknown } | null)?.status
      if (status === 404) onProblem('gone')
      else if (status === 403) onProblem('forbidden')
    })

  // a new page from another device or a save: show the server's title unless one is being typed
  useEffect(() => setTitle(null), [page.data?.title])

  const saveTitle = () => {
    // Return and the blur that follows both land here: one save is enough
    if (save.isPending) return
    if (title === null || !page.data || title.trim() === page.data.title) return setTitle(null)
    save.mutate({ title: title.trim() }, { onSuccess: () => setTitle(null), onError: failed('Could not rename the page.') })
  }
  const saveIcon = (icon: string | null) => save.mutate({ icon }, { onError: failed('Could not change the icon.') })
  const coverFromLibrary = () =>
    pickImage({ square: false }).then(
      async (file) => {
        if (!file) return
        const url = await uploadImage.mutateAsync(file)
        await save.mutateAsync({ cover_url: url })
      },
      failed('Could not read the image.'),
    ).catch(failed('Could not upload the cover.'))
  const coverActions = (): SheetAction[] => [
    { label: 'Upload an image', icon: 'import', onPress: () => void coverFromLibrary() },
    {
      label: 'Paste an image URL',
      icon: 'link2',
      onPress: () =>
        setPrompt({
          title: 'Cover image',
          label: 'Image URL',
          placeholder: 'https://…',
          keyboard: 'url',
          confirmLabel: 'Use image',
          onSubmit: async (value) => {
            const url = validCoverUrl(value)
            if (!url) throw new Error('Enter an http(s) image URL.')
            await save.mutateAsync({ cover_url: url })
          },
        }),
    },
    ...(page.data?.cover_url ? [{ label: 'Remove cover', icon: 'trash' as const, destructive: true, onPress: () => save.mutate({ cover_url: null }, { onError: failed('Could not remove the cover.') }) }] : []),
  ]
  /** A page write that changes the body or who may edit it: the editor reconnects to the saved page. */
  const reload = async (write: () => Promise<unknown>, what: string) => {
    setBusy(true)
    setNotice(null)
    try {
      await write()
      await page.refetch()
      void queryClient.invalidateQueries({ queryKey: keys.pages(workspaceId) })
      setGeneration((value) => value + 1)
    } catch (error) {
      failed(what)(error)
      throw error
    } finally {
      setBusy(false)
    }
  }
  const spaces = [...(teamspaces.data ?? [])].sort((a, b) => a.position - b.position).map((item) => ({ key: `teamspace:${item.id}`, name: item.name, icon: 'people' as const }))
  const moveMenu = (): SheetAction[] =>
    page.data
      ? [...spaces, { key: 'private', name: 'Private', icon: 'lock' as const }].map((space) => {
          const move = page.data ? spaceMove(pages.data ?? [], page.data, space.key) : null
          return {
            label: space.name,
            icon: space.icon,
            detail: page.data && spaceKeyOf(page.data) === space.key ? (move ? 'Move to the top of this space' : 'Here now') : undefined,
            disabled: !move,
            onPress: () => page.data && move && void reload(() => moveDocPage(client, workspaceId, page.data!, move), 'Could not move the page.').catch(() => undefined),
          }
        })
      : []
  const exportMenu = (): SheetAction[] => {
    const name = page.data ? pageTitle(page.data) : 'page'
    const run = (withChildren: boolean) =>
      void openFile(exportUrl(session.server, workspaceId, id, withChildren), `${name.replace(/[^\p{L}\p{N} ._-]/gu, '').trim() || 'page'}.zip`, sessionHeaders(session)).catch(failed('Could not export the page.'))
    return [
      { label: 'Markdown', icon: 'documentDownload', onPress: () => run(false) },
      ...(hasChildren ? [{ label: 'Markdown with sub-pages', icon: 'documentDownload' as const, onPress: () => run(true) }] : []),
    ]
  }
  const hasChildren = descendantsOf(pages.data ?? [], id).length > 0
  const pageMenu = (): SheetAction[] =>
    page.data
      ? [
          { label: favorite ? 'Remove from favorites' : 'Add to favorites', icon: 'star', onPress: () => toggleFavorite.mutate({ pageId: id, favorite: !favorite }) },
          { label: 'Move to…', icon: 'folder', detail: page.data ? spaces.find((space) => space.key === spaceKeyOf(page.data!))?.name ?? 'Private' : undefined, disabled: busy, onPress: () => setMenu(moveMenu()) },
          { label: locked ? 'Unlock page' : 'Lock page', icon: locked ? 'unlock' : 'lock', detail: locked ? undefined : 'Nobody can edit it until it is unlocked', disabled: busy, onPress: () => void reload(() => lockPage(client, workspaceId, id, !locked), locked ? 'Could not unlock the page.' : 'Could not lock the page.').catch(() => undefined) },
          // a database has no body, so no history
          ...(isDatabase ? [] : [{ label: 'Version history', icon: 'history' as const, onPress: () => setHistoryOpen(true) }]),
          {
            label: 'Duplicate',
            icon: 'copy',
            onPress: () => duplicate.mutate({ pageId: id, withChildren: false }, { onSuccess: (copy) => router.push(`/docs/${copy.id}`), onError: failed('Could not duplicate the page.') }),
          },
          ...(hasChildren
            ? [{ label: 'Duplicate with sub-pages', icon: 'copy' as const, onPress: () => duplicate.mutate({ pageId: id, withChildren: true }, { onSuccess: (copy) => router.push(`/docs/${copy.id}`), onError: failed('Could not duplicate the page.') }) }]
            : []),
          { label: 'Export', icon: 'download', onPress: () => setMenu(exportMenu()) },
          { label: page.data.icon ? 'Change icon' : 'Add icon', icon: 'emojiHappy', disabled: locked, onPress: () => setChoosingIcon(true) },
          { label: page.data.cover_url ? 'Change cover' : 'Add cover', icon: 'sticker', disabled: locked, onPress: () => setMenu(coverActions()) },
          {
            label: 'Move to trash',
            icon: 'trash',
            destructive: true,
            onPress: () =>
              page.data &&
              setConfirm({
                ...trashPrompt(pages.data ?? [], page.data),
                confirmLabel: 'Move to trash',
                danger: true,
                onConfirm: () => page.data && trash.mutate(page.data, { onSuccess: () => (router.canGoBack() ? router.back() : router.navigate('/docs')), onError: failed('Could not move the page to the trash.') }),
              }),
          },
        ]
      : []

  return (
    <SafeAreaView edges={['top', 'left', 'right']} className="flex-1 bg-background">
      <PaneHeader className="px-3">
        <IconButton icon="back" label="Back to docs" color={muted} onPress={() => (router.canGoBack() ? router.back() : router.navigate('/docs'))} />
        <Text numberOfLines={1} className="font-noto-medium text-[13px] flex-1">
          {page.data ? pageTitle(page.data) : ''}
        </Text>
        {isDatabase ? null : (
          <View>
            <IconButton icon="comment" label={openThreads > 0 ? `Comments, ${openThreads} open` : 'Comments'} color={muted} onPress={() => setCommentsOpen(true)} />
            {openThreads > 0 ? (
              <View pointerEvents="none" className="absolute -top-1 -right-1.5">
                <CountBadge count={openThreads} />
              </View>
            ) : null}
          </View>
        )}
        <IconButton icon="star" label={favorite ? 'Remove from favorites' : 'Add to favorites'} color={favorite ? colors.primary : muted} onPress={() => toggleFavorite.mutate({ pageId: id, favorite: !favorite })} />
        <IconButton icon="more" label="Page options" color={muted} onPress={() => setMenu(pageMenu())} />
      </PaneHeader>
      {problem?.notice || (sync?.ready && sync.status !== 'live') ? (
        <Text accessibilityRole="alert" className="text-[12px] mx-3 mb-1 text-muted-foreground">
          {problem?.notice ?? (sync ? collabStatusLabel(sync) : '')}
        </Text>
      ) : null}
      {notice ? (
        <Text accessibilityRole="alert" onPress={() => setNotice(null)} className="text-[13px] mx-3 mb-1 p-2.5 rounded-md overflow-hidden text-destructive bg-destructive/10">
          {notice}
        </Text>
      ) : null}
      {!page.data ? (
        page.isError ? (
          <ErrorView error={page.error} onRetry={() => void page.refetch()} />
        ) : (
          <LoadingView />
        )
      ) : (
        <KeyboardView className="flex-1">
          <ScrollView
            {...caret.scrollProps}
            contentContainerClassName="pb-8"
            keyboardShouldPersistTaps="handled"
            refreshControl={<RefreshControl refreshing={page.isRefetching} onRefresh={() => void Promise.all([page.refetch(), linkedTasks.refetch()])} tintColor={colors.mutedForeground} />}
          >
            {page.data.cover_url ? (
              <View>
                <Image
                  accessibilityLabel="Cover"
                  // a cover on another server loads through Orbit, which hides the reader from it
                  source={serverImage(proxiedImageUrl(page.data.cover_url, new URL(session.server).origin))}
                  className="h-35 w-full bg-muted"
                  resizeMode="cover"
                />
                {!locked ? (
                  <View className="absolute right-3 bottom-2">
                    <Button label="Change cover" size="xs" variant="secondary" onPress={() => setMenu(coverActions())} />
                  </View>
                ) : null}
              </View>
            ) : null}
            <View className="px-3 pt-6">
              {page.data.icon ? (
                <Text accessibilityRole="button" accessibilityLabel="Change icon" onPress={locked ? undefined : () => setChoosingIcon(true)} className="text-[40px] leading-[48px] mb-2 self-start">
                  {page.data.icon}
                </Text>
              ) : null}
              {!locked && (!page.data.icon || !page.data.cover_url) ? (
                <View className="flex-row gap-2 mb-2.5">
                  {page.data.icon ? null : <Button label="😀 Add icon" variant="ghost" size="sm" muted onPress={() => setChoosingIcon(true)} />}
                  {page.data.cover_url ? null : <Button label="🖼️ Add cover" variant="ghost" size="sm" muted onPress={() => setMenu(coverActions())} />}
                </View>
              ) : null}
              {locked ? (
                <View className="flex-row items-center gap-1.5 mb-2.5">
                  <Icon name="lock" size={13} color={colors.mutedForeground} />
                  <Text className="text-[12px] text-muted-foreground">Locked. Unlock it on the web to edit.</Text>
                </View>
              ) : null}
              <TextInput
                accessibilityLabel="Page title"
                value={title ?? page.data.title}
                placeholder="Untitled"
                placeholderTextColor={muted}
                editable={!locked}
                onChangeText={setTitle}
                onBlur={saveTitle}
                onSubmitEditing={saveTitle}
                returnKeyType="done"
                className="font-noto-bold text-[16px] leading-[20px] mb-[17px] p-0 text-foreground"
              />
              {page.data.database_id ? <RowProperties databaseId={page.data.database_id} rowId={id} /> : null}
              <LinkedTasksSection tasks={linkedTasks.data ?? []} statuses={statuses.data ?? []} />
            </View>
            <View onLayout={caret.onEditorLayout}>
              {isDatabase ? (
                <DatabaseRows databaseId={id} />
              ) : problem?.stop ? null : (
                <EditorView
                  ref={editor}
                  kind="pages"
                  docId={id}
                  epoch={page.data.collab_epoch}
                  generation={generation}
                  editable={editable}
                  onStatus={setSync}
                  onProblem={onProblem}
                  onProbe={onProbe}
                  onFormat={setFormat}
                  suggestions={suggestions}
                  onSuggestionStale={() => setNotice('The text changed since the suggestion, so the page did not change. Ask the agent again.')}
                />
              )}
            </View>
          </ScrollView>
          {format.focused && editable ? (
            <EditorToolbar
              format={format}
              onCommand={run}
              onBlockMenu={() => setChoosingBlock(true)}
              onImage={() => void addImage()}
              onComment={() => {
                if (!format.selection) return
                setCommentQuote(format.selection)
                setCommentsOpen(true)
              }}
            />
          ) : null}
        </KeyboardView>
      )}
      <ActionSheet visible={menu !== null} actions={menu ?? []} onClose={() => setMenu(null)} />
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
      <PromptDialog request={prompt} onClose={() => setPrompt(null)} />
      <HistorySheet
        pageId={historyOpen ? id : null}
        locked={locked}
        onRestore={(version) => (page.data ? reload(() => restoreVersion(client, workspaceId, page.data!, version.id), 'Could not restore the version.') : Promise.resolve())}
        onClose={() => setHistoryOpen(false)}
      />
      <ActionSheet
        visible={choosingBlock}
        title="Turn into"
        actions={(Object.keys(BLOCK_KINDS) as BlockKind[]).map((kind) => ({ label: BLOCK_KINDS[kind].label, onPress: () => run({ type: 'block', kind }) }))}
        onClose={() => setChoosingBlock(false)}
      />
      <IconDialog visible={choosingIcon} title="Page icon" current={page.data?.icon ?? null} onPick={saveIcon} onClose={() => setChoosingIcon(false)} />
      <CommentsSheet
        pageId={id}
        visible={commentsOpen}
        privatePage={page.data ? page.data.teamspace_id === null : false}
        quote={commentQuote}
        onClose={() => {
          setCommentsOpen(false)
          setCommentQuote(null)
        }}
        onThreadCreated={(thread, quote) => {
          run({ type: 'comment', threadId: thread.id, from: quote.from, to: quote.to, quote: quote.text })
          setCommentQuote(null)
        }}
        onApplySuggestion={editorReady ? (threadId, oldText, newText) => run({ type: 'apply-suggestion', threadId, oldText, newText }) : undefined}
      />
    </SafeAreaView>
  )
}
