/** Secure Store keys allow only letters, digits, `.`, `-` and `_`. */
export const sectionOpenKey = (id: string) => `section-open.${id}`

/** The stored state of a card, or `fallback` when none is stored (or the value is not one we wrote). */
export function storedOpen(raw: string | null, fallback: boolean): boolean {
  return raw === '1' ? true : raw === '0' ? false : fallback
}
