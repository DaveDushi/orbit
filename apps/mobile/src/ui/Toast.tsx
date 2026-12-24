import { useEffect, useRef, useState } from 'react'
import { Animated, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'

import { Text } from './Text'

let listener: ((text: string) => void) | null = null

/** A short note at the bottom of the screen ("Text copied"), as the web's toast. */
export function showToast(text: string) {
  listener?.(text)
}

const SHOWN_MS = 1600

/** Shows the notes of `showToast`; the root layout renders it once, over every screen. */
export function ToastHost() {
  const insets = useSafeAreaInsets()
  const [text, setText] = useState<string | null>(null)
  const opacity = useRef(new Animated.Value(0)).current
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined
    listener = (next) => {
      clearTimeout(timer)
      setText(next)
      Animated.timing(opacity, { toValue: 1, duration: 150, useNativeDriver: true }).start()
      timer = setTimeout(() => Animated.timing(opacity, { toValue: 0, duration: 200, useNativeDriver: true }).start(({ finished }) => finished && setText(null)), SHOWN_MS)
    }
    return () => {
      listener = null
      clearTimeout(timer)
    }
  }, [opacity])
  if (text === null) return null
  return (
    <View pointerEvents="none" className="absolute inset-x-0 items-center" style={{ bottom: insets.bottom + 72 }}>
      <Animated.View accessibilityRole="alert" accessibilityLiveRegion="polite" className="rounded-full bg-foreground px-4 py-2" style={{ opacity }}>
        <Text className="text-[13px] leading-[18px] text-background">{text}</Text>
      </Animated.View>
    </View>
  )
}
