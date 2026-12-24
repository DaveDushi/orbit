import { Alert, View } from 'react-native'
import { router } from 'expo-router'
import { type CloudPreference, preferenceLabels } from '@orbit/api/cloudBrowser'

import { SelectField } from '../settings/Fields'
import { Note, SettingsCard } from '../settings/Shell'
import { useClearCloudBrowser, useCloudBrowser, useCloudPreference } from '../../hooks/cloud-browser'
import { Button } from '../../ui'

const OPTIONS = (Object.keys(preferenceLabels) as CloudPreference[]).map((value) => ({ value, label: preferenceLabels[value] }))

/** The web's Agents → Safety → Cloud browser: which browser agents use, Open, and "Clear cloud browser data". */
export function CloudBrowserCard() {
  const view = useCloudBrowser()
  const preference = useCloudPreference()
  const clear = useClearCloudBrowser()
  if (view.data?.installed !== true) return null
  const { data } = view
  const clearData = () =>
    Alert.alert('Clear cloud browser data?', 'This signs you out of every site in your cloud browser and deletes its cookies, site data and downloads.', [
      { text: 'Cancel', style: 'cancel' },
      { text: 'Clear data', style: 'destructive', onPress: () => clear.mutate() },
    ])
  return (
    <SettingsCard
      title="Cloud browser"
      description="Your own browser on the Orbit server. Agents use it when your Orbit desktop app is closed, so they can work while your computer is off; you can watch and use it from here. Sign-ins are kept encrypted between uses. The same rules as in the desktop app apply: agents ask before new sites and never type passwords or payment details."
    >
      <View className="gap-3">
        {!data.available ? <Note>{data.reason}</Note> : null}
        <SelectField label="Browser for agents" value={data.preference} options={OPTIONS} onChange={(value) => preference.mutate(value as CloudPreference)} />
        <View className="flex-row flex-wrap gap-2">
          {data.available ? <Button variant="outline" size="sm" label="Open cloud browser" onPress={() => router.push('/cloud-browser')} /> : null}
          <Button variant="outline" size="sm" label="Clear cloud browser data" disabled={clear.isPending || (!data.running && data.profile_bytes === 0)} onPress={clearData} />
        </View>
        {clear.isError ? <Note error>The data could not be cleared.</Note> : null}
      </View>
    </SettingsCard>
  )
}
