import { useId, useState, type FormEvent } from 'react'
import { toast } from 'sonner'
import type { MailCloudflareRules } from '@orbit/api/generated/types.gen'
import { confirmAction } from '@/components/common/confirmAction'
import { InfoTip } from '@/components/common/InfoTip'
import { Modal } from '@/components/common/Modal'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  useCheckCloudflareRules,
  useCloudflareRules,
  useSaveCloudflareRules,
  useTurnOffCloudflareRules,
} from '@/features/mail/api/cloudflareRules'
import { count, mailProblem, since } from './mailSettingsLib'

const DEFAULT_WORKER = 'orbit-mail-inbound'

/**
 * Settings → Mail → Providers: for each domain that receives through Cloudflare, Orbit can make the Email Routing
 * rule of each address (address → Worker) and delete it with the address. Shown only when the workspace has such a
 * domain.
 */
export function CloudflareRulesCard() {
  const rules = useCloudflareRules()
  const [editing, setEditing] = useState<MailCloudflareRules | null>(null)
  if (!rules.data?.length) return null
  return (
    <SettingsCard
      title="Cloudflare routing rules"
      description="Cloudflare Email Routing needs one rule for each address, which sends its mail to the Orbit Worker. With an API token, Orbit makes the rule when you add an address or a mailbox, and deletes it when you remove one. Orbit never deletes a rule that it did not make or take over."
      flush
    >
      <div className="flex flex-col divide-y">
        {rules.data.map((entry) => <RulesRow key={entry.domain_id} entry={entry} onEdit={() => setEditing(entry)} />)}
      </div>
      {editing ? <RulesForm entry={editing} onClose={() => setEditing(null)} /> : null}
    </SettingsCard>
  )
}

function RulesRow({ entry, onEdit }: { entry: MailCloudflareRules; onEdit: () => void }) {
  const check = useCheckCloudflareRules()
  const turnOff = useTurnOffCloudflareRules()
  const missing = entry.missing.length

  function runCheck() {
    check.mutate(entry.domain_id, {
      onSuccess: (result) => toast(result.missing.length === 0 ? 'Every address has its rule' : `${count(result.missing.length, 'address', 'addresses')} without a rule`),
      onError: (error) => toast.error(mailProblem(error, 'The rules could not be checked.')),
    })
  }

  async function stop() {
    const confirmed = await confirmAction({
      title: `Stop managing the rules of ${entry.domain_name}?`,
      description: 'The rules stay in Cloudflare. New addresses then need a rule that you add by hand.',
      confirmLabel: 'Turn off',
      danger: true,
    })
    if (!confirmed) return
    turnOff.mutate(entry.domain_id, { onError: (error) => toast.error(mailProblem(error, 'The rules could not be turned off.')) })
  }

  return (
    <div className="flex flex-col gap-2 px-4 py-3">
      <div className="flex flex-wrap items-start gap-3">
        <div className="flex min-w-0 flex-[1_1_16rem] flex-col gap-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[0.8125rem] font-medium text-foreground">{entry.domain_name}</span>
            {!entry.enabled ? <Badge variant="secondary">Off</Badge> : missing > 0 ? <Badge variant="destructive">Cloudflare rule missing</Badge> : <Badge variant="outline">Automatic</Badge>}
          </div>
          <span className="text-xs text-muted-foreground">
            {entry.enabled
              ? `${count(entry.rules.length, 'rule', 'rules')} for ${count(entry.address_count, 'address', 'addresses')} · Worker ${entry.worker_name ?? ''}${entry.last_synced_at ? ` · Checked ${since(entry.last_synced_at)}` : ''}`
              : `${count(entry.address_count, 'address', 'addresses')} · Rules are added by hand`}
          </span>
          {!entry.provider_cloudflare ? <span className="text-xs text-muted-foreground">This domain does not receive through a Cloudflare provider now. Route it to one in Domains.</span> : null}
          {entry.enabled && entry.last_error ? <span role="status" className="text-xs text-destructive">{entry.last_error}</span> : null}
        </div>
        <div className="flex items-center gap-1">
          {entry.enabled ? (
            <>
              <Button type="button" variant={missing > 0 ? 'default' : 'outline'} size="sm" disabled={check.isPending} onClick={runCheck}>
                {check.isPending ? 'Checking…' : missing > 0 ? 'Retry' : 'Check rules'}
              </Button>
              <Button type="button" variant="ghost" size="sm" onClick={onEdit}>Change</Button>
              <Button type="button" variant="ghost" size="sm" className="text-destructive" disabled={turnOff.isPending} onClick={() => void stop()}>Turn off</Button>
            </>
          ) : (
            <Button type="button" variant="outline" size="sm" disabled={!entry.provider_cloudflare} onClick={onEdit}>Manage automatically</Button>
          )}
        </div>
      </div>
      {entry.enabled ? <CheckResult entry={entry} /> : null}
    </div>
  )
}

