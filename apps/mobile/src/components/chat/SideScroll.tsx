import { type ReactNode, useId, useRef, useState } from 'react'
import { Platform, ScrollView, View } from 'react-native'
import { Modal } from '../../ui/Modal'
import Svg, { Defs, LinearGradient, Rect, Stop } from 'react-native-svg'

import { sideScroll } from '../../data/table-columns'
import { Button, SafeAreaView, Text } from '../../ui'
import { useNestedModal } from '../../ui/NestedModal'

/**
 * A touch that starts on the table makes this view, not the message's long-press `Pressable`, the JS responder, and
 * keeps it: a sideways drag scrolls the table, and the message's swipe to reply does not take it.
 */
const claimTouch = () => true
const keepTouch = () => false

/**
 * A table that scrolls sideways when it is wider than the message, with a fade at the right edge while more of it is
 * off screen, and "Open full table" for a sheet where it scrolls both ways. `fade` is the colour under the table;
 * `children` gets the visible width (0 in the sheet and until it is measured: the columns' own widths).
 *
 * On iOS a ScrollView does not scroll while one of its ancestors is the JS responder (React Native's
 * `RCTScrollViewComponentView` `_shouldDisableScrollInteraction`), and the message row is a `Pressable` that takes the
 * responder on every touch for its long press. So the table's content claims the touch itself: it is inside the
 * ScrollView, not above it, and a long press on the rest of the message still works.
 */
export function SideScroll({ fade, className, children }: { fade: string; className?: string; children: (width: number) => ReactNode }) {
  const [view, setView] = useState(0)
  const [content, setContent] = useState(0)
  const offset = useRef(0)
  // only `more` is state while scrolling: the table rows do not render again on each scroll event
  const [more, setMore] = useState(false)
  const [open, setOpen] = useState(false)
  const onDismiss = useNestedModal(open)
  const wide = sideScroll(content, view, 0).wide
  // one gradient id for each table: on the web, all SVGs of the page share their ids
  const id = `side-scroll-fade-${useId().replace(/[^\w-]/g, '')}`
  return (
    <View className="gap-1">
      <View className={className}>
        <ScrollView
          horizontal
          directionalLockEnabled
          contentContainerClassName="min-w-full"
          onLayout={(event) => {
            const width = event.nativeEvent.layout.width
            setView(width)
            setMore(sideScroll(content, width, offset.current).more)
          }}
          onContentSizeChange={(width) => {
            setContent(width)
            setMore(sideScroll(width, view, offset.current).more)
          }}
          onScroll={(event) => {
            offset.current = event.nativeEvent.contentOffset.x
            setMore(sideScroll(content, view, offset.current).more)
          }}
          scrollEventThrottle={32}
        >
          <View className="grow" onStartShouldSetResponder={claimTouch} onResponderTerminationRequest={keepTouch}>
            {children(view)}
          </View>
        </ScrollView>
        {more ? (
          <View pointerEvents="none" className="absolute top-0 right-0 bottom-0 w-8">
            <Svg width="100%" height="100%">
              <Defs>
                <LinearGradient id={id} x1="0" y1="0" x2="1" y2="0">
                  <Stop offset="0" stopColor={fade} stopOpacity={0} />
                  <Stop offset="1" stopColor={fade} stopOpacity={0.95} />
                </LinearGradient>
              </Defs>
              <Rect width="100%" height="100%" fill={`url(#${id})`} />
            </Svg>
          </View>
        ) : null}
      </View>
      {wide ? (
        <View className="items-start">
          <Button label="Open full table" icon="arrowUpRightSquare" variant="ghost" size="sm" onPress={() => setOpen(true)} />
        </View>
      ) : null}
      <Modal visible={open} animationType="slide" presentationStyle="pageSheet" onRequestClose={() => setOpen(false)} onDismiss={onDismiss}>
        <SafeAreaView edges={Platform.OS === 'ios' ? ['bottom', 'left', 'right'] : ['top', 'bottom', 'left', 'right']} className="flex-1 bg-popover">
          <View className="h-13 flex-row items-center gap-2 px-3 border-b border-border">
            <View className="flex-1 items-start">
              <Button label="Close" variant="ghost" onPress={() => setOpen(false)} />
            </View>
            <Text numberOfLines={1} accessibilityRole="header" className="font-noto-semibold text-[15px] shrink">
              Table
            </Text>
            <View className="flex-1" />
          </View>
          <ScrollView contentContainerClassName="p-3">
            <ScrollView horizontal directionalLockEnabled>
              <View className="rounded-md border border-border">{children(0)}</View>
            </ScrollView>
          </ScrollView>
        </SafeAreaView>
      </Modal>
    </View>
  )
}
