import { maySignIn, signedIn, signInPagePath, type SignInCard as Card } from '@orbit/api/agentSignIn'
import { useQuery } from '@tanstack/react-query'
import * as WebBrowser from 'expo-web-browser'
import { View } from 'react-native'

import { sentCardActions } from '../../data/chat-api'
import { keys } from '../../data/keys'
import type { MessageRecord } from '../../data/orbit'
import { useOrbit } from '../../orbit-context'
import { Button, Text } from '../../ui'

/**
 * The web's `SignInCard`: under the agent's sign-in card, for its driver only. The sign-in must run in a browser session
 * (the server checks it), so the button opens the web's `/agent-sign-in` page in the in-app browser; the card asks
 * again when it closes and shows "Signed in" once the server queued the driver's run.
 */
export function SignInCard({ message, card }: { message: MessageRecord; card: Card }) {
  const { client, workspaceId, user, session } = useOrbit()
  const mine = maySignIn(card, user.id)
  const sent = useQuery({ queryKey: keys.sentActions(workspaceId, message.id), queryFn: () => sentCardActions(client, workspaceId, message.id), enabled: mine })
  if (!mine) return null

  const open = async () => {
    await WebBrowser.openBrowserAsync(`${session.server}${signInPagePath(workspaceId, card, message.id)}`, { presentationStyle: WebBrowser.WebBrowserPresentationStyle.PAGE_SHEET })
    void sent.refetch()
  }

  return (
    <View className="mt-1.5 gap-2 rounded-lg border border-border bg-card p-3">
      {signedIn(sent.data) ? (
        <Text className="text-[12px] leading-[17px] text-muted-foreground">Signed in to {card.integration}.</Text>
      ) : (
        <View className="flex-row flex-wrap gap-2">
          <Button label={`Sign in to ${card.integration}`} size="sm" variant="primary" onPress={() => void open()} />
        </View>
      )}
    </View>
  )
}
