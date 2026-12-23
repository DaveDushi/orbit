'use dom'

// The page body editor (and a task's description): BlockNote with Orbit's schema (`@orbit/editor`), bound to the
// document's Y.Doc over the collab socket, so it co-edits the same document as the web. It runs in a web view; the
// screen around it is native and talks to it through props, native actions (async functions) and `run` (the
// toolbar's commands).
import '@blocknote/react/style.css'
import 'katex/dist/katex.min.css'
import './PageEditor.css'

import { withCollaboration } from '@blocknote/core/yjs'
import { BlockNoteViewRaw, useCreateBlockNote } from '@blocknote/react'
import { setEditableInPlace } from '@orbit/editor/editable'
import { commentMarks } from '@orbit/editor/commentMarks'
import { CollabSession, type CollabProblem, type CollabState } from '@orbit/editor/collab/session'
import { type CollabKind, collabSocket, COLLAB_FRAGMENT } from '@orbit/editor/collab/target'
import { ticketWebSocket, type TicketResult } from '@orbit/editor/collab/ticketSocket'
import { watchDeletedFiles } from '@orbit/editor/deletedFiles'
import { isSafeLinkHref } from '@orbit/editor/links'
import { selectBlockExtension } from '@orbit/editor/selectBlock'
import { applySuggestion, refreshSuggestions, sameText, suggestionsExtension } from '@orbit/editor/suggestions'
import { textDirectionExtension } from '@orbit/editor/textDirection'
import { CALLOUT_DEFAULT_EMOJI, createEditorSchemas, type PageEditorInstance } from '@orbit/editor/schema'
import { type DOMImperativeFactory, useDOMImperativeHandle } from 'expo/dom'
import katex from 'katex'
import { createContext, type CSSProperties, type Ref, use, useEffect, useMemo, useRef, useState } from 'react'
import { WebsocketProvider } from 'y-websocket'
import * as Y from 'yjs'

import { BLOCK_KINDS, blockKindOf, docsLinkPageId, type EditorCommand, type FormatState, INLINE_STYLES, parseCommand } from '../../data/page-editor'

/** What a page card shows about the page it links to. */
export interface PageCardInfo {
  title: string
  icon: string | null
  trashed: boolean
  /** A database page (its block card says so). */
  database?: boolean
}

export interface PageEditorColors {
  background: string
  foreground: string
  mutedForeground: string
  muted: string
  border: string
  primary: string
}

/** What a ref method receives over the bridge: JSON. */
type BridgeValue = Parameters<DOMImperativeFactory[string]>[number]

export interface PageEditorRef extends DOMImperativeFactory {
  /** Runs an `EditorCommand` (it crosses the bridge as JSON). */
  run: (command: BridgeValue) => void
}

