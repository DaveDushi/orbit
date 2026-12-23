import { useState } from 'react'
import { Pressable, View } from 'react-native'
import { type ActivityStep, type AgentActivity as Activity, type StepKind, activitySummary, liveLine, stepView } from '@orbit/api/agentActivity'

import { useTheme } from '../../theme'
import { StopRunButton, useMayStopRun } from '../agentic/StopRun'
import { Icon, type IconName, Spinner, Text } from '../../ui'

const ICONS: Record<StepKind, IconName> = {
  search: 'search',
  read: 'docText',
  write: 'edit',
  message: 'comment',
  code: 'code',
  integration: 'global',
  memory: 'lampOn',
}

/**
 * The web's `AgentActivity`: under the agent's answer, one live line while it works ("Working · reading a Drive
 * file…", with Stop for its driver and for owners and admins), then one line ("6 steps · 42 s") that a tap opens into the steps. A step's arguments and error text show
 * when a tap opens it.
 */
export function AgentActivity({ activity, messageId }: { activity: Activity; messageId: string }) {
  const { colors } = useTheme()
  const [open, setOpen] = useState(false)
  // Stop for the run's driver and for owners and admins (a run from before Stop names no driver: admins only).
  const mayStop = useMayStopRun(activity.driver_id ?? '')
  if (activity.status === 'working') {
    return (
      <View className="mt-1 flex-row items-center gap-1.5">
        <Spinner />
        <Text numberOfLines={1} accessibilityLiveRegion="polite" className="shrink text-[12px] leading-[16px] text-muted-foreground">
          {liveLine(activity)}
        </Text>
        {mayStop ? <StopRunButton target={{ message_id: messageId }} /> : null}
      </View>
    )
  }
  if (activity.steps.length === 0 && !activity.omitted) return null
  const failed = activity.steps.some((step) => step.error)
  return (
    <View className="mt-1">
      <Pressable
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        accessibilityHint={open ? 'Hides the steps' : 'Shows the steps'}
        onPress={() => setOpen(!open)}
        hitSlop={6}
        className="flex-row items-center gap-1 self-start"
      >
        <Icon name="settings" size={12} color={colors.mutedForeground} />
        <Text numberOfLines={1} className="shrink text-[12px] leading-[16px] text-muted-foreground">
          {activitySummary(activity)}
        </Text>
        {failed ? <Icon name="danger" size={12} color={colors.destructive} /> : null}
        <Icon name={open ? 'chevronDown' : 'chevronRight'} size={12} color={colors.mutedForeground} />
      </Pressable>
      {open ? (
        <View className="mt-1 gap-0.5 border-l border-border pl-2.5">
          {activity.omitted ? (
            <Text className="text-[12px] leading-[17px] text-muted-foreground">{activity.omitted === 1 ? '1 earlier step' : `${activity.omitted} earlier steps`} not listed</Text>
          ) : null}
          {activity.steps.map((step, index) => (
            <StepRow key={index} step={step} />
          ))}
        </View>
      ) : null}
    </View>
  )
}

function StepRow({ step }: { step: ActivityStep }) {
  const { colors } = useTheme()
  const [open, setOpen] = useState(false)
  const view = stepView(step)
  const hasDetails = Boolean(step.detail || step.error)
  return (
    <View>
      <Pressable disabled={!hasDetails} accessibilityRole={hasDetails ? 'button' : undefined} accessibilityState={hasDetails ? { expanded: open } : undefined} onPress={() => setOpen(!open)} className="min-h-6 flex-row items-center gap-1.5">
        <Icon name={view.failed ? 'danger' : ICONS[view.kind]} size={13} color={view.failed ? colors.destructive : colors.mutedForeground} />
        <Text numberOfLines={1} className={`shrink text-[12px] leading-[17px] ${view.failed ? 'text-destructive' : 'text-foreground/85'}`}>
          {view.text}
          {view.target ? <Text className="text-muted-foreground"> · {view.target}</Text> : null}
          {view.count > 1 ? <Text className="text-muted-foreground"> ×{view.count}</Text> : null}
        </Text>
      </Pressable>
      {open ? (
        <View className="mb-1 ml-5 gap-1 rounded-md bg-muted px-2 py-1.5">
          <Text className="font-mono text-[11px] leading-[15px] text-muted-foreground">{step.tool}</Text>
          {step.detail ? <Text className="font-mono text-[11px] leading-[15px] text-foreground/80">{step.detail}</Text> : null}
          {step.error ? <Text className="font-mono text-[11px] leading-[15px] text-destructive">{step.error}</Text> : null}
        </View>
      ) : null}
    </View>
  )
}
