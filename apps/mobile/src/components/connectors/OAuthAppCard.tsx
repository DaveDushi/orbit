import { deleteOAuthApp, saveOAuthApp, type OAuthApp } from '@orbit/api/connectors'
import * as Clipboard from 'expo-clipboard'
import { useState } from 'react'
import { Alert, Linking, Pressable, View } from 'react-native'

import { useOrbit } from '../../orbit-context'
import { Button, Input, Text } from '../../ui'
import { Note, SettingsCard } from '../settings/Shell'

/**
 * The workspace's OAuth app of a service whose sign-in needs one (Google), as on the web's connector detail: owners
 * and admins paste the client ID and secret once; members see whether it is set up.
 */
export function OAuthAppCard({ app, canManage, onChanged }: { app: OAuthApp; canManage: boolean; onChanged: () => void }) {
  const { client, workspaceId } = useOrbit()
  const [editing, setEditing] = useState(false)
  const [clientId, setClientId] = useState('')
  const [clientSecret, setClientSecret] = useState('')
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)

  const save = async () => {
    setBusy(true)
    setFailure(null)
    try {
      await saveOAuthApp(client, workspaceId, app.id, clientId, clientSecret)
      setEditing(false)
      setClientId('')
      setClientSecret('')
      onChanged()
    } catch (error) {
      setFailure(error instanceof Error ? error.message : 'It could not be saved.')
    } finally {
      setBusy(false)
    }
  }
  const remove = () =>
    Alert.alert(`Remove the ${app.name} OAuth app?`, `Every ${app.name} sign-in made with it stops working within the hour.`, [
      { text: 'Cancel', style: 'cancel' },
      { text: 'Remove', style: 'destructive', onPress: () => void deleteOAuthApp(client, workspaceId, app.id).then(onChanged, () => setFailure('It could not be removed.')) },
    ])

  const title = `${app.name} sign-in`
  const description = `${app.name} lets only apps that you register sign in. Make an OAuth client of type “Web application” in the ${app.name} Cloud console with the redirect URI below, then paste its client ID and secret. Every ${app.name} connector of this workspace uses it.`
  if (!canManage) {
    return (
      <SettingsCard title={title} description={description}>
        <Note>{app.configured ? 'Set up. Connect your account below.' : 'Not set up yet. Ask an owner or admin to set it up.'}</Note>
      </SettingsCard>
    )
  }
  return (
    <SettingsCard title={title} description={description}>
      {failure ? <Note error>{failure}</Note> : null}
      {app.configured && !editing ? (
        <View className="gap-3">
          <Text className="text-[14px] leading-[20px]">Set up · <Text className="text-muted-foreground">{app.client_id}</Text></Text>
          <View className="flex-row gap-2">
            <Button label="Change" size="sm" variant="outline" onPress={() => setEditing(true)} />
            <Button label="Remove" size="sm" variant="outline" onPress={remove} />
          </View>
        </View>
      ) : (
        <View className="gap-3">
          <View className="gap-1">
            <Text className="text-[13px] font-medium">Authorized redirect URI</Text>
            <Pressable accessibilityRole="button" accessibilityHint="Copies the address" onPress={() => void Clipboard.setStringAsync(app.redirect_uri).then(() => setCopied(true))}>
              <Text selectable className="text-[12px] leading-[17px] text-muted-foreground">{app.redirect_uri}</Text>
              <Text className="text-[12px] font-medium text-primary">{copied ? 'Copied' : 'Copy'}</Text>
            </Pressable>
          </View>
          <Input label="Client ID" autoCapitalize="none" autoCorrect={false} value={clientId} placeholder="1234-abc.apps.googleusercontent.com" onChangeText={setClientId} />
          <Input label="Client secret" help="Orbit keeps it encrypted and never shows it again." autoCapitalize="none" autoCorrect={false} secureTextEntry value={clientSecret} onChangeText={setClientSecret} />
          <View className="flex-row flex-wrap items-center gap-2">
            <Button label="Save" size="sm" disabled={busy || !clientId.trim() || !clientSecret.trim()} onPress={() => void save()} />
            {app.configured ? <Button label="Cancel" size="sm" variant="outline" onPress={() => setEditing(false)} /> : null}
            <Pressable accessibilityRole="link" onPress={() => void Linking.openURL(app.console)}>
              <Text className="text-[13px] font-medium text-primary">Open the {app.name} Cloud console</Text>
            </Pressable>
          </View>
        </View>
      )}
    </SettingsCard>
  )
}
