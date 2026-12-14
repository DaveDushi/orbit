import { expect, test } from 'bun:test'

import { commit, cropFrom, EMPTY_EDIT, editedName, editedType, type EditState, imageTypeOfName, isEditableImage, newHistory, outputRect, redo, rotateClockwise, strokeWidths, undo } from './imageEdit'

test('a quarter turn moves the crop and the shapes with the image', () => {
  // a 200 × 100 image: after a turn it is 100 × 200, and its top left corner is at the top right
  const state: EditState = {
    rotation: 0,
    crop: { x: 10, y: 20, width: 50, height: 30 },
    shapes: [
      { kind: 'pen', color: '#000', size: 2, points: [{ x: 0, y: 0 }] },
      { kind: 'arrow', color: '#000', size: 2, from: { x: 0, y: 0 }, to: { x: 200, y: 100 } },
      { kind: 'text', color: '#000', size: 2, at: { x: 10, y: 20 }, text: 'Hi' },
    ],
  }
  const turned = rotateClockwise(state, 100)
  expect(turned.rotation).toBe(1)
  expect(turned.crop).toEqual({ x: 50, y: 10, width: 30, height: 50 })
  expect(turned.shapes[0]).toMatchObject({ points: [{ x: 100, y: 0 }] })
  expect(turned.shapes[1]).toMatchObject({ from: { x: 100, y: 0 }, to: { x: 0, y: 200 } })
  expect(turned.shapes[2]).toMatchObject({ at: { x: 80, y: 10 } })
  expect(outputRect(200, 100, turned)).toEqual({ x: 50, y: 10, width: 30, height: 50 })
  expect(outputRect(200, 100, { ...turned, crop: null })).toEqual({ x: 0, y: 0, width: 100, height: 200 })

  // four turns: where it started
  let back = state
  for (let i = 0; i < 4; i++) back = rotateClockwise(back, i % 2 === 0 ? 100 : 200)
  expect(back).toEqual(state)
})

test('a crop stays in the image, and a click is no crop', () => {
  expect(cropFrom({ x: 150, y: 80 }, { x: -20, y: 10.4 }, 100, 60)).toEqual({ x: 0, y: 10, width: 100, height: 50 })
  expect(cropFrom({ x: 10, y: 10 }, { x: 13, y: 40 }, 100, 60)).toBeNull()
})

test('undo and redo walk the history; a new edit drops what was undone', () => {
  const one = { ...EMPTY_EDIT, rotation: 1 } as EditState
  const two = { ...EMPTY_EDIT, rotation: 2 } as EditState
  let history = commit(commit(newHistory(), one), two)
  history = undo(history)
  expect(history.present).toBe(one)
  history = redo(history)
  expect(history.present).toBe(two)
  history = commit(undo(undo(history)), two)
  expect(history.past).toEqual([EMPTY_EDIT])
  expect(history.future).toEqual([])
  // nothing to undo or redo: no change
  expect(undo(newHistory())).toEqual(newHistory())
  expect(redo(history)).toBe(history)
})

test('the saved file keeps PNGs, and other types become JPEG', () => {
  expect(isEditableImage('image/PNG')).toBe(true)
  expect(isEditableImage('image/svg+xml')).toBe(false)
  expect(isEditableImage('image/heic')).toBe(false)
  expect(editedType('image/png')).toBe('image/png')
  expect(editedType('image/webp')).toBe('image/jpeg')
  expect(editedName('Screenshot 2026.12.14.png', 'image/png')).toBe('Screenshot 2026.12.14.png')
  expect(editedName('photo.webp', 'image/jpeg')).toBe('photo.jpg')
  expect(editedName('', 'image/jpeg')).toBe('image.jpg')
  expect(imageTypeOfName('pasted-1.PNG')).toBe('image/png')
  expect(imageTypeOfName('IMG_0001.HEIC')).toBe('image/heic')
  expect(imageTypeOfName('photo')).toBe('image/jpeg')
})

test('line widths follow the image size', () => {
  expect(strokeWidths(300, 200)).toEqual([2, 4, 8])
  expect(strokeWidths(4032, 3024)).toEqual([13, 26, 52])
})
