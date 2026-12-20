/** The cloud browser's live frames on the phone: a JPEG `ArrayBuffer` as an image address (`data:` URL). */
export function jpegDataUrl(buffer: ArrayBuffer): string {
  const bytes = new Uint8Array(buffer)
  let binary = ''
  // in chunks: one fromCharCode call per byte is slow, one call with all of them overflows the stack
  for (let at = 0; at < bytes.length; at += 0x8000) binary += String.fromCharCode(...bytes.subarray(at, at + 0x8000))
  return `data:image/jpeg;base64,${btoa(binary)}`
}

/** A one-finger drag on the picture scrolls the page: the page moves the other way, in page pixels. */
export function dragToWheel(dy: number, dx: number, scale: number): { deltaX: number; deltaY: number } {
  const factor = scale > 0 ? 1 / scale : 1
  return { deltaX: Math.round(-dx * factor) || 0, deltaY: Math.round(-dy * factor) || 0 }
}
