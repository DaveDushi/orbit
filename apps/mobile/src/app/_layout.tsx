import '../global.css'
import { NotoSans_400Regular } from '@expo-google-fonts/noto-sans/400Regular'
import { NotoSans_500Medium } from '@expo-google-fonts/noto-sans/500Medium'
import { NotoSans_600SemiBold } from '@expo-google-fonts/noto-sans/600SemiBold'
import { NotoSans_700Bold } from '@expo-google-fonts/noto-sans/700Bold'
import { focusManager, onlineManager, QueryClientProvider } from '@tanstack/react-query'
import { DarkTheme, DefaultTheme, type ErrorBoundaryProps, SplashScreen, Stack, ThemeProvider, usePathname } from 'expo-router'
import { StatusBar } from 'expo-status-bar'
import * as SystemUI from 'expo-system-ui'
import { useFonts } from 'expo-font'
import * as Network from 'expo-network'
import { useEffect, useState } from 'react'
import { AppState, View } from 'react-native'

import { NoWorkspace } from '../components/NoWorkspace'
import { accountKey, serverHost, type StoredSession } from '../data/accounts'
import { OrbitProvider } from '../orbit-context'
import { ProfileSheetProvider } from '../components/ProfileSheet'
import { PersistedCache } from '../query-cache'
import { newQueryClient, SessionProvider, useSession } from '../session-context'
import { fonts, loadAppearance, palettes, setOpenPage, type Theme, useFont, useOpenSection } from '../theme'
import { AppColorScope, partScreenLayout, useAppPalette } from '../theme/ColorScope'
import { type FontChoice, fontFace } from '../theme/typography'
import { Button, EmptyState, LoadingView, ToastHost } from '../ui'

void SplashScreen.preventAutoHideAsync()

// the signed-out screens; each signed-in account has its own (`SessionState.queries`)
const queryClient = newQueryClient()

// Offline, queries wait instead of failing, and they refetch when the phone is online again.
onlineManager.setEventListener((setOnline) => {
  const subscription = Network.addNetworkStateListener((state) => setOnline(state.isConnected !== false))
  return () => subscription.remove()
})

// React Native has no window focus: coming back from the background refetches stale queries. `inactive` (the CallKit
// screen, a permission prompt, Control Center) is not a return.
focusManager.setEventListener((setFocused) => {
  const subscription = AppState.addEventListener('change', (state) => setFocused(state !== 'background'))
  return () => subscription.remove()
})

function navigationTheme({ scheme, colors }: Theme, font: FontChoice) {
  const base = scheme === 'dark' ? DarkTheme : DefaultTheme
  return {
    ...base,
    colors: { ...base.colors, primary: colors.primary, background: colors.background, card: colors.background, text: colors.foreground, border: colors.border, notification: colors.primary },
    fonts: {
      regular: { fontWeight: 'normal' as const, ...fontFace(font, '400Regular') },
      medium: { fontWeight: 'normal' as const, ...fontFace(font, '500Medium') },
      bold: { fontWeight: 'normal' as const, ...fontFace(font, '600SemiBold') },
      heavy: { fontWeight: 'normal' as const, ...fontFace(font, '700Bold') },
    },
  }
}

/** A render error anywhere in the app: expo-router shows this in place of the root layout, and Try again renders it again. */
export function ErrorBoundary({ retry }: ErrorBoundaryProps) {
  // the providers are gone with the layout, so the splash screen may still be up
  useEffect(() => {
    SplashScreen.hide()
  }, [])
  return (
    <AppColorScope>
      <View className="flex-1 bg-background">
        <EmptyState
          icon="danger"
          title="Something went wrong"
          description="This part of Orbit stopped working. Try again, or restart the app."
          action={<Button label="Try again" onPress={() => void retry()} />}
        />
      </View>
    </AppColorScope>
  )
}

export default function RootLayout() {
  const [fontsLoaded, fontError] = useFonts({ NotoSans_400Regular, NotoSans_500Medium, NotoSans_600SemiBold, NotoSans_700Bold })
  return (
    <QueryClientProvider client={queryClient}>
      <SessionProvider>
        <RootNavigator fontsReady={fontsLoaded || fontError !== null} />
      </SessionProvider>
    </QueryClientProvider>
  )
}

