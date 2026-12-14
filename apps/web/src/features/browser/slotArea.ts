import type { DesktopTheme } from '@/lib/desktopApp'

/** A CSS colour of Orbit's theme, as the browser computes it (a variable such as `--background`). */
function color(probe: HTMLElement, variable: string): string {
  probe.style.color = `var(${variable})`
  return getComputedStyle(probe).color
}

/** Orbit's look now, for the desktop panel's toolbar: its colours in this theme, its font. */
export function orbitTheme(doc: Document = document): DesktopTheme {
  const probe = doc.createElement('span')
  probe.style.display = 'none'
  doc.body.append(probe)
  try {
    return {
      dark: doc.documentElement.classList.contains('dark'),
      background: color(probe, '--background'),
      card: color(probe, '--card'),
      foreground: color(probe, '--foreground'),
      muted: color(probe, '--muted-foreground'),
      border: color(probe, '--border'),
      accent: color(probe, '--primary'),
      font: getComputedStyle(doc.body).fontFamily,
    }
  } finally {
    probe.remove()
  }
}

/** Orbit's own layers (dialogs, menus, lists) that open over the slot: the panel steps aside while one is open. */
const OVERLAYS = '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"], [data-slot="popover-content"]'

/** Whether one of Orbit's layers covers part of `rect` (the native panel would hide it). */
export function overlayCovers(rect: DOMRect, doc: Document = document): boolean {
  for (const layer of doc.querySelectorAll(OVERLAYS)) {
    const box = layer.getBoundingClientRect()
    if (box.width > 0 && box.height > 0 && box.left < rect.right && box.right > rect.left && box.top < rect.bottom && box.bottom > rect.top) return true
  }
  return false
}

/** The room for the panel in CSS pixels, rounded; null when it is too small or covered by an Orbit layer. */
export function slotArea(rect: DOMRect, covered: boolean): { x: number; y: number; width: number; height: number } | null {
  if (covered || rect.width < 1 || rect.height < 1) return null
  return { x: Math.round(rect.left * 100) / 100, y: Math.round(rect.top * 100) / 100, width: Math.round(rect.width * 100) / 100, height: Math.round(rect.height * 100) / 100 }
}
