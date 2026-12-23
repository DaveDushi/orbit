import { createExtension } from '@blocknote/core'
import type { Node as PMNode } from '@tiptap/pm/model'
import { Plugin, PluginKey, type EditorState } from '@tiptap/pm/state'
import { Decoration, DecorationSet, type EditorView } from '@tiptap/pm/view'

// An agent's suggested edit of a comment thread's anchored text (the server's `page_thread_suggestions`): the editor
// shows it inline (old text struck red, new text green) until a person decides, and Accept replaces the anchored text
// in the collaborative document as one local transaction, so Undo takes it back and concurrent edits stay.

/** The text that carries a thread's comment mark: its range and text, and how many textblocks it spans. */
export interface Anchor {
  from: number
  to: number
  text: string
  blocks: number
}

/** Where the comment mark of `threadId` is in `doc`; null when the thread has no marked text. */
export function anchorOf(doc: PMNode, threadId: string): Anchor | null {
  let from = -1
  let to = -1
  const parts: string[] = []
  let lastParent: PMNode | null = null
  doc.descendants((node, pos, parent) => {
    if (!node.isText || !node.marks.some((mark) => mark.type.name === 'comment' && mark.attrs.threadId === threadId)) return
    if (from < 0) from = pos
    to = pos + node.nodeSize
    if (parent !== lastParent) parts.push('')
    lastParent = parent
    parts[parts.length - 1] += node.text ?? ''
  })
  return from < 0 ? null : { from, to, text: parts.join('\n'), blocks: parts.length }
}

/** The same text apart from runs of white space (the server compares this way too). */
export function sameText(a: string, b: string): boolean {
  const norm = (value: string) => value.split(/\s+/).filter(Boolean).join(' ')
  return norm(a) === norm(b)
}

/** The thread's anchored text is still `oldText`, inside one block, so the suggestion can be applied. */
export function suggestionApplies(doc: PMNode, threadId: string, oldText: string): boolean {
  const anchor = anchorOf(doc, threadId)
  return anchor !== null && anchor.blocks === 1 && sameText(anchor.text, oldText)
}

/**
 * Replaces the thread's anchored text with `newText` as one transaction (Undo takes it back); the new text keeps the
 * thread's comment mark. False, with nothing changed, when the anchored text is no longer `oldText`.
 */
export function applySuggestion(view: EditorView, threadId: string, oldText: string, newText: string): boolean {
  const anchor = anchorOf(view.state.doc, threadId)
  if (!anchor || anchor.blocks !== 1 || !sameText(anchor.text, oldText)) return false
  const mark = view.state.doc
    .nodeAt(anchor.from)
    ?.marks.find((candidate) => candidate.type.name === 'comment' && candidate.attrs.threadId === threadId)
  const tr = view.state.tr.insertText(newText, anchor.from, anchor.to)
  if (mark) tr.addMark(anchor.from, anchor.from + newText.length, mark)
  view.dispatch(tr.scrollIntoView())
  return true
}

const key = new PluginKey('orbitSuggestions')

/** The decorations of pending suggestions (thread id → new text) whose anchor still reads as the old text. */
function decorations(state: EditorState, pending: ReadonlyMap<string, { oldText: string; newText: string }>) {
  const items: Decoration[] = []
  for (const [threadId, suggestion] of pending) {
    const anchor = anchorOf(state.doc, threadId)
    if (!anchor || anchor.blocks !== 1 || !sameText(anchor.text, suggestion.oldText)) continue
    items.push(
      Decoration.inline(anchor.from, anchor.to, { class: 'orbit-suggestion-old', 'data-suggestion-old': threadId }),
      Decoration.widget(
        anchor.to,
        () => {
          const span = document.createElement('span')
          span.className = 'orbit-suggestion-new'
          span.dataset.suggestionNew = threadId
          span.contentEditable = 'false'
          span.textContent = ` ${suggestion.newText}`
          return span
        },
        { side: 1, key: `${threadId}:${suggestion.newText}`, ignoreSelection: true },
      ),
    )
  }
  return DecorationSet.create(state.doc, items)
}

/**
 * Shows pending suggestions inline. `pending` is read on every render of the decorations; call `refreshSuggestions`
 * after it changed.
 */
export function suggestionsExtension(pending: () => ReadonlyMap<string, { oldText: string; newText: string }>) {
  return createExtension({
    key: 'orbitSuggestions',
    prosemirrorPlugins: [new Plugin({ key, props: { decorations: (state) => decorations(state, pending()) } })],
  })
}

/** Redraws the inline suggestions (their data changed). */
export function refreshSuggestions(view: EditorView | undefined) {
  if (view && !view.isDestroyed) view.dispatch(view.state.tr.setMeta(key, true).setMeta('addToHistory', false))
}
