// The image editor's screen, the same on the web (a dialog, loaded on first use) and in the iPhone app (a web view):
// a canvas with the image and the edits, the tools under it, and Cancel, Undo, Redo and Save above it. It styles
// itself (inline styles from `colors`), so it needs no CSS of the app around it.
import { type CSSProperties, type PointerEvent as ReactPointerEvent, type ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react'

import {
  commit,
  cropFrom,
  EDIT_COLORS,
  type EditHistory,
  newHistory,
  outputRect,
  paintEdit,
  type Point,
  rectOf,
  redo,
  rotateClockwise,
  rotatedSize,
  type Shape,
  strokeWidths,
  textFontSize,
  undo,
} from './imageEdit'

export interface ImageEditorColors {
  background: string
  foreground: string
  muted: string
  mutedForeground: string
  border: string
  primary: string
  primaryForeground: string
}

export interface ImageEditorProps {
  /** The image: an object URL or a `data:` URL. */
  source: string
  colors: ImageEditorColors
  /** The edited image, at its full size. */
  onSave: (canvas: HTMLCanvasElement) => void
  onCancel: () => void
}

type Tool = 'crop' | 'pen' | 'arrow' | 'rect' | 'text' | 'redact'

const TOOLS: { tool: Tool; label: string; icon: ReactNode }[] = [
  { tool: 'crop', label: 'Crop', icon: <path d="M6 2v14a2 2 0 0 0 2 2h14M18 22V8a2 2 0 0 0-2-2H2" /> },
  { tool: 'pen', label: 'Draw', icon: <path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" /> },
  { tool: 'arrow', label: 'Arrow', icon: <path d="M5 19 19 5M9 5h10v10" /> },
  { tool: 'rect', label: 'Rectangle', icon: <rect x="3" y="5" width="18" height="14" rx="1" /> },
  { tool: 'text', label: 'Text', icon: <path d="M4 7V4h16v3M9 20h6M12 4v16" /> },
  { tool: 'redact', label: 'Blur', icon: <path d="M3 3h6v6H3zM15 3h6v6h-6zM9 9h6v6H9zM3 15h6v6H3zM15 15h6v6h-6z" /> },
]

/** What the pointer draws before it lets go. */
type Draft = { kind: 'shape'; shape: Shape } | { kind: 'crop'; from: Point; to: Point } | null

export function ImageEditor({ source, colors, onSave, onCancel }: ImageEditorProps) {
  const [image, setImage] = useState<HTMLImageElement | null>(null)
  const [failed, setFailed] = useState(false)
  const [history, setHistory] = useState<EditHistory>(() => newHistory())
  const [tool, setTool] = useState<Tool>('pen')
  const [color, setColor] = useState<string>(EDIT_COLORS[0])
  const [sizeIndex, setSizeIndex] = useState(1)
  const [draft, setDraft] = useState<Draft>(null)
  const [typing, setTyping] = useState<{ at: Point; text: string } | null>(null)
  const [stage, setStage] = useState({ width: 0, height: 0 })
  const stageRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const element = new Image()
    element.onload = () => setImage(element)
    element.onerror = () => setFailed(true)
    element.src = source
  }, [source])

  useLayoutEffect(() => {
    const element = stageRef.current
    if (!element) return
    const observer = new ResizeObserver(() => setStage({ width: element.clientWidth, height: element.clientHeight }))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  const state = history.present
  const width = image?.naturalWidth ?? 0
  const height = image?.naturalHeight ?? 0
  const full = { x: 0, y: 0, ...rotatedSize(width, height, state.rotation) }
  // the crop tool shows the whole image with the crop marked; the others show what is saved
  const region = tool === 'crop' ? full : outputRect(width, height, state)
  const scale = region.width > 0 && region.height > 0 ? Math.min(4, (stage.width - 16) / region.width, (stage.height - 16) / region.height) : 0
  const size = strokeWidths(full.width, full.height)[sizeIndex]
  const shownCrop = draft?.kind === 'crop' ? rectOf(draft.from, draft.to) : state.crop

  useLayoutEffect(() => {
    const canvas = canvasRef.current
    const context = canvas?.getContext('2d')
    if (!canvas || !context || !image || scale <= 0) return
    const ratio = window.devicePixelRatio || 1
    canvas.width = Math.max(1, Math.round(region.width * scale * ratio))
    canvas.height = Math.max(1, Math.round(region.height * scale * ratio))
    context.clearRect(0, 0, canvas.width, canvas.height)
    const shapes = draft?.kind === 'shape' ? [...state.shapes, draft.shape] : state.shapes
    paintEdit(context, image, width, height, { ...state, shapes }, region, scale * ratio)
    if (tool === 'crop' && shownCrop) {
      const s = scale * ratio
      context.save()
      context.fillStyle = 'rgba(0,0,0,0.55)'
      context.beginPath()
      context.rect(0, 0, canvas.width, canvas.height)
      context.rect(shownCrop.x * s, shownCrop.y * s, shownCrop.width * s, shownCrop.height * s)
      context.fill('evenodd')
      context.setLineDash([6 * ratio, 4 * ratio])
      context.strokeStyle = '#ffffff'
      context.lineWidth = 2 * ratio
      context.strokeRect(shownCrop.x * s, shownCrop.y * s, shownCrop.width * s, shownCrop.height * s)
      context.restore()
    }
  })

  function toImage(event: ReactPointerEvent<HTMLCanvasElement>): Point {
    const box = event.currentTarget.getBoundingClientRect()
    return { x: (event.clientX - box.left) / scale + region.x, y: (event.clientY - box.top) / scale + region.y }
  }

  // The text being typed, also for a blur that comes after a click has placed it already.
  const typed = useRef(typing)
  function type(next: { at: Point; text: string } | null) {
    typed.current = next
    setTyping(next)
  }
  function finishTyping() {
    const done = typed.current
    type(null)
    if (done && done.text.trim()) setHistory((current) => commit(current, { ...current.present, shapes: [...current.present.shapes, { kind: 'text', color, size, at: done.at, text: done.text }] }))
  }

  function onPointerDown(event: ReactPointerEvent<HTMLCanvasElement>) {
    if (!image || event.button > 0) return
    const at = toImage(event)
    if (tool === 'text') {
      // a click elsewhere places the text being typed first
      if (typing) finishTyping()
      else type({ at, text: '' })
      event.preventDefault()
      return
    }
    event.currentTarget.setPointerCapture(event.pointerId)
    if (tool === 'crop') setDraft({ kind: 'crop', from: at, to: at })
    else if (tool === 'pen') setDraft({ kind: 'shape', shape: { kind: 'pen', color, size, points: [at] } })
    else if (tool === 'redact') setDraft({ kind: 'shape', shape: { kind: 'redact', from: at, to: at } })
    else setDraft({ kind: 'shape', shape: { kind: tool, color, size, from: at, to: at } })
  }

  function onPointerMove(event: ReactPointerEvent<HTMLCanvasElement>) {
    if (!draft) return
    const at = toImage(event)
    if (draft.kind === 'crop') return setDraft({ ...draft, to: at })
    const shape = draft.shape
    if (shape.kind === 'pen') {
      const last = shape.points[shape.points.length - 1]
      if (Math.hypot(at.x - last.x, at.y - last.y) * scale < 2) return
      setDraft({ kind: 'shape', shape: { ...shape, points: [...shape.points, at] } })
    } else if (shape.kind !== 'text') setDraft({ kind: 'shape', shape: { ...shape, to: at } })
  }

  function onPointerUp() {
    const done = draft
    setDraft(null)
    if (!done) return
    if (done.kind === 'crop') {
      const crop = cropFrom(done.from, done.to, full.width, full.height)
      if (crop) setHistory((current) => commit(current, { ...current.present, crop }))
      return
    }
    const shape = done.shape
    // a click with a line tool is not a shape (with the pen it is a dot)
    if (shape.kind !== 'pen' && shape.kind !== 'text' && Math.hypot(shape.to.x - shape.from.x, shape.to.y - shape.from.y) * scale < 4) return
    setHistory((current) => commit(current, { ...current.present, shapes: [...current.present.shapes, shape] }))
  }

  function rotate() {
    finishTyping()
    setHistory((current) => commit(current, rotateClockwise(current.present, rotatedSize(width, height, current.present.rotation).height)))
  }

  function save() {
    if (!image) return
    if (history.past.length === 0) return onCancel()
    const out = outputRect(width, height, state)
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(out.width))
    canvas.height = Math.max(1, Math.round(out.height))
    const context = canvas.getContext('2d')
    if (!context) return
    paintEdit(context, image, width, height, state, out, 1)
    onSave(canvas)
  }

  // Ctrl/⌘ Z undoes, with Shift (or Ctrl Y) it redoes; not while text is typed.
  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if (typing || !(event.metaKey || event.ctrlKey)) return
      const key = event.key.toLowerCase()
      if (key === 'z' || key === 'y') {
        event.preventDefault()
        setHistory((current) => (key === 'y' || event.shiftKey ? redo(current) : undo(current)))
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [typing])

  const button = (active = false, disabled = false): CSSProperties => ({
    display: 'inline-flex',
    alignItems: 'center',
    justifyContent: 'center',
    gap: 6,
    height: 36,
    minWidth: 36,
    padding: '0 10px',
    borderRadius: 8,
    border: 'none',
    font: 'inherit',
    fontSize: 13,
    cursor: disabled ? 'default' : 'pointer',
    opacity: disabled ? 0.4 : 1,
    color: active ? colors.primaryForeground : colors.foreground,
    background: active ? colors.primary : 'transparent',
    touchAction: 'manipulation',
  })
  const icon = (path: ReactNode) => (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      {path}
    </svg>
  )
  const drawing = tool === 'pen' || tool === 'arrow' || tool === 'rect' || tool === 'text'

  return (
    <div
      data-slot="image-editor"
      style={{ display: 'flex', flexDirection: 'column', width: '100%', height: '100%', background: colors.background, color: colors.foreground, fontFamily: 'system-ui, -apple-system, "Segoe UI", sans-serif', userSelect: 'none', WebkitUserSelect: 'none' }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 4, padding: '6px 8px', borderBottom: `1px solid ${colors.border}` }}>
        <button type="button" style={button()} onClick={onCancel}>
          Cancel
        </button>
        <div style={{ flex: 1, textAlign: 'center', fontSize: 14, fontWeight: 600 }}>Edit image</div>
        <button type="button" aria-label="Undo" title="Undo" style={button(false, history.past.length === 0)} disabled={history.past.length === 0} onClick={() => setHistory(undo)}>
          {icon(<path d="M9 14 4 9l5-5M4 9h10.5a5.5 5.5 0 0 1 0 11H11" />)}
        </button>
        <button type="button" aria-label="Redo" title="Redo" style={button(false, history.future.length === 0)} disabled={history.future.length === 0} onClick={() => setHistory(redo)}>
          {icon(<path d="m15 14 5-5-5-5M20 9H9.5a5.5 5.5 0 0 0 0 11H13" />)}
        </button>
        <button type="button" style={{ ...button(true, !image), fontWeight: 600 }} disabled={!image} onClick={save}>
          Save
        </button>
      </div>

      <div ref={stageRef} style={{ position: 'relative', flex: 1, minHeight: 0, display: 'flex', alignItems: 'center', justifyContent: 'center', background: colors.muted, overflow: 'hidden' }}>
        {failed ? (
          <div style={{ fontSize: 14, color: colors.mutedForeground }}>This image could not be opened.</div>
        ) : image && scale > 0 ? (
          <div style={{ position: 'relative', width: region.width * scale, height: region.height * scale }}>
            <canvas
              ref={canvasRef}
              aria-label="Image"
              style={{ display: 'block', width: '100%', height: '100%', touchAction: 'none', cursor: tool === 'text' ? 'text' : 'crosshair' }}
              onPointerDown={onPointerDown}
              onPointerMove={onPointerMove}
              onPointerUp={onPointerUp}
              onPointerCancel={() => setDraft(null)}
            />
            {typing ? (
              <input
                autoFocus
                aria-label="Text"
                value={typing.text}
                placeholder="Text"
                onChange={(event) => type({ ...typing, text: event.target.value })}
                onBlur={finishTyping}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') finishTyping()
                  if (event.key === 'Escape') {
                    event.stopPropagation()
                    type(null)
                  }
                }}
                style={{
                  position: 'absolute',
                  left: (typing.at.x - region.x) * scale,
                  top: (typing.at.y - region.y) * scale,
                  minWidth: 120,
                  padding: 0,
                  border: `1px dashed ${colors.primary}`,
                  outline: 'none',
                  background: 'rgba(0,0,0,0.15)',
                  color,
                  fontWeight: 600,
                  fontSize: Math.max(14, textFontSize(size) * scale),
                  lineHeight: 1.2,
                  fontFamily: 'system-ui, -apple-system, "Segoe UI", sans-serif',
                }}
              />
            ) : null}
          </div>
        ) : null}
      </div>

      <div style={{ display: 'flex', flexDirection: 'column', gap: 4, padding: '6px 8px', borderTop: `1px solid ${colors.border}` }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 6, minHeight: 36, flexWrap: 'wrap' }}>
          {drawing ? (
            <>
              {EDIT_COLORS.map((swatch) => (
                <button
                  key={swatch}
                  type="button"
                  aria-label={`Colour ${swatch}`}
                  aria-pressed={swatch === color}
                  onClick={() => setColor(swatch)}
                  style={{ width: 26, height: 26, borderRadius: 13, background: swatch, cursor: 'pointer', border: `2px solid ${swatch === color ? colors.primary : colors.border}`, boxShadow: swatch === color ? `0 0 0 2px ${colors.background} inset` : undefined }}
                />
              ))}
              <span style={{ width: 1, height: 22, background: colors.border, margin: '0 4px' }} />
              {(['Small', 'Medium', 'Large'] as const).map((label, index) => (
                <button key={label} type="button" aria-label={`${label} size`} aria-pressed={index === sizeIndex} style={button(index === sizeIndex)} onClick={() => setSizeIndex(index)}>
                  <span style={{ width: 4 + index * 4, height: 4 + index * 4, borderRadius: 8, background: 'currentColor' }} />
                </button>
              ))}
            </>
          ) : tool === 'crop' ? (
            <>
              <span style={{ fontSize: 13, color: colors.mutedForeground }}>Drag over the part to keep</span>
              {state.crop ? (
                <button type="button" style={button()} onClick={() => setHistory((current) => commit(current, { ...current.present, crop: null }))}>
                  Reset crop
                </button>
              ) : null}
            </>
          ) : (
            <span style={{ fontSize: 13, color: colors.mutedForeground }}>Drag over what to hide</span>
          )}
        </div>
        <div role="toolbar" aria-label="Tools" style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', gap: 2, flexWrap: 'wrap' }}>
          {TOOLS.map((item) => (
            <button
              key={item.tool}
              type="button"
              aria-label={item.label}
              title={item.label}
              aria-pressed={tool === item.tool}
              style={button(tool === item.tool)}
              onClick={() => {
                finishTyping()
                setTool(item.tool)
              }}
            >
              {icon(item.icon)}
            </button>
          ))}
          <button type="button" aria-label="Rotate" title="Rotate" style={button()} onClick={rotate} disabled={!image}>
            {icon(<path d="M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5" />)}
          </button>
        </div>
      </div>
    </div>
  )
}
