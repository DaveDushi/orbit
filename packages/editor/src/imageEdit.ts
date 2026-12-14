// The image editor of a chat composer (web and the iPhone app's web view): crop, rotate, drawings, arrows,
// rectangles, text and redact boxes on a picked or pasted image, with undo and redo. Everything is kept in the pixels
// of the rotated image (before the crop), so the edits only paint when the image is saved.

export interface Point {
  x: number
  y: number
}

export interface Rect {
  x: number
  y: number
  width: number
  height: number
}

export type Shape =
  | { kind: 'pen'; color: string; size: number; points: Point[] }
  | { kind: 'arrow'; color: string; size: number; from: Point; to: Point }
  | { kind: 'rect'; color: string; size: number; from: Point; to: Point }
  | { kind: 'text'; color: string; size: number; at: Point; text: string }
  | { kind: 'redact'; from: Point; to: Point }

/** Quarter turns clockwise. */
export type Rotation = 0 | 1 | 2 | 3

export interface EditState {
  rotation: Rotation
  /** In the rotated image; `null` keeps the whole image. */
  crop: Rect | null
  shapes: Shape[]
}

export const EMPTY_EDIT: EditState = { rotation: 0, crop: null, shapes: [] }

export const EDIT_COLORS = ['#ef4444', '#f59e0b', '#22c55e', '#3b82f6', '#ffffff', '#111111'] as const

/** The image types a canvas reads and writes back; others (SVG, HEIC, video) have no Edit button. */
export function isEditableImage(type: string): boolean {
  return ['image/png', 'image/jpeg', 'image/webp', 'image/gif'].includes(type.toLowerCase())
}

/** The type of a phone's picked or pasted image from its file name (the phone gives no type for a paste). */
export function imageTypeOfName(name: string): string {
  const extension = /\.([^./\\]+)$/.exec(name)?.[1]?.toLowerCase()
  return extension === 'png' ? 'image/png' : extension === 'gif' ? 'image/gif' : extension === 'webp' ? 'image/webp' : extension === 'heic' ? 'image/heic' : 'image/jpeg'
}

/** The saved file keeps a PNG as PNG (screenshots stay sharp); anything else becomes a JPEG. */
export function editedType(type: string): 'image/png' | 'image/jpeg' {
  return type.toLowerCase() === 'image/png' ? 'image/png' : 'image/jpeg'
}

/** The name of the saved file: the original name with the extension of its new type. */
export function editedName(name: string, type: 'image/png' | 'image/jpeg'): string {
  const base = name.replace(/\.[^./\\]*$/, '') || 'image'
  return `${base}.${type === 'image/png' ? 'png' : 'jpg'}`
}

/**
 * Line widths of the three sizes, in image pixels: from the image's long side, so a mark looks the same on a phone
 * photo and a small screenshot.
 */
export function strokeWidths(width: number, height: number): [number, number, number] {
  const unit = Math.max(2, Math.round(Math.max(width, height) / 300))
  return [unit, unit * 2, unit * 4]
}

/** The rotated image's size. */
export function rotatedSize(width: number, height: number, rotation: Rotation): { width: number; height: number } {
  return rotation % 2 === 0 ? { width, height } : { width: height, height: width }
}

/** The part of the rotated image that is saved. */
export function outputRect(width: number, height: number, state: EditState): Rect {
  const size = rotatedSize(width, height, state.rotation)
  return state.crop ?? { x: 0, y: 0, ...size }
}

/** Two corners as a rectangle with a positive width and height. */
export function rectOf(from: Point, to: Point): Rect {
  return { x: Math.min(from.x, to.x), y: Math.min(from.y, to.y), width: Math.abs(to.x - from.x), height: Math.abs(to.y - from.y) }
}

/** A dragged crop inside the image, or `null` when it is too small to mean one (a click). */
export function cropFrom(from: Point, to: Point, width: number, height: number): Rect | null {
  const clamp = (point: Point) => ({ x: Math.min(width, Math.max(0, point.x)), y: Math.min(height, Math.max(0, point.y)) })
  const rect = rectOf(clamp(from), clamp(to))
  const rounded = { x: Math.round(rect.x), y: Math.round(rect.y), width: Math.round(rect.width), height: Math.round(rect.height) }
  return rounded.width < 8 || rounded.height < 8 ? null : rounded
}

/**
 * Turns the image a quarter clockwise: the crop and every shape turn with it. `height` is the height of the image as
 * it is shown before the turn (the rotated one).
 */
export function rotateClockwise(state: EditState, height: number): EditState {
  const turn = (point: Point): Point => ({ x: height - point.y, y: point.x })
  const shapes = state.shapes.map((shape): Shape => {
    switch (shape.kind) {
      case 'pen':
        return { ...shape, points: shape.points.map(turn) }
      case 'text':
        return { ...shape, at: turn(shape.at) }
      default:
        return { ...shape, from: turn(shape.from), to: turn(shape.to) }
    }
  })
  const crop = state.crop ? rectOf(turn(state.crop), turn({ x: state.crop.x + state.crop.width, y: state.crop.y + state.crop.height })) : null
  return { rotation: ((state.rotation + 1) % 4) as Rotation, crop, shapes }
}

/** Undo and redo: the states before the current one and those undone after it. */
export interface EditHistory {
  past: EditState[]
  present: EditState
  future: EditState[]
}

export const newHistory = (present: EditState = EMPTY_EDIT): EditHistory => ({ past: [], present, future: [] })

export function commit(history: EditHistory, next: EditState): EditHistory {
  return { past: [...history.past, history.present], present: next, future: [] }
}

