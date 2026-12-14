import { Image, View } from 'react-native'
import type { AgentActivity } from '@orbit/api/agentActivity'
import { browserSite, usedBrowser } from '@orbit/api/agentBrowser'

import { useBrowserFrame } from '../../data/agent-browser'
import { Icon, Text } from '../../ui'

/**
 * The web's `AgentBrowserPreview`, read-only: the picture of the agent's tab in the driver's Orbit desktop browser
 * after its newest step, the step and the site, under the agent's message. Only the driver gets frames.
 */
export function AgentBrowserPreview({ conversationId, threadRootId, activity }: { conversationId: string; threadRootId: string | null; activity: AgentActivity }) {
  const frame = useBrowserFrame(conversationId, threadRootId, usedBrowser(activity.steps))
  if (!frame) return null
  const site = frame.url ? browserSite(frame.url) : ''
  const failed = frame.status !== 'ok'
  return (
    <View className="mt-2 overflow-hidden rounded-lg border border-border bg-card" accessibilityLabel={`The agent's browser${site ? ` at ${site}` : ''}`}>
      <View className="flex-row items-center gap-1.5 border-b border-border px-2.5 py-1.5">
        <Icon name="global" size={13} />
        <Text numberOfLines={1} className="shrink text-[12px] font-medium text-foreground">{frame.title.trim() || site || 'Browser'}</Text>
        <Text className="ml-auto text-[12px] text-muted-foreground">{activity.status === 'working' ? 'Live' : 'Last picture'}</Text>
      </View>
      {frame.image ? <Image source={{ uri: frame.image }} style={{ width: '100%', aspectRatio: 16 / 10 }} resizeMode="contain" /> : null}
      <View className="flex-row items-center gap-1.5 px-2.5 py-1.5">
        <Text numberOfLines={1} className={`shrink text-[12px] ${failed ? 'text-destructive' : 'text-foreground'}`}>
          {frame.step || 'Working in the browser'}
          {frame.status === 'refused' ? ' · refused' : frame.status === 'failed' ? ' · failed' : ''}
        </Text>
        {site ? <Text numberOfLines={1} className="ml-auto text-[12px] text-muted-foreground">{site}</Text> : null}
      </View>
    </View>
  )
}
