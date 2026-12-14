import { toast } from 'sonner'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Switch } from '@/components/ui/switch'
import { SettingsRow } from '@/features/settings/components/SettingsParts'
import { useImprovementSettings, useSaveImprovementSettings } from './api'

/** Admin → General: the "Suggest a change" switch. Off by default. */
export function ImprovementsCard() {
  const settings = useImprovementSettings()
  const save = useSaveImprovementSettings()
  return (
    <SettingsCard title="Suggest a change" description="Bug reports and ideas from the people of this Orbit, for an agent on this server." flush>
      <SettingsRow className="flex-nowrap">
        <div className="flex min-w-0 flex-1 items-center gap-1 text-[0.8125rem]">
          <span className="font-medium text-foreground">Suggest a change</span>
          <InfoTip text="On: everyone who is a member of a workspace finds Suggest a change and My suggestions in their account menu. A member's suggestion waits under Feedback & fixes until an instance admin approves it; only then does the agent on this server read it with orbit improvements. Authors get a notification at each status change." />
        </div>
        <Switch
          aria-label="Suggest a change"
          checked={settings.data?.enabled ?? false}
          disabled={!settings.data || save.isPending}
          onCheckedChange={(checked: boolean) => save.mutate(checked, {
            onSuccess: () => toast(checked ? 'Suggest a change is on' : 'Suggest a change is off'),
            onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The setting could not be changed.'),
          })}
        />
      </SettingsRow>
    </SettingsCard>
  )
}
