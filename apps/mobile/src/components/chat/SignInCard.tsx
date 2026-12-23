import { mayAskAdmin, maySignIn, signedIn, signInEnded, signInPagePath, type SignInCard as Card } from '@orbit/api/agentSignIn'
import { catalogEntryFor, connectionFor, connectorLogo, readConnectorCatalog, readConnectors } from '@orbit/api/connectors'
import { useQuery } from '@tanstack/react-query'
import * as WebBrowser from 'expo-web-browser'
import { useState } from 'react'
import { View } from 'react-native'

import { send, sentCardActions } from '../../data/chat-api'
import { keys } from '../../data/keys'
import type { MessageRecord } from '../../data/orbit'
import { useOrbit } from '../../orbit-context'
import { useMembers } from '../../queries'
import { Button, Text } from '../../ui'
import { ConnectorLogo } from '../connectors/ConnectorLogo'

const lower = (text: string) => text.charAt(0).toLowerCase() + text.slice(1)

/**
 * The web's `SignInCard` (the agent's Connect card), for its driver only. The sign-in must run in a browser session (the
 * server checks it), so Connect opens the web's `/agent-sign-in` page in the in-app browser; the card asks again when it
 * closes and says "connected" once the server queued the driver's run. A driver who cannot connect it gets Ask an
 * admin: a reply in the thread that mentions the owners and admins.
 */
export function SignInCard({ message, card }: { message: MessageRecord; card: Card }) {
  const { client, workspaceId, user, session } = useOrbit()
  const mine = maySignIn(card, user.id)
  const ask = mayAskAdmin(card, user.id)
  const sent = useQuery({ queryKey: keys.sentActions(workspaceId, message.id), queryFn: () => sentCardActions(client, workspaceId, message.id), enabled: mine })
  const connectors = useQuery({ queryKey: ['connectors', workspaceId], queryFn: () => readConnectors(client, workspaceId), enabled: mine || ask })
  const catalog = useQuery({ queryKey: ['connectors-catalog'], queryFn: () => readConnectorCatalog(client, workspaceId), enabled: mine || ask, staleTime: Infinity })
  const members = useMembers()
  const [asked, setAsked] = useState(false)
  if (!mine && !ask) return null

  const connector = connectors.data?.items.find((item) => item.id === card.integrationId || (card.catalogId !== null && item.catalog_id === card.catalogId))
  const entry = catalogEntryFor(catalog.data, card.catalogId ?? connector?.catalog_id, card.integration)
  const scope = connector ? connectionFor(connector).scope : entry ? (entry.connect_mode === 'team' ? 'team' : 'personal') : null
  const ended = signInEnded(message.body)
  const logo = <ConnectorLogo logo={connectorLogo(entry?.id, card.integration)} />

  if (signedIn(sent.data)) {
    const account = connector ? connectionFor(connector).connection?.account : null
    return (
      <View className="mt-1.5 flex-row gap-3 rounded-lg border border-border bg-card p-3">
        {logo}
        <View className="flex-1 gap-0.5">
          <Text className="text-[13px] font-medium leading-[18px]">✓ {card.integration} connected{account ? ` as ${account}` : ''}</Text>
          <Text className="text-[12px] leading-[17px] text-muted-foreground">The agent goes on in this thread.</Text>
        </View>
      </View>
    )
  }

  const open = async () => {
    await WebBrowser.openBrowserAsync(`${session.server}${signInPagePath(workspaceId, card, message.id)}`, { presentationStyle: WebBrowser.WebBrowserPresentationStyle.PAGE_SHEET })
    void sent.refetch()
    void connectors.refetch()
  }
  const askAdmins = () => {
    const admins = (members.data ?? []).filter((member) => (member.role === 'owner' || member.role === 'admin') && member.user_id !== user.id)
    const mentions = admins.map((member) => `<@${member.user_id}>`).join(' ')
    const what = card.catalogId ? `add and connect **${card.integration}**` : `connect the team's **${card.integration}** account`
    setAsked(true)
    void send(client, workspaceId, message.conversation_id, {
      body: `${mentions} Could you ${what} for the agent? Settings → Agentic → Workspace, or the card above.`.trim(),
      nonce: `ask-admin:${message.id}:${user.id}`.slice(0, 64),
      threadRootId: message.thread_root_id ?? message.id,
    }).catch(() => setAsked(false))
  }

  return (
    <View className="mt-1.5 flex-row gap-3 rounded-lg border border-border bg-card p-3">
      {logo}
      <View className="flex-1 gap-2">
        <View className="gap-0.5">
          <Text className={`text-[13px] font-medium leading-[18px] ${ended ? 'text-red-500' : ''}`}>
            {ended ? `${card.integration}: the sign-in has ended` : `${card.catalogId ? 'Add' : 'Connect'} ${card.integration}`}
          </Text>
          {entry ? (
            <Text className="text-[12px] leading-[17px] text-muted-foreground">
              Can: {lower(entry.reads[0])} · Asks you first: {lower(entry.asks[0])}
            </Text>
          ) : null}
          {scope ? (
            <Text className="text-[12px] leading-[17px] text-muted-foreground">
              {scope === 'team' ? 'The team’s account: it works for everyone' : 'Your own account: only for your requests'}
            </Text>
          ) : null}
        </View>
        <View className="flex-row flex-wrap items-center gap-2">
          {mine ? (
            <Button label={`${ended ? 'Reconnect' : 'Connect'} ${card.integration}`} size="sm" variant="primary" onPress={() => void open()} />
          ) : (
            <>
              <Button label={asked ? 'Asked' : 'Ask an admin'} size="sm" variant="secondary" disabled={asked || members.isPending} onPress={askAdmins} />
              <Text className="text-[12px] leading-[17px] text-muted-foreground">Only owners and admins can {card.catalogId ? 'add it' : 'connect the team’s account'}.</Text>
            </>
          )}
        </View>
      </View>
    </View>
  )
}