/** The addresses without a rule, and after a check, the rules Orbit does not own. */
function CheckResult({ entry }: { entry: MailCloudflareRules }) {
  if (entry.missing.length === 0 && !entry.foreign_rules?.length) return null
  return (
    <div className="grid gap-2 rounded-md bg-muted/40 p-3 text-xs">
      {entry.missing.length > 0 ? (
        <div>
          <p className="m-0 font-medium text-foreground">Addresses without a rule</p>
          <ul className="m-0 list-disc pl-5">{entry.missing.map((address) => <li key={address}>{address}</li>)}</ul>
        </div>
      ) : null}
      {entry.foreign_rules?.length ? (
        <div>
          <p className="m-0 font-medium text-foreground">Rules without an Orbit address (Orbit leaves them)</p>
          <ul className="m-0 list-disc pl-5">
            {entry.foreign_rules.map((rule) => <li key={rule.rule_id}>{rule.address} → {rule.target}</li>)}
          </ul>
        </div>
      ) : null}
    </div>
  )
}

/** The zone, the Worker and the API token (write-only: left empty, the saved token stays). */
function RulesForm({ entry, onClose }: { entry: MailCloudflareRules; onClose: () => void }) {
  const ids = useId()
  const save = useSaveCloudflareRules()
  const [zoneId, setZoneId] = useState(entry.zone_id ?? '')
  const [workerName, setWorkerName] = useState(entry.worker_name ?? DEFAULT_WORKER)
  const [apiToken, setApiToken] = useState('')
  const ready = zoneId.trim() !== '' && workerName.trim() !== '' && (entry.enabled || apiToken.trim() !== '')

  function submit(event: FormEvent) {
    event.preventDefault()
    if (save.isPending || !ready) return
    save.mutate(
      { domainId: entry.domain_id, zoneId, workerName, apiToken },
      {
        onSuccess: (result) => {
          toast(result.last_error ? 'Saved. Some rules are missing: see the list.' : 'Saved. Every address has its rule.')
          onClose()
        },
      },
    )
  }

  return (
    <Modal title={`Cloudflare rules for ${entry.domain_name}`} description="Orbit keeps one rule for each address of this domain." onClose={onClose} dismissible={!save.isPending}>
      <form className="grid gap-4" onSubmit={submit}>
        <Field>
          <FieldLabel htmlFor={`${ids}-zone`}>
            Zone ID
            <InfoTip text="In Cloudflare, open the domain's zone (for mail.example.com, the zone is example.com). The Zone ID is on the Overview page, in the API section." />
          </FieldLabel>
          <Input id={`${ids}-zone`} autoComplete="off" spellCheck={false} value={zoneId} onChange={(event) => setZoneId(event.target.value)} />
        </Field>
        <Field>
          <FieldLabel htmlFor={`${ids}-worker`}>
            Worker name
            <InfoTip text="The Worker that sends the mail to Orbit (the one from this provider's setup)." />
          </FieldLabel>
          <Input id={`${ids}-worker`} autoComplete="off" spellCheck={false} value={workerName} onChange={(event) => setWorkerName(event.target.value)} />
        </Field>
        <Field>
          <FieldLabel htmlFor={`${ids}-token`}>
            API token
            <InfoTip text="Cloudflare → My Profile → API Tokens → Create Token, with the permission Zone → Email Routing Rules → Edit on this zone. Orbit stores it encrypted and never shows it again." />
          </FieldLabel>
          <Input
            id={`${ids}-token`}
            type="password"
            autoComplete="off"
            placeholder={entry.enabled ? 'Set. Leave empty to keep it.' : undefined}
            value={apiToken}
            onChange={(event) => setApiToken(event.target.value)}
          />
        </Field>
        {save.error ? <p role="alert" className="text-sm text-destructive">{mailProblem(save.error, 'The settings were not saved.')}</p> : null}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />}>Cancel</DialogClose>
          <Button type="submit" disabled={save.isPending || !ready}>{save.isPending ? 'Saving…' : 'Save and check'}</Button>
        </DialogFooter>
      </form>
    </Modal>
  )
}
