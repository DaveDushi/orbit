import type { PasskeyChallenge } from '@orbit/api/generated/types.gen'
import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Image, Linking, Share, View } from 'react-native'

import { ConfirmDialog, type ConfirmRequest, Dialog, PromptDialog, type PromptRequest } from '../../../components/settings/Dialog'
import { ACCOUNT_NAV, Badge, Note, RowIcon, RowText, SettingsCard, SettingsRow, SettingsShell } from '../../../components/settings/Shell'
import { copyText } from '../../../data/copy'
import { accountKeys, type TotpSetup, twoFactorSummary } from '../../../data/account-api'
import { isPasskeyCancel } from '../../../data/passkey-host'
import { appPasskeysWork, defaultPasskeyName, finishAddingPasskey, startAddingPasskey } from '../../../data/passkeys'
import { useAuthOptions, usePasskeys, useRemovePasskey, useTwoFactor, useTwoFactorWrites } from '../../../hooks/account'
import { useOrbit } from '../../../orbit-context'
import { errorMessage } from '../../../session-context'
import { Button, Input, Text } from '../../../ui'
import { showToast } from '../../../ui/Toast'

/**
 * The web's Security page: the authenticator app (set up, new recovery codes, turn off), each step confirmed with the
 * password, and the passkeys (add with the system passkey sheet on a server the app has passkeys for, remove).
 */
export default function SecurityScreen() {
  const status = useTwoFactor()
  const writes = useTwoFactorWrites()
  const [prompt, setPrompt] = useState<PromptRequest | null>(null)
  const [setup, setSetup] = useState<TotpSetup | null>(null)
  const [codes, setCodes] = useState<{ title: string; codes: string[] } | null>(null)
  const enabled = status.data?.totp_enabled === true

  const askPassword = (title: string, description: string, confirmLabel: string, then: (password: string) => Promise<unknown>) =>
    setPrompt({ title, description, label: 'Current password', confirmLabel, secure: true, onSubmit: then })

  return (
    <SettingsShell title="Account settings" nav={ACCOUNT_NAV} refreshing={status.isRefetching} onRefresh={() => void status.refetch()}>
      <SettingsCard
        title="Authenticator app"
        description="Sign-in asks for a code from an app such as 1Password, Authy or Google Authenticator after your password."
        actions={
          status.data ? (
            enabled ? (
              <>
                <Button
                  label="New recovery codes"
                  variant="outline"
                  onPress={() =>
                    askPassword('New recovery codes', 'Your current recovery codes stop working.', 'Make new codes', async (password) =>
                      setCodes({ title: 'New recovery codes', codes: await writes.regenerate.mutateAsync(password) }),
                    )
                  }
                />
                <Button
                  label="Turn off"
                  variant="destructive"
                  onPress={() =>
                    askPassword('Turn off two-factor sign-in?', 'Sign-in asks only for your password again, and your recovery codes stop working.', 'Turn off', (password) =>
                      writes.disable.mutateAsync(password),
                    )
                  }
                />
              </>
            ) : (
              <Button
                label="Set up"
                variant="outline"
                onPress={() => askPassword('Set up an authenticator app', 'Confirm your password to start.', 'Continue', async (password) => setSetup(await writes.setup.mutateAsync(password)))}
              />
            )
          ) : undefined
        }
        flush
      >
        {status.isPending ? <View className="p-4"><Note loading>Loading…</Note></View> : null}
        {status.isError ? <View className="p-4"><Note error>Two-factor sign-in could not be loaded.</Note></View> : null}
        {status.data ? (
          <SettingsRow first>
            <RowIcon icon="mobile" />
            <RowText title="Two-factor sign-in" subtitle={twoFactorSummary(status.data)} badges={<Badge label={enabled ? 'On' : 'Off'} tone={enabled ? 'primary' : 'secondary'} />} />
          </SettingsRow>
        ) : null}
      </SettingsCard>

      <PasskeysCard />

      <PromptDialog request={prompt} onClose={() => setPrompt(null)} />
      <SetupDialog
        setup={setup}
        onEnabled={(list) => {
          setSetup(null)
          setCodes({ title: 'Two-factor sign-in is on', codes: list })
        }}
        onClose={() => setSetup(null)}
      />
      <RecoveryCodesDialog codes={codes} onClose={() => setCodes(null)} />
    </SettingsShell>
  )
}

