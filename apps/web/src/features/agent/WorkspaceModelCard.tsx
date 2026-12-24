import { useState } from 'react'
import { toast } from 'sonner'
import { modelAccessSummary, usageByPerson, type WorkspaceModelAccess } from '@orbit/api/agent'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PasswordInput } from '@/components/ui/password-input'
import { Progress } from '@/components/ui/progress'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { FieldGrid } from '@/features/settings/components/SettingsParts'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useAgentProfiles, useSaveWorkspaceModelAccess, useTestWorkspaceModelAccess, useWorkspaceModelAccess } from './api'

const TITLE = 'Workspace model key'
const DESCRIPTION =
  "An Anthropic API key that pays for the agents whose card says Workspace pays, so everyone who may use them can, without their own ChatGPT account. The key is stored encrypted and never shown again. Each person's use is counted below; the agent still acts only with that person's access, and that person approves its changes."

const COLLAPSE = { id: 'agentic.workspace-model', defaultOpen: false }

const money = (usd: number) => usd.toLocaleString(undefined, { style: 'currency', currency: 'USD' })
const tokens = (count: number) => count.toLocaleString()

/** Agents → Models & billing, for owners and admins: the Anthropic key of workspace agents, its model, budget and use. */
export function WorkspaceModelCard() {
  const { workspace } = useWorkspace()
  const canManage = useAgentProfiles(workspace.id).data?.can_manage === true
  const access = useWorkspaceModelAccess(workspace.id, canManage)
  if (!canManage) return null
  if (access.isPending) return <SettingsCard title={TITLE} collapse={COLLAPSE}><p role="status">Loading the model key…</p></SettingsCard>
  if (access.isError) return <SettingsCard title={TITLE} collapse={COLLAPSE}><p role="alert">The model key settings could not be loaded. <Button variant="ghost" onClick={() => void access.refetch()}>Retry</Button></p></SettingsCard>
  // Remount on save so the fields show what the server stored.
  return <ModelKeyCard key={`${workspace.id}:${access.data.updated_at}`} workspaceId={workspace.id} access={access.data} />
}

