import { useEffect, useState } from 'react'
import { View } from 'react-native'
import { APPROVAL_LIFETIME_MS, APPROVAL_REPLIES, mayAnswer, type ApprovalQuestion } from '@orbit/api/agentApprovals'

import { problemDetail } from '../../data/agentic'
import { newNonce } from '../../data/chat'
import * as chat from '../../data/chat-api'
import type { MessageRecord } from '../../data/orbit'
import { useAlwaysAllow } from '../../hooks/agentApprovals'
import { useOrbit } from '../../orbit-context'
import { Button, Text } from '../../ui'

type Answer = 'allow' | 'always' | 'deny'

const ANSWERED: Record<Answer, string> = { allow: 'Allowed once.', always: 'Always allowed.', deny: 'Denied.' }

/**
 * The web's `ApprovalCard`: under the agent's question, for its driver only and until it expires. Allow and Deny reply
 * "yes" or "no" in the thread, as typing them does; Always allow first saves the rule the server stored with the
 * question, then replies "yes".
 */
export function ApprovalCard({ message, question }: { message: MessageRecord; question: ApprovalQuestion }) {
  const { client, workspaceId, user } = useOrbit()
  const always = useAlwaysAllow()
  const [answered, setAnswered] = useState<Answer | null>(null)
  const [error, setError] = useState<string | null>(null)
  const askedAt = Date.parse(message.created_at)
  const now = useNow(askedAt + APPROVAL_LIFETIME_MS)
  if (!mayAnswer(question, user.id, askedAt, now)) return null

  const reply = (answer: Answer) => {
    setAnswered(answer)
    const body = answer === 'deny' ? APPROVAL_REPLIES.deny : APPROVAL_REPLIES.allow
    chat.send(client, workspaceId, message.conversation_id, { body, nonce: newNonce(), threadRootId: message.thread_root_id ?? null }).catch(() => {
      setAnswered(null)
      setError('The answer could not be sent.')
    })
  }
  const allowAlways = () =>
    always.mutate(question.approvalId, {
      onSuccess: () => reply('always'),
      onError: (failure) => setError(problemDetail(failure, 'The rule could not be saved.')),
    })

  return (
    <View className="mt-1.5 gap-2 rounded-lg border border-border bg-card p-3">
      {answered ? (
        <Text className="text-[12px] leading-[17px] text-muted-foreground">{ANSWERED[answered]}</Text>
      ) : (
        <View className="flex-row flex-wrap gap-2">
          <Button label="Allow" size="sm" variant="primary" disabled={always.isPending} onPress={() => reply('allow')} />
          {question.offersAlways ? <Button label="Always allow" size="sm" variant="outline" disabled={always.isPending} onPress={allowAlways} /> : null}
          <Button label="Deny" size="sm" variant="outline" disabled={always.isPending} onPress={() => reply('deny')} />
        </View>
      )}
      {error ? <Text className="text-[12px] leading-[17px] text-destructive">{error}</Text> : null}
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