/** Step two of the setup: the QR code (for another device), the key, the authenticator app link, then the code. */
function SetupDialog({ setup, onEnabled, onClose }: { setup: TotpSetup | null; onEnabled: (codes: string[]) => void; onClose: () => void }) {
  const { enable } = useTwoFactorWrites()
  const [code, setCode] = useState('')
  const submit = () => {
    if (!code.trim()) return
    enable.mutate(code.trim(), {
      onSuccess: (codes) => {
        setCode('')
        onEnabled(codes)
      },
    })
  }
  return (
    <Dialog
      visible={setup !== null}
      title="Add Orbit to your authenticator app"
      description="Open the setup link in an authenticator app on this phone, or scan the QR code from another device, or enter the key by hand. Then enter the code the app shows."
      onClose={onClose}
      footer={
        <>
          <Button label="Cancel" variant="outline" onPress={onClose} />
          <Button label={enable.isPending ? 'Turning on…' : 'Turn on'} disabled={enable.isPending || !code.trim()} onPress={submit} />
        </>
      }
    >
      {setup ? (
        <>
          <Image accessibilityLabel="QR code for your authenticator app" source={{ uri: setup.qr_code }} className="size-42 self-center rounded-md bg-white" />
          <Button label="Open in authenticator app" icon="key" variant="outline" onPress={() => void Linking.openURL(setup.otpauth_url).catch(() => undefined)} />
          <CopyValue label="Setup key" value={setup.secret} />
          <Input label="Code from the app" value={code} onChangeText={setCode} keyboardType="number-pad" autoComplete="one-time-code" textContentType="oneTimeCode" returnKeyType="done" onSubmitEditing={submit} error={enable.isError ? errorMessage(enable.error) : undefined} />
        </>
      ) : null}
    </Dialog>
  )
}

function RecoveryCodesDialog({ codes, onClose }: { codes: { title: string; codes: string[] } | null; onClose: () => void }) {
  const text = codes ? `Orbit recovery codes\nEach code signs in once in place of an authenticator app code.\n\n${codes.codes.join('\n')}\n` : ''
  return (
    <Dialog
      visible={codes !== null}
      title={codes?.title ?? ''}
      description="Save these recovery codes somewhere safe. Each one signs you in once if you lose your authenticator app. They are shown only now."
      onClose={onClose}
      footer={
        <>
          <Button label="Copy" icon="copy" variant="outline" onPress={() => void copyText(text, 'Codes copied')} />
          <Button label="Share" icon="send" variant="outline" onPress={() => void Share.share({ message: text })} />
          <Button label="Done" onPress={onClose} />
        </>
      }
    >
      <View accessibilityLabel="Recovery codes" className="flex-row flex-wrap gap-y-1.5 p-4 rounded-md bg-muted">
        {codes?.codes.map((code) => (
          <Text key={code} selectable className="w-[50%] font-mono text-[13px] text-foreground leading-[21px]">
            {code}
          </Text>
        ))}
      </View>
    </Dialog>
  )
}

/** A read-only value to select, copy or share. */
function CopyValue({ label, value }: { label: string; value: string }) {
  return (
    <View className="gap-2">
      <Text className="font-noto-medium text-[14px]">{label}</Text>
      <View className="flex-row items-center gap-2">
        <Text selectable className="flex-1 font-mono text-[13px] text-foreground p-2 rounded-md border border-input leading-[21px]">
          {value}
        </Text>
        <Button label="Copy" variant="outline" size="sm" onPress={() => void copyText(value, `${label} copied`)} />
        <Button label="Share" variant="outline" size="sm" onPress={() => void Share.share({ message: value })} />
      </View>
    </View>
  )
}

/**
 * The web's Passkeys card: every passkey with its last use, Remove, and Add passkey where the app can make one (a
 * server at a host of the app's associated domains; its passkeys belong to that host, not the web host).
 */
