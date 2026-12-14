import { editedName, editedType } from '@orbit/editor/imageEdit'
import { lazy, Suspense, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { Dialog, DialogContent, DialogTitle } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'

// The editor (canvas code) loads on the first Edit, not with the chat.
const ImageEditor = lazy(() => import('@orbit/editor/ImageEditor').then((module) => ({ default: module.ImageEditor })))

const COLORS = {
  background: 'var(--background)',
  foreground: 'var(--foreground)',
  muted: 'var(--muted)',
  mutedForeground: 'var(--muted-foreground)',
  border: 'var(--border)',
  primary: 'var(--primary)',
  primaryForeground: 'var(--primary-foreground)',
}

/**
 * Edits an image of the composer before it is sent: crop, rotate, drawings, arrows, rectangles, text and blur boxes.
 * Save gives the edited file, Cancel (or Esc) keeps the original.
 */
export function ImageEditDialog({ file, onSave, onClose }: { file: File; onSave: (edited: File) => void; onClose: () => void }) {
  const [source, setSource] = useState<string | null>(null)
  useEffect(() => {
    const url = URL.createObjectURL(file)
    // the URL is an external resource: it is made here so the cleanup can revoke it
    // oxlint-disable-next-line react/set-state-in-effect
    setSource(url)
    return () => URL.revokeObjectURL(url)
  }, [file])

  function save(canvas: HTMLCanvasElement) {
    const type = editedType(file.type)
    canvas.toBlob(
      (blob) => {
        if (!blob) return void toast.error('Could not save the image. Try again.')
        onSave(new File([blob], editedName(file.name || 'Pasted image', type), { type }))
        onClose()
      },
      type,
      0.92,
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(open, details) => {
        // a click beside the editor would drop the edits: only Cancel and Esc close it
        if (details.reason === 'outside-press') return details.cancel()
        if (!open) onClose()
      }}
    >
      <DialogContent showCloseButton={false} mobileSheet={false} className="flex flex-col h-[min(860px,calc(var(--app-height,100dvh)-2rem))] max-w-[calc(100%-2rem)] overflow-hidden p-0 sm:max-w-5xl">
        <DialogTitle className="sr-only">Edit image</DialogTitle>
        <Suspense
          fallback={
            <div className="flex size-full items-center justify-center">
              <Spinner />
            </div>
          }
        >
          {source ? <ImageEditor source={source} colors={COLORS} onSave={save} onCancel={onClose} /> : null}
        </Suspense>
      </DialogContent>
    </Dialog>
  )
}