export interface PageEditorProps {
  /** The Orbit server, `https://…` (the socket opens on the same host). */
  server: string
  workspaceId: string
  /** A docs page, or a task's description (the task schema: no page cards, no Drive files). */
  kind: CollabKind
  /** The page or task id. */
  docId: string
  /** `Page.collab_epoch` / `Task.collab_epoch`. */
  epoch: string
  /** Bump to drop the document and connect again (after a reset). */
  generation: number
  editable: boolean
  theme: 'light' | 'dark'
  colors: PageEditorColors
  /** The local caret's name and color for the others. */
  user: { name: string; color: string }
  /** Page cards' targets, by page id. */
  pages: Record<string, PageCardInfo>
  /** Member names for @mention chips, by user id. */
  members: Record<string, string>
  /** Agents' pending suggested edits, by thread id: shown inline (old text struck, new text green). */
  suggestions: Record<string, { oldText: string; newText: string }>
  getTicket: () => Promise<TicketResult>
  /** The data URL of an Orbit file (`/api/…`, which needs the session); `null` when it cannot be loaded. */
  loadFile: (url: string) => Promise<string | null>
  /** An Orbit file an admin deleted (it answers 410): its file block says "Deleted file". */
  fileDeleted: (url: string) => Promise<boolean>
  openPage: (pageId: string) => Promise<void>
  /** A Drive file block's name and whether the reader may open it (the server checks Drive access on every read). */
  resolveDriveFile: (workspaceId: string, nodeId: string) => Promise<DriveFileInfo>
  /** Opens a Drive file block's file in the app's file preview. */
  openDriveFile: (workspaceId: string, nodeId: string, name: string) => Promise<void>
  openUrl: (url: string) => Promise<void>
  /** Opens an Orbit file of a file block (`/api/…`) in the app's file preview (it plays audio and video, shows PDF and text). */
  openFile: (url: string, name: string) => Promise<void>
  onStatus: (state: CollabState) => Promise<void>
  onProblem: (problem: CollabProblem) => Promise<void>
  /** Handshakes keep failing: the screen checks the page over REST. */
  onProbe: () => Promise<void>
  onFormat: (state: FormatState) => Promise<void>
  /** An accepted suggested edit could not be made: the anchored text changed meanwhile. */
  onSuggestionStale: () => Promise<void>
  /** The editor's height in px, for the native view that holds it (the page scrolls natively). */
  onHeight: (height: number) => Promise<void>
  ref?: Ref<PageEditorRef>
  dom?: import('expo/dom').DOMProps
}

/** What a Drive file block shows: the file's name, or why it cannot be opened. */
export interface DriveFileInfo {
  name: string | null
  /** `available`, `locked` (no access to it) or `unavailable` (gone). */
  status: string
}

interface Lookups {
  pages: Record<string, PageCardInfo>
  members: Record<string, string>
  openPage: (pageId: string) => void
  resolveDriveFile: (workspaceId: string, nodeId: string) => Promise<DriveFileInfo>
  openDriveFile: (workspaceId: string, nodeId: string, name: string) => void
}

// Node views render through portals inside the editor view, so they see this provider.
const LookupsContext = createContext<Lookups>({
  pages: {},
  members: {},
  openPage: () => {},
  resolveDriveFile: async () => ({ name: null, status: 'unavailable' }),
  openDriveFile: () => {},
})

function PageCard({ block }: { block: { props: { pageId: string } } }) {
  const { pages, openPage } = use(LookupsContext)
  const page = pages[block.props.pageId]
  return (
    <button
      type="button"
      contentEditable={false}
      className="orbit-page-card"
      data-state={!page ? 'missing' : page.trashed ? 'trashed' : 'ok'}
      onMouseDown={(event) => event.stopPropagation()}
      onClick={(event) => {
        event.preventDefault()
        if (page && !page.trashed) openPage(block.props.pageId)
      }}
    >
      <span className="orbit-page-card-icon">{page?.icon ?? '📄'}</span>
      <span className="orbit-page-card-title">{page ? page.title.trim() || 'Untitled' : 'Missing page'}</span>
      {page?.trashed ? <span className="orbit-page-card-note">Page in trash</span> : null}
    </button>
  )
}

/**
 * A database block (an inline database or a linked view of one): a card that opens the database, where the phone shows
 * its rows read-only. The web app draws the table here.
 */
function DatabaseCard({ block }: { block: { props: { databaseId: string } } }) {
  const { pages, openPage } = use(LookupsContext)
  const page = pages[block.props.databaseId]
  return (
    <button
      type="button"
      contentEditable={false}
      className="orbit-page-card"
      data-state={!page ? 'missing' : page.trashed ? 'trashed' : 'ok'}
      onMouseDown={(event) => event.stopPropagation()}
      onClick={(event) => {
        event.preventDefault()
        if (page && !page.trashed) openPage(block.props.databaseId)
      }}
    >
      <span className="orbit-page-card-icon">{page?.icon ?? '▦'}</span>
      <span className="orbit-page-card-title">{page ? page.title.trim() || 'Untitled' : 'Missing database'}</span>
      <span className="orbit-page-card-note">{page?.trashed ? 'Database in trash' : 'Database'}</span>
    </button>
  )
}

