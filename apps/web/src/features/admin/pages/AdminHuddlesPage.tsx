import { useState } from 'react'
import { toast } from 'sonner'
import type { HuddleSettingsView } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { LoadingText } from '@/components/ui/spinner'
import { useHuddleAiSettings, useHuddleSettings, useRemoveHuddleSettings, useSaveHuddleAiSettings, useSaveHuddleSettings } from '@/features/huddles/api'
import { FieldGrid } from '@/features/settings/components/SettingsParts'

const DESCRIPTION =
  'Huddles are audio calls with optional video and screen share in channels and DMs. The sound and pictures go through Cloudflare Realtime, not through this server. Create a Realtime SFU app (and, for networks that block UDP, a TURN key) in the Cloudflare dashboard under Realtime, and enter them here. The secrets are stored encrypted and are never shown again.'

function problemText(error: unknown, fallback: string) {
  return error instanceof ApiProblem ? error.detail : fallback
}

const gigabytes = (bytes: number) => (bytes / 1_000_000_000).toLocaleString(undefined, { maximumFractionDigits: bytes < 10_000_000_000 ? 2 : 0 })

/** Admin → Huddles: the installation's Cloudflare Realtime app, and how much of the month's free data is used. */
export function AdminHuddlesPage() {
  const settings = useHuddleSettings()
  if (settings.isPending) return <SettingsCard title="Huddles"><p><LoadingText>Loading settings…</LoadingText></p></SettingsCard>
  if (settings.isError) return <SettingsCard title="Huddles"><p role="alert">Settings could not be loaded. <Button variant="ghost" onClick={() => void settings.refetch()}>Retry</Button></p></SettingsCard>
  // Remount on save so the form shows what the server stored.
  return (
    <div className="flex flex-col gap-4">
      <HuddlesCard key={`${settings.data.app_id}:${settings.data.turn_key_id}:${settings.data.egress_cap_gb}`} view={settings.data} />
      {settings.data.configured ? <WorkersAiCard /> : null}
    </div>
  )
}

/**
 * The agent in huddles (`.ai/huddle-voice.md`): the Workers AI account that transcribes huddles live and gives the
 * agent its voice. The token is write-only.
 */
function WorkersAiCard() {
  const view = useHuddleAiSettings().data
  const save = useSaveHuddleAiSettings()
  const [accountId, setAccountId] = useState<string | null>(null)
  const [token, setToken] = useState('')
  if (!view) return null
  const shownAccount = accountId ?? view.account_id ?? ''
  const store = (account: string, newToken: string) =>
    save.mutate(
      { account_id: account.trim(), ...(newToken.trim() ? { token: newToken.trim() } : {}) },
      {
        onSuccess: () => {
          setAccountId(null)
          setToken('')
          toast(account.trim() ? 'Workers AI saved. Cloudflare accepted the token.' : 'Workers AI removed.')
        },
        onError: (error) => toast.error(problemText(error, 'Workers AI could not be saved.')),
      },
    )
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault()
        store(shownAccount, token)
      }}
    >
      <SettingsCard
        title="Agent in huddles"
        description="With a Cloudflare Workers AI account, the agent of the person who starts a huddle listens: Deepgram transcribes the huddle live for the notes, and the agent answers aloud when asked. Workspaces set their own monthly limit (Settings → General)."
      >
        <p data-slot="huddles-ai-state" className="mb-4 text-sm">
          {view.account_id && view.token_saved ? 'The agent can listen in huddles.' : 'The agent cannot listen in huddles until a Workers AI account is saved.'}
        </p>
        <FieldGrid>
          <Field>
            <FieldLabel htmlFor="huddles-ai-account">Account ID <InfoTip text="The Cloudflare account ID (dashboard → Workers AI, or the URL of the account's home page)." /></FieldLabel>
            <Input id="huddles-ai-account" autoComplete="off" spellCheck={false} value={shownAccount} onChange={(event) => setAccountId(event.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor="huddles-ai-token">API token <InfoTip text="A Cloudflare API token with the Workers AI Read and Edit permissions of this account. Orbit keeps it encrypted and sends it only to Cloudflare. Leave the field empty to keep the saved one." /></FieldLabel>
            <Input id="huddles-ai-token" type="password" autoComplete="off" placeholder={view.token_saved ? 'Saved' : ''} value={token} onChange={(event) => setToken(event.target.value)} />
          </Field>
        </FieldGrid>
        <div className="mt-4 flex justify-end gap-2">
          {view.account_id ? (
            <Button type="button" variant="outline" disabled={save.isPending} onClick={() => store('', '')}>
              Remove
            </Button>
          ) : null}
          <Button type="submit" disabled={save.isPending || !shownAccount.trim()}>{save.isPending ? 'Checking with Cloudflare…' : 'Save'}</Button>
        </div>
      </SettingsCard>
    </form>
  )
}

