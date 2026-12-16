import { type ComponentRef, useRef } from 'react'
import { Image, type ImageSourcePropType, Platform, Pressable, ScrollView } from 'react-native'
import { DOUBLE_TAP_ZOOM, isDoubleTap, MAX_ZOOM, type Tap, zoomRect } from '../../data/zoom'

/**
 * An image of the full-screen viewer that zooms as in Photos: two fingers pinch (iOS scroll view zoom, 100% to 500%),
 * a double tap zooms in around the tap or back to 100%, and one finger pans a zoomed image. `onZoomed` tells the
 * pager, which swipes to the next image only at 100%. Android has no scroll view zoom: there it stays at 100%.
 */
export function ZoomableImage({ source, size, onZoomed }: { source: ImageSourcePropType; size: { width: number; height: number }; onZoomed: (zoomed: boolean) => void }) {
  const scroll = useRef<ComponentRef<typeof ScrollView>>(null)
  const zoomed = useRef(false)
  const lastTap = useRef<Tap | null>(null)
  return (
    <ScrollView
      ref={scroll}
      style={size}
      contentContainerStyle={size}
      minimumZoomScale={1}
      maximumZoomScale={MAX_ZOOM}
      bouncesZoom
      centerContent
      showsHorizontalScrollIndicator={false}
      showsVerticalScrollIndicator={false}
      scrollEventThrottle={16}
      onScroll={(event) => {
        const now = (event.nativeEvent.zoomScale ?? 1) > 1.01
        if (now === zoomed.current) return
        zoomed.current = now
        onZoomed(now)
      }}
    >
      <Pressable
        accessible={false}
        onPress={(event) => {
          // The tap in the image's coordinates at 100% (the zoomed view is the scroll view's content).
          const tap = { at: Date.now(), x: event.nativeEvent.locationX, y: event.nativeEvent.locationY }
          const double = isDoubleTap(lastTap.current, tap)
          lastTap.current = double ? null : tap
          if (!double || Platform.OS !== 'ios') return
          scroll.current?.scrollResponderZoomTo({ ...zoomRect(tap, size, zoomed.current ? 1 : DOUBLE_TAP_ZOOM), animated: true })
        }}
      >
        <Image accessibilityIgnoresInvertColors source={source} style={size} resizeMode="contain" />
      </Pressable>
    </ScrollView>
  )
}
