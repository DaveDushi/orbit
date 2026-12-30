import { getHuddleVoiceSettings } from '@orbit/api/generated/sdk.gen'
import { voiceUsageText } from '@orbit/api/huddleVoice'
import { useQuery } from '@tanstack/react-query'

import { Note, SettingsCard } from '../settings/Shell'
import { useOrbit } from '../../orbit-context'

/** The web's "Agent in huddles" card on Agents → Models & billing: the month's Workers AI use (`.ai/huddle-voice.md`). */
export function HuddleVoiceUsageCard() {
  const { client, workspaceId } = useOrbit()
  const settings = useQuery({
    queryKey: ['huddle-voice-settings', workspaceId],
    queryFn: async () => (await getHuddleVoiceSettings({ client, path: { workspace_id: workspaceId }, throwOnError: true })).data,
  }).data
  if (!settings?.available || !settings.usage) return null
  return (
    <SettingsCard title="Agent in huddles" description="Speech-to-text and the agent's voice in huddles run on the installation's Workers AI account. The limit is in Settings → General on the web.">
      <Note>This month: {voiceUsageText(settings.usage, settings.monthly_cap_cents)}</Note>
    </SettingsCard>
  )
}
