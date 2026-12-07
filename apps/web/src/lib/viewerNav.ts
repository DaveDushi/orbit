/** Previous / next in the full-screen viewers (`ImageViewer`, `FileViewer`): the step and the keys that make it. */

/** The index one step of `delta` away, kept inside a list of `length` items. */
export function stepIndex(index: number, delta: number, length: number): number {
  return Math.min(Math.max(0, index + delta), Math.max(0, length - 1))
}

/**
 * What keeps its own arrow keys in a viewer: text fields, a video or audio player (seek), tabs, and a PDF or a sheet
 * (scroll) that has the focus.
 */
const OWN_ARROWS =
  'input, textarea, select, [contenteditable]:not([contenteditable="false"]), video, audio, [role="tablist"], [role="slider"], [data-drive-preview="pdf"], [data-drive-preview="sheet"]'

type ArrowKeyEvent = Pick<KeyboardEvent, 'key' | 'altKey' | 'ctrlKey' | 'metaKey' | 'shiftKey'> & { target: EventTarget | null }

/** The step of a key press in a viewer: -1 for Left, 1 for Right, 0 for other keys, with a modifier, or in content that keeps its arrows. */
export function arrowStep(event: ArrowKeyEvent): -1 | 0 | 1 {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return 0
  if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return 0
  if (event.target instanceof Element && event.target.closest(OWN_ARROWS)) return 0
  return event.key === 'ArrowLeft' ? -1 : 1
}