/**
 * A Drive file block (web: "Insert from Drive"): the file's name from the server, which checks the reader's Drive
 * access on every read; a tap opens the file in the app's preview.
 */
function DriveFileCard({ block }: { block: { props: { workspaceId: string; nodeId: string } } }) {
  const { resolveDriveFile, openDriveFile } = use(LookupsContext)
  const { workspaceId, nodeId } = block.props
  const [info, setInfo] = useState<DriveFileInfo | null>(null)
  useEffect(() => {
    let live = true
    if (nodeId) void resolveDriveFile(workspaceId, nodeId).then((next) => live && setInfo(next), () => live && setInfo({ name: null, status: 'unavailable' }))
    return () => {
      live = false
    }
  }, [resolveDriveFile, workspaceId, nodeId])
  const available = info?.status === 'available' && info.name !== null
  return (
    <button
      type="button"
      contentEditable={false}
      className="orbit-page-card"
      data-state={available ? 'ok' : 'drive-file'}
      onMouseDown={(event) => event.stopPropagation()}
      onClick={(event) => {
        event.preventDefault()
        if (available) openDriveFile(workspaceId, nodeId, info.name!)
      }}
    >
      <span className="orbit-page-card-icon">📎</span>
      <span className="orbit-page-card-title">{info?.name ?? 'Drive file'}</span>
      {info && !available ? <span className="orbit-page-card-note">{info.status === 'locked' ? 'No access' : 'Not available'}</span> : null}
    </button>
  )
}

function Callout({ block, contentRef }: { block: { props: { emoji: string } }; contentRef: (node: HTMLElement | null) => void }) {
  return (
    <div className="orbit-callout">
      <span className="orbit-callout-emoji" contentEditable={false}>
        {block.props.emoji || CALLOUT_DEFAULT_EMOJI}
      </span>
      <div ref={contentRef} className="orbit-callout-text" />
    </div>
  )
}

/** A formula inside a sentence (`trust: false`: no command loads a URL). The web app edits it; here it is drawn. */
function InlineMath({ inlineContent }: { inlineContent: { props: { latex: string } } }) {
  const latex = inlineContent.props.latex.trim()
  if (!latex) return <span className="orbit-math">formula</span>
  try {
    const html = katex.renderToString(latex, { displayMode: false, throwOnError: true, trust: false, strict: 'ignore' })
    return <span className="orbit-math" dangerouslySetInnerHTML={{ __html: html }} />
  } catch {
    return <span className="orbit-math">{latex}</span>
  }
}

function Mention({ inlineContent }: { inlineContent: { props: { userId: string; name: string } } }) {
  const { members } = use(LookupsContext)
  const name = members[inlineContent.props.userId] ?? (inlineContent.props.name || 'Unknown user')
  return (
    <span className="orbit-mention" contentEditable={false}>
      @{name}
    </span>
  )
}

const COLORED_TOKENS = new Set(['keyword', 'string', 'comment', 'class', 'property', 'entity', 'jsxliterals'])

const { pageEditorSchema, taskEditorSchema } = createEditorSchemas({
  page: { render: PageCard },
  driveFile: { render: DriveFileCard },
  database: { render: DatabaseCard },
  callout: { render: Callout },
  mention: { render: Mention },
  math: { render: InlineMath },
  codeBlock: { tokenClass: (type) => (COLORED_TOKENS.has(type) ? `orbit-token-${type}` : undefined) },
})

interface Connection {
  doc: Y.Doc
  provider: WebsocketProvider
  fragment: Y.XmlFragment
}

const CONNECTING: CollabState = { status: 'connecting', problem: null, ready: false }

