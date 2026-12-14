'use dom'

// The composer's image editor in a web view: the web's editor (`@orbit/editor/ImageEditor`), so crop, rotate, the
// drawings, text and blur boxes work and look the same on both. The image comes in and goes out as a `data:` URL.
import { ImageEditor, type ImageEditorColors } from '@orbit/editor/ImageEditor'
import type { DOMProps } from 'expo/dom'

export interface ImageEditorDomProps {
  dom?: DOMProps
  /** The image as a `data:` URL. */
  source: string
  /** The type to save as: `image/png` or `image/jpeg`. */
  type: string
  colors: ImageEditorColors
  onSave: (dataUrl: string) => Promise<void>
  onCancel: () => Promise<void>
}

export default function ImageEditorDom({ source, type, colors, onSave, onCancel }: ImageEditorDomProps) {
  return (
    <div style={{ position: 'fixed', inset: 0 }}>
      <ImageEditor source={source} colors={colors} onSave={(canvas) => void onSave(canvas.toDataURL(type, 0.92))} onCancel={() => void onCancel()} />
    </div>
  )
}
