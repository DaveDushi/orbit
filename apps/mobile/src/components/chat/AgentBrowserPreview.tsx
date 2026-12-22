import { useEffect, useState } from 'react'
import { AppState, Image, Pressable, View } from 'react-native'
import { router } from 'expo-router'
import type { AgentActivity } from '@orbit/api/agentActivity'
import { frameView, usedBrowser } from '@orbit/api/agentBrowser'
import { liveSocketUrl } from '@orbit/api/cloudBrowser'

import { sessionHeaders } from '../../data/accounts'
import { useBrowserFrame } from '../../data/agent-browser'
import { jpegDataUrl } from '../../data/cloud-browser'
import { useOrbit } from '../../orbit-context'
import { Icon, Text } from '../../ui'

/** React Native's `WebSocket` takes the upgrade headers as a third argument (see live.ts). */
const NativeWebSocket = WebSocket as unknown as new (url: string, protocols: null, options: { headers: Record<string, string> }) => WebSocket

/**
 * The web's `AgentBrowserPreview`, read-only: a compact chip (the site, the step, Live while the run works) under the
 * agent's message; a tap opens the picture of the agent's tab in the driver's Orbit desktop browser, and closes it.
 * Only the driver gets frames. While the agent works in the driver's cloud browser, a live thumbnail shows it; a tap
 * opens the full-screen cloud browser (Take over, Stop).
 */
export function AgentBrowserPreview({ conversationId, threadRootId, activity }: { conversationId: string; threadRootId: string | null; activity: AgentActivity }) {
  const frame = useBrowserFrame(conversationId, threadRootId, usedBrowser(activity.steps))
  const [open, setOpen] = useState(false)
  if (!frame) return null
  const { site, title, failedLoad } = frameView(frame)
  const failed = frame.status !== 'ok' || failedLoad
  const working = activity.status === 'working'
  const live = frame.cloud === true && working
  return (
    <View className="mt-2">
      <Pressable
        onPress={() => setOpen(!open)}
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        accessibilityLabel={`The agent's browser: ${failedLoad ? title : site || title}, ${frame.step}`}
        className="flex-row items-center gap-1.5 self-start rounded-full border border-border bg-card px-2.5 py-1"
      >
        <Icon name="global" size={13} />
        <Text numberOfLines={1} className="shrink text-[12px] font-medium text-foreground">{failedLoad ? title : site || title}</Text>
        <Text numberOfLines={1} className={`shrink text-[12px] ${failed ? 'text-destructive' : 'text-muted-foreground'}`}>
          · {frame.step || 'Working in the browser'}
          {frame.status === 'refused' ? ' · refused' : frame.status === 'failed' ? ' · failed' : ''}
        </Text>
        {working ? <View className="size-1.5 rounded-full bg-primary" /> : null}
      </Pressable>
      {frame.cloud ? (
        <Pressable accessibilityRole="link" onPress={() => router.push('/cloud-browser')} className="mt-1 self-start rounded-full px-2 py-1">
          <Text className="text-[12px] text-primary">Open cloud browser</Text>
        </Pressable>
      ) : null}
      {live ? <CloudThumbnail title={title} /> : open && frame.image ? (
        <View className="mt-1.5 overflow-hidden rounded-lg border border-border bg-card">
          <Image source={{ uri: frame.image }} style={{ width: '100%', aspectRatio: 16 / 10 }} resizeMode="contain" accessibilityLabel={title} />
        </View>
      ) : null}
    </View>
  )
}

/** The cloud browser live and small (the server sends one frame every 2 s at most); a tap opens it full screen. */
function CloudThumbnail({ title }: { title: string }) {
  const { session } = useOrbit()
  const [image, setImage] = useState<string | null>(null)
  const [active, setActive] = useState(AppState.currentState === 'active')
  useEffect(() => {
    const app = AppState.addEventListener('change', (next) => setActive(next === 'active'))
    return () => app.remove()
  }, [])
  useEffect(() => {
    // in the background the socket closes; back in the foreground it opens again
    if (!active) return
    const ws = new NativeWebSocket(liveSocketUrl(session.server, true), null, { headers: sessionHeaders(session) })
    ws.binaryType = 'arraybuffer'
    ws.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) setImage(jpegDataUrl(event.data))
    }
    return () => ws.close()
  }, [session, active])
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`The agent's cloud browser, live: ${title}. Open full screen`}
      onPress={() => router.push('/cloud-browser')}
      className="mt-1.5 w-full max-w-[320px] overflow-hidden rounded-lg border border-border bg-card"
    >
      {image ? (
        <Image source={{ uri: image }} style={{ width: '100%', aspectRatio: 16 / 10 }} resizeMode="contain" />
      ) : (
        <View style={{ aspectRatio: 16 / 10 }} className="items-center justify-center">
          <Text className="text-[12px] text-muted-foreground">Connecting to the cloud browser…</Text>
        </View>
      )}
    </Pressable>
  )
}
