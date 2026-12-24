import { View } from 'react-native'
import { MODE_HELP, MODE_LABELS, NEVER_ASK_WARNING, type ApprovalRule } from '@orbit/api/agentApprovals'

import { problemDetail } from '../../data/agentic'
import { useApprovalSettings, useRemoveApprovalRule, useSaveApprovalMode, useSaveNeverAsk } from '../../hooks/agentApprovals'
import { Button, Text } from '../../ui'
import { FieldLabel, Note, OptionHint, OptionText, Select, SettingsCard, SettingsRow, Toggle } from '../settings/Shell'

const DESCRIPTION =
  'When the agent works for you in this workspace, it asks you before it writes. Choose how often. Risky actions ask in both modes, unless you choose Always allow (risky) on their question or Never ask for an agent. Orbit decides this on the server and records every action that runs without a question in the audit log.'

/** The web's Agents → Safety → Approvals: the person's mode and "Always allow" rules; owners and admins see everyone's. */
export function Approvals() {
  const settings = useApprovalSettings()
  const save = useSaveApprovalMode()
  const remove = useRemoveApprovalRule()
  const neverAsk = useSaveNeverAsk()

  if (settings.isPending) return <SettingsCard title="Approvals" description={DESCRIPTION}><Note loading>Loading…</Note></SettingsCard>
  if (settings.isError) {
    return (
      <SettingsCard title="Approvals" description={DESCRIPTION}>
        <View className="flex-row items-center gap-2">
          <Note error>The approval settings could not be loaded.</Note>
          <Button label="Retry" variant="ghost" onPress={() => void settings.refetch()} />
        </View>
      </SettingsCard>
    )
  }
  const { mode, modes, risky, rules, others, agents = [] } = settings.data
  return (
    <>
      <SettingsCard title="Approvals" description={DESCRIPTION}>
        <View className="gap-4">
          <View className="gap-1.5">
            <OptionText title="Mode" help={MODE_HELP[mode]} />
            <Select label="Approval mode" value={mode} disabled={save.isPending} options={modes.map((value) => ({ value, label: MODE_LABELS[value] }))} onChange={(value) => save.mutate(value)} />
            {save.isError ? <OptionHint error>{problemDetail(save.error, 'The mode could not be saved.')}</OptionHint> : null}
          </View>
          {agents.length ? (
            <View className="gap-1.5">
              <OptionText title="Never ask" help={NEVER_ASK_WARNING} />
              {agents.map((agent) => (
                <View key={agent.id} className="flex-row items-center gap-3">
                  <Text className="flex-1 text-[14px]" numberOfLines={1}>{agent.name}</Text>
                  <Toggle label={`Never ask: ${agent.name}`} value={agent.never_ask} disabled={neverAsk.isPending} onChange={(on) => neverAsk.mutate({ agent: agent.id, on })} />
                </View>
              ))}
              {agents.some((agent) => agent.never_ask) ? <OptionHint error>An agent with Never ask on does everything for you without a question, also risky actions.</OptionHint> : null}
              {neverAsk.isError ? <OptionHint error>{problemDetail(neverAsk.error, 'Never ask could not be saved.')}</OptionHint> : null}
            </View>
          ) : null}
          <View className="gap-1">
            <FieldLabel>Risky actions</FieldLabel>
            {risky.map((line) => (
              <Text key={line} className="text-[12px] leading-[17px] text-muted-foreground">• {line}</Text>
            ))}
          </View>
        </View>
      </SettingsCard>
      <RuleCard title="Your Always allow rules" rules={rules} empty="None yet. Choose Always allow on one of the agent's questions." remove={remove} />
      {others ? <RuleCard title="Other members' rules" rules={others} empty="No other member has a rule." remove={remove} showOwner /> : null}
    </>
  )
}

function RuleCard({ title, rules, empty, remove, showOwner = false }: { title: string; rules: ApprovalRule[]; empty: string; remove: ReturnType<typeof useRemoveApprovalRule>; showOwner?: boolean }) {
  if (rules.length === 0) return <SettingsCard title={title}><Note>{empty}</Note></SettingsCard>
  return (
    <SettingsCard title={title} flush>
      {rules.map((rule, index) => (
        <SettingsRow key={rule.id} first={index === 0}>
          <View className="flex-1 min-w-0 gap-0.5">
            <Text numberOfLines={2} className="font-mono text-[12px] text-foreground">{rule.label}</Text>
            {rule.risky ? <Text className="text-[12px] text-destructive">Risky: {rule.risky}</Text> : null}
            <Text className="text-[12px] text-muted-foreground">
              {showOwner ? `${rule.user_name ?? 'A former member'} · ` : ''}
              {new Date(rule.created_at).toLocaleDateString()}
            </Text>
          </View>
          <Button label="Remove" size="sm" variant="outline" disabled={remove.isPending} onPress={() => remove.mutate(rule.id)} />
        </SettingsRow>
      ))}
      {remove.isError ? <View className="px-4 pb-3"><OptionHint error>{problemDetail(remove.error, 'The rule could not be removed.')}</OptionHint></View> : null}
    </SettingsCard>
  )
}
