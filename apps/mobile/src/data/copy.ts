import * as Clipboard from 'expo-clipboard'

import { showToast } from '../ui/Toast'

/**
 * Puts `text` on the system clipboard and says so (`done`), as the web's copy actions do. iOS shows nothing when an
 * app writes the clipboard, so without the note a copy looks like it did nothing.
 */
export async function copyText(text: string, done = 'Copied'): Promise<boolean> {
  const copied = await Clipboard.setStringAsync(text).catch(() => false)
  showToast(copied ? done : 'Could not copy. Try again.')
  return copied
}