function ModelKeyCard({ workspaceId, access }: { workspaceId: string; access: WorkspaceModelAccess }) {
  const save = useSaveWorkspaceModelAccess(workspaceId)
  const test = useTestWorkspaceModelAccess(workspaceId)
  const [apiKey, setApiKey] = useState('')
  const [model, setModel] = useState(access.model)
  const [budget, setBudget] = useState(access.budget_usd === null ? '' : String(access.budget_usd))
  const budgetValue = budget.trim() === '' ? null : Number(budget)
  const budgetInvalid = budgetValue !== null && (!Number.isFinite(budgetValue) || budgetValue < 0 || budgetValue > 1_000_000)
  const changed = apiKey.trim() !== '' || model !== access.model || budgetValue !== access.budget_usd
  const models = access.models.map((option) => ({ value: option.id, label: `${option.name}${option.recommended ? ' (recommended)' : ''} · ${money(option.input_usd_per_mtok)} in / ${money(option.output_usd_per_mtok)} out per million tokens` }))
  const used = access.budget_usd ? Math.min(100, Math.round((access.spent_usd / access.budget_usd) * 100)) : null

  function submit(event: React.FormEvent) {
    event.preventDefault()
    if (!changed || budgetInvalid || save.isPending) return
    save.mutate(
      { ...(apiKey.trim() ? { api_key: apiKey.trim() } : {}), model, budget_usd: budgetValue },
      { onSuccess: () => toast('Model key saved') },
    )
  }

  function runTest() {
    test.mutate(apiKey.trim() || undefined, {
      onSuccess: (result) => (result.ok ? toast(result.detail) : toast.error(result.detail)),
      onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The key could not be tested.'),
    })
  }

  return (
    <form onSubmit={submit}>
      <SettingsCard title={TITLE} description={DESCRIPTION} collapse={{ ...COLLAPSE, summary: modelAccessSummary(access) }}>
        <div className="flex flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="workspace-model-key">
              Anthropic API key <InfoTip text="Create it in the Anthropic Console (console.anthropic.com → API keys). Orbit sends it only to Anthropic, never to the agent service or a browser." />
            </FieldLabel>
            <PasswordInput id="workspace-model-key" autoComplete="off" spellCheck={false} placeholder={access.configured ? `Saved key ending in ${access.key_last4}. Paste a new key to replace it.` : 'sk-ant-…'} value={apiKey} onChange={(event) => { save.reset(); setApiKey(event.target.value) }} />
          </Field>
          <FieldGrid>
            <Field>
              <FieldLabel htmlFor="workspace-model">
                Model <InfoTip text="The model of every workspace agent. Prices are Anthropic's list prices." />
              </FieldLabel>
              <Select items={models} value={model} onValueChange={(value) => { save.reset(); setModel(value ?? access.model) }}>
                <SelectTrigger id="workspace-model"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {models.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="workspace-model-budget">
                Monthly budget (USD) <InfoTip text="Workspace agents stop starting new runs when this month's use reaches it, until the 1st of next month (UTC). Owners and admins get a direct message at 80 % and 100 %. Empty: no limit." />
              </FieldLabel>
              <Input id="workspace-model-budget" inputMode="decimal" placeholder="No limit" aria-invalid={budgetInvalid || undefined} value={budget} onChange={(event) => { save.reset(); setBudget(event.target.value) }} />
            </Field>
          </FieldGrid>
          {budgetInvalid ? <p role="alert" className="text-sm text-destructive">The budget must be a number from 0 to 1,000,000.</p> : null}
          {save.isError ? <p role="alert" className="text-sm text-destructive">{save.error instanceof ApiProblem ? save.error.detail : 'The model key could not be saved.'}</p> : null}
          <div className="flex flex-wrap items-center justify-end gap-2">
            {access.updated_by_name ? <span className="mr-auto text-xs text-muted-foreground">Last changed by {access.updated_by_name}</span> : null}
            {access.configured ? <Button type="button" variant="ghost" className="text-destructive" disabled={save.isPending} onClick={() => save.mutate(null, { onSuccess: () => toast('Model key removed') })}>Remove key</Button> : null}
            <Button type="button" variant="outline" disabled={test.isPending || (!access.configured && !apiKey.trim())} onClick={runTest}>{test.isPending ? 'Testing…' : 'Test key'}</Button>
            <Button type="submit" disabled={!changed || budgetInvalid || save.isPending}>{save.isPending ? 'Saving…' : 'Save'}</Button>
          </div>
        </div>
        <section aria-labelledby="workspace-model-usage" className="mt-6 flex flex-col gap-3 border-t border-border pt-4">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h3 id="workspace-model-usage" className="text-sm font-medium text-foreground">Use in {access.month}</h3>
            <span className="text-sm text-muted-foreground">{money(access.spent_usd)}{access.budget_usd !== null ? ` of ${money(access.budget_usd)}` : ''}</span>
          </div>
          {used !== null ? <Progress value={used} aria-label="Budget used" /> : null}
          <p className="text-xs text-muted-foreground">{access.agents.length ? `Paid by the workspace: ${access.agents.join(', ')}.` : 'No agent is paid by the workspace yet. Choose Workspace under Who pays on an agent’s card in Settings → Agents.'}</p>
          {access.usage.length === 0 ? (
            <p className="text-sm text-muted-foreground">No use this month.</p>
          ) : (
            <>
              <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm" aria-label="Use per person">
                {usageByPerson(access.usage).map((person) => <li key={person.user_id}><span className="text-foreground">{person.user_name}</span> <span className="text-muted-foreground">{money(person.cost_usd)}</span></li>)}
              </ul>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-sm">
                  <thead className="text-xs text-muted-foreground">
                    <tr><th className="py-1 pr-3 font-medium">Person</th><th className="py-1 pr-3 font-medium">Agent</th><th className="py-1 pr-3 font-medium">Model</th><th className="py-1 pr-3 text-right font-medium">Calls</th><th className="py-1 pr-3 text-right font-medium">Tokens in / out</th><th className="py-1 text-right font-medium">Cost</th></tr>
                  </thead>
                  <tbody>
                    {access.usage.map((row) => (
                      <tr key={`${row.user_id}:${row.agent_user_id}:${row.model}`} className="border-t border-border">
                        <td className="py-1.5 pr-3 text-foreground">{row.user_name}</td>
                        <td className="py-1.5 pr-3">{row.agent_name}</td>
                        <td className="py-1.5 pr-3 text-muted-foreground">{access.models.find((option) => option.id === row.model)?.name ?? row.model}</td>
                        <td className="py-1.5 pr-3 text-right tabular-nums">{row.requests.toLocaleString()}</td>
                        <td className="py-1.5 pr-3 text-right tabular-nums">{tokens(row.input_tokens + row.cache_read_tokens + row.cache_write_tokens)} / {tokens(row.output_tokens)}</td>
                        <td className="py-1.5 text-right tabular-nums">{money(row.cost_usd)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </>
          )}
        </section>
      </SettingsCard>
    </form>
  )
}
