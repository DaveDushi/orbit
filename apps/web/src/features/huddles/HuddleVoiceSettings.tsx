import { useState } from 'react'
import { toast } from 'sonner'
import type { HuddleVoiceSettings as Settings } from '@orbit/api/generated/types.gen'
import { voiceUsageText } from '@orbit/api/huddleVoice'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useHuddleVoiceSettings, useSaveHuddleVoiceSettings } from './api'

/**
 * Workspace settings → General: the agent that listens in huddles (`.ai/huddle-voice.md`): on in new huddles, its
 * comments, the language, and the monthly Workers AI limit (owners and admins). The month's use is also on
 * Settings → Agents → Models & billing.
 */

const LANGUAGES: Record<Settings['language'], string> = { en: 'English', multi: 'Several languages', he: 'Hebrew' }


export function HuddleVoiceSettings({ workspaceId }: { workspaceId: string }) {
  const settings = useHuddleVoiceSettings(workspaceId).data
  const save = useSaveHuddleVoiceSettings(workspaceId)
  const [cap, setCap] = useState<string | null>(null)
  if (!settings) return null
  const shownCap = cap ?? (settings.monthly_cap_cents / 100).toFixed(2)
  const store = (patch: Partial<Settings>, capText = shownCap) => {
    const parsed = Number.parseFloat(capText)
    if (!Number.isFinite(parsed) || parsed < 0 || parsed > 1000) {
      toast.error('Set a monthly limit from $0 to $1000.')
      return
    }
    const next = { ...settings, ...patch }
    save.mutate(
      { enabled: next.enabled, comments: next.comments, language: next.language, monthly_cap_cents: Math.round(parsed * 100) },
      { onSuccess: () => setCap(null), onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The setting could not be saved.') },
    )
  }
  const locked = !settings.can_edit || save.isPending
  return (
    <SettingsCard
      title="Agent in huddles"
      description="The workspace's team agent (Team PA) listens to each huddle: what people say is turned into text live for the shared notes (no audio is kept), and the agent speaks only when someone asks it by name or it has something useful. It knows only the call, that conversation and the web, never anybody's private notes or mail. Everyone in the huddle sees that it listens and can turn it off. Each person can also turn on private tips from their own agent in the huddle."
    >
      <div className="flex flex-col gap-4">
        {!settings.available ? <p className="text-[0.8125rem] text-muted-foreground">{settings.reason ?? 'The team agent cannot listen in huddles here.'}</p> : settings.agent_name ? <p className="text-[0.8125rem] text-muted-foreground">{settings.agent_name} listens in huddles.</p> : null}
        <label className="flex items-center gap-2 text-[0.8125rem]">
          <Switch checked={settings.enabled} disabled={locked} onCheckedChange={(checked) => store({ enabled: checked })} />
          The team agent listens in new huddles
        </label>
        <label className="flex items-center gap-2 text-[0.8125rem]">
          <Switch checked={settings.comments} disabled={locked} onCheckedChange={(checked) => store({ comments: checked })} />
          Comments without being asked
          <InfoTip text="A useful fact, correction or reminder, at most one every few minutes. Off: it speaks only when someone says its name. In a huddle, “Donna, be quiet” does the same for that huddle." />
        </label>
        <div className="flex flex-wrap items-center gap-2 text-[0.8125rem]">
          <span className="flex items-center gap-1">
            Language
            <InfoTip text="English uses Deepgram Flux, which also hears when a person finished speaking. Other languages use Deepgram Nova-3." />
          </span>
          <Select value={settings.language} disabled={locked} onValueChange={(value) => store({ language: value as Settings['language'] })}>
            <SelectTrigger className="w-48" aria-label="Language">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.entries(LANGUAGES).map(([value, label]) => (
                <SelectItem key={value} value={value}>
                  {label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <div className="flex flex-wrap items-center gap-2 text-[0.8125rem]">
          <label htmlFor="huddle-voice-cap" className="flex items-center gap-1">
            Monthly limit (USD)
            <InfoTip text="Workers AI costs about $0.46 per hour of speech and $0.03 per 1,000 characters the agent says; each answer of the team agent costs its model's tokens (about 1 to 3 cents). At the limit the agent stops listening until next month; notes go on with the server's own speech model." />
          </label>
          <Input id="huddle-voice-cap" inputMode="decimal" className="w-24" disabled={!settings.can_edit} value={shownCap} onChange={(event) => setCap(event.target.value)} />
          {cap !== null ? (
            <Button size="sm" disabled={save.isPending} onClick={() => store({}, cap)}>
              Save
            </Button>
          ) : null}
        </div>
        {settings.usage ? (
          <p data-slot="huddle-voice-usage" className="text-[0.8125rem] text-muted-foreground">
            This month: {voiceUsageText(settings.usage, settings.monthly_cap_cents)}
          </p>
        ) : null}
      </div>
    </SettingsCard>
  )
}

/** Settings → Agents → Models & billing: the month's use of the agent in huddles. */
export function HuddleVoiceUsageCard({ workspaceId }: { workspaceId: string }) {
  const settings = useHuddleVoiceSettings(workspaceId).data
  if (!settings?.available || !settings.usage) return null
  return (
    <SettingsCard title="Agent in huddles" description="Speech-to-text and the voice in huddles run on the installation's Workers AI account; the team agent's answers run on the workspace's Anthropic key and are also in its use above. The limit is in Settings → General.">
      <p data-slot="huddle-voice-usage" className="text-[0.8125rem]">
        This month: {voiceUsageText(settings.usage, settings.monthly_cap_cents)}
      </p>
    </SettingsCard>
  )
}
