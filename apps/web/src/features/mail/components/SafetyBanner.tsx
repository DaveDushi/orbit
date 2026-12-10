import { useState, type ComponentType, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Danger, DocumentText, ProfileCircle, ShieldCross } from 'reicon-react'
import type { MailMessageView } from '@orbit/api/generated/types.gen'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useSetTrustedSender } from '@/features/mail/api/myAddresses'
import { lookalikeOffer } from '@/features/mail/lookalike'
import { mailProblem } from '@/features/settings/pages/mail/mailSettingsLib'
import { MyAddressDialog } from './MyAddressDialog'

const domainOf = (address: string | undefined) => address?.split('@').pop() ?? ''

function Banner({
  kind,
  icon: Icon,
  title,
  variant,
  children,
}: {
  kind: string
  icon: ComponentType<{ className?: string }>
  title: string
  variant?: 'destructive'
  children: ReactNode
}) {
  return (
    <Alert variant={variant} data-kind={kind}>
      <Icon />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>{children}</AlertDescription>
    </Alert>
  )
}

/**
 * The warnings over a message (spec §8.3): failed authentication (DMARC), a sender that uses a member's name, a
 * message from outside that joined a conversation started inside, and a message that could not
 * be read in full.
 */
export function SafetyBanner({ message }: { message: MailMessageView }) {
  const address = message.from?.address
  const domain = domainOf(address)
  const banners: ReactNode[] = []
  if (message.auth.dmarc === 'fail') {
    banners.push(
      <Banner key="auth" kind="auth" icon={ShieldCross} variant="destructive" title="Failed authentication">
        This message says it is from {domain || 'a domain'}, but that domain did not confirm it (DMARC). It may be forged: do
        not trust its links or requests.
      </Banner>,
    )
  }
  if (message.lookalike_member) {
    banners.push(
      <Banner key="lookalike" kind="lookalike" icon={ProfileCircle} variant="destructive" title="Lookalike name">
        The sender uses the name of {message.lookalike_member}, but {address ?? 'this address'} is not theirs.
        <LookalikeAction message={message} />
      </Banner>,
    )
  }
  if (message.external) {
    banners.push(
      <Banner key="joined" kind="joined" icon={Danger} title="Outside reply">
        This message came from outside the workspace into a conversation that started inside it. Check the sender before
        you act on it.
      </Banner>,
    )
  }
  if (message.warning) {
    banners.push(
      <Banner key="warning" kind="warning" icon={DocumentText} title="Shown as plain text">
        {message.warning === 'limit'
          ? 'This message is too large or too complex to show in full.'
          : 'This message could not be read in full.'}{' '}
        Download the original to see all of it.
      </Banner>,
    )
  }
  if (banners.length === 0) return null
  return <div className="mt-3 flex flex-col gap-2">{banners}</div>
}

/**
 * "Not a lookalike?": the named member adds the address as one of their own (a code confirms it); anyone else hides
 * this banner for this sender, for themselves only (Settings → Mail → Mail preferences → Trusted senders undoes it).
 * The Failed authentication banner never hides.
 */
function LookalikeAction({ message }: { message: MailMessageView }) {
  const offer = lookalikeOffer(message)
  const trust = useSetTrustedSender()
  const [adding, setAdding] = useState(false)
  const address = message.from?.address
  if (!offer || !address) return null
  return (
    <span className="mt-2 flex flex-wrap items-center gap-2">
      <span>Not a lookalike? This is {offer === 'add' ? 'your' : `${message.lookalike_member}’s`} address.</span>
      {offer === 'add' ? (
        <Button type="button" size="sm" variant="outline" onClick={() => setAdding(true)}>Add as my address</Button>
      ) : (
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={trust.isPending}
          onClick={() => trust.mutate({ address, trusted: true }, { onError: (error) => toast.error(mailProblem(error, 'The warning was not hidden.')) })}
        >
          Hide for this sender
        </Button>
      )}
      {adding ? <MyAddressDialog address={address} onClose={() => setAdding(false)} /> : null}
    </span>
  )
}
