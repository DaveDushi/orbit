import { Link } from 'react-router'
import { toast } from 'sonner'
import { type CloudPreference, preferenceLabels } from '@orbit/api/cloudBrowser'
import { confirmAction } from '@/components/common/confirmAction'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useClearCloudBrowser, useCloudBrowser, useCloudPreference } from './api'

const OPTIONS = (Object.keys(preferenceLabels) as CloudPreference[]).map((value) => ({ value, label: preferenceLabels[value] }))

const megabytes = (bytes: number) => `${Math.max(1, Math.round(bytes / 1_000_000))} MB`

/**
 * Agents → Safety → Cloud browser: which browser agents use for the person, and "Clear cloud browser data". Shown when
 * the server has a cloud browser (the person may not be allowed to use it: then only the desktop choices matter).
 */
export function CloudBrowserCard() {
  const view = useCloudBrowser()
  const preference = useCloudPreference()
  const clear = useClearCloudBrowser()
  if (view.data?.installed !== true) return null
  const { data } = view
  const clearData = async () => {
    const yes = await confirmAction({
      title: 'Clear cloud browser data?',
      description: 'This signs you out of every site in your cloud browser and deletes its cookies, site data and downloads.',
      confirmLabel: 'Clear data',
      danger: true,
    })
    if (yes) clear.mutate(undefined, { onSuccess: () => toast('Cloud browser data cleared'), onError: () => toast.error('The data could not be cleared.') })
  }
  return (
    <SettingsCard
      title="Cloud browser"
      description="Your own browser on the Orbit server. Agents use it when your Orbit desktop app is closed, so they can work while your computer is off; you can watch and use it from any device. Sign-ins are kept encrypted between uses. The same rules as in the desktop app apply: agents ask before new sites and never type passwords or payment details."
    >
      <div className="flex flex-col gap-4">
        {!data.available ? <p className="m-0 text-sm text-muted-foreground">{data.reason}</p> : null}
        <Field>
          <FieldLabel htmlFor="cloud-preference">
            Browser for agents <InfoTip text="Desktop app first: agents use your Orbit desktop app while it is open, else your cloud browser. Cloud browser only: always the cloud browser. Desktop app only: never the cloud browser." />
          </FieldLabel>
          <Select items={OPTIONS} value={data.preference} onValueChange={(value) => preference.mutate(value as CloudPreference, { onError: () => toast.error('The choice could not be saved.') })}>
            <SelectTrigger id="cloud-preference" className="w-80 max-w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {OPTIONS.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
            </SelectContent>
          </Select>
        </Field>
        <div className="flex flex-wrap items-center gap-2">
          {data.available ? <Button render={<Link to="/cloud-browser" />} nativeButton={false} size="sm" variant="outline">Open cloud browser</Button> : null}
          <Button type="button" size="sm" variant="outline" disabled={clear.isPending || (!data.running && data.profile_bytes === 0)} onClick={() => void clearData()}>
            Clear cloud browser data
          </Button>
          {data.profile_bytes > 0 ? <span className="text-xs text-muted-foreground">Saved data: {megabytes(data.profile_bytes)}</span> : null}
        </div>
      </div>
    </SettingsCard>
  )
}
