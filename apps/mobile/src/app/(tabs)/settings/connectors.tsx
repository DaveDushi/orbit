import { addCatalogEntry, catalogEntryFor, connectionFor, connectorLogo, connectorState, GOOGLE_AUDIENCE_URL, googleTestMode, readConnectorCatalog, readConnectors, readOAuthApps, type CatalogEntry, type ConnectMode, type ConnectorState } from '@orbit/api/connectors'
import { useQuery } from '@tanstack/react-query'
import * as WebBrowser from 'expo-web-browser'
import { useState } from 'react'
import { Linking, Pressable, View } from 'react-native'

import { AgentToolsCard } from '../../../components/agentic/AgentTools'
import { ConnectorLogo } from '../../../components/connectors/ConnectorLogo'
import { OAuthAppCard } from '../../../components/connectors/OAuthAppCard'
import { Note, SettingsCard, SettingsRow, SettingsShell, WORKSPACE_NAV } from '../../../components/settings/Shell'
import { useOrbit } from '../../../orbit-context'
import { Button, Text } from '../../../ui'
import { PickerSheet } from '../../../ui/PickerSheet'

const STATE_TEXT: Record<ConnectorState, string> = {
  ready: 'Ready',
  connected: 'Working',
  ending: 'Sign-in ends soon',
  signed_out: 'Signed out',
  not_connected: 'Not connected',
}

const MODE_OPTIONS: { key: ConnectMode; label: string }[] = [
  { key: 'personal', label: 'Just me: each person connects their own' },
  { key: 'team', label: 'The whole team: one shared account' },
  { key: 'either', label: 'Both: their own, else the team’s' },
]

/**
 * The web's Settings → Connectors at phone size: the workspace's connectors with their state for this person and a
 * Connect or Reconnect button, then the catalog. A sign-in runs in the web's Connectors page in the in-app browser
 * (the server binds it to a browser session); adding a catalog entry is an API call (owners and admins). Advanced
 * (owners and admins) edits every connector natively, as on the web. The agent access table stays on the web.
 */
