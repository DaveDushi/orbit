import { useEffect, useRef } from 'react'
import { cn } from 'cn'

/** A camera or screen track. Also in the mini window's document: the element is made there, the track is this page's. */
export function TrackVideo({ track, mirrored, className }: { track: MediaStreamTrack; mirrored?: boolean; className?: string }) {
  const ref = useRef<HTMLVideoElement>(null)
  useEffect(() => {
    const element = ref.current
    if (!element) return
    element.srcObject = new MediaStream([track])
    void element.play().catch(() => {})
    return () => {
      element.srcObject = null
    }
  }, [track])
  return <video ref={ref} autoPlay playsInline muted data-slot="huddle-video" className={cn('size-full bg-black object-contain', mirrored && '-scale-x-100', className)} />
}
