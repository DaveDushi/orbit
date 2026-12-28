import { router } from 'expo-router'
import * as WebBrowser from 'expo-web-browser'
import { useEffect, useState } from 'react'
import { Linking, ScrollView, View } from 'react-native'

import { ApiProblem } from '@orbit/api/problem'

import { accountKey, type ProxyAccess, serverHost } from '../data/accounts'
import { PRIVACY_POLICY_URL, TERMS_OF_SERVICE_URL } from '../data/legal'
import { createClient, DEFAULT_SERVER, normalizeServer, type SignIn, signIn as signInWithPassword, signInSecondFactor } from '../data/orbit'
import { isPasskeyCancel } from '../data/passkey-host'
import { appPasskeysWork, signInWithPasskey } from '../data/passkeys'
import { loadLastServer } from '../session'
import { errorMessage, useSession } from '../session-context'
import { alpha, useTheme } from '../theme'
import { Button, Input, KeyboardView, Text } from '../ui'

type Step = { name: 'credentials' } | { name: 'two_factor'; server: string; twoFactorToken: string }

export default function SignInScreen() {
  const { state, signIn, accounts, switchAccount } = useSession()
  // `/add-account`: the same form over the open account, which stays saved
  const adding = state.status === 'signed_in'
  const { colors } = useTheme()
  const [step, setStep] = useState<Step>({ name: 'credentials' })
  const [server, setServer] = useState(DEFAULT_SERVER)
  // a Cloudflare Access service token for a server behind Cloudflare Access; kept in the keychain with the account
  const [showAccess, setShowAccess] = useState(false)
  const [accessId, setAccessId] = useState('')
  const [accessSecret, setAccessSecret] = useState('')
  const access: ProxyAccess | undefined = showAccess && accessId.trim() && accessSecret.trim() ? { clientId: accessId.trim(), clientSecret: accessSecret.trim() } : undefined
  /** A client without a session, for the sign-in requests. */
  const anonymous = (target: string) => createClient(target, () => null, { access })
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(state.status === 'signed_out' ? state.error : undefined)

  // after a sign-out or an ended session, the server the user signed in with last, not the default
  useEffect(() => {
    void loadLastServer().then((last) => {
      if (last) setServer((current: string) => (current === DEFAULT_SERVER ? last : current))
    })
  }, [])

  const run = async (action: () => Promise<void>) => {
    setBusy(true)
    setError(undefined)
    try {
      await action()
    } catch (cause) {
      // Cloudflare Access sent the request to its sign-in page: the fields for its service token open
      if (cause instanceof ApiProblem && cause.code === 'proxy_redirect') setShowAccess(true)
      setError(errorMessage(cause))
    } finally {
      setBusy(false)
    }
  }

  const submitCredentials = () =>
    run(async () => {
      const normalized = normalizeServer(server)
      await finish(normalized, await signInWithPassword(anonymous(normalized), email.trim(), password))
    })

  const finish = async (target: string, result: SignIn) => {
    if (result.kind === 'two_factor') setStep({ name: 'two_factor', server: target, twoFactorToken: result.twoFactorToken })
    else await signIn({ server: target, token: result.token, ...(access ? { access } : {}) }, result.user)
  }

  const submitPasskey = () =>
    run(async () => {
      const normalized = normalizeServer(server)
      try {
        await finish(normalized, await signInWithPasskey(anonymous(normalized)))
      } catch (cause) {
        if (!isPasskeyCancel(cause)) throw cause
      }
    })

  const submitCode = (current: Extract<Step, { name: 'two_factor' }>) =>
    run(async () => {
      const result = await signInSecondFactor(anonymous(current.server), current.twoFactorToken, code.trim())
      if (result.kind === 'signed_in') await signIn({ server: current.server, token: result.token, ...(access ? { access } : {}) }, result.user)
    })

  const credentials = step.name === 'credentials'

  return (
    <KeyboardView
      className="flex-1 bg-background"
      // the web sign-in's soft accent glow from the top edge
      style={{ backgroundImage: `radial-gradient(ellipse 60% 45% at 50% 0%, ${alpha(colors.primary, 0.14)}, transparent)` }}
    >
      <ScrollView contentContainerClassName="grow justify-center p-6" keyboardShouldPersistTaps="handled">
        {/* the web `AuthForm`: a header, then an inset panel with the fields and actions */}
        <View className="w-full max-w-115 self-center rounded-xl border border-border bg-card shadow-lg">
          <View className="gap-1 px-6 pt-6 pb-5">
            <Text className="font-noto-semibold text-[20px] leading-[28px]">{credentials ? (adding ? 'Add account' : 'Orbit') : 'Two-factor code'}</Text>
            <Text className="text-[13px] leading-[19.5px] text-muted-foreground">
              {credentials
                ? adding
                  ? 'Sign in to another account, on this server or another one.'
                  : 'Sign in to your tasks, docs, mail and chat.'
                : 'Enter the 6-digit code from your authenticator app, or a recovery code.'}
            </Text>
          </View>
          <View className="-mx-px -mb-px gap-4 rounded-xl border border-border bg-background/40 p-6">
            {step.name === 'credentials' ? (
              <>
                <Input label="Server" required placeholder="orbit.example.com" autoCapitalize="none" autoCorrect={false} keyboardType="url" textContentType="URL" value={server} onChangeText={setServer} />
                {showAccess ? (
                  <>
                    <Input
                      label="Access client ID"
                      help="Create a service token in Cloudflare Zero Trust (Access → Service credentials) and allow it with a Service Auth policy on this server's Access application. The app sends it on every request to this server, and keeps it in the keychain."
                      placeholder="xxxxxxxx.access"
                      autoCapitalize="none"
                      autoCorrect={false}
                      value={accessId}
                      onChangeText={setAccessId}
                    />
                    <Input label="Access client secret" secureTextEntry autoCapitalize="none" autoCorrect={false} value={accessSecret} onChangeText={setAccessSecret} />
                  </>
                ) : (
                  <Text accessibilityRole="button" onPress={() => setShowAccess(true)} className="self-start text-[13px] text-muted-foreground">
                    Server behind Cloudflare Access?
                  </Text>
                )}
                <Input label="Email" required placeholder="you@example.com" autoCapitalize="none" autoComplete="email" keyboardType="email-address" textContentType="username" value={email} onChangeText={setEmail} />
                <Input
                  label="Password"
                  required
                  secureTextEntry
                  autoComplete="current-password"
                  textContentType="password"
                  value={password}
                  onChangeText={setPassword}
                  returnKeyType="go"
                  onSubmitEditing={() => server && email && password && submitCredentials()}
                  error={error}
                />
                {server.trim() ? (
                  <Text accessibilityRole="link" onPress={() => void Linking.openURL(`${normalizeServer(server)}/recovery`)} className="self-end text-[13px] text-muted-foreground">
                    Forgot password?
                  </Text>
                ) : null}
                <Button label="Sign in" size="lg" block loading={busy} disabled={!server || !email || !password} onPress={submitCredentials} />
                {server.trim() && appPasskeysWork(normalizeServer(server)) ? (
                  <Button label="Sign in with a passkey" icon="key" variant="outline" size="lg" block disabled={busy} onPress={submitPasskey} />
                ) : null}
                {server.trim() ? (
                  // the sign-up link in the email opens the web app, so sign-up is done there; then sign in here
                  <Text accessibilityRole="link" onPress={() => void WebBrowser.openBrowserAsync(`${normalizeServer(server)}/register`, { presentationStyle: WebBrowser.WebBrowserPresentationStyle.PAGE_SHEET })} className="self-center text-[13px] text-muted-foreground">
                    No account? Create one
                  </Text>
                ) : null}
              </>
            ) : (
              <>
                <Input
                  label="Code"
                  required
                  placeholder="123456"
                  autoCapitalize="none"
                  autoComplete="one-time-code"
                  textContentType="oneTimeCode"
                  autoFocus
                  value={code}
                  onChangeText={setCode}
                  returnKeyType="go"
                  onSubmitEditing={() => code && submitCode(step)}
                  error={error}
                />
                <View className="gap-3">
                  <Button label="Verify" size="lg" block loading={busy} disabled={!code.trim()} onPress={() => submitCode(step)} />
                  <Button
                    label="Back"
                    variant="outline"
                    size="lg"
                    block
                    disabled={busy}
                    onPress={() => {
                      setStep({ name: 'credentials' })
                      setCode('')
                      setError(undefined)
                    }}
                  />
                </View>
              </>
            )}
          </View>
        </View>
        {adding ? (
          <View className="mt-2 items-center">
            <Button label="Cancel" variant="ghost" muted disabled={busy} onPress={() => router.back()} />
          </View>
        ) : null}
        {/* accounts still saved on this phone (the open one's session ended): open one without a password */}
        {!adding && credentials && accounts.length > 0 ? (
          <View className="mt-4 w-full max-w-115 gap-2 self-center">
            <Text className="text-center text-[13px] leading-[19.5px] text-muted-foreground">Or continue with a saved account</Text>
            {accounts.map((account) => (
              <Button
                key={accountKey(account)}
                label={`${account.email ?? 'Account'} · ${serverHost(account.server)}`}
                variant="outline"
                block
                disabled={busy}
                onPress={() => void switchAccount(accountKey(account))}
              />
            ))}
          </View>
        ) : null}
        {TERMS_OF_SERVICE_URL || PRIVACY_POLICY_URL ? (
          <Text className="mt-4 w-full max-w-115 self-center text-center text-[12px] leading-[18px] text-muted-foreground">
            By signing in, you agree to the{' '}
            {TERMS_OF_SERVICE_URL ? (
              <Text accessibilityRole="link" onPress={() => void WebBrowser.openBrowserAsync(TERMS_OF_SERVICE_URL).catch(() => undefined)} className="text-[12px] leading-[18px] text-muted-foreground underline">
                Terms of service
              </Text>
            ) : null}
            {TERMS_OF_SERVICE_URL && PRIVACY_POLICY_URL ? ' and the ' : null}
            {PRIVACY_POLICY_URL ? (
              <Text accessibilityRole="link" onPress={() => void WebBrowser.openBrowserAsync(PRIVACY_POLICY_URL).catch(() => undefined)} className="text-[12px] leading-[18px] text-muted-foreground underline">
                Privacy policy
              </Text>
            ) : null}
            .
          </Text>
        ) : null}
      </ScrollView>
    </KeyboardView>
  )
}
