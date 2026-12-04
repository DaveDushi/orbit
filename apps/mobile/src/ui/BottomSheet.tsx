import { type ReactNode, useEffect, useRef, useState } from 'react'
import { Animated, Easing, Modal, Pressable, type StyleProp, useWindowDimensions, View, type ViewStyle } from 'react-native'

import { alpha, cssColors } from '../theme'
import { KeyboardView } from './KeyboardView'
import { useNestedModal } from './NestedModal'

/**
 * A sheet that rises from the bottom over a dimmed screen: the dim fades and only the panel slides, as the web's phone
 * sheets do (the Modal's own slide moved the dim with the panel). While it closes it keeps showing what it showed when
 * open, so the panel does not empty mid-slide. `avoidKeyboard` lifts it over the keyboard with `KeyboardView`.
 */
export function BottomSheet({
  visible,
  onClose,
  className = '',
  style,
  maxHeight = 0.8,
  avoidKeyboard = false,
  statusBarTranslucent,
  children,
}: {
  visible: boolean
  onClose: () => void
  /** The panel's look. */
  className?: string
  style?: StyleProp<ViewStyle>
  /** The panel's highest share of the space above the keyboard. */
  maxHeight?: number
  avoidKeyboard?: boolean
  statusBarTranslucent?: boolean
  children: ReactNode
}) {
  const { height } = useWindowDimensions()
  const progress = useRef(new Animated.Value(0)).current
  const [mounted, setMounted] = useState(visible)
  const shown = useRef(children)
  if (visible) shown.current = children
  if (visible && !mounted) setMounted(true)
  const onDismiss = useNestedModal(mounted)

  useEffect(() => {
    if (!mounted) return
    Animated.timing(progress, { toValue: visible ? 1 : 0, duration: visible ? 220 : 180, easing: Easing.out(Easing.cubic), useNativeDriver: true }).start(({ finished }) => {
      if (finished && !visible) setMounted(false)
    })
  }, [visible, mounted, progress])

  const Root = avoidKeyboard ? KeyboardView : View
  return (
    <Modal visible={mounted} transparent animationType="none" onRequestClose={onClose} onDismiss={onDismiss} statusBarTranslucent={statusBarTranslucent}>
      <Root className="flex-1 justify-end">
        <Animated.View style={{ position: 'absolute', inset: 0, backgroundColor: alpha(cssColors.black, 0.4), opacity: progress }}>
          <Pressable accessibilityLabel="Close" className="flex-1" onPress={onClose} />
        </Animated.View>
        {/* Animated: only the slide; the look is the caller's classes on the inner view */}
        <Animated.View
          accessibilityViewIsModal
          pointerEvents={visible ? 'auto' : 'none'}
          style={{ maxHeight: `${maxHeight * 100}%`, transform: [{ translateY: progress.interpolate({ inputRange: [0, 1], outputRange: [height, 0] }) }] }}
        >
          <View className={`shrink ${className}`} style={style}>
            {shown.current}
          </View>
        </Animated.View>
      </Root>
    </Modal>
  )
}
