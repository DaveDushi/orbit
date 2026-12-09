import { useEffect, useState } from 'react'
import { View } from 'react-native'
import { APPROVAL_LIFETIME_MS, approvalAnswerOf, approvalCardState, approvalText, type ApprovalButton, type ApprovalQuestion } from '@orbit/api/agentApprovals'
import { ApiProblem } from '@orbit/api/problem'

import { timeOfDay } from '../../data/format'
import type { MessageRecord } from '../../data/orbit'
import { useAnswerApproval } from '../../hooks/agentApprovals'
import { useOrbit } from '../../orbit-context'
import { useTheme } from '../../theme'
import { Button, HelpTip, Icon, Text } from '../../ui'

/** What a refused button says: another device or a typed reply answered first, or the question expired. Both are final: the buttons go. */
const REFUSED: Record<string, string> = {
  agent_approval_answered: 'Already answered.',
  agent_approval_expired: 'This question expired. The agent asks again if it still needs it.',
}

/**
 * The web's `ApprovalCard`: under the agent's question, its driver gets Allow · Always allow · Deny until it expires;
 * each button sends their reply through the server, which writes the answer on the question. Everyone then sees the
 * answer on every device ("Allowed once by David · 11:39"), also after a typed "yes" or "no"; a second answer is
 * refused ("Already answered."). Always allow's tip names its rule; a risky action says why it has none.
 */
export function ApprovalCard({ message, question }: { message: MessageRecord; question: ApprovalQuestion }) {
  const { user } = useOrbit()
  const { colors } = useTheme()
  const answer = useAnswerApproval()
  const [refused, setRefused] = useState<{ text: string; final: boolean } | null>(null)
  const askedAt = Date.parse(message.created_at)
  const now = useNow(askedAt + APPROVAL_LIFETIME_MS)
  const state = approvalCardState(question, approvalAnswerOf(message.blocks), user.id, askedAt, now)
  if (!state) return null
  if (state.kind !== 'open') {
    const allowed = state.kind === 'answered' && state.answer !== 'denied'
    return (
      <View className="mt-1.5 flex-row items-center gap-1.5">
        <Icon name={allowed ? 'checkCircle' : 'closeCircle'} size={14} color={allowed ? colors.foreground : colors.mutedForeground} />
        <Text className={`flex-1 text-[12px] leading-[17px] ${allowed ? 'text-foreground' : 'text-muted-foreground'}`}>
          {state.text}
          {state.kind === 'answered' ? <Text className="text-[12px] leading-[17px] text-muted-foreground"> · {timeOfDay(new Date(state.at).toISOString())}</Text> : null}
        </Text>
      </View>
    )
  }
  if (refused?.final) {
    return (
      <View className="mt-1.5 flex-row items-center gap-1.5">
        <Icon name="closeCircle" size={14} color={colors.mutedForeground} />
        <Text className="flex-1 text-[12px] leading-[17px] text-muted-foreground">{refused.text}</Text>
      </View>
    )
  }
  const { alwaysLabel, risky } = approvalText(message.body)
  const reply = (button: ApprovalButton) => {
    setRefused(null)
    answer.mutate(
      { approvalId: question.approvalId, answer: button },
      {
        onError: (failure) => {
          const code = failure instanceof ApiProblem ? failure.code : ''
          setRefused({ text: REFUSED[code] ?? (failure instanceof ApiProblem && failure.detail ? failure.detail : 'The answer could not be sent.'), final: code in REFUSED })
        },
      },
    )
  }

  return (
    <View className="mt-1.5 gap-2 rounded-lg border border-border bg-card p-3">
      <View className="flex-row flex-wrap items-center gap-2">
        <Button label="Allow" size="sm" variant="primary" disabled={answer.isPending} onPress={() => reply('allow')} />
        {question.offersAlways ? <Button label="Always allow" size="sm" variant="outline" disabled={answer.isPending} onPress={() => reply('always')} /> : null}
        <Button label="Deny" size="sm" variant="outline" disabled={answer.isPending} onPress={() => reply('deny')} />
        {question.offersAlways ? (
          <HelpTip
            label="About Always allow"
            text={`Allow runs it once. Always allow stops asking you for ${alwaysLabel ? `“${alwaysLabel}”` : 'this kind of action'}; remove the rule in Settings → Agentic.`}
          >
            <Icon name="infoCircle" size={16} color={colors.mutedForeground} />
          </HelpTip>
        ) : null}
      </View>
      {!question.offersAlways && risky ? <Text className="text-[12px] leading-[17px] text-muted-foreground">No Always allow: a risky action asks every time. Risk: {risky}.</Text> : null}
      {refused ? <Text className="text-[12px] leading-[17px] text-destructive">{refused.text}</Text> : null}
    </View>
  )
}

/** The time, ticking once when `until` passes, so the buttons go when the question expires. */
function useNow(until: number) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (until <= now) return
    const timer = setTimeout(() => setNow(Date.now()), Math.min(until - now + 50, 2 ** 31 - 1))
    return () => clearTimeout(timer)
  }, [until, now])
  return now
}
