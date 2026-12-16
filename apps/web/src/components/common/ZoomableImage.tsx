// An image to zoom and pan in a full-screen viewer (`ImageViewer`, the image preview of `FileViewer`): the wheel and a
// trackpad pinch zoom around the pointer, two fingers pinch, a double click or double tap zooms in or back to 100%,
// and a drag (mouse or one finger) pans a zoomed image. The parent keeps the view (its bar shows the zoom).
import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent } from 'react'
import { cn } from 'cn'
import { clampView, swipeStep, toggleZoom, zoomAround, type Point, type ZoomView } from '@/lib/zoomPan'

/** Two taps this close in time (ms) and place (px) are a double tap; a pointer that moves this far is a drag. */
const DOUBLE_TAP_MS = 300
const TAP_SLOP = 8

/** The pointers down now, and the gesture they started: the view, the center and the distance between two fingers. */
type Gesture = { view: ZoomView; center: Point; distance: number; first: Point; last: Point; touch: boolean }

function centerOf(points: Point[]): Point {
  const [a, b = a] = points
  return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
}

function distanceOf(points: Point[]): number {
  return points.length < 2 ? 0 : Math.hypot(points[0].x - points[1].x, points[0].y - points[1].y)
}

/** A point in px from the stage's center. */
function stagePoint(stage: HTMLElement, clientX: number, clientY: number): Point {
  const rect = stage.getBoundingClientRect()
  return { x: clientX - rect.left - rect.width / 2, y: clientY - rect.top - rect.height / 2 }
}

/** Clamp the view to the image and stage as laid out now (their size at 100%: transforms do not change it). */
function fit(view: ZoomView, stage: HTMLElement, image: HTMLImageElement | null): ZoomView {
  if (!image) return view
  return clampView(view, { width: image.offsetWidth, height: image.offsetHeight }, { width: stage.clientWidth, height: stage.clientHeight })
}

interface ZoomableImageProps {
  src: string
  alt: string
  view: ZoomView
  onView: (view: ZoomView) => void
  /** A finger swipe to the side on an image at 100%: -1 previous, 1 next. */
  onSwipe?: (delta: -1 | 1) => void
  /** A click on the dark area around the image (not after a drag). */
  onBackgroundClick?: () => void
  className?: string
  imageClassName?: string
  'data-drive-preview'?: string
}