function PasskeysCard() {
  const { client, session } = useOrbit()
  const queryClient = useQueryClient()
  const passkeys = usePasskeys()
  const remove = useRemovePasskey()
  const options = useAuthOptions()
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  const [adding, setAdding] = useState(false)
  const [addError, setAddError] = useState<string | null>(null)
  const list = passkeys.data ?? []
  const canAdd = options.data?.passkeys_enabled === true && appPasskeysWork(session.server)
  const day = (iso: string) => new Date(iso).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
  const empty = list.length === 0 && passkeys.isSuccess
  const browserOnly = !canAdd && !options.isPending

  // runs once the dialog has gone, so the system sheet is not presented on the closing dialog
  const create = async (challenge: PasskeyChallenge, name: string) => {
    try {
      const passkey = await finishAddingPasskey(client, challenge, name)
      showToast(`${passkey.name} is added`)
    } catch (cause) {
      if (!isPasskeyCancel(cause)) setAddError(errorMessage(cause))
    } finally {
      void queryClient.invalidateQueries({ queryKey: accountKeys.passkeys })
    }
  }

  return (
    <SettingsCard
      title="Passkeys"
      description="Sign in with your fingerprint, face or device screen lock instead of a password. A passkey added in this app signs in to the app; one added in a browser signs in on the web."
      actions={
        canAdd ? (
          <Button
            label="Add passkey"
            variant="outline"
            onPress={() => {
              setAddError(null)
              setAdding(true)
            }}
          />
        ) : undefined
      }
      flush
    >
      {passkeys.isPending ? <View className="p-4"><Note loading>Loading passkeys…</Note></View> : null}
      {passkeys.isError ? <View className="p-4"><Note error>Passkeys could not be loaded. {errorMessage(passkeys.error)}</Note></View> : null}
      {list.map((passkey, index) => (
        <SettingsRow key={passkey.id} first={index === 0}>
          <RowIcon icon="key" />
          <RowText title={passkey.name} subtitle={`Added ${day(passkey.created_at)} · ${passkey.last_used_at ? `last used ${day(passkey.last_used_at)}` : 'never used'}`} />
          <Button
            label="Remove"
            size="sm"
            variant="outline"
            disabled={remove.isPending}
            onPress={() =>
              setConfirm({
                title: `Remove ${passkey.name}?`,
                description: 'You can no longer sign in with this passkey.',
                confirmLabel: 'Remove',
                danger: true,
                onConfirm: () => remove.mutate(passkey.id),
              })
            }
          />
        </SettingsRow>
      ))}
      {remove.isError || addError || empty || browserOnly ? (
        <View className={`p-4 gap-2 ${list.length > 0 ? 'border-t border-border' : ''}`}>
          {remove.isError ? <Note error>The passkey could not be removed. {errorMessage(remove.error)}</Note> : null}
          {addError ? <Note error>The passkey could not be added. {addError}</Note> : null}
          {empty ? <Note>No passkeys yet.</Note> : null}
          {browserOnly ? <Note>To add a passkey, open Orbit in a browser: this server has no passkeys for the app.</Note> : null}
        </View>
      ) : null}
      <AddPasskeyDialog visible={adding} onClose={() => setAdding(false)} onStarted={create} />
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
    </SettingsCard>
  )
}

/** Asks for the name and the password; once the server accepts the password, it closes and the system sheet opens. */
function AddPasskeyDialog({ visible, onClose, onStarted }: { visible: boolean; onClose: () => void; onStarted: (challenge: PasskeyChallenge, name: string) => Promise<void> }) {
  const { client } = useOrbit()
  const [name, setName] = useState(defaultPasskeyName)
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | undefined>()
  const [started, setStarted] = useState<{ challenge: PasskeyChallenge; name: string } | null>(null)
  const submit = async () => {
    if (!name.trim() || !password || busy) return
    setBusy(true)
    setError(undefined)
    try {
      setStarted({ challenge: await startAddingPasskey(client, password), name: name.trim() })
      setPassword('')
      onClose()
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      visible={visible}
      title="Add a passkey"
      description="Confirm your password, then save the passkey with Face ID or Touch ID."
      onClose={onClose}
      onClosed={() => {
        if (!started) return
        setStarted(null)
        void onStarted(started.challenge, started.name)
      }}
      footer={
        <>
          <Button label="Cancel" variant="outline" onPress={onClose} />
          <Button label={busy ? 'Checking…' : 'Continue'} disabled={busy || !name.trim() || !password} onPress={() => void submit()} />
        </>
      }
    >
      <Input label="Name" value={name} onChangeText={setName} maxLength={64} autoCapitalize="words" />
      <Input label="Current password" value={password} onChangeText={setPassword} secureTextEntry autoComplete="current-password" textContentType="password" returnKeyType="go" onSubmitEditing={() => void submit()} error={error} />
    </Dialog>
  )
}
