// Port of the chat reference ImageViewer: full-screen overlay with filename, zoom %, download, ± / reset / close,
// and previous / next through a list of images (arrow keys, buttons, a swipe).
import { useEffect, useRef, useState, type ComponentProps, type KeyboardEvent, type TouchEvent } from 'react'
import { ArrowLeft2, ArrowRight2, Copy, Download, Xmark as X } from 'reicon-react'
import { cn } from 'cn'
import { toast } from 'sonner'
import { copyImage } from '@/lib/copyImage'
import type { Attachment } from '@/lib/attachmentLib'
import { arrowStep } from '@/lib/viewerNav'
import { Button, buttonVariants } from '@/components/ui/button'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { Tip } from '@/components/common/Tip'

const MIN_ZOOM = 0.5
const MAX_ZOOM = 4
/** A one-finger move this far to the side (px) on an image at 100% goes to the previous or next image. */
const SWIPE_DISTANCE = 60

type Point = { x: number; y: number }
/** The touch gesture in progress: where it started, with the zoom and pan it started from, and where it is now. */
type Gesture = { distance: number; center: Point; zoom: number; pan: Point; last: Point }

const clampZoom = (value: number) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, value))

function touchCenter(touches: TouchEvent['touches']): Point {
  const [a, b = a] = [touches[0], touches[1]]
  return { x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2 }
}

function touchDistance(touches: TouchEvent['touches']): number {
  return touches.length < 2 ? 0 : Math.hypot(touches[0].clientX - touches[1].clientX, touches[0].clientY - touches[1].clientY)
}

/** A light-on-dark control in the viewer's top bar. */
function ViewerBarButton({ className, size = 'icon-lg', title, ...props }: ComponentProps<typeof Button>) {
  return (
    <Tip label={title} side="bottom">
      <Button
        data-slot="image-viewer-button"
        variant="ghost"
        size={size}
        className={cn('bg-white/10 text-white hover:bg-white/15 hover:text-white dark:hover:bg-white/15', className)}
        {...props}
      />
    </Tip>
  )
}

interface ImageViewerProps {
  /** The image it opens on. */
  attachment: Attachment
  /** The images to go through, in order (a conversation's, oldest first). Without it, only `attachment`. */
  images?: Attachment[]
  /** There are images before the first one that are not loaded yet: load them. */
  onLoadOlder?: () => void
  /** There are images after the last one that are not loaded yet: load them. */
  onLoadNewer?: () => void
  onClose: () => void
}

