import { describe, expect, test } from 'bun:test'
import { Schema } from '@tiptap/pm/model'
import { EditorState, type Transaction } from '@tiptap/pm/state'
import type { EditorView } from '@tiptap/pm/view'
import { anchorOf, applySuggestion, sameText, suggestionApplies } from './suggestions'

const schema = new Schema({
  nodes: { doc: { content: 'block+' }, block: { content: 'text*' }, text: {} },
  marks: { comment: { attrs: { threadId: {}, orphan: { default: false } }, inclusive: false }, bold: {} },
})
const mark = (threadId: string) => schema.marks.comment.create({ threadId })
const doc = schema.node('doc', null, [
  schema.node('block', null, [schema.text('Pack the box. '), schema.text('Tape it twice.', [mark('t1')])]),
  schema.node('block', null, [schema.text('Ship ', [mark('t2')]), schema.text('today', [mark('t2'), schema.marks.bold.create()])]),
  schema.node('block', null, [schema.text('Wrap', [mark('t3')])]),
  schema.node('block', null, [schema.text('it', [mark('t3')])]),
])

/** A view that only holds a state and applies what it dispatches. */
function fakeView(state: EditorState) {
  const view = { state, dispatch: (tr: Transaction) => (view.state = view.state.apply(tr)) }
  return view as unknown as EditorView & { state: EditorState }
}

describe('suggestions', () => {
  test('anchorOf reads the marked text of one thread, across runs and blocks', () => {
    expect(anchorOf(doc, 't1')).toMatchObject({ text: 'Tape it twice.', blocks: 1 })
    expect(anchorOf(doc, 't2')).toMatchObject({ text: 'Ship today', blocks: 1 })
    expect(anchorOf(doc, 't3')).toMatchObject({ text: 'Wrap\nit', blocks: 2 })
    expect(anchorOf(doc, 'none')).toBeNull()
  })

  test('a suggestion applies only to the same text inside one block', () => {
    expect(suggestionApplies(doc, 't1', ' Tape  it twice. ')).toBe(true)
    expect(suggestionApplies(doc, 't1', 'Tape it once.')).toBe(false)
    expect(suggestionApplies(doc, 't3', 'Wrap it')).toBe(false)
    expect(sameText('a\n b', 'a b')).toBe(true)
  })

  test('accept replaces the anchored text in one transaction and keeps the thread anchored', () => {
    const view = fakeView(EditorState.create({ doc }))
    expect(applySuggestion(view, 't1', 'Tape it twice.', 'Tape it once.')).toBe(true)
    expect(view.state.doc.child(0).textContent).toBe('Pack the box. Tape it once.')
    expect(anchorOf(view.state.doc, 't1')?.text).toBe('Tape it once.')
    // The text changed since: nothing happens.
    expect(applySuggestion(view, 't1', 'Tape it twice.', 'Tape.')).toBe(false)
    expect(view.state.doc.child(0).textContent).toBe('Pack the box. Tape it once.')
  })
})