export default function PageEditor(props: PageEditorProps) {
  const { server, workspaceId, kind, docId, epoch, generation, editable, theme, colors, pages, members } = props
  // Native actions arrive as new functions with every prop update; the socket and the editor read the latest.
  const actions = useRef(props)
  useEffect(() => {
    actions.current = props
  })
  const editorRef = useRef<PageEditorInstance | null>(null)
  const rootRef = useRef<HTMLDivElement>(null)
  const [session, setSession] = useState<{ connection: Connection; state: CollabState } | null>(null)

  useDOMImperativeHandle(
    props.ref as Ref<PageEditorRef>,
    () => ({
      run: (value: BridgeValue) => {
        const command = parseCommand(value)
        const editor = editorRef.current
        if (!command || !editor) return
        if (command.type === 'apply-suggestion') {
          const view = editor.prosemirrorView
          if (!view || !applySuggestion(view, command.threadId, command.oldText, command.newText)) void actions.current.onSuggestionStale()
        } else if (command.type === 'comment') markComment(editor, command)
        else runCommand(editor, command)
      },
    }),
    [],
  )

  useEffect(() => {
    const doc = new Y.Doc()
    const { serverUrl, room, params } = collabSocket(server, { workspaceId, kind, id: docId, epoch })
    const provider = new WebsocketProvider(serverUrl, room, doc, {
      params,
      disableBc: true,
      maxBackoffTime: 5000,
      WebSocketPolyfill: ticketWebSocket(() => actions.current.getTicket()),
    })
    provider.awareness.setLocalStateField('user', actions.current.user)
    const connection = { doc, provider, fragment: doc.getXmlFragment(COLLAB_FRAGMENT) }
    const current = new CollabSession(connection, {
      onChange: (state) => {
        setSession((shown) => (shown?.connection === connection ? { connection, state } : shown))
        void actions.current.onStatus(state)
      },
      onProblem: (problem) => void actions.current.onProblem(problem),
      onProbe: () => void actions.current.onProbe(),
    })
    setSession({ connection, state: current.state })
    void actions.current.onStatus(current.state)
    return () => {
      current.destroy()
      setSession(null)
    }
  }, [server, workspaceId, kind, docId, epoch, generation])

  useEffect(() => {
    const root = rootRef.current
    if (!root) return
    let last = 0
    const observer = new ResizeObserver(() => {
      const height = Math.ceil(root.getBoundingClientRect().height)
      if (height === last) return
      last = height
      void actions.current.onHeight(height)
    })
    observer.observe(root)
    return () => observer.disconnect()
  }, [])

  const style = {
    '--orbit-background': colors.background,
    '--orbit-foreground': colors.foreground,
    '--orbit-muted-foreground': colors.mutedForeground,
    '--orbit-muted': colors.muted,
    '--orbit-border': colors.border,
    '--orbit-primary': colors.primary,
  } as CSSProperties

  const lookups = useMemo<Lookups>(
    () => ({
      pages,
      members,
      openPage: (id) => void actions.current.openPage(id),
      resolveDriveFile: (workspace, node) => actions.current.resolveDriveFile(workspace, node),
      openDriveFile: (workspace, node, name) => void actions.current.openDriveFile(workspace, node, name),
    }),
    [pages, members],
  )
  const state = session?.state ?? CONNECTING
  return (
    <div ref={rootRef} className="orbit-page-editor" data-theme={theme} style={style}>
      {session && state.ready ? (
        <LookupsContext value={lookups}>
          <Editor
            key={`${kind}:${docId}:${epoch}:${generation}`}
            kind={kind}
            connection={session.connection}
            editable={editable && state.problem !== 'read-only'}
            theme={theme}
            server={server}
            actions={actions}
            editorRef={editorRef}
            suggestions={props.suggestions}
          />
        </LookupsContext>
      ) : (
        <div className="orbit-page-editor-loading" aria-label={kind === 'tasks' ? 'Loading the description' : 'Loading the page'}>
          <span />
          <span />
          <span />
        </div>
      )}
    </div>
  )
}

interface EditorProps {
  kind: CollabKind
  connection: Connection
  editable: boolean
  theme: 'light' | 'dark'
  server: string
  actions: { current: PageEditorProps }
  suggestions: PageEditorProps['suggestions']
  editorRef: { current: PageEditorInstance | null }
}

