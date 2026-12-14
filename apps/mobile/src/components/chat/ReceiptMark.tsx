import { receiptText, type ReceiptStatus, type ReceiptView } from '@orbit/api/readReceipts'
import { SvgXml } from 'react-native-svg'

import { timeOfDay } from '../../data/format'
import { useTheme } from '../../theme'
import { HelpTip } from '../../ui/HelpTip'

/** The web `ReceiptIcon`'s marks: a hollow circle (sending), a circle with a check (sent; filled: delivered), an eye (seen). */
function markXml(status: ReceiptStatus, color: string, background: string): string {
  const svg = (inner: string) => `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16">${inner}</svg>`
  if (status === 'seen') {
    return svg(
      `<path fill="${color}" d="M8 3C4.4 3 1.6 5.3.5 8c1.1 2.7 3.9 5 7.5 5s6.4-2.3 7.5-5C14.4 5.3 11.6 3 8 3Zm0 8.2A3.2 3.2 0 1 1 8 4.8a3.2 3.2 0 0 1 0 6.4Z"/><circle cx="8" cy="8" r="1.7" fill="${color}"/>`,
    )
  }
  const circle = (fill: string) => `<circle cx="8" cy="8" r="6.25" fill="${fill}" stroke="${color}" stroke-width="1.5"/>`
  if (status === 'sending') return svg(circle('none'))
  const filled = status === 'delivered'
  return svg(
    `${circle(filled ? color : 'none')}<path d="m5.2 8.2 1.9 1.9 3.7-4" fill="none" stroke="${filled ? background : color}" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>`,
  )
}

/** The read receipt at the end of the user's own message; a tap says what it means ("Seen by 2 of 3: …"). */
export function ReceiptMark({ view, nameOf }: { view: ReceiptView; nameOf: (userId: string) => string }) {
  const { colors } = useTheme()
  const text = receiptText(view, nameOf, (at) => timeOfDay(new Date(at).toISOString()))
  const color = view.status === 'seen' ? colors.primary : colors.mutedForeground
  return (
    <HelpTip text={text} label={text} className="w-4 h-5 self-end items-center justify-center mb-0.5">
      <SvgXml xml={markXml(view.status, String(color), String(colors.card))} width={14} height={14} />
    </HelpTip>
  )
}
