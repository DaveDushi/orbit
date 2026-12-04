import { createContext, use, useEffect, useId } from 'react'
import { Platform } from 'react-native'

/** Given by a Modal that holds other Modals (the drawer): see `data/nested-modals.ts`. */
export const ModalLayer = createContext<((id: string, shown: boolean) => void) | null>(null)

/**
 * Tells the enclosing `ModalLayer` that this Modal is up, from when it shows until it has gone. Give the result to the
 * Modal's `onDismiss`: iOS removes a Modal only after `visible` turns false, and says so there.
 */
export function useNestedModal(visible: boolean): () => void {
  const report = use(ModalLayer)
  const id = useId()
  useEffect(() => {
    if (visible) report?.(id, true)
    // only iOS calls onDismiss; elsewhere a Modal is gone once it hides
    else if (Platform.OS !== 'ios') report?.(id, false)
  }, [visible, report, id])
  useEffect(() => () => report?.(id, false), [report, id])
  return () => report?.(id, false)
}