function Editor({ kind, connection, editable, theme, server, actions, editorRef, suggestions }: EditorProps) {
  const [files] = useState(() => new Map<string, Promise<string>>())
  const rootRef = useRef<HTMLDivElement>(null)
  const editor: PageEditorInstance = useCreateBlockNote(
    // The server initializes every document, so there is no initial content: the fragment is the page.
    withCollaboration({
      // a task's description has the task schema: the page schema would keep blocks the server's sanitizer drops
      schema: (kind === 'tasks' ? taskEditorSchema : pageEditorSchema) as typeof pageEditorSchema,
      // Without the comment mark, y-prosemirror would drop the text of anchored comments for everyone.
      extensions: [
        commentMarks(),
        selectBlockExtension(),
        textDirectionExtension(),
        // agents' pending suggested edits, read through the ref: the props change, the editor does not
        suggestionsExtension(() => new Map(Object.entries(actions.current.suggestions ?? {}))),
      ],
      collaboration: {
        provider: connection.provider,
        fragment: connection.fragment,
        user: actions.current.user,
        showCursorLabels: 'activity',
      },
      // the web's link policy: http(s), mailto and in-app page links; any other href is neither created nor opened
      links: {
        isValidLink: isSafeLinkHref,
        onClick: (event: MouseEvent) => {
          const href = event.target instanceof Element ? event.target.closest('a')?.getAttribute('href') : null
          if (!href) return true
          const pageId = docsLinkPageId(href, server)
          if (pageId) void actions.current.openPage(pageId)
          else if (isSafeLinkHref(href)) void actions.current.openUrl(href)
          return true
        },
      },
      // Orbit files need the session, which only the app has; an outside image block comes here as Orbit's image
      // proxy path (`ProxiedImageBlock` in @orbit/editor/schema), so it loads with the session too.
      resolveFileUrl: (url: string) => {
        if (!url.startsWith('/')) return Promise.resolve(url)
        let file = files.get(url)
        if (!file) {
          file = actions.current.loadFile(url).then((data) => data ?? url)
          files.set(url, file)
        }
        return file
      },
    }),
  )

  useEffect(() => watchDeletedFiles(editor, (url) => actions.current.fileDeleted(url)), [editor])

  // a new, decided or replaced suggestion: draw the inline marks again
  useEffect(() => refreshSuggestions(editor.prosemirrorView), [editor, suggestions])

  // The view mounts once, with the first value; later changes switch the mounted editor (see `setEditableInPlace`).
  const [mountEditable] = useState(editable)
  useEffect(() => setEditableInPlace(editor, editable), [editor, editable])

  useEffect(() => {
    editorRef.current = editor
    let last = ''
    let focused = false
    let blurTimer: ReturnType<typeof setTimeout> | undefined
    const send = (state: FormatState) => {
      const json = JSON.stringify(state)
      if (json === last) return
      last = json
      focused = state.focused
      void actions.current.onFormat(state)
    }
    const report = () => {
      clearTimeout(blurTimer)
      const state = formatState(editor, rootRef.current)
      // A tap on the native toolbar can blur the editor for a moment (the web target); its command focuses it again.
      if (focused && !state.focused) blurTimer = setTimeout(() => send(formatState(editor, rootRef.current)), 250)
      else send(state)
    }
    const offSelection = editor.onSelectionChange(report)
    const offFocus = editor.onFocusChange(report)
    const offChange = editor.onChange(report)
    return () => {
      offSelection()
      offFocus()
      offChange()
      clearTimeout(blurTimer)
      if (editorRef.current === editor) editorRef.current = null
    }
  }, [editor, editorRef, actions])

  return (
    <div
      ref={rootRef}
      className="orbit-editor-root"
      onClick={(event) => {
        // A tap on a file block opens its Orbit file in the app's preview (web: the file beside the page).
        const block = (event.target as Element).closest('.bn-block-content[data-content-type="file"]')
        const url = block?.getAttribute('data-url') ?? ''
        if (url.startsWith('/api/')) void actions.current.openFile(url, block?.getAttribute('data-name') || 'file')
      }}
    >
      <BlockNoteViewRaw
        editor={editor}
        editable={mountEditable}
        theme={theme}
        formattingToolbar={false}
        linkToolbar={false}
        slashMenu={false}
        sideMenu={false}
        filePanel={false}
        tableHandles={false}
        emojiPicker={false}
        comments={false}
      />
    </div>
  )
}

