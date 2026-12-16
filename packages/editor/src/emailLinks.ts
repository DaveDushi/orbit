// Bare email addresses in message text, shared by the web and the mobile chat: where they are, and their mailto: link.

/** A strict address: dot-atom local part (no dot at its ends), host names with a dot, a letters-only top level. */
const ADDRESS = String.raw`[A-Za-z0-9_%+-](?:[A-Za-z0-9._%+-]*[A-Za-z0-9_%+-])?@(?:[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z]{2,}(?![A-Za-z0-9-])`
const EXACT = new RegExp(`^${ADDRESS}$`)
// A URL is matched whole first, so an address inside it (`https://user@host.com/a@b.com`) stays part of the URL.
const URL_OR_ADDRESS = new RegExp(String.raw`https?:\/\/[^\s<>]+|${ADDRESS}`, 'g')
const MAX_LENGTH = 254

/** A run of text: `email` is set when the run is an address. */
export type EmailRun = { text: string; email?: true }

/** Splits text into runs: the bare addresses, and the text around them (URLs included, untouched). */
export function splitEmails(text: string): EmailRun[] {
  const runs: EmailRun[] = []
  let last = 0
  for (const match of text.matchAll(URL_OR_ADDRESS)) {
    const value = match[0]
    const start = match.index
    // `.a@b.co` or `x/a@b.co` is part of something else (a path, a dotted name): no link
    if (/^https?:/i.test(value) || value.length > MAX_LENGTH || /[./@]/.test(text[start - 1] ?? '')) continue
    if (start > last) runs.push({ text: text.slice(last, start) })
    runs.push({ text: value, email: true })
    last = start + value.length
  }
  if (last < text.length) runs.push({ text: text.slice(last) })
  return runs
}

/** The `mailto:` link of an address, or null when it is not a strict address (nothing else gets into the link). */
export function mailtoHref(address: string): string | null {
  if (address.length > MAX_LENGTH || !EXACT.test(address)) return null
  const at = address.lastIndexOf('@')
  return `mailto:${encodeURIComponent(address.slice(0, at))}@${address.slice(at + 1)}`
}
