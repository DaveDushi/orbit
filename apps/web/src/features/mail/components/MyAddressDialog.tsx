import { useId, useState, type FormEvent } from 'react'
import { toast } from 'sonner'
import type { MailMyAddress } from '@orbit/api/generated/types.gen'
import { Modal } from '@/components/common/Modal'
import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useAddMyAddress, useVerifyMyAddress } from '@/features/mail/api/myAddresses'
import { codeDigits } from '@/features/mail/lookalike'
import { mailProblem } from '@/features/settings/pages/mail/mailSettingsLib'

/**
 * Adds one of your other email addresses: Orbit mails a code to it, and the address counts as yours (no Lookalike
 * name banner) once you enter the code. `pending`: an address added before, whose code you enter now.
 */
export function MyAddressDialog({ address: initial = '', pending, onClose }: { address?: string; pending?: MailMyAddress; onClose: () => void }) {
  const id = useId()
  const add = useAddMyAddress()
  const verify = useVerifyMyAddress()
  const [address, setAddress] = useState(pending?.address ?? initial)
  const [sent, setSent] = useState<MailMyAddress | null>(pending ?? null)
  const [code, setCode] = useState('')

  function send(event?: FormEvent) {
    event?.preventDefault()
    const trimmed = address.trim()
    if (!trimmed || add.isPending) return
    add.mutate(trimmed, {
      onSuccess: (alias) => {
        setSent(alias)
        setCode('')
        toast(`Code sent to ${alias.address}`)
      },
    })
  }

  function confirm(event: FormEvent) {
    event.preventDefault()
    if (!sent || code.length !== 6 || verify.isPending) return
    verify.mutate({ aliasId: sent.id, code }, {
      onSuccess: (alias) => {
        toast(`${alias.address} is now one of your addresses`)
        onClose()
      },
    })
  }

  return (
    <Modal title={sent ? 'Enter the code' : 'Add one of your addresses'} onClose={onClose} dismissible={!add.isPending && !verify.isPending}>
      {sent ? (
        <form className="grid gap-4" onSubmit={confirm}>
          <p className="m-0 text-sm text-muted-foreground">
            We sent a 6-digit code to <span className="font-medium text-foreground">{sent.address}</span>. It works for 30 minutes.
          </p>
          <Field>
            <FieldLabel htmlFor={`${id}-code`}>Code</FieldLabel>
            <Input id={`${id}-code`} inputMode="numeric" autoComplete="one-time-code" autoFocus value={code} onChange={(event) => setCode(codeDigits(event.target.value))} />
          </Field>
          {verify.error ? <p role="alert" className="m-0 text-sm text-destructive">{mailProblem(verify.error, 'The code was not checked.')}</p> : null}
          {add.error ? <p role="alert" className="m-0 text-sm text-destructive">{mailProblem(add.error, 'No new code was sent.')}</p> : null}
          <DialogFooter>
            <Button type="button" variant="outline" disabled={add.isPending} onClick={() => send()}>{add.isPending ? 'Sending…' : 'Send a new code'}</Button>
            <Button type="submit" disabled={code.length !== 6 || verify.isPending}>{verify.isPending ? 'Checking…' : 'Confirm'}</Button>
          </DialogFooter>
        </form>
      ) : (
        <form className="grid gap-4" onSubmit={send}>
          <p className="m-0 text-sm text-muted-foreground">An address you use outside Orbit, for example of another company. Mail from it then does not show the Lookalike name warning.</p>
          <Field>
            <FieldLabel htmlFor={`${id}-address`}>Email address</FieldLabel>
            <Input id={`${id}-address`} type="email" autoComplete="email" autoFocus value={address} onChange={(event) => setAddress(event.target.value)} />
          </Field>
          {add.error ? <p role="alert" className="m-0 text-sm text-destructive">{mailProblem(add.error, 'No code was sent.')}</p> : null}
          <DialogFooter>
            <DialogClose render={<Button type="button" variant="outline" />}>Cancel</DialogClose>
            <Button type="submit" disabled={!address.trim() || add.isPending}>{add.isPending ? 'Sending…' : 'Send code'}</Button>
          </DialogFooter>
        </form>
      )}
    </Modal>
  )
}
