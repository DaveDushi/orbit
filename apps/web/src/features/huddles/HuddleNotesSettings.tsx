import { useState } from 'react'
import { toast } from 'sonner'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useHuddleNotesSettings, useSaveHuddleNotesSettings } from './api'

/**
 * Workspace settings → General: huddle notes on or off, their copy in Drive › Meetings, and how many days they are kept
 * (owners and admins).
 */
export function HuddleNotesSettings({ workspaceId }: { workspaceId: string }) {
  const settings = useHuddleNotesSettings(workspaceId).data
  const save = useSaveHuddleNotesSettings(workspaceId)
  const [days, setDays] = useState<string | null>(null)
  if (!settings) return null
  const shownDays = days ?? (settings.retention_days ? String(settings.retention_days) : '')
  const store = (enabled: boolean, retention: string, saveToDrive = settings.save_to_drive) => {
    const parsed = retention.trim() === '' ? null : Number.parseInt(retention, 10)
    if (parsed !== null && (!Number.isFinite(parsed) || parsed < 1 || parsed > 3650)) {
      toast.error('Keep notes for 1 to 3650 days, or leave the field empty to keep them.')
      return
    }
    save.mutate({ enabled, retention_days: parsed, save_to_drive: saveToDrive }, { onSuccess: () => setDays(null), onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The setting could not be saved.') })
  }
  return (
    <SettingsCard
      title="Huddle notes"
      description="Anyone in a huddle can start notes: each person's microphone is turned into text (no audio is kept), and after the huddle an agent writes notes into the conversation."
    >
      <div className="flex flex-col gap-4">
        {!settings.available ? <p className="text-[0.8125rem] text-muted-foreground">This server has no speech model, so notes cannot start.</p> : null}
        <label className="flex items-center gap-2 text-[0.8125rem]">
          <Switch checked={settings.enabled} disabled={!settings.can_edit || save.isPending} onCheckedChange={(checked) => store(checked, shownDays)} />
          Huddle notes
        </label>
        <label className="flex items-center gap-2 text-[0.8125rem]">
          <Switch checked={settings.save_to_drive} disabled={!settings.can_edit || save.isPending} onCheckedChange={(checked) => store(settings.enabled, shownDays, checked)} />
          Save notes to Drive
          <InfoTip text="After a huddle, the notes and the transcript are saved as a Markdown file in Drive › Meetings › the channel or direct message. Only the people who can read that conversation see the file." />
        </label>
        <div className="flex flex-wrap items-center gap-2 text-[0.8125rem]">
          <label htmlFor="huddle-notes-days" className="flex items-center gap-1">
            Delete notes after (days)
            <InfoTip text="Transcripts and notes older than this are deleted; their message in the conversation says so. Empty keeps them." />
          </label>
          <Input id="huddle-notes-days" inputMode="numeric" className="w-24" placeholder="Keep" disabled={!settings.can_edit} value={shownDays} onChange={(event) => setDays(event.target.value)} />
          {days !== null ? (
            <Button size="sm" disabled={save.isPending} onClick={() => store(settings.enabled, days)}>
              Save
            </Button>
          ) : null}
        </div>
      </div>
    </SettingsCard>
  )
}
