import { mailtoHref } from '@orbit/editor/emailLinks'
import { composeEmail, isPlainClick } from '@/lib/navigateBridge'

/** A bare email address: a plain click writes to it in Orbit Mail when the user has a mailbox, else `mailto:`. */
export function EmailLink({ address }: { address: string }) {
  const href = mailtoHref(address)
  if (!href) return address
  return (
    <a
      href={href}
      className="text-primary hover:underline"
      onClick={(event) => {
        if (isPlainClick(event) && composeEmail(address)) event.preventDefault()
      }}
    >
      {address}
    </a>
  )
}