export default function ConnectorsScreen() {
  const { client, session, workspaceId } = useOrbit()
  const list = useQuery({ queryKey: ['connectors', workspaceId], queryFn: () => readConnectors(client, workspaceId) })
  const catalog = useQuery({ queryKey: ['connectors-catalog'], queryFn: () => readConnectorCatalog(client, workspaceId), staleTime: Infinity })
  const [choosing, setChoosing] = useState<CatalogEntry | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  const [now] = useState(Date.now)
  const items = list.data?.items ?? []
  const entries = catalog.data ?? []
  const canManage = list.data?.can_manage === true
  // Services whose sign-in needs the workspace's own OAuth app (Google): set up once, before anyone connects.
  const appIds = new Set(entries.flatMap((entry) => (entry.oauth_app ? [entry.oauth_app] : [])))
  const apps = useQuery({ queryKey: ['connectors-oauth-apps', workspaceId], queryFn: () => readOAuthApps(client, workspaceId), enabled: appIds.size > 0 })
  const appMissing = (entry: CatalogEntry | undefined) => Boolean(entry?.oauth_app) && !apps.data?.find((app) => app.id === entry?.oauth_app)?.configured

  const connect = async (integrationId: string, scope: 'personal' | 'team') => {
    const query = new URLSearchParams({ workspace: workspaceId, start: integrationId, scope })
    await WebBrowser.openBrowserAsync(`${session.server}/settings/connectors?${query}`, { presentationStyle: WebBrowser.WebBrowserPresentationStyle.PAGE_SHEET })
    void list.refetch()
  }
  const add = async (entry: CatalogEntry, mode: ConnectMode) => {
    setFailure(null)
    try {
      const added = await addCatalogEntry(client, workspaceId, entry.id, mode)
      void list.refetch()
      if (added[0]) await connect(added[0].id, mode === 'personal' ? 'personal' : 'team')
    } catch {
      setFailure(`${entry.name} could not be added.`)
    }
  }

  return (
    <SettingsShell title="Settings" nav={WORKSPACE_NAV} refreshing={list.isRefetching} onRefresh={() => void list.refetch()}>
      <SettingsCard title="In this workspace" description="The services your agents can use. Connect your own account where it says Each person; owners and admins connect the team’s. Agents ask you before they change anything." flush={items.length > 0}>
        {list.isPending ? <Note loading>Loading connectors…</Note> : null}
        {list.isError ? <Note error>Connectors could not be loaded.</Note> : null}
        {list.data && items.length === 0 ? <Note>None yet. Add one below.</Note> : null}
        {items.map((item, index) => {
          const entry = catalogEntryFor(entries, item.catalog_id, item.name)
          const state = connectorState(item, now)
          const { scope, connection } = connectionFor(item)
          const mayConnect = item.kind === 'mcp' && item.usable && (scope === 'personal' || canManage) && (state === 'not_connected' || state === 'signed_out') && !appMissing(entry)
          const testMode = googleTestMode(entry?.oauth_app, connection)
          const whose = item.kind !== 'mcp' || item.connect_mode === 'team' ? 'Team' : item.connect_mode === 'personal' ? 'Each person' : 'Each person or team'
          return (
            <SettingsRow key={item.id} first={index === 0}>
              <ConnectorLogo logo={connectorLogo(entry?.id, item.name)} />
              <View className="min-w-0 flex-1 gap-0.5">
                <Text className="text-[15px] font-medium leading-[20px]">{item.name}</Text>
                <Text className={`text-[12px] leading-[17px] ${state === 'signed_out' ? 'text-red-500' : 'text-muted-foreground'}`}>
                  {whose} · {STATE_TEXT[state]}{connection?.account ? ` · ${connection.account}` : ''}
                </Text>
                {testMode ? (
                  <Pressable accessibilityRole="link" onPress={() => void Linking.openURL(GOOGLE_AUDIENCE_URL)}>
                    <Text className="text-[12px] leading-[17px] text-amber-600">
                      Google test mode: a sign-in lasts 7 days. <Text className="font-medium underline">Publish the app</Text> (Google Auth Platform → Audience), then reconnect.
                    </Text>
                  </Pressable>
                ) : null}
              </View>
              {mayConnect ? <Button label={state === 'signed_out' ? 'Reconnect' : 'Connect'} size="sm" variant={state === 'signed_out' ? 'primary' : 'outline'} onPress={() => void connect(item.id, scope)} /> : null}
            </SettingsRow>
          )
        })}
      </SettingsCard>

      {(apps.data ?? []).filter((app) => appIds.has(app.id)).map((app) => (
        <OAuthAppCard key={app.id} app={app} canManage={canManage} onChanged={() => void apps.refetch()} />
      ))}

      <SettingsCard title="Add a connector" description="Services Orbit adds in one step. Owners and admins add them; custom connectors (any MCP server) are on the web." flush={entries.length > 0}>
        {failure ? <Note error>{failure}</Note> : null}
        {entries.map((entry, index) => {
          const added = items.some((item) => catalogEntryFor(entries, item.catalog_id, item.name)?.id === entry.id)
          return (
            <SettingsRow key={entry.id} first={index === 0}>
              <ConnectorLogo logo={connectorLogo(entry.id, entry.name)} />
              <View className="min-w-0 flex-1 gap-0.5">
                <Text className="text-[15px] font-medium leading-[20px]">{entry.name}{added ? '  ✓' : ''}</Text>
                <Text numberOfLines={2} className="text-[12px] leading-[17px] text-muted-foreground">{entry.description}</Text>
              </View>
              {canManage && !added && !entry.setup && !appMissing(entry) ? (
                <Pressable accessibilityRole="button" onPress={() => (entry.connect_modes.length > 1 ? setChoosing(entry) : void add(entry, entry.connect_mode))}>
                  <Text className="text-[14px] font-medium text-primary">Add</Text>
                </Pressable>
              ) : null}
            </SettingsRow>
          )
        })}
      </SettingsCard>

      {/* owners and admins: every connector's address, credential, roles and tools (it was Agentic → Workspace) */}
      <AgentToolsCard />

      <PickerSheet
        visible={choosing !== null}
        title={choosing ? `Who connects ${choosing.name}?` : ''}
        options={MODE_OPTIONS.filter((option) => choosing?.connect_modes.includes(option.key))}
        onSelect={(key) => {
          const entry = choosing
          setChoosing(null)
          if (entry) void add(entry, key as ConnectMode)
        }}
        onClose={() => setChoosing(null)}
      />
    </SettingsShell>
  )
}
