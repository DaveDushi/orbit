import type { CollabProblem, CollabState } from '@orbit/editor/collab/session'
import { isSafeLinkHref } from '@orbit/editor/links'
import { useQuery } from '@tanstack/react-query'
import { router } from 'expo-router'
import { type ComponentRef, memo, useEffect, useMemo, useRef, useState } from 'react'
import { type LayoutChangeEvent, Linking, type NativeScrollEvent, type NativeSyntheticEvent, type ScrollView } from 'react-native'

import { collabTicket, descendants, fileDataUrl, fileDeleted, resolveDriveFile } from '../../data/docs-api'
import { keys } from '../../data/keys'
import { downloadUrl } from '../../data/drive'
import { openFile } from '../tasks/files'
import { type FormatState, whileMounted } from '../../data/page-editor'
import { usePageTrash } from '../../hooks/docs'
import { useOrbit } from '../../orbit-context'
import { useMembers, usePages } from '../../queries'
import { useTheme } from '../../theme'
import PageEditor, { type PageCardInfo, type PageEditorProps, type PageEditorRef } from './PageEditor.dom'
import { sessionHeaders } from '../../data/accounts'

type EditorViewProps = Pick<PageEditorProps, 'kind' | 'docId' | 'epoch' | 'generation' | 'editable'> & {
  /** Agents' pending suggested edits, by thread id (a page's comments); keep the object stable while they do not change. */
  suggestions?: PageEditorProps['suggestions']
  onSuggestionStale?: () => void
  ref: React.Ref<PageEditorRef>
  onStatus: (state: CollabState) => void
  onProblem: (problem: CollabProblem) => void
  onProbe: () => void
  onFormat: (state: FormatState) => void
}

/**
 * The page editor (a docs page, or a task's description) with what it needs from the app: the session (tickets,
 * files), the theme, page and member names.
 * Every render sends all props to the web view, so it renders only when they change: the screen re-renders on every
 * selection change (the toolbar), and the callbacks are read through a ref.
 */
const NO_SUGGESTIONS: PageEditorProps['suggestions'] = {}

