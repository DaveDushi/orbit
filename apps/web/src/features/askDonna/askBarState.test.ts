import { describe, expect, test } from 'bun:test'
import { askBarMode, askBarSpace, isTextField } from './askBarState'

describe('askBarMode', () => {
  test('shows the bar, or its button when the person collapsed it', () => {
    expect(askBarMode({ collapsed: false, covered: false, peek: false })).toBe('bar')
    expect(askBarMode({ collapsed: true, covered: false, peek: false })).toBe('button')
  })

  test('hides the bar and the button while something else uses the bottom of the page', () => {
    expect(askBarMode({ collapsed: false, covered: true, peek: false })).toBe('hidden')
    expect(askBarMode({ collapsed: true, covered: true, peek: false })).toBe('hidden')
  })

  test('the shortcut shows the bar over all of that', () => {
    expect(askBarMode({ collapsed: true, covered: true, peek: true })).toBe('bar')
    expect(askBarMode({ collapsed: true, covered: false, peek: true })).toBe('bar')
  })
})

test('askBarSpace keeps the 16px offset and an 8px gap above the bar', () => {
  expect(askBarSpace(42)).toBe('66px')
  expect(askBarSpace(41.2)).toBe('66px')
})

test('isTextField: text inputs, text areas and rich text, not buttons or check boxes', () => {
  const make = (html: string) => {
    const host = document.createElement('div')
    host.innerHTML = html
    return host.firstElementChild
  }
  expect(isTextField(make('<input type="text">'))).toBe(true)
  expect(isTextField(make('<input type="search">'))).toBe(true)
  expect(isTextField(make('<textarea></textarea>'))).toBe(true)
  expect(isTextField(make('<input type="checkbox">'))).toBe(false)
  expect(isTextField(make('<button>Send</button>'))).toBe(false)
  expect(isTextField(null)).toBe(false)
  const editor = make('<div contenteditable="true"></div>') as HTMLElement
  document.body.append(editor)
  expect(isTextField(editor)).toBe(true)
  editor.remove()
})
