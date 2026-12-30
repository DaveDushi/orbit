import type { GithubConnectCard as Card } from '@orbit/api/github'
import { View } from 'react-native'

import { CONNECT_MESSAGES } from '../../data/github-api'
import { useConnectGithub, useGithubConnection } from '../../hooks/github'
import { useOrbit } from '../../orbit-context'
import { Button, Text } from '../../ui'
import { ConnectGithubPrompt } from '../github/ConnectGithubPrompt'

/**
 * The web's `GithubConnectCard` (the agent's GitHub Connect card), for its driver only: an API call needed their own
 * GitHub account. Connect runs GitHub's sign-in in the system browser and the card says "connected" after it; the
 * driver then tells the agent to go on.
 */
export function GithubConnectCard({ card }: { card: Card }) {
  const { user } = useOrbit()
  const mine = card.driverId === user.id
  const connection = useGithubConnection(mine)
  const connect = useConnectGithub()
  if (!mine || !connection.data) return null
  const { status, login } = connection.data
  const frame = 'mt-1.5 flex-row gap-3 rounded-lg border border-border bg-card p-3'

  if (status === 'unavailable' || status === 'needs_recreate') return <View className={frame}><View className="flex-1"><ConnectGithubPrompt status={status} /></View></View>
  if (status === 'connected') {
    return (
      <View className={frame}>
        <View className="flex-1 gap-0.5">
          <Text className="text-[13px] font-medium leading-[18px]">✓ GitHub connected{login ? ` as ${login}` : ''}</Text>
          <Text className="text-[12px] leading-[17px] text-muted-foreground">Tell the agent to go on.</Text>
        </View>
      </View>
    )
  }
  const again = status === 'broken' || card.reconnect
  const outcome = connect.data
  return (
    <View className={frame}>
      <View className="flex-1 gap-2">
        <View className="gap-0.5">
          <Text className="text-[13px] font-medium leading-[18px]">{again ? 'Reconnect GitHub' : 'Connect GitHub'}</Text>
          <Text className="text-[12px] leading-[17px] text-muted-foreground">Your own GitHub account: agents read and review pull requests as you, with your GitHub permissions.</Text>
        </View>
        <View className="flex-row">
          <Button label={again ? 'Reconnect GitHub' : 'Connect GitHub'} size="sm" loading={connect.isPending} onPress={() => connect.mutate()} />
        </View>
        {connect.isError ? <Text className="text-[12px] leading-[16px] text-destructive">The connection could not start. Try again.</Text> : null}
        {outcome && outcome !== 'connected' ? <Text className="text-[12px] leading-[16px] text-destructive">{CONNECT_MESSAGES[outcome]}</Text> : null}
      </View>
    </View>
  )
}
