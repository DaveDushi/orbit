import { toast } from 'sonner'
import { MODE_HELP, MODE_LABELS, NEVER_ASK_WARNING, type ApprovalMode, type ApprovalRule } from '@orbit/api/agentApprovals'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Switch } from '@/components/ui/switch'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useApprovalSettings, useRemoveApprovalRule, useSaveApprovalMode, useSaveNeverAsk } from './approvalsApi'

const DESCRIPTION =
  'When the agent works for you in this workspace, it asks you before it writes. Choose how often. Risky actions ask in both modes, unless you choose Always allow (risky) on their question or Never ask for an agent. Orbit decides this on the server and records every action that runs without a question in the audit log.'

const failed = (error: unknown, fallback: string) => toast.error(error instanceof ApiProblem ? error.detail : fallback)

/** Agents → Safety: the person's approval mode and "Always allow" rules; owners and admins also see every member's rules. */
export function ApprovalsPage() {
  const { workspace } = useWorkspace()
  const settings = useApprovalSettings(workspace.id)
  const save = useSaveApprovalMode(workspace.id)
  const remove = useRemoveApprovalRule(workspace.id)
  const neverAsk = useSaveNeverAsk(workspace.id)

  if (settings.isPending) return <SettingsCard title="Approvals" description={DESCRIPTION}><p role="status">Loading…</p></SettingsCard>
  if (settings.isError) {
    return (
      <SettingsCard title="Approvals" description={DESCRIPTION}>
        <p role="alert">The approval settings could not be loaded. <Button variant="ghost" onClick={() => void settings.refetch()}>Retry</Button></p>
      </SettingsCard>
    )
  }
  const { mode, modes, risky, rules, others, agents = [] } = settings.data
  const removeRule = (rule: ApprovalRule) => remove.mutate(rule.id, { onError: (error) => failed(error, 'The rule could not be removed.') })

  return (
    <SettingsCard title="Approvals" description={DESCRIPTION}>
      <RadioGroup
        aria-label="Approval mode"
        value={mode}
        disabled={save.isPending}
        onValueChange={(value) => save.mutate(value as ApprovalMode, { onError: (error) => failed(error, 'The mode could not be saved.') })}
      >
        {modes.map((value) => (
          <Label key={value} className="items-center gap-2 font-normal">
            <RadioGroupItem value={value} />
            {MODE_LABELS[value]} <InfoTip text={MODE_HELP[value]} />
          </Label>
        ))}
      </RadioGroup>

      {agents.length ? (
        <>
          <h3 className="mt-5 flex items-center gap-1.5 text-sm font-medium">Never ask <InfoTip text={NEVER_ASK_WARNING} /></h3>
          <ul data-slot="never-ask" className="mt-1.5 divide-y rounded-lg border">
            {agents.map((agent) => (
              <li key={agent.id} className="flex min-w-0 items-center gap-3 px-3 py-2">
                <Label htmlFor={`never-ask-${agent.id}`} className="min-w-0 flex-1 truncate font-normal">{agent.name}</Label>
                {agent.never_ask ? <Badge variant="destructive">Never asks you</Badge> : null}
                <Switch
                  id={`never-ask-${agent.id}`}
                  checked={agent.never_ask}
                  disabled={neverAsk.isPending}
                  onCheckedChange={(on) => neverAsk.mutate({ agent: agent.id, on }, { onError: (error) => failed(error, 'Never ask could not be saved.') })}
                />
              </li>
            ))}
          </ul>
          {agents.some((agent) => agent.never_ask) ? <p role="note" className="mt-1.5 text-xs text-destructive">An agent with Never ask on does everything for you without a question, also risky actions.</p> : null}
        </>
      ) : null}

      <h3 className="mt-5 text-sm font-medium">Risky actions</h3>
      <ul data-slot="risky-actions" className="mt-1.5 list-disc space-y-0.5 pl-5 text-sm text-muted-foreground">
        {risky.map((line) => <li key={line}>{line}</li>)}
      </ul>

      <h3 className="mt-5 text-sm font-medium">Your Always allow rules</h3>
      <RuleList rules={rules} empty="None yet. Choose Always allow on one of the agent's questions." pending={remove.isPending} onRemove={removeRule} />

      {others ? (
        <>
          <h3 className="mt-5 text-sm font-medium">Other members' rules</h3>
          <RuleList rules={others} empty="No other member has a rule." pending={remove.isPending} onRemove={removeRule} showOwner />
        </>
      ) : null}
    </SettingsCard>
  )
}

function RuleList({ rules, empty, pending, onRemove, showOwner = false }: { rules: ApprovalRule[]; empty: string; pending: boolean; onRemove: (rule: ApprovalRule) => void; showOwner?: boolean }) {
  if (rules.length === 0) return <p className="mt-1.5 text-sm text-muted-foreground">{empty}</p>
  return (
    <ul data-slot="approval-rules" className="mt-1.5 divide-y rounded-lg border">
      {rules.map((rule) => (
        <li key={rule.id} className="flex min-w-0 items-center gap-3 px-3 py-2">
          <div className="min-w-0 flex-1">
            <p className="flex min-w-0 items-center gap-2">
              <span className="truncate font-mono text-[0.8125rem]">{rule.label}</span>
              {rule.risky ? <Badge variant="outline" className="shrink-0 text-destructive" title={rule.risky}>Risky</Badge> : null}
            </p>
            <p className="text-xs text-muted-foreground">
              {showOwner ? `${rule.user_name ?? 'A former member'} · ` : null}
              {new Date(rule.created_at).toLocaleDateString()}
            </p>
          </div>
          <Button size="sm" variant="outline" disabled={pending} onClick={() => onRemove(rule)}>
            Remove
          </Button>
        </li>
      ))}
    </ul>
  )
}
