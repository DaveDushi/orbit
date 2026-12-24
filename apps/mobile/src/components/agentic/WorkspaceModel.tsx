import { useState } from 'react'
import { View } from 'react-native'

import { modelAccessSummary, usageByPerson, type WorkspaceModelAccess } from '@orbit/api/agent'
import { SelectField } from '../settings/Fields'
import { Note, SettingsCard } from '../settings/Shell'
import { problemDetail } from '../../data/agentic'
import { useAgentProfiles, useSaveWorkspaceModelAccess, useTestWorkspaceModelAccess, useWorkspaceModelAccess } from '../../hooks/agent'
import { useOrbit } from '../../orbit-context'
import { Button, Input, Text } from '../../ui'

const TITLE = 'Workspace model key'
const DESCRIPTION =
  "An Anthropic API key that pays for the agents whose card says Workspace pays, so everyone who may use them can, without their own ChatGPT account. The key is stored encrypted and never shown again. Each person's use is counted below; the agent still acts only with that person's access, and that person approves its changes."

const COLLAPSE = { id: 'agentic.workspace-model', defaultOpen: false }

const money = (usd: number) => `$${usd.toFixed(2)}`

/** The web's Workspace model key card on Agents → Models & billing, for owners and admins. */
export function WorkspaceModelCard() {
  const { workspaceId } = useOrbit()
  const canManage = useAgentProfiles().data?.can_manage === true
  const access = useWorkspaceModelAccess(canManage)
  if (!canManage) return null
  if (access.isPending) return <SettingsCard title={TITLE} collapse={COLLAPSE}><Note>Loading the model key…</Note></SettingsCard>
  if (access.isError) {
    return (
      <SettingsCard title={TITLE} collapse={COLLAPSE}>
        <View className="flex-row items-center gap-2">
          <Note error>The model key settings could not be loaded.</Note>
          <Button label="Retry" variant="ghost" onPress={() => void access.refetch()} />
        </View>
      </SettingsCard>
    )
  }
  // Remount on save so the fields show what the server stored.
  return <KeyCard key={`${workspaceId}:${access.data.updated_at}`} access={access.data} />
}

function KeyCard({ access }: { access: WorkspaceModelAccess }) {
  const save = useSaveWorkspaceModelAccess()
  const test = useTestWorkspaceModelAccess()
  const [apiKey, setApiKey] = useState('')
  const [model, setModel] = useState(access.model)
  const [budget, setBudget] = useState(access.budget_usd === null ? '' : String(access.budget_usd))
  const budgetValue = budget.trim() === '' ? null : Number(budget.replace(',', '.'))
  const budgetInvalid = budgetValue !== null && (!Number.isFinite(budgetValue) || budgetValue < 0 || budgetValue > 1_000_000)
  const changed = apiKey.trim() !== '' || model !== access.model || budgetValue !== access.budget_usd
  const models = access.models.map((option) => ({ value: option.id, label: `${option.name}${option.recommended ? ' (recommended)' : ''} · ${money(option.input_usd_per_mtok)} in / ${money(option.output_usd_per_mtok)} out per million tokens` }))
  const reset = () => {
    save.reset()
    test.reset()
  }

  return (
    <SettingsCard title={TITLE} description={DESCRIPTION} collapse={{ ...COLLAPSE, summary: modelAccessSummary(access) }}>
      <View className="gap-4">
        <Input
          label="Anthropic API key"
          help="Create it in the Anthropic Console (console.anthropic.com → API keys). Orbit sends it only to Anthropic, never to the agent service or an app."
          secureTextEntry
          autoCapitalize="none"
          autoCorrect={false}
          placeholder={access.configured ? `Saved key ending in ${access.key_last4}` : 'sk-ant-…'}
          value={apiKey}
          onChangeText={(value) => {
            reset()
            setApiKey(value)
          }}
        />
        <SelectField label="Model" value={model} options={models} onChange={(value) => { reset(); setModel(value) }} />
        <Input
          label="Monthly budget (USD)"
          help="Workspace agents stop starting new runs when this month's use reaches it, until the 1st of next month (UTC). Owners and admins get a direct message at 80 % and 100 %. Empty: no limit."
          keyboardType="decimal-pad"
          placeholder="No limit"
          value={budget}
          onChangeText={(value) => {
            reset()
            setBudget(value)
          }}
          error={budgetInvalid ? 'The budget must be a number from 0 to 1,000,000.' : undefined}
        />
        {save.isError ? <Note error>{problemDetail(save.error, 'The model key could not be saved.')}</Note> : null}
        {save.isSuccess ? <Note>Saved.</Note> : null}
        {test.data ? <Note error={!test.data.ok}>{test.data.detail}</Note> : null}
        {test.isError ? <Note error>{problemDetail(test.error, 'The key could not be tested.')}</Note> : null}
        <View className="flex-row flex-wrap justify-end gap-2">
          {access.configured ? <Button label="Remove key" variant="ghost" disabled={save.isPending} onPress={() => save.mutate(null)} /> : null}
          <Button label={test.isPending ? 'Testing…' : 'Test key'} variant="outline" disabled={test.isPending || (!access.configured && !apiKey.trim())} onPress={() => test.mutate(apiKey.trim() || undefined)} />
          <Button label={save.isPending ? 'Saving…' : 'Save'} disabled={!changed || budgetInvalid || save.isPending} onPress={() => save.mutate({ ...(apiKey.trim() ? { api_key: apiKey.trim() } : {}), model, budget_usd: budgetValue })} />
        </View>
        <View className="gap-2 border-t border-border pt-3">
          <Text className="font-noto-medium text-[14px]">
            Use in {access.month}: {money(access.spent_usd)}
            {access.budget_usd !== null ? ` of ${money(access.budget_usd)}` : ''}
          </Text>
          <Note>{access.agents.length ? `Paid by the workspace: ${access.agents.join(', ')}.` : 'No agent is paid by the workspace yet. Choose Workspace under Who pays on an agent’s card.'}</Note>
          {access.usage.length === 0 ? <Note>No use this month.</Note> : null}
          {usageByPerson(access.usage).map((person) => (
            <View key={person.user_id} className="gap-0.5">
              <View className="flex-row justify-between">
                <Text className="text-[14px]">{person.user_name}</Text>
                <Text className="text-[14px]">{money(person.cost_usd)}</Text>
              </View>
              {access.usage
                .filter((row) => row.user_id === person.user_id)
                .map((row) => (
                  <Text key={`${row.agent_user_id}:${row.model}`} className="text-[12px] text-muted-foreground">
                    {row.agent_name} · {row.requests.toLocaleString()} calls · {money(row.cost_usd)}
                  </Text>
                ))}
            </View>
          ))}
        </View>
      </View>
    </SettingsCard>
  )
}