export const EditorView = memo(function EditorView({ ref, kind, docId, epoch, generation, editable, suggestions = NO_SUGGESTIONS, ...callbacks }: EditorViewProps) {
  const { client, workspaceId, session, user } = useOrbit()
  const { scheme, colors } = useTheme()
  const pages = usePages()
  const trash = usePageTrash()
  const members = useMembers()
  // A database row and its sub-pages are not in the tree: the server lists the sub-pages that the page cards point to.
  const inTree = pages.data?.some((item) => item.id === docId) ?? true
  const subPages = useQuery({
    queryKey: [...keys.pages(workspaceId), 'descendants', docId],
    queryFn: () => descendants(client, workspaceId, docId),
    enabled: kind === 'pages' && !inTree,
    retry: false,
  })
  const [height, setHeight] = useState(120)
  const latest = useRef(callbacks)
  useEffect(() => {
    latest.current = callbacks
  })
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  const cards = useMemo(() => {
    const out: Record<string, PageCardInfo> = {}
    for (const item of trash.data ?? []) out[item.id] = { title: item.title, icon: item.icon, trashed: true, database: item.kind === 'database' }
    for (const item of subPages.data ?? []) out[item.id] = { title: item.title, icon: item.icon, trashed: false, database: item.kind === 'database' }
    for (const item of pages.data ?? []) out[item.id] = { title: item.title, icon: item.icon, trashed: false, database: item.kind === 'database' }
    return out
  }, [pages.data, trash.data, subPages.data])
  const names = useMemo(() => Object.fromEntries((members.data ?? []).map((member) => [member.user_id, member.display_name])), [members.data])
  const editorColors = useMemo(
    () => ({ background: colors.background, foreground: colors.foreground, mutedForeground: colors.mutedForeground, muted: colors.muted, border: colors.border, primary: colors.primary }),
    [colors],
  )
  // the server shows everyone else this session's name and a color of its own
  const me = useMemo(() => ({ name: user.display_name, color: colors.mutedForeground }), [user.display_name, colors.mutedForeground])
  const actions = useMemo(
    () => ({
      getTicket: whileMounted(mounted, () => collabTicket(client, docId, kind === 'tasks' ? 'task' : 'page')),
      loadFile: whileMounted(mounted, (url: string) => fileDataUrl(session.server, sessionHeaders(session), url)),
      fileDeleted: whileMounted(mounted, (url: string) => fileDeleted(session.server, sessionHeaders(session), url)),
      openPage: whileMounted(mounted, async (target: string) => router.push(`/docs/${target}`)),
      resolveDriveFile: whileMounted(mounted, (workspace: string, node: string) => resolveDriveFile(client, workspaceId, docId, workspace, node)),
      openDriveFile: whileMounted(mounted, async (workspace: string, node: string, name: string) => {
        await openFile(await downloadUrl(client, workspace, node), name).catch(() => {})
      }),
      // only Orbit's own files: the token goes to this server and nowhere else
      openFile: whileMounted(mounted, async (url: string, name: string) => {
        if (url.startsWith('/api/')) await openFile(`${session.server}${url}`, name, sessionHeaders(session)).catch(() => {})
      }),
      // the editor already filters links; the app checks again before it hands one to the OS
      openUrl: whileMounted(mounted, async (url: string) => {
        if (isSafeLinkHref(url)) void Linking.openURL(url).catch(() => {})
      }),
      onStatus: whileMounted(mounted, async (state: CollabState) => latest.current.onStatus(state)),
      onProblem: whileMounted(mounted, async (problem: CollabProblem) => latest.current.onProblem(problem)),
      onProbe: whileMounted(mounted, async () => latest.current.onProbe()),
      onFormat: whileMounted(mounted, async (state: FormatState) => latest.current.onFormat(state)),
      onSuggestionStale: whileMounted(mounted, async () => latest.current.onSuggestionStale?.()),
      onHeight: whileMounted(mounted, async (next: number) => setHeight(next)),
    }),
    [client, workspaceId, kind, docId, session.server, session.token, session.access],
  )
  const dom = useMemo(() => ({ scrollEnabled: false, style: { height } }), [height])

  return (
    <PageEditor
      ref={ref}
      dom={dom}
      server={session.server}
      workspaceId={workspaceId}
      kind={kind}
      docId={docId}
      epoch={epoch}
      generation={generation}
      editable={editable}
      theme={scheme}
      colors={editorColors}
      user={me}
      pages={cards}
      members={names}
      suggestions={suggestions}
      {...actions}
    />
  )
})

/** Room kept between the caret and the toolbar or the top of the screen while typing. */
const CARET_MARGIN = 24

/**
 * Keeps the editor's caret between the top of the screen and the toolbar while typing: the editor does not scroll
 * itself, the screen's `ScrollView` does. Spread `scrollProps` on that scroll view and put `onEditorLayout` on the
 * editor's wrapper, a direct child of the scroll view's content.
 */
export function useCaretFollow(format: FormatState) {
  const scroll = useRef<ComponentRef<typeof ScrollView>>(null)
  const scrollY = useRef(0)
  const viewportHeight = useRef(0)
  const editorTop = useRef(0)
  useEffect(() => {
    if (!format.focused || !format.caret) return
    const top = editorTop.current + format.caret.top
    const bottom = editorTop.current + format.caret.bottom
    const visibleTop = scrollY.current + CARET_MARGIN
    const visibleBottom = scrollY.current + viewportHeight.current - CARET_MARGIN
    if (bottom > visibleBottom) scroll.current?.scrollTo({ y: bottom - viewportHeight.current + CARET_MARGIN, animated: true })
    else if (top < visibleTop) scroll.current?.scrollTo({ y: Math.max(0, top - CARET_MARGIN), animated: true })
  }, [format])
  return {
    scrollProps: {
      ref: scroll,
      scrollEventThrottle: 16,
      onScroll: (event: NativeSyntheticEvent<NativeScrollEvent>) => (scrollY.current = event.nativeEvent.contentOffset.y),
      onLayout: (event: LayoutChangeEvent) => (viewportHeight.current = event.nativeEvent.layout.height),
    },
    onEditorLayout: (event: LayoutChangeEvent) => (editorTop.current = event.nativeEvent.layout.y),
  }
}
