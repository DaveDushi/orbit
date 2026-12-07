import { afterEach, expect, test } from 'bun:test'
import { arrowStep, stepIndex } from './viewerNav'

afterEach(() => {
  document.body.innerHTML = ''
})

test('a step stays inside the list', () => {
  expect(stepIndex(0, 1, 5)).toBe(1)
  expect(stepIndex(3, -1, 5)).toBe(2)
  expect(stepIndex(0, -1, 5)).toBe(0)
  expect(stepIndex(4, 1, 5)).toBe(4)
  expect(stepIndex(0, 1, 1)).toBe(0)
  expect(stepIndex(0, 1, 0)).toBe(0)
})

const key = (key: string, target: EventTarget | null = document.body, change = {}) =>
  arrowStep({ key, target, altKey: false, ctrlKey: false, metaKey: false, shiftKey: false, ...change })

test('Left and Right step; other keys and keys with a modifier do not', () => {
  expect(key('ArrowLeft')).toBe(-1)
  expect(key('ArrowRight')).toBe(1)
  for (const other of ['ArrowUp', 'ArrowDown', 'Escape', 'Home', ' ']) expect(key(other)).toBe(0)
  for (const modifier of ['altKey', 'ctrlKey', 'metaKey', 'shiftKey']) expect(key('ArrowRight', document.body, { [modifier]: true })).toBe(0)
})

test('the arrows stay with text fields, players, tabs, a PDF and a sheet', () => {
  document.body.innerHTML = `
    <input id="input" /><textarea id="textarea"></textarea><div contenteditable="true"><p id="editable">x</p></div>
    <video id="video" controls></video><audio id="audio" controls></audio>
    <div role="tablist"><button id="tab">Sheet 1</button></div>
    <div data-drive-preview="pdf"><canvas id="pdf"></canvas></div>
    <div data-drive-preview="sheet"><div id="sheet"></div></div>
    <div data-drive-preview="image"><button id="free">Next</button></div>`
  for (const id of ['input', 'textarea', 'editable', 'video', 'audio', 'tab', 'pdf', 'sheet']) {
    expect(key('ArrowRight', document.getElementById(id))).toBe(0)
  }
  expect(key('ArrowRight', document.getElementById('free'))).toBe(1)
})