export function ZoomableImage({ src, alt, view, onView, onSwipe, onBackgroundClick, className, imageClassName, ...data }: ZoomableImageProps) {
  const [stage, setStage] = useState<HTMLDivElement | null>(null)
  const image = useRef<HTMLImageElement>(null)
  const pointers = useRef(new Map<number, Point>())
  const gesture = useRef<Gesture | null>(null)
  const [gesturing, setGesturing] = useState(false)
  // A drag ends with a click on what is under the pointer: that click must not close the viewer. Nor does a press
  // that started on the image (with the pointer captured, its click can come from the stage).
  const dragged = useRef(false)
  const onImage = useRef(false)
  const lastTap = useRef<{ at: number; point: Point } | null>(null)
  // Handlers read the newest view here: several events can come before one render.
  const current = useRef(view)
  const change = useRef(onView)
  useLayoutEffect(() => {
    current.current = view
    change.current = onView
  })
  // A view from the parent (its zoom buttons, which zoom around the center) is kept inside the image too.
  useLayoutEffect(() => {
    if (!stage) return
    const fitted = fit(view, stage, image.current)
    if (fitted.zoom !== view.zoom || fitted.x !== view.x || fitted.y !== view.y) change.current(fitted)
  }, [stage, view])

  /** A point in px from the stage's center. */
  const toStage = (clientX: number, clientY: number) => stagePoint(stage!, clientX, clientY)

  function apply(next: ZoomView) {
    current.current = fit(next, stage!, image.current)
    change.current(current.current)
  }

  // A native listener: React's wheel listener is passive and cannot stop the page from scrolling, or the desktop
  // app's web view from zooming the whole page on Ctrl + wheel (a trackpad pinch is a Ctrl + wheel too).
  useEffect(() => {
    if (!stage) return
    function onWheel(event: WheelEvent) {
      event.preventDefault()
      const view = current.current
      // A trackpad pinch sends small steps; a mouse wheel's steps are about 100.
      const speed = event.ctrlKey ? 0.01 : 0.002
      const at = stagePoint(stage!, event.clientX, event.clientY)
      current.current = fit(zoomAround(view, view.zoom * Math.exp(-event.deltaY * speed), at), stage!, image.current)
      change.current(current.current)
    }
    stage.addEventListener('wheel', onWheel, { passive: false })
    return () => stage.removeEventListener('wheel', onWheel)
  }, [stage])

  // A new set of pointers (a finger more or less) starts the gesture again from the view as it is now.
  function startGesture(touch: boolean) {
    const points = [...pointers.current.values()]
    const center = centerOf(points)
    const previous = gesture.current
    gesture.current = {
      view: current.current,
      center,
      distance: distanceOf(points),
      first: previous?.first ?? center,
      last: center,
      touch,
    }
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.pointerType === 'mouse' && event.button !== 0) return
    // Keep the moves when the pointer leaves the stage (over the bar, out of the window).
    event.currentTarget.setPointerCapture(event.pointerId)
    if (pointers.current.size === 0) {
      dragged.current = false
      onImage.current = event.target === image.current
      gesture.current = null
    }
    pointers.current.set(event.pointerId, toStage(event.clientX, event.clientY))
    startGesture(event.pointerType === 'touch')
    setGesturing(true)
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const start = gesture.current
    if (!start || !pointers.current.has(event.pointerId)) return
    pointers.current.set(event.pointerId, toStage(event.clientX, event.clientY))
    const points = [...pointers.current.values()]
    const center = centerOf(points)
    start.last = center
    if (Math.hypot(center.x - start.first.x, center.y - start.first.y) > TAP_SLOP) dragged.current = true
    if (points.length >= 2 && start.distance > 0) {
      apply(zoomAround(start.view, (start.view.zoom * distanceOf(points)) / start.distance, start.center, center))
    } else if (start.view.zoom > 1) {
      apply({ ...start.view, x: start.view.x + center.x - start.center.x, y: start.view.y + center.y - start.center.y })
    }
  }

  function onPointerUp(event: PointerEvent<HTMLDivElement>) {
    if (!pointers.current.delete(event.pointerId)) return
    const start = gesture.current
    if (pointers.current.size > 0) return startGesture(event.pointerType === 'touch')
    gesture.current = null
    setGesturing(false)
    if (!start || event.type === 'pointercancel') return
    const now = performance.now()
    if (!dragged.current) {
      const point = start.last
      const previous = lastTap.current
      const double = previous && now - previous.at < DOUBLE_TAP_MS && Math.hypot(point.x - previous.point.x, point.y - previous.point.y) < 30
      lastTap.current = double ? null : { at: now, point }
      // Only on the image: a tap on the dark area around it closes the viewer.
      if (double && onImage.current) apply(toggleZoom(current.current, point))
      return
    }
    lastTap.current = null
    // One finger to the side on an image at 100%: the next image (to the left) or the previous one.
    if (start.touch && start.view.zoom <= 1 && current.current.zoom <= 1 && start.distance === 0) {
      const delta = swipeStep(start.last.x - start.first.x, start.last.y - start.first.y)
      if (delta !== 0) onSwipe?.(delta)
    }
  }

  function onClick() {
    if (dragged.current || onImage.current) return
    onBackgroundClick?.()
  }

  return (
    <div
      ref={setStage}
      className={cn('flex min-h-0 min-w-0 flex-1 touch-none items-center justify-center overflow-hidden select-none', view.zoom > 1 && 'cursor-grab active:cursor-grabbing', className)}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      onClick={onClick}
    >
      <img
        ref={image}
        src={src}
        alt={alt}
        draggable={false}
        className={cn(
          'max-h-full max-w-full origin-center object-contain select-none',
          // No transition while a pointer moves the image: it must follow without lag.
          gesturing ? 'transition-none' : 'transition-transform duration-150',
          view.zoom <= 1 && 'cursor-zoom-in',
          imageClassName,
        )}
        style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${view.zoom})` }}
        {...data}
      />
    </div>
  )
}