export function undo(history: EditHistory): EditHistory {
  const previous = history.past.at(-1)
  return previous ? { past: history.past.slice(0, -1), present: previous, future: [history.present, ...history.future] } : history
}

export function redo(history: EditHistory): EditHistory {
  const next = history.future[0]
  return next ? { past: [...history.past, history.present], present: next, future: history.future.slice(1) } : history
}

/** The two lines of an arrow's head at `to`. */
export function arrowHead(from: Point, to: Point, size: number): [Point, Point] {
  const angle = Math.atan2(to.y - from.y, to.x - from.x)
  const length = Math.max(size * 4, 12)
  const side = (offset: number) => ({ x: to.x - length * Math.cos(angle + offset), y: to.y - length * Math.sin(angle + offset) })
  return [side(Math.PI / 7), side(-Math.PI / 7)]
}

/** The font size of a text shape of line width `size`. */
export const textFontSize = (size: number) => Math.max(14, size * 6)

/** The text font: the system UI font, so the web and the phone draw the same letters. */
export const textFont = (size: number) => `600 ${textFontSize(size)}px system-ui, -apple-system, "Segoe UI", sans-serif`

/**
 * Paints the edited image into `context`: the part `region` of the rotated image at `scale` canvas pixels per image
 * pixel, from the canvas's top left. Redact boxes pixelate what is painted under them, so they also hide drawings.
 */
export function paintEdit(context: CanvasRenderingContext2D, image: CanvasImageSource, width: number, height: number, state: EditState, region: Rect, scale: number) {
  context.save()
  context.setTransform(scale, 0, 0, scale, -region.x * scale, -region.y * scale)
  context.save()
  if (state.rotation === 1) {
    context.translate(height, 0)
    context.rotate(Math.PI / 2)
  } else if (state.rotation === 2) {
    context.translate(width, height)
    context.rotate(Math.PI)
  } else if (state.rotation === 3) {
    context.translate(0, width)
    context.rotate(-Math.PI / 2)
  }
  context.drawImage(image, 0, 0, width, height)
  context.restore()
  for (const shape of state.shapes) paintShape(context, shape, region, scale)
  context.restore()
}

export function paintShape(context: CanvasRenderingContext2D, shape: Shape, region: Rect, scale: number) {
  context.lineCap = 'round'
  context.lineJoin = 'round'
  switch (shape.kind) {
    case 'pen': {
      context.strokeStyle = shape.color
      context.lineWidth = shape.size
      context.beginPath()
      shape.points.forEach((point, index) => (index === 0 ? context.moveTo(point.x, point.y) : context.lineTo(point.x, point.y)))
      // a tap is a dot
      if (shape.points.length === 1) context.lineTo(shape.points[0].x + 0.01, shape.points[0].y)
      context.stroke()
      return
    }
    case 'arrow': {
      const [left, right] = arrowHead(shape.from, shape.to, shape.size)
      context.strokeStyle = shape.color
      context.lineWidth = shape.size
      context.beginPath()
      context.moveTo(shape.from.x, shape.from.y)
      context.lineTo(shape.to.x, shape.to.y)
      context.moveTo(left.x, left.y)
      context.lineTo(shape.to.x, shape.to.y)
      context.lineTo(right.x, right.y)
      context.stroke()
      return
    }
    case 'rect': {
      const rect = rectOf(shape.from, shape.to)
      context.strokeStyle = shape.color
      context.lineWidth = shape.size
      context.strokeRect(rect.x, rect.y, rect.width, rect.height)
      return
    }
    case 'text': {
      context.font = textFont(shape.size)
      context.textBaseline = 'top'
      // a dark or light outline keeps the text readable on any photo
      context.lineWidth = Math.max(2, textFontSize(shape.size) / 6)
      context.strokeStyle = isLight(shape.color) ? 'rgba(0,0,0,0.6)' : 'rgba(255,255,255,0.8)'
      shape.text.split('\n').forEach((line, index) => {
        const y = shape.at.y + index * textFontSize(shape.size) * 1.2
        context.strokeText(line, shape.at.x, y)
        context.fillStyle = shape.color
        context.fillText(line, shape.at.x, y)
      })
      return
    }
    case 'redact':
      pixelate(context, rectOf(shape.from, shape.to), region, scale)
  }
}

/** Big blocks of the average colour: the text under them cannot be read back. */
function pixelate(context: CanvasRenderingContext2D, rect: Rect, region: Rect, scale: number) {
  const x = Math.round((rect.x - region.x) * scale)
  const y = Math.round((rect.y - region.y) * scale)
  const width = Math.round(rect.width * scale)
  const height = Math.round(rect.height * scale)
  if (width < 1 || height < 1) return
  const block = Math.max(8, Math.round(Math.min(width, height) / 5))
  const small = context.canvas.ownerDocument.createElement('canvas')
  small.width = Math.max(1, Math.ceil(width / block))
  small.height = Math.max(1, Math.ceil(height / block))
  const smallContext = small.getContext('2d')
  if (!smallContext) return
  smallContext.imageSmoothingEnabled = true
  smallContext.drawImage(context.canvas, x, y, width, height, 0, 0, small.width, small.height)
  context.save()
  context.setTransform(1, 0, 0, 1, 0, 0)
  context.imageSmoothingEnabled = false
  context.drawImage(small, 0, 0, small.width, small.height, x, y, width, height)
  context.restore()
}

function isLight(color: string): boolean {
  const hex = /^#([0-9a-f]{6})$/i.exec(color)?.[1]
  if (!hex) return false
  const [r, g, b] = [0, 2, 4].map((at) => parseInt(hex.slice(at, at + 2), 16))
  return 0.299 * r + 0.587 * g + 0.114 * b > 160
}
