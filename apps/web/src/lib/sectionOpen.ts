import { useState } from 'react'

/** Open or closed cards belong to the person on this device, so they live in `localStorage`, not on the account. */
const key = (id: string) => `orbit:section-open:${id}`

/** The stored state of a card, or `fallback` when none is stored (or the value is not one we wrote). */
export function storedOpen(raw: string | null, fallback: boolean): boolean {
  return raw === '1' ? true : raw === '0' ? false : fallback
}

/** A card's open state, kept per card id. Without an id the card is always open. */
export function useSectionOpen(id: string | undefined, defaultOpen: boolean): [boolean, (open: boolean) => void] {
  const [open, setOpen] = useState(() => {
    if (!id) return true
    try {
      return storedOpen(window.localStorage.getItem(key(id)), defaultOpen)
    } catch {
      return defaultOpen
    }
  })
  return [open, (next) => {
    setOpen(next)
    if (!id) return
    try {
      window.localStorage.setItem(key(id), next ? '1' : '0')
    } catch {
      // private mode or a full disk: the card still opens, it is only not remembered
    }
  }]
}
