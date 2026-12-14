import { type Href, router } from 'expo-router'
import type { BottomTabBarProps } from 'expo-router/js-tabs'
import { Pressable, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'

import { useMailBadge, useMailEnabled } from '../hooks/mail'
import { useIsGuest } from '../orbit-context'
import { useChatBadge } from '../queries'
import { useTheme } from '../theme'
import { CountBadge, Icon, type IconName, Text } from '../ui'

/** The web `MobileDock`: the tab routes in its order. Drive sits where Mail goes when the server has mail on. */
const ITEMS: { route: string; href: Href; label: string; icon: IconName }[] = [
  { route: 'index', href: '/', label: 'Home', icon: 'home' },
  { route: 'tasks', href: '/tasks', label: 'Tasks', icon: 'tasks' },
  { route: 'docs', href: '/docs', label: 'Docs', icon: 'docs' },
  { route: 'chat', href: '/chat', label: 'Chat', icon: 'chat' },
  { route: 'drive', href: '/drive', label: 'Drive', icon: 'folder' },
  { route: 'settings', href: '/settings', label: 'Settings', icon: 'settings' },
]

/** A guest's dock: Home, Chat and Settings, which shows a guest its own account settings (the web's `/profile`). */
const GUEST_ITEMS = ITEMS.filter((item) => item.route === 'index' || item.route === 'chat' || item.route === 'settings')
/** With mail on, Mail takes Drive's place (Drive stays in the drawer): six items fit the phone's width. */
const MAIL_ITEMS = ITEMS.map((item): (typeof ITEMS)[number] => (item.route === 'drive' ? { route: 'mail', href: '/mail', label: 'Mail', icon: 'mail' } : item))

export function Dock({ state }: BottomTabBarProps) {
  const { colors } = useTheme()
  const guest = useIsGuest()
  const mailOn = useMailEnabled() && !guest
  const items = guest ? GUEST_ITEMS : mailOn ? MAIL_ITEMS : ITEMS
  const mailBadge = useMailBadge(mailOn)
  const insets = useSafeAreaInsets()
  const chatBadge = useChatBadge()
  const current = state.routes[state.index]?.name
  return (
    <View accessibilityRole="tablist" className="flex-row min-h-14 pt-3 bg-background" style={{ paddingBottom: insets.bottom }}>
      {items.map((item) => {
        const active = item.route === current
        const count = item.route === 'chat' ? chatBadge.count : item.route === 'mail' ? mailBadge : 0
        // a dot when chat is unread but nothing counts, like a channel message that does not mention you
        const dot = item.route === 'chat' && count === 0 && chatBadge.unread
        const color = active ? colors.primary : colors.mutedForeground
        return (
          <Pressable
            key={item.label}
            accessibilityRole="tab"
            accessibilityLabel={count > 0 ? `${item.label}, ${count} unread` : dot ? `${item.label}, unread` : item.label}
            accessibilityState={{ selected: active }}
            onPress={() => router.navigate(item.href)}
            className="flex-1 h-11 items-center justify-center gap-0.5"
          >
            <View>
              <Icon name={item.icon} size={20} color={color} />
              {count > 0 ? (
                <View className="absolute -top-1 left-3">
                  <CountBadge count={count} />
                </View>
              ) : dot ? (
                <View className="absolute -top-0.5 -right-0.5 size-2 rounded-full bg-primary" />
              ) : null}
            </View>
            <Text className={`font-noto-medium text-[10px] ${active ? 'text-primary' : 'text-muted-foreground'}`}>{item.label}</Text>
          </Pressable>
        )
      })}
    </View>
  )
}
