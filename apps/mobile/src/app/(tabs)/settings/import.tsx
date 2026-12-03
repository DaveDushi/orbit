import { router } from 'expo-router'
import { View } from 'react-native'

import { RowIcon, SettingsCard, SettingsRow, SettingsShell, WORKSPACE_NAV } from '../../../components/settings/Shell'
import { Button, LabelTip } from '../../../ui'

const SOURCES = [{ name: 'Notion', description: 'Import pages and databases into Docs.', href: '/docs/import' }] as const

/** The web's Settings → Import: where to bring data into the workspace from other tools. */
export default function ImportScreen() {
  return (
    <SettingsShell title="Settings" nav={WORKSPACE_NAV}>
      <SettingsCard title="Import" flush>
        {SOURCES.map((source, index) => (
          <SettingsRow key={source.name} first={index === 0}>
            <RowIcon icon="import" />
            <View className="min-w-0 flex-1">
              <LabelTip label={source.name} text={source.description} className="font-noto-medium text-[13px]" />
            </View>
            <Button label={`Import from ${source.name}`} variant="outline" size="sm" onPress={() => router.push(source.href)} />
          </SettingsRow>
        ))}
      </SettingsCard>
    </SettingsShell>
  )
}