function formatState(editor: PageEditorInstance, root: HTMLElement | null): FormatState {
  const focused = editor.isFocused()
  const active = editor.getActiveStyles() as Record<string, unknown>
  const styles = Object.fromEntries(INLINE_STYLES.map((style) => [style, active[style] === true])) as FormatState['styles']
  let block: FormatState['block'] = null
  let caret: FormatState['caret'] = null
  try {
    block = blockKindOf(editor.getTextCursorPosition().block as { type: string; props?: Record<string, unknown> })
    const view = editor.prosemirrorView
    if (view && root) {
      const coords = view.coordsAtPos(view.state.selection.head)
      const top = root.getBoundingClientRect().top
      caret = { top: Math.round(coords.top - top), bottom: Math.round(coords.bottom - top) }
    }
  } catch {
    // no text selection (a whole block is selected)
  }
  let selection: FormatState['selection'] = null
  const view = editor.prosemirrorView
  if (view && !view.state.selection.empty) {
    const { from, to } = view.state.selection
    const text = view.state.doc.textBetween(from, to, '\n').trim()
    if (text) selection = { from, to, text }
  }
  return { focused, styles, block, canIndent: editor.canNestBlock(), canOutdent: editor.canUnnestBlock(), caret, selection }
}

/** Puts a new thread's comment mark on the text that was selected, as the web's comment button does. */
function markComment(editor: PageEditorInstance, command: Extract<EditorCommand, { type: 'comment' }>) {
  const view = editor.prosemirrorView
  const type = view?.state.schema.marks.comment
  if (!view || !type || command.to > view.state.doc.content.size || command.from >= command.to) return
  // the text moved meanwhile (another person typed): the thread stays on the whole page
  if (!sameText(view.state.doc.textBetween(command.from, command.to, '\n'), command.quote)) return
  view.dispatch(view.state.tr.addMark(command.from, command.to, type.create({ threadId: command.threadId, orphan: false })))
}

function runCommand(editor: PageEditorInstance, command: EditorCommand) {
  if (!editor.isEditable) return
  switch (command.type) {
    case 'style':
      editor.toggleStyles({ [command.style]: true } as never)
      break
    case 'block': {
      const spec = BLOCK_KINDS[command.kind]
      const blocks = editor.getSelection()?.blocks ?? [editor.getTextCursorPosition().block]
      const update = { type: spec.type, props: 'props' in spec ? spec.props : {} }
      for (const block of blocks) editor.updateBlock(block, update as never)
      break
    }
    case 'indent':
      if (editor.canNestBlock()) editor.nestBlock()
      break
    case 'outdent':
      if (editor.canUnnestBlock()) editor.unnestBlock()
      break
    case 'undo':
      editor.undo()
      break
    case 'redo':
      editor.redo()
      break
    case 'image':
      insertAfterCursor(editor, { type: 'image', props: { url: command.url, name: command.name } })
      break
    case 'divider':
      insertAfterCursor(editor, { type: 'divider' })
      break
    case 'blur':
      editor.blur()
      return
  }
  editor.focus()
}

/** Inserts `block` after the cursor's block and puts the cursor in a new paragraph after it. */
function insertAfterCursor(editor: PageEditorInstance, block: Record<string, unknown>) {
  const at = editor.getTextCursorPosition().block
  const [inserted] = editor.insertBlocks([block as never, { type: 'paragraph' }], at, 'after')
  const next = inserted ? editor.getNextBlock(inserted) : undefined
  if (next) editor.setTextCursorPosition(next, 'start')
}