function RootNavigator({ fontsReady }: { fontsReady: boolean }) {
  const { state } = useSession()
  // the root is above `AppColorScope`, so it reads the app's colours itself (custom theme in the new UI). Docs, Chat and
  // Tasks get their own under Per app (`partScreenLayout`).
  const palette = useAppPalette(null)
  const theme: Theme = { fonts, scheme: palette.scheme, colors: { ...palettes[palette.scheme], ...palette.colors } }
  const font = useFont()
  const [schemeLoaded, setSchemeLoaded] = useState(false)
  // the splash screen stays up until the first session check ends; a later one (another account opens) shows a loader
  const [launched, setLaunched] = useState(false)
  const ready = fontsReady && schemeLoaded && (launched || state.status !== 'loading')
  if (ready && !launched) setLaunched(true)

  useEffect(() => {
    void loadAppearance().finally(() => setSchemeLoaded(true))
  }, [])
  const signedIn = state.status === 'signed_in'

  useEffect(() => {
    if (ready) SplashScreen.hide()
  }, [ready])

  if (!ready) return null

  const stack = (
    <Stack
      screenLayout={partScreenLayout}
      screenOptions={{
        headerShown: false,
        contentStyle: { backgroundColor: theme.colors.background },
        headerStyle: { backgroundColor: theme.colors.background },
        headerShadowVisible: false,
        headerTintColor: theme.colors.foreground,
        headerTitleStyle: { ...fontFace(font, '600SemiBold'), fontSize: 17, color: theme.colors.foreground },
        headerBackButtonDisplayMode: 'minimal',
      }}
    >
      <Stack.Protected guard={signedIn}>
        <Stack.Screen name="(tabs)" />
        <Stack.Screen name="chat/[id]" />
        <Stack.Screen name="chat/[id]/members" />
        <Stack.Screen name="chat/[id]/search" />
        <Stack.Screen name="chat/[id]/pins" />
        <Stack.Screen name="chat/[id]/files" />
        <Stack.Screen name="chat/[id]/threads" />
        <Stack.Screen name="chat/[id]/integrations" />
        <Stack.Screen name="chat/thread/[id]" />
        <Stack.Screen name="chat/unreads" />
        <Stack.Screen name="chat/threads" />
        <Stack.Screen name="chat/browse" />
        <Stack.Screen name="share" />
        <Stack.Screen name="mail/compose" options={{ presentation: 'fullScreenModal' }} />
        {/* a pull request opens over the tab it came from (chat, inbox, a task), like the web's overlay */}
        <Stack.Screen name="pulls" options={{ presentation: 'fullScreenModal' }} />
        <Stack.Screen name="cloud-browser" options={{ presentation: 'fullScreenModal' }} />
        <Stack.Screen name="add-account" options={{ presentation: 'modal' }} />
      </Stack.Protected>
      <Stack.Protected guard={!signedIn}>
        <Stack.Screen name="sign-in" />
      </Stack.Protected>
    </Stack>
  )

  return (
    <AppColorScope>
      <ThemeProvider value={navigationTheme(theme, font)}>
        <OpenPage />
        {state.status === 'loading' ? (
          <LoadingView />
        ) : state.status === 'offline' ? (
          <SessionOffline session={state.session} />
        ) : state.status === 'signed_in' ? (
          // a new account starts a new tree: its own cache, its own workspace choice, its screens from the start
          <QueryClientProvider key={accountKey(state.session)} client={state.queries}>
            <PersistedCache slot={state.session.slot} server={state.session.server} userId={state.user.id}>
              <OrbitProvider noWorkspace={<NoWorkspace />}>
                <ProfileSheetProvider>{stack}</ProfileSheetProvider>
              </OrbitProvider>
            </PersistedCache>
          </QueryClientProvider>
        ) : (
          stack
        )}
        <ToastHost />
      </ThemeProvider>
    </AppColorScope>
  )
}

/**
 * Tells Per app which part of the app is open, and gives the status bar and the root view its colours. Its own
 * component: a move to another page does not render the root again.
 */
function OpenPage() {
  const pathname = usePathname()
  useEffect(() => {
    setOpenPage(pathname)
  }, [pathname])
  const palette = useAppPalette(useOpenSection())
  const background = palette.colors.background ?? palettes[palette.scheme].background
  useEffect(() => {
    // the root view shows behind screen transitions and the keyboard; keep it on the theme canvas
    void SystemUI.setBackgroundColorAsync(background)
  }, [background])
  return <StatusBar style={palette.scheme === 'dark' ? 'light' : 'dark'} />
}

/** The saved session could not be checked at launch (offline, a server error): the user stays signed in. */
function SessionOffline({ session }: { session: StoredSession }) {
  const { retry, signOut, accounts, switchAccount } = useSession()
  // another saved account may be on a server that answers
  const others = accounts.filter((account) => accountKey(account) !== accountKey(session))
  const [retrying, setRetrying] = useState(false)
  return (
    <View className="flex-1 bg-background">
      <EmptyState
        icon="danger"
        title="Orbit is unavailable"
        description={`${serverHost(session.server)} could not verify this session. Check your connection and retry.`}
        action={
          <View className="items-center gap-2">
            <Button label="Retry" loading={retrying} onPress={() => {
              setRetrying(true)
              void retry().finally(() => setRetrying(false))
            }} />
            <Button label="Sign out" variant="ghost" muted onPress={() => void signOut()} />
            {others.map((account) => (
              <Button key={accountKey(account)} label={`Switch to ${account.email ?? serverHost(account.server)}`} variant="ghost" muted onPress={() => void switchAccount(accountKey(account))} />
            ))}
          </View>
        }
      />
    </View>
  )
}