function HuddlesCard({ view }: { view: HuddleSettingsView }) {
  const save = useSaveHuddleSettings()
  const remove = useRemoveHuddleSettings()
  const [appId, setAppId] = useState(view.app_id ?? '')
  const [appSecret, setAppSecret] = useState('')
  const [turnKeyId, setTurnKeyId] = useState(view.turn_key_id ?? '')
  const [turnToken, setTurnToken] = useState('')
  const [cap, setCap] = useState(String(view.egress_cap_gb))

  function submit(event: React.FormEvent) {
    event.preventDefault()
    const capGb = Number(cap)
    if (!Number.isInteger(capGb) || capGb < 1 || capGb > 100_000) {
      toast.error('Enter a monthly limit from 1 to 100000 GB.')
      return
    }
    save.mutate(
      {
        app_id: appId.trim(),
        ...(appSecret.trim() ? { app_secret: appSecret.trim() } : {}),
        turn_key_id: turnKeyId.trim(),
        ...(turnToken.trim() ? { turn_key_token: turnToken.trim() } : {}),
        egress_cap_gb: capGb,
      },
      {
        onSuccess: () => toast('Huddles saved. Cloudflare accepted the app.'),
        onError: (error) => toast.error(problemText(error, 'The settings could not be saved.')),
      },
    )
  }

  const used = view.usage_bytes / (view.egress_cap_gb * 1_000_000_000)
  return (
    <form onSubmit={submit} className="flex flex-col gap-4">
      <SettingsCard title="Huddles" description={DESCRIPTION}>
        <p data-slot="huddles-state" className="mb-4 text-sm">
          {view.configured ? 'Huddles are on: members can start one in any channel or DM.' : 'Huddles are off until a Cloudflare Realtime app is saved.'}
        </p>
        <FieldGrid>
          <Field>
            <FieldLabel htmlFor="huddles-app-id">App ID <InfoTip text="The ID of the Realtime SFU app (Cloudflare dashboard → Realtime → SFU)." /></FieldLabel>
            <Input id="huddles-app-id" required autoComplete="off" spellCheck={false} value={appId} onChange={(event) => setAppId(event.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor="huddles-app-secret">App secret <InfoTip text="The app's secret (API token). Orbit keeps it encrypted and sends it only to Cloudflare. Leave the field empty to keep the saved one." /></FieldLabel>
            <Input id="huddles-app-secret" type="password" required={!view.configured} autoComplete="off" placeholder={view.configured ? 'Saved' : ''} value={appSecret} onChange={(event) => setAppSecret(event.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor="huddles-turn-id">TURN key ID <InfoTip text="Optional. A TURN key (Cloudflare dashboard → Realtime → TURN) lets people on networks that block UDP join through a relay. Empty: no relay." /></FieldLabel>
            <Input id="huddles-turn-id" autoComplete="off" spellCheck={false} value={turnKeyId} onChange={(event) => setTurnKeyId(event.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor="huddles-turn-token">TURN key token <InfoTip text="The TURN key's API token. Leave the field empty to keep the saved one." /></FieldLabel>
            <Input id="huddles-turn-token" type="password" autoComplete="off" placeholder={view.turn_key_id ? 'Saved' : ''} value={turnToken} onChange={(event) => setTurnToken(event.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor="huddles-cap">
              Monthly data limit (GB){' '}
              <InfoTip text={`Cloudflare gives ${view.free_tier_gb.toLocaleString()} GB of Realtime data free each month and bills $0.05 for each GB above it. Orbit counts an estimate (an upper bound) and stops new joins, cameras and screen shares at this limit. Keep it below ${view.free_tier_gb.toLocaleString()} GB to stay in the free tier.`} />
            </FieldLabel>
            <Input id="huddles-cap" type="number" required min={1} max={100000} step={1} value={cap} onChange={(event) => setCap(event.target.value)} />
          </Field>
        </FieldGrid>
        <div className="mt-4 flex justify-end gap-2">
          {view.configured ? (
            <Button
              type="button"
              variant="outline"
              disabled={remove.isPending}
              onClick={() =>
                remove.mutate(undefined, {
                  onSuccess: () => toast('Huddles are off'),
                  onError: (error) => toast.error(problemText(error, 'Huddles could not be turned off.')),
                })
              }
            >
              Turn huddles off
            </Button>
          ) : null}
          <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Checking with Cloudflare…' : 'Save'}</Button>
        </div>
      </SettingsCard>
      <SettingsCard title="Use this month" description="Orbit's estimate of the data Cloudflare sent to huddle clients in the current month (UTC). It is an upper bound: the real number is in the Cloudflare dashboard under Realtime.">
        <p className="text-sm">
          About <strong>{gigabytes(view.usage_bytes)} GB</strong> of {view.egress_cap_gb.toLocaleString()} GB ({view.usage_month})
        </p>
        <div role="progressbar" aria-label="Huddle data used this month" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.min(100, Math.round(used * 100))} className="mt-2 h-1.5 overflow-hidden rounded-full bg-secondary">
          <div className="h-full rounded-full bg-primary" style={{ width: `${Math.min(100, used * 100)}%` }} />
        </div>
      </SettingsCard>
    </form>
  )
}