export function ImageViewer({ attachment, images, onLoadOlder, onLoadNewer, onClose }: ImageViewerProps) {
  const [shown, setShown] = useState(attachment)
  // The list can change while the viewer is open (a page of messages comes or goes): the image on show is found by id.
  const list = images?.some((image) => image.id === shown.id) ? images : [shown]
  const index = list.findIndex((image) => image.id === shown.id)
  // A step past the end of the list loaded more: the step is made once the images come.
  const [waiting, setWaiting] = useState<-1 | 0 | 1>(0)
  const hasPrevious = index > 0 || Boolean(onLoadOlder)
  const hasNext = index < list.length - 1 || Boolean(onLoadNewer)
  const [zoom, setZoomState] = useState(1)
  const [pan, setPan] = useState<Point>({ x: 0, y: 0 })
  const [gesturing, setGesturing] = useState(false)
  const gesture = useRef<Gesture | null>(null)
  // The wheel handler reads the newest zoom and pan here: several wheel events can come before one render.
  const view = useRef({ zoom, pan })
  const [stage, setStage] = useState<HTMLElement | null>(null)
  // Closing plays the dialog's exit first; the caller unmounts the viewer once it has finished.
  const [open, setOpen] = useState(true)
  const close = () => setOpen(false)

  // Back at 100% or less there is nothing to pan to, so the image goes back to the center.
  function setZoom(value: number, nextPan: Point = pan) {
    const next = clampZoom(value)
    view.current = { zoom: next, pan: next <= 1 ? { x: 0, y: 0 } : nextPan }
    setZoomState(view.current.zoom)
    setPan(view.current.pan)
  }

  // Another image starts at 100%, centered (the wheel's copy of the zoom is reset in its effect).
  function show(next: Attachment) {
    setShown(next)
    setZoomState(1)
    setPan({ x: 0, y: 0 })
  }

  function step(delta: -1 | 1) {
    const next = list[index + delta]
    setWaiting(0)
    if (next) return show(next)
    const load = delta < 0 ? onLoadOlder : onLoadNewer
    if (!load) return
    setWaiting(delta)
    load()
  }

  // The images of a step past the end came: show the one next to the image on show.
  const arrived = waiting === 0 ? undefined : list[index + waiting]
  if (arrived) {
    setWaiting(0)
    show(arrived)
  }

  // The mouse wheel (and a trackpad pinch) zooms around the pointer. A native listener, because React's
  // wheel listener is passive and cannot stop the page from scrolling.
  useEffect(() => {
    view.current = { zoom: 1, pan: { x: 0, y: 0 } }
    if (!stage) return
    function onWheel(event: WheelEvent) {
      event.preventDefault()
      const { zoom, pan } = view.current
      const next = clampZoom(zoom * Math.exp(-event.deltaY * 0.002))
      const rect = stage!.getBoundingClientRect()
      const at = { x: event.clientX - rect.left - rect.width / 2, y: event.clientY - rect.top - rect.height / 2 }
      setZoom(next, { x: at.x - ((at.x - pan.x) * next) / zoom, y: at.y - ((at.y - pan.y) * next) / zoom })
    }
    stage.addEventListener('wheel', onWheel, { passive: false })
    return () => stage.removeEventListener('wheel', onWheel)
  }, [stage, shown.id])

  // Two fingers pinch to zoom (and move the image with them); one finger pans a zoomed image.
  function startGesture(event: TouchEvent) {
    const center = touchCenter(event.touches)
    gesture.current = { distance: touchDistance(event.touches), center, zoom, pan, last: center }
    setGesturing(true)
  }

  function moveGesture(event: TouchEvent) {
    const start = gesture.current
    if (!start) return
    const center = touchCenter(event.touches)
    start.last = center
    const distance = touchDistance(event.touches)
    const pinching = event.touches.length >= 2 && start.distance > 0
    if (!pinching && start.zoom <= 1) return
    setZoom(pinching ? (start.zoom * distance) / start.distance : start.zoom, {
      x: start.pan.x + center.x - start.center.x,
      y: start.pan.y + center.y - start.center.y,
    })
  }

  function endGesture(event: TouchEvent) {
    // Lifting one of two fingers goes on as a pan from where the image is now.
    if (event.touches.length > 0) return startGesture(event)
    const start = gesture.current
    gesture.current = null
    setGesturing(false)
    // One finger to the side on an image at 100% or less: the next image (to the left) or the previous one.
    if (!start || start.distance > 0 || start.zoom > 1) return
    const dx = start.last.x - start.center.x
    if (Math.abs(dx) >= SWIPE_DISTANCE && Math.abs(dx) > Math.abs(start.last.y - start.center.y)) step(dx < 0 ? 1 : -1)
  }

  // Escape, focus trap and scroll lock come from the Dialog; focus stays inside it, so zoom keys bubble here.
  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const delta = arrowStep(event.nativeEvent)
    if (delta !== 0) {
      event.preventDefault()
      return step(delta)
    }
    if (event.key === '+' || event.key === '=') setZoom(zoom + 0.25)
    if (event.key === '-' || event.key === '_') setZoom(zoom - 0.25)
    if (event.key === '0') setZoom(1)
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) setOpen(false)
      }}
      onOpenChangeComplete={(next) => {
        if (!next) onClose()
      }}
    >
      <DialogContent
        mobileSheet={false}
        showCloseButton={false}
        aria-label={shown.fileName}
        onKeyDown={handleKeyDown}
        className="top-0 right-0 left-0 z-[100] flex h-[var(--app-height,100svh)] max-h-[var(--app-height,100svh)] w-full max-w-none translate-x-0 translate-y-0 flex-col gap-0 overflow-hidden rounded-none bg-black/90 p-0 pt-[env(safe-area-inset-top,0px)] pr-[env(safe-area-inset-right,0px)] pb-[env(safe-area-inset-bottom,0px)] pl-[env(safe-area-inset-left,0px)] text-white ring-0 backdrop-blur-sm duration-150 motion-reduce:animate-none sm:max-w-none"
      >
        <div className="flex h-14 shrink-0 items-center justify-between gap-3 overflow-x-auto border-b border-white/10 px-4 duration-200 animate-in slide-in-from-top-2 motion-reduce:animate-none">
          <div className="min-w-0">
            <div className="truncate text-sm font-bold">{shown.fileName}</div>
            <div className="text-xs font-semibold text-white/55 tabular-nums">
              {list.length > 1 ? `${index + 1} / ${list.length} · ` : ''}
              {Math.round(zoom * 100)}%
            </div>
          </div>
          <div className="flex items-center gap-2">
            <ViewerBarButton title="Copy image" aria-label="Copy image" onClick={() => {
              void copyImage(shown.url).then(
                () => toast('Image copied'),
                () => toast.error('Could not copy the image. Try downloading it instead.'),
              )
            }}>
              <Copy className="size-4" />
            </ViewerBarButton>
            <Tip label="Download image" side="bottom">
              <a
                data-slot="image-viewer-button"
                href={shown.url}
                download={shown.fileName}
                className={cn(buttonVariants({ variant: 'ghost', size: 'icon-lg' }), 'bg-white/10 text-white hover:bg-white/15 hover:text-white dark:hover:bg-white/15')}
                aria-label="Download image"
                onClick={(e) => e.stopPropagation()}
              >
                <Download className="size-4" />
              </a>
            </Tip>
            <ViewerBarButton className="text-lg font-bold" title="Zoom out" aria-label="Zoom out" onClick={() => setZoom(zoom - 0.25)}>
              −
            </ViewerBarButton>
            <ViewerBarButton size="lg" className="px-3 text-xs font-bold" title="Reset zoom" onClick={() => setZoom(1)}>
              Reset
            </ViewerBarButton>
            <ViewerBarButton className="text-lg font-bold" title="Zoom in" aria-label="Zoom in" onClick={() => setZoom(zoom + 0.25)}>
              +
            </ViewerBarButton>
            <ViewerBarButton title="Close image viewer" aria-label="Close image viewer" onClick={close}>
              <X className="size-4" />
            </ViewerBarButton>
          </div>
        </div>
        <div className="relative flex min-h-0 flex-1">
          <Button type="button" variant="ghost" className="flex h-auto min-h-0 w-full flex-1 shrink! cursor-zoom-out items-center justify-center overflow-auto rounded-none border-0 p-2 font-normal whitespace-normal select-auto hover:bg-transparent touch-none sm:p-6 dark:hover:bg-transparent active:not-aria-[haspopup]:translate-y-0"
            ref={setStage}
            title="Close image viewer"
            onClick={close}
            onTouchStart={startGesture}
            onTouchMove={moveGesture}
            onTouchEnd={endGesture}
            onTouchCancel={endGesture}
          >
            <img
              key={shown.id}
              src={shown.url}
              alt={shown.fileName}
              draggable={false}
              className={cn(
                'max-h-full max-w-full origin-center rounded-md object-contain shadow-[0_25px_50px_-12px_rgba(0,0,0,0.6)] select-none duration-200 animate-in fade-in zoom-in-95 motion-reduce:animate-none',
                // No transition while a finger moves the image: it must follow the finger without lag.
                gesturing ? 'transition-none' : 'transition-transform',
              )}
              style={{ transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})` }}
              onClick={(e) => e.stopPropagation()}
            />
          </Button>
          {hasPrevious || hasNext ? (
            <>
              <ViewerBarButton
                title="Previous image"
                aria-label="Previous image"
                aria-busy={waiting === -1 || undefined}
                className={cn('absolute top-1/2 left-3 -translate-y-1/2', !hasPrevious && 'invisible')}
                onClick={() => step(-1)}
              >
                <ArrowLeft2 className="size-5" />
              </ViewerBarButton>
              <ViewerBarButton
                title="Next image"
                aria-label="Next image"
                aria-busy={waiting === 1 || undefined}
                className={cn('absolute top-1/2 right-3 -translate-y-1/2', !hasNext && 'invisible')}
                onClick={() => step(1)}
              >
                <ArrowRight2 className="size-5" />
              </ViewerBarButton>
            </>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  )
}
