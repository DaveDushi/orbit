import { type ReactNode, useEffect, useRef, useState } from 'react'
import { Animated, Easing, Platform, Pressable, type StyleProp, useWindowDimensions, View, type ViewStyle } from 'react-native'
import { Modal } from './Modal'

import { alpha, cssColors } from '../theme'
import { KeyboardView } from './KeyboardView'
import { useNestedModal } from './NestedModal'

/**
 * A sheet that rises from the bottom over a dimmed screen: the dim fades and only the panel slides, as the web's phone
 * sheets do (the Modal's own slide moved the dim with the panel). While it closes it keeps showing what it showed when
 * open, so the panel does not empty mid-slide. `avoidKeyboard` lifts it over the keyboard with `KeyboardView`.
 * `onClosed` runs once the sheet has gone: open a picker or another sheet from a row there (`data/sheet-action.ts`).
 */
export function BottomSheet({
  visible,
  onClose,
  className = '',
  style,
  maxHeight = 0.8,
  avoidKeyboard = false,
  statusBarTranslucent,
  onClosed,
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
  /** On iOS when UIKit has dismissed the Modal (only then can a picker be presented), elsewhere after the slide. */
  onClosed?: () => void
  children: ReactNode
}) {
  const { height } = useWindowDimensions()
  const progress = useRef(new Animated.Value(0)).current
  const [mounted, setMounted] = useState(visible)
  const shown = useRef(children)
  if (visible) shown.current = children
  if (visible && !mounted) setMounted(true)
  const nestedDismissed = useNestedModal(mounted)
  const closed = useRef(onClosed)
  closed.current = onClosed
  // iOS only: UIKit has dismissed the Modal (both the drawer and a picker wait for this)
  const onDismiss = () => {
    nestedDismissed()
    closed.current?.()
  }

  useEffect(() => {
    if (!mounted) return
    Animated.timing(progress, { toValue: visible ? 1 : 0, duration: visible ? 220 : 180, easing: Easing.out(Easing.cubic), useNativeDriver: true }).start(({ finished }) => {
      if (!finished || visible) return
      setMounted(false)
      if (Platform.OS !== 'ios') closed.current?.()
    })
  }, [visible, mounted, progress])

  const Root = avoidKeyboard ? KeyboardView : View
  return (
    <Modal visible={mounted} transparent animationType="none" onRequestClose={onClose} onDismiss={Platform.OS === 'ios' ? onDismiss : undefined} statusBarTranslucent={statusBarTranslucent}>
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
