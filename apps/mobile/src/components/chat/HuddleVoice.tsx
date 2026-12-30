import { type ActiveCall } from '@orbit/api/huddleStore'
import { ApiProblem } from '@orbit/api/problem'
import { agentFirstName, type HuddleVoiceView, voiceMark, voiceNotice, voiceThinking } from '@orbit/api/huddleVoice'
import { getHuddleVoiceSettings } from '@orbit/api/generated/sdk.gen'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Alert, View } from 'react-native'

import { setHuddleVoiceQuiet, startHuddleVoice, stopHuddleVoice } from '../../data/huddles'
import type { OrbitClient } from '../../data/orbit'
import { Button, Text } from '../../ui'
import { HelpTip } from '../../ui/HelpTip'

/**
 * The agent that listens in the huddle (`.ai/huddle-voice.md`), as on the web: its mark that everybody sees, the
 * notice when it joins (once per huddle), its last words or "thinking…", and its switches (quiet, stop) for anyone in
 * the huddle. Its voice plays as its seat's audio track.
 */

const failed = (error: unknown, fallback: string) => Alert.alert(error instanceof ApiProblem ? error.detail : fallback)

/** Whether the agent can listen in this workspace (Workers AI is set up and the workspace has it on). */
export function useVoiceAvailable(client: OrbitClient, workspaceId: string): boolean {
  const settings = useQuery({
    queryKey: ['huddle-voice-settings', workspaceId],
    queryFn: async () => (await getHuddleVoiceSettings({ client, path: { workspace_id: workspaceId }, throwOnError: true })).data,
  }).data
  return Boolean(settings?.available && settings.enabled)
}

/** Turns the agent on in the call's huddle. */
export async function startVoice(client: OrbitClient, active: ActiveCall): Promise<void> {
  const { huddle, participantId } = active.state
  if (!huddle || !participantId) return
  try {
    await startHuddleVoice(client, active.workspaceId, huddle.id, participantId)
  } catch (error) {
    failed(error, 'The agent could not start listening.')
  }
}

export function VoiceRow({ client, active, view, nameOf }: { client: OrbitClient; active: ActiveCall; view: HuddleVoiceView; nameOf: (userId: string) => string | undefined }) {
  const { huddle, participantId } = active.state
  const [busy, setBusy] = useState(false)
  const [closed, setClosed] = useState<string | null>(null)
  const voice = huddle?.voice
  if (!huddle || !voice || !participantId) return null
  const name = agentFirstName(huddle, nameOf)
  const mark = voiceMark(huddle, name)
  const act = async (change: () => Promise<void>, fallback: string) => {
    setBusy(true)
    try {
      await change()
    } catch (error) {
      failed(error, fallback)
    } finally {
      setBusy(false)
    }
  }
  const last = view.huddleId === huddle.id ? view.said.at(-1) : undefined
  const noticeKey = `${huddle.id}:${voice.started_at}`
  return (
    <View accessibilityLabel={name} className="gap-1.5 rounded-lg bg-secondary/60 p-2">
      <View className="flex-row items-center gap-2">
        {mark?.detail ? (
          <HelpTip text={mark.detail} label={mark.text}>
            <Text className="font-noto-medium text-[12px] leading-[16px] text-primary">{mark.text}</Text>
          </HelpTip>
        ) : (
          <Text className="font-noto-medium text-[12px] leading-[16px] text-primary">{mark?.text}</Text>
        )}
        <View className="flex-1" />
        {voice.state === 'on' ? (
          <Button label={voice.quiet ? 'Allow comments' : 'Only when asked'} size="sm" variant="ghost" disabled={busy} onPress={() => void act(() => setHuddleVoiceQuiet(client, active.workspaceId, huddle.id, participantId, !voice.quiet), 'This did not work.')} />
        ) : null}
        <Button label="Stop" size="sm" variant="outline" disabled={busy} onPress={() => void act(() => stopHuddleVoice(client, active.workspaceId, huddle.id, participantId), `${name} could not stop.`)} />
      </View>
      {voice.state === 'paused' ? null : voiceThinking(view) ? (
        <Text className="text-[12px] leading-[16px] text-muted-foreground">{name} is thinking…</Text>
      ) : last ? (
        <Text className="text-[13px] leading-[18px]">
          <Text className="font-noto-medium text-[13px] leading-[18px]">{name}: </Text>
          {last.text}
          {last.stopped ? ' (stopped)' : ''}
        </Text>
      ) : null}
      {voice.state === 'on' && closed !== noticeKey ? (
        <View accessibilityRole="alert" className="gap-1">
          <Text className="text-[12px] leading-[16px] text-muted-foreground">{voiceNotice(name)}</Text>
          <View className="flex-row justify-end">
            <Button label="OK" size="sm" onPress={() => setClosed(noticeKey)} />
          </View>
        </View>
      ) : null}
    </View>
  )
}
