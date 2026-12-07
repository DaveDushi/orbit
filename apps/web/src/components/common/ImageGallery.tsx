import { useState, type ReactNode } from 'react'
import type { Attachment } from '@/lib/attachmentLib'
import { ImageGalleryContext } from './imageGalleryContext'
import { ImageViewer } from './ImageViewer'

/**
 * The images of a list (a conversation, a thread) in one viewer: an image that `Attachments` opens inside it shows
 * here, and the arrows go through all of `images`. The viewer is here, not in a row, so it stays when rows unmount.
 */
export function ImageGallery({
  images,
  onLoadOlder,
  onLoadNewer,
  children,
}: {
  /** In list order, oldest first. */
  images: Attachment[]
  /** There are older messages to load. */
  onLoadOlder?: () => void
  /** There are newer messages to load. */
  onLoadNewer?: () => void
  children: ReactNode
}) {
  const [viewing, setViewing] = useState<Attachment | null>(null)
  return (
    <ImageGalleryContext value={setViewing}>
      {children}
      {viewing ? (
        <ImageViewer attachment={viewing} images={images} onLoadOlder={onLoadOlder} onLoadNewer={onLoadNewer} onClose={() => setViewing(null)} />
      ) : null}
    </ImageGalleryContext>
  )
}
