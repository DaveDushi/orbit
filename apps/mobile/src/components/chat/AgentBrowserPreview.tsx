import { useState } from 'react'
import { Image, Pressable, View } from 'react-native'
import { router } from 'expo-router'
import type { AgentActivity } from '@orbit/api/agentActivity'
import { frameView, usedBrowser } from '@orbit/api/agentBrowser'

import { useBrowserFrame } from '../../data/agent-browser'
import { Icon, Text } from '../../ui'

/**
 * The web's `AgentBrowserPreview`, read-only: a compact chip (the site, the step, Live while the run works) under the
 * agent's message; a tap opens the picture of the agent's tab in the driver's Orbit desktop browser, and closes it.
 * Only the driver gets frames.
 */
export function AgentBrowserPreview({ conversationId, threadRootId, activity }: { conversationId: string; threadRootId: string | null; activity: AgentActivity }) {
  const frame = useBrowserFrame(conversationId, threadRootId, usedBrowser(activity.steps))
  const [open, setOpen] = useState(false)
  if (!frame) return null
  const { site, title, failedLoad } = frameView(frame)
  const failed = frame.status !== 'ok' || failedLoad
  const working = activity.status === 'working'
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
      {open && frame.image ? (
        <View className="mt-1.5 overflow-hidden rounded-lg border border-border bg-card">
          <Image source={{ uri: frame.image }} style={{ width: '100%', aspectRatio: 16 / 10 }} resizeMode="contain" accessibilityLabel={title} />
        </View>
      ) : null}
    </View>
  )
}
