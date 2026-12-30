import { Redirect, router, usePathname } from 'expo-router'
import { Tabs } from 'expo-router/js-tabs'
import { useEffect } from 'react'
import { View } from 'react-native'

import { AskDonnaBar } from '../../components/AskDonna'
import { BillingBanner } from '../../components/BillingBanner'
import { HuddleBar } from '../../components/chat/Huddle'
import { ConnectionBanner } from '../../components/ConnectionBanner'
import { Dock } from '../../components/Dock'
import { DrawerProvider } from '../../components/Drawer'
import { MailServerBanner } from '../../components/MailServerBanner'
import { guestHome, guestMayOpen } from '../../data/guest'
import { useStartPage } from '../../hooks/start-page'
import { useLiveUpdates } from '../../live'
import { useIsGuest, useOrbit } from '../../orbit-context'
import { usePushNotifications } from '../../push'
import { useCallKit } from '../../callkit'
import { useSiri } from '../../siri'
import { OpenColorScope, partScreenLayout } from '../../theme/ColorScope'
import { hasPendingShare } from '../../share-intent'
import { useTheme } from '../../theme'

export default function TabsLayout() {
  const { colors } = useTheme()
  const live = useLiveUpdates()
  usePushNotifications(useOrbit().client)
  useCallKit()
  useSiri()
  const guest = useIsGuest()
  const pathname = usePathname()
  // a share that came while signed out (or before the app was ready) opens once the tabs are there
  useEffect(() => {
    if (hasPendingShare()) router.navigate('/share')
  }, [])
  // a guest only opens Home and Chat: it has no start page
  const choosingStart = useStartPage(!guest)
  // a guest only opens Chat and its account settings: any other tab sends it to Chat
  if (guest && !guestMayOpen(pathname)) return <Redirect href={guestHome} />
  return (
    <DrawerProvider>
      {/* a tab that is not open stays mounted but hidden (React Activity): a move to another tab does not render it again */}
      <Tabs activityEnabled screenLayout={partScreenLayout} tabBar={(props) => (
          <OpenColorScope>
            <ConnectionBanner status={live} />
            <HuddleBar />
            <AskDonnaBar />
            <MailServerBanner />
            <BillingBanner />
            <Dock {...props} />
          </OpenColorScope>
        )} screenOptions={{ headerShown: false, sceneStyle: { backgroundColor: colors.background } }}>
        <Tabs.Screen name="index" />
        <Tabs.Screen name="tasks" />
        <Tabs.Screen name="docs" />
        <Tabs.Screen name="chat" />
        <Tabs.Screen name="mail" />
        <Tabs.Screen name="drive" />
        <Tabs.Screen name="settings" />
        {/* reached from the bell of every tab header, like the web's Activity: no dock item */}
        <Tabs.Screen name="activity" />
        {/* reached from the search button of Home, Settings and the drawer: no dock item */}
        <Tabs.Screen name="search" />
      </Tabs>
      {/* Home does not show for a moment before the app moves to the saved start page; the tabs stay mounted for the move */}
      {choosingStart && <View className="absolute inset-0 bg-background" />}
    </DrawerProvider>
  )
}
