import { useEffect, useState } from 'react'

import { sectionOpenKey as key, storedOpen } from '../data/section-open'
import { storage } from '../storage'

/**
 * The web's `useSectionOpen`: a card's open state, kept on the device per card id. The store is async, so the card
 * shows `defaultOpen` for a moment; a tap before the stored value arrives wins. Without an id the card is always open.
 */
export function useSectionOpen(id: string | undefined, defaultOpen: boolean): [boolean, (open: boolean) => void] {
  const [open, setOpen] = useState(id ? defaultOpen : true)
  const [touched, setTouched] = useState(false)
  useEffect(() => {
    if (!id || touched) return
    let live = true
    storage.get(key(id)).then((raw) => { if (live) setOpen(storedOpen(raw, defaultOpen)) }, () => {})
    return () => { live = false }
  }, [id, defaultOpen, touched])
  return [open, (next) => {
    setTouched(true)
    setOpen(next)
    if (id) storage.set(key(id), next ? '1' : '0').catch(() => {})
  }]
}
