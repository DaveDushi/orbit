// Port of the chat reference ImageViewer: full-screen overlay with filename, zoom %, download, ± / reset / close,
// and previous / next through a list of images (arrow keys, buttons, a swipe).
import { useState, type ComponentProps, type KeyboardEvent } from 'react'
import { ArrowLeft2, ArrowRight2, Copy, Download, Xmark as X } from 'reicon-react'
import { cn } from 'cn'
import { toast } from 'sonner'
import { copyImage } from '@/lib/copyImage'
import type { Attachment } from '@/lib/attachmentLib'
import { arrowStep } from '@/lib/viewerNav'
import { MAX_ZOOM, MIN_ZOOM, RESET_VIEW, zoomAround, type ZoomView } from '@/lib/zoomPan'
import { Button, buttonVariants } from '@/components/ui/button'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { Tip } from '@/components/common/Tip'
import { ZoomableImage } from '@/components/common/ZoomableImage'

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
  const [view, setView] = useState<ZoomView>(RESET_VIEW)
  const zoom = view.zoom
  // Closing plays the dialog's exit first; the caller unmounts the viewer once it has finished.
  const [open, setOpen] = useState(true)
  const close = () => setOpen(false)

  // The bar's buttons and keys zoom around the center; `ZoomableImage` keeps the pan inside the image on its next move.
  function zoomBy(delta: number) {
    setView(delta === 0 ? RESET_VIEW : (current) => zoomAround(current, current.zoom + delta, { x: 0, y: 0 }))
  }

  // Another image starts at 100%, centered.
  function show(next: Attachment) {
    setShown(next)
    setView(RESET_VIEW)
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

  // Escape, focus trap and scroll lock come from the Dialog; focus stays inside it, so zoom keys bubble here.
  function handleKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const delta = arrowStep(event.nativeEvent)
    if (delta !== 0) {
      event.preventDefault()
      return step(delta)
    }
    if (event.key === '+' || event.key === '=') zoomBy(0.5)
    if (event.key === '-' || event.key === '_') zoomBy(-0.5)
    if (event.key === '0') zoomBy(0)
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
            <ViewerBarButton className="text-lg font-bold" title="Zoom out" aria-label="Zoom out" disabled={zoom <= MIN_ZOOM} focusableWhenDisabled onClick={() => zoomBy(-0.5)}>
              −
            </ViewerBarButton>
            <ViewerBarButton size="lg" className="px-3 text-xs font-bold" title="Reset zoom" onClick={() => zoomBy(0)}>
              Reset
            </ViewerBarButton>
            <ViewerBarButton className="text-lg font-bold" title="Zoom in" aria-label="Zoom in" disabled={zoom >= MAX_ZOOM} focusableWhenDisabled onClick={() => zoomBy(0.5)}>
              +
            </ViewerBarButton>
            <ViewerBarButton title="Close image viewer" aria-label="Close image viewer" onClick={close}>
              <X className="size-4" />
            </ViewerBarButton>
          </div>
        </div>
        <div className="relative flex min-h-0 flex-1">
          <ZoomableImage
            key={shown.id}
            src={shown.url}
            alt={shown.fileName}
            view={view}
            onView={setView}
            onSwipe={step}
            onBackgroundClick={close}
            className="p-2 sm:p-6"
            imageClassName="rounded-md shadow-[0_25px_50px_-12px_rgba(0,0,0,0.6)] duration-200 animate-in fade-in zoom-in-95 motion-reduce:animate-none"
          />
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
