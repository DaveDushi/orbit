import type { MailMyAddress } from '@orbit/api/generated/types.gen'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Alert } from 'react-native'

import { mailKeys } from '../../data/keys'
import * as mail from '../../data/mail-api'
import { useOrbit } from '../../orbit-context'
import { errorMessage } from '../../session-context'
import { Button, Input, Text } from '../../ui'
import { Dialog } from '../settings/Dialog'

/** A 6-digit code as typed: digits only, at most 6 (the web's `codeDigits`). */
const codeDigits = (text: string) => text.replace(/\D/g, '').slice(0, 6)

/**
 * The web's `MyAddressDialog`: the member a Lookalike name banner names adds the sender's address as one of their own.
 * Orbit mails a code to it; once the code is in, mail from it shows no Lookalike name warning.
 */
export function MyAddressDialog({ address, visible, onClose }: { address: string; visible: boolean; onClose: () => void }) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const [sent, setSent] = useState<MailMyAddress | null>(null)
  const [code, setCode] = useState('')
  const add = useMutation({ mutationFn: () => mail.addMyAddress(client, workspaceId, address) })
  const verify = useMutation({ mutationFn: (alias: MailMyAddress) => mail.verifyMyAddress(client, workspaceId, alias.id, code) })
  const close = () => {
    setSent(null)
    setCode('')
    add.reset()
    verify.reset()
    onClose()
  }
  const send = () =>
    add.mutate(undefined, {
      onSuccess: (alias) => {
        setSent(alias)
        setCode('')
      },
    })
  const confirm = () => {
    if (!sent || code.length !== 6) return
    verify.mutate(sent, {
      onSuccess: (alias) => {
        void queryClient.invalidateQueries({ queryKey: mailKeys.threadDetails(workspaceId) })
        close()
        Alert.alert(`${alias.address} is now one of your addresses`)
      },
    })
  }
  const failed = verify.error ?? add.error
  return (
    <Dialog
      visible={visible}
      title={sent ? 'Enter the code' : 'Add as my address'}
      description={sent ? `We sent a 6-digit code to ${sent.address}. It works for 30 minutes.` : `Orbit sends a code to ${address}. Once you enter it, mail from this address does not show the Lookalike name warning.`}
      onClose={close}
      footer={
        sent ? (
          <>
            <Button label="Send a new code" variant="outline" size="sm" loading={add.isPending} onPress={send} />
            <Button label="Confirm" size="sm" loading={verify.isPending} disabled={code.length !== 6} onPress={confirm} />
          </>
        ) : (
          <>
            <Button label="Cancel" variant="outline" size="sm" onPress={close} />
            <Button label="Send code" size="sm" loading={add.isPending} onPress={send} />
          </>
        )
      }
    >
      {sent ? <Input label="Code" value={code} onChangeText={(text) => setCode(codeDigits(text))} keyboardType="number-pad" textContentType="oneTimeCode" autoComplete="one-time-code" autoFocus /> : null}
      {failed ? (
        <Text accessibilityRole="alert" className="text-[13px] text-destructive">
          {errorMessage(failed)}
        </Text>
      ) : null}
    </Dialog>
  )
}
