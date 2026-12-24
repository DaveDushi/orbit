import { useState } from 'react'
import { toast } from 'sonner'
import { AGENT_DEFAULT_CHOICE as DEFAULT, agentModelChoices, type AgentModelSettings } from '@orbit/api/agent'
import { ApiProblem } from '@orbit/api/problem'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { FieldGrid } from '@/features/settings/components/SettingsParts'
import { useCurrentUser } from '@/features/auth/api'
import { useAgentModel, useSaveAgentModel, useSaveHeartbeatModel } from './api'

/**
 * Agents → Models & billing: the installation's model, for every agent whose card keeps "Default". Only
 * installation admins see and change it (it was the Agentic → Admin tab, then the Agents tab).
 */
export function DefaultModelCard() {
  const admin = useCurrentUser().data?.installation_admin === true
  return admin ? <DefaultModel /> : null
}

function DefaultModel() {
  const model = useAgentModel()
  if (model.isPending) return <SettingsCard title="Default model"><p role="status">Loading the default model…</p></SettingsCard>
  if (model.isError) return <SettingsCard title="Default model"><p role="alert">The default model could not be loaded. <Button variant="ghost" onClick={() => void model.refetch()}>Retry</Button></p></SettingsCard>
  // Remount on save so the fields show what the server stored.
  return (
    <>
      <ModelCard key={`${model.data.model}/${model.data.thinking}`} settings={model.data} />
      <HeartbeatModelCard settings={model.data} />
    </>
  )
}

/** The model of the heartbeat's first check, for agents on ChatGPT. Saved on change. */
function HeartbeatModelCard({ settings }: { settings: AgentModelSettings }) {
  const save = useSaveHeartbeatModel()
  const options = [
    { value: DEFAULT, label: 'Cheapest (automatic)' },
    ...(settings.available?.models ?? []).map((option) => ({ value: option.id, label: option.name })),
  ]
  if (settings.heartbeat_model && !options.some((option) => option.value === settings.heartbeat_model)) options.push({ value: settings.heartbeat_model, label: settings.heartbeat_model })
  return (
    <SettingsCard title="Heartbeat check model" description="Each heartbeat first asks this model, with no tools, whether there is anything to do; only then does the agent run on its own model. For agents on the person's ChatGPT. Agents that the workspace pays for always check with Claude Haiku 5.5. Automatic picks the cheapest ChatGPT model.">
      <Field>
        <FieldLabel htmlFor="heartbeat-model">Model</FieldLabel>
        <Select items={options} value={settings.heartbeat_model ?? DEFAULT} onValueChange={(value) => save.mutate(value === DEFAULT || !value ? null : value, { onSuccess: () => toast('Heartbeat check model saved') })}>
          <SelectTrigger id="heartbeat-model" className="w-full max-w-sm"><SelectValue /></SelectTrigger>
          <SelectContent>
            {options.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
          </SelectContent>
        </Select>
        {save.isError ? <FieldDescription className="text-destructive">{save.error instanceof ApiProblem ? save.error.detail : 'The model could not be saved.'}</FieldDescription> : null}
      </Field>
    </SettingsCard>
  )
}

function ModelCard({ settings }: { settings: AgentModelSettings }) {
  const save = useSaveAgentModel()
  const [model, setModel] = useState(settings.model ?? DEFAULT)
  const [thinking, setThinking] = useState(settings.thinking ?? DEFAULT)
  const changed = model !== (settings.model ?? DEFAULT) || thinking !== (settings.thinking ?? DEFAULT)
  const { models, levels } = agentModelChoices(settings)

  function submit(event: React.FormEvent) {
    event.preventDefault()
    if (!changed || save.isPending) return
    save.mutate(
      { model: model === DEFAULT ? null : model, thinking: thinking === DEFAULT ? null : thinking },
      { onSuccess: () => toast('Default model saved') },
    )
  }

  return (
    <form onSubmit={submit}>
      <SettingsCard title="Default model" description="The installation's model, for every new run, in every workspace, of each agent whose card keeps Default. Only installation administrators change it. More thinking gives better answers, but they are slower and use more of the driver's ChatGPT limits.">
        <FieldGrid>
          <Field>
            <FieldLabel htmlFor="agent-model">Model</FieldLabel>
            <Select items={models} value={model} onValueChange={(value) => { save.reset(); setModel(value ?? DEFAULT) }}>
              <SelectTrigger id="agent-model"><SelectValue /></SelectTrigger>
              <SelectContent>
                {models.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
            {settings.available ? null : <FieldDescription>The agent service is offline, so only the default model can be chosen now.</FieldDescription>}
          </Field>
          <Field>
            <FieldLabel htmlFor="agent-thinking">Thinking level</FieldLabel>
            <Select items={levels} value={thinking} onValueChange={(value) => { save.reset(); setThinking(value ?? DEFAULT) }}>
              <SelectTrigger id="agent-thinking"><SelectValue /></SelectTrigger>
              <SelectContent>
                {levels.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
          </Field>
        </FieldGrid>
        {save.isError ? <p role="alert" className="mt-3 text-sm text-destructive">{save.error instanceof ApiProblem ? save.error.detail : 'The model could not be saved.'}</p> : null}
        <div className="mt-4 flex items-center justify-end gap-3">
          {settings.updated_by_name ? <span className="mr-auto text-xs text-muted-foreground">Last changed by {settings.updated_by_name}</span> : null}
          <Button type="submit" disabled={!changed || save.isPending}>{save.isPending ? 'Saving…' : 'Save default model'}</Button>
        </div>
      </SettingsCard>
    </form>
  )
}
