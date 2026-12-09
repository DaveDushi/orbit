import { nextPinId, parseClosedPins, pinAfterChange, pinnedBarKey, pinnedBarVisible, shownPinId } from '@orbit/api/pinnedBar'
import { router } from 'expo-router'
import { useEffect, useState } from 'react'
import { Pressable, View } from 'react-native'

import type { MessageRecord } from '../../data/orbit'
import { useConversationList } from '../../hooks/chat'
import { useOrbit } from '../../orbit-context'
import { storage } from '../../storage'
import { useTheme } from '../../theme'
import { Icon, IconButton, Text } from '../../ui'
import { useMessageText } from './MessageList'

const NO_PINS: MessageRecord[] = []

/** Goes to a pinned message: a reply opens its thread, any other message the conversation around it. */
export function openPinnedMessage(message: MessageRecord) {
  if (message.thread_root_id) router.push(`/chat/thread/${message.thread_root_id}`)
  else router.setParams({ message: message.id, m: undefined })
}

/**
 * The web's pinned bar under the conversation header (`@orbit/api/pinnedBar`): the pin it shows (a tap opens it and
 * shows the next one), "N pinned" (the Pinned messages screen) and a close button. It reads the pins list that the
 * live events patch, so it asks the server once when the conversation opens.
 */
export function PinnedBar({ conversationId }: { conversationId: string }) {
  const { workspaceId, user } = useOrbit()
  const { colors } = useTheme()
  const words = useMessageText()
  const pins = useConversationList(conversationId, 'pins').data ?? NO_PINS
  const key = pinnedBarKey(workspaceId, user.id, conversationId)
  // undefined while the device store answers: the bar waits, so a closed bar does not flash
  const [closed, setClosed] = useState<string[] | null | undefined>(undefined)
  const [currentId, setCurrentId] = useState<string | null>(null)
  useEffect(() => {
    let live = true
    storage.get(key).then(
      (raw) => live && setClosed((value) => (value === undefined ? parseClosedPins(raw) : value)),
      () => live && setClosed((value) => (value === undefined ? null : value)),
    )
    return () => {
      live = false
    }
  }, [key])
  const ids = pins.map((pin) => pin.id)
  // A new pin is shown at once (and brings a closed bar back).
  const [seen, setSeen] = useState(ids)
  if (ids.join() !== seen.join()) {
    setSeen(ids)
    setCurrentId(pinAfterChange(seen, ids, currentId))
  }

  if (closed === undefined || !pinnedBarVisible(ids, closed)) return null
  const shownId = shownPinId(ids, currentId)
  const pin = pins.find((item) => item.id === shownId)
  if (!pin) return null
  const author = words.authorOf(pin)
  const preview = words.text(pin.body) || (pin.sticker_id ? 'Sticker' : 'Sent a file')

  const close = () => {
    setClosed(ids)
    storage.set(key, JSON.stringify(ids)).catch(() => {})
  }

  return (
    <View className="h-10 flex-row items-center gap-1 border-b border-border pl-3 pr-1">
      <Icon name="pinTack" size={16} color={colors.mutedForeground} />
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={`Pinned message from ${author}: ${preview}. Open it`}
        className="flex-1 min-w-0 flex-row items-center gap-1.5 self-stretch px-1 rounded-md active:bg-muted/60"
        onPress={() => {
          openPinnedMessage(pin)
          setCurrentId(nextPinId(ids, shownId))
        }}
      >
        <Text numberOfLines={1} className="font-noto-medium text-[13px]">
          {author}
        </Text>
        <Text numberOfLines={1} className="flex-1 text-[13px] text-muted-foreground">
          {preview}
        </Text>
      </Pressable>
      <Pressable accessibilityRole="button" accessibilityLabel={`${pins.length} pinned: show all`} className="h-8 justify-center px-2 rounded-md active:bg-muted/60" onPress={() => router.push(`/chat/${conversationId}/pins`)}>
        <Text className="text-[12px] text-muted-foreground">{pins.length} pinned</Text>
      </Pressable>
      <IconButton icon="close" label="Hide the pinned bar until a new pin" size={32} iconSize={14} color={colors.mutedForeground} onPress={close} />
    </View>
  )
}
