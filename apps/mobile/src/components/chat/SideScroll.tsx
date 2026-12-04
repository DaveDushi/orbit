import { type ReactNode, useId, useState } from 'react'
import { ScrollView, View } from 'react-native'
import Svg, { Defs, LinearGradient, Rect, Stop } from 'react-native-svg'

/**
 * A table that scrolls sideways when it is wider than the message, with a fade at the right edge while more of it is
 * off screen. `fade` is the colour under the table; `children` gets the visible width (0 until it is measured).
 */
export function SideScroll({ fade, className, children }: { fade: string; className?: string; children: (width: number) => ReactNode }) {
  const [view, setView] = useState(0)
  const [content, setContent] = useState(0)
  const [offset, setOffset] = useState(0)
  const more = content - view - offset > 1
  // one gradient id for each table: on the web, all SVGs of the page share their ids
  const id = `side-scroll-fade-${useId().replace(/[^\w-]/g, '')}`
  return (
    <View className={className}>
      <ScrollView
        horizontal
        contentContainerClassName="min-w-full"
        onLayout={(event) => setView(event.nativeEvent.layout.width)}
        onContentSizeChange={(width) => setContent(width)}
        onScroll={(event) => setOffset(event.nativeEvent.contentOffset.x)}
        scrollEventThrottle={32}
      >
        <View className="grow">{children(view)}</View>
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
  )
}
