import { createContext } from 'react'
import type { Attachment } from '@/lib/attachmentLib'

/** Opens an image in the viewer of the list around it (`ImageGallery`), to go through all of the list's images. */
export const ImageGalleryContext = createContext<((image: Attachment) => void) | null>(null)
