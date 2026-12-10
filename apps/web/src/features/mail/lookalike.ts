import type { MailMessageView } from '@orbit/api/generated/types.gen'

/**
 * What the Lookalike name banner offers: the member it names adds the address as one of their own (confirmed by a
 * code); anyone else hides the banner for this one sender, for themselves. Nothing without a banner or an address.
 */
export function lookalikeOffer(message: Pick<MailMessageView, 'lookalike_member' | 'lookalike_self' | 'from'>): 'add' | 'hide' | null {
  if (!message.lookalike_member || !message.from?.address) return null
  return message.lookalike_self ? 'add' : 'hide'
}

/** A 6-digit code as typed: digits only, at most 6. */
export const codeDigits = (text: string) => text.replace(/\D/g, '').slice(0, 6)
