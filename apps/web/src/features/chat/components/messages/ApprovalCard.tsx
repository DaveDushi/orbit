import { useContext, useEffect, useState } from 'react'
import { CloseCircle, TickCircle } from 'reicon-react'
import { APPROVAL_LIFETIME_MS, approvalAnswerOf, approvalCardState, approvalText, type ApprovalButton, type ApprovalQuestion } from '@orbit/api/agentApprovals'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { Button } from '@/components/ui/button'
import { useAnswerApproval } from '@/features/agent/approvalsApi'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useChatContext } from '../../api/chatContext'
import { messageTime } from '../../lib/time'
import type { Message } from '../../api/types'

/** What a refused button says: another device or a typed reply answered first, or the question expired. Both are final: the buttons go. */
const REFUSED: Record<string, string> = {
  agent_approval_answered: 'Already answered.',
  agent_approval_expired: 'This question expired. The agent asks again if it still needs it.',
}

/**
 * The card under the agent's question. Its driver gets Allow · Always allow · Deny until it expires; each button sends
 * their reply ("yes", or "no" for Deny) through the server, which writes the answer on the question. Everyone then sees
 * the answer on every device ("Allowed once by David · 11:39"), from the question's `agent_approval` block, also after
 * a typed "yes" or "no". A second answer is refused ("Already answered."). Always allow's tip names its rule; a risky
 * action has no Always allow, and the card says why.
 */
export function ApprovalCard({ message, question }: { message: Message; question: ApprovalQuestion }) {
  const workspaceId = useContext(WorkspaceContext)?.workspace.id ?? ''
  const { currentUserId } = useChatContext()
  const answer = useAnswerApproval(workspaceId)
  const [refused, setRefused] = useState<{ text: string; final: boolean } | null>(null)
  const now = useNow(message.createdAt + APPROVAL_LIFETIME_MS)
  const state = approvalCardState(question, approvalAnswerOf(message.blocks), currentUserId, message.createdAt, now)
  if (!workspaceId || !state) return null
  if (state.kind !== 'open') {
    const Icon = state.kind === 'answered' && state.answer !== 'denied' ? TickCircle : CloseCircle
    return (
      <p
        data-slot="approval-card"
        data-answer={state.kind === 'answered' ? state.answer : 'closed'}
        className="mt-1.5 flex max-w-[640px] min-w-0 items-center gap-1.5 text-xs text-muted-foreground data-[answer=allowed]:text-foreground data-[answer=always]:text-foreground"
      >
        <Icon size={14} aria-hidden className="shrink-0" />
        <span>
          {state.text}
          {state.kind === 'answered' ? <span className="text-muted-foreground"> · {messageTime(state.at)}</span> : null}
        </span>
      </p>
    )
  }
  if (refused?.final) {
    return (
      <p data-slot="approval-card" data-answer="refused" className="mt-1.5 flex max-w-[640px] min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
        <CloseCircle size={14} aria-hidden className="shrink-0" />
        <span role="alert">{refused.text}</span>
      </p>
    )
  }
  const { alwaysLabel, risky } = approvalText(message.body)
  const reply = (button: ApprovalButton) => {
    setRefused(null)
    answer.mutate(
      { approvalId: question.approvalId, answer: button },
      {
        onError: (error) => {
          const code = error instanceof ApiProblem ? error.code : ''
          setRefused({ text: REFUSED[code] ?? (error instanceof ApiProblem ? error.detail : 'The answer could not be sent.'), final: code in REFUSED })
        },
      },
    )
  }

  return (
    <div data-slot="approval-card" className="mt-1.5 flex max-w-[640px] min-w-0 flex-wrap items-center gap-2 rounded-lg border bg-card p-3">
      <Button size="sm" disabled={answer.isPending} onClick={() => reply('allow')}>
        Allow
      </Button>
      {question.offersAlways ? (
        <Button size="sm" variant="outline" disabled={answer.isPending} onClick={() => reply('always')}>
          Always allow
        </Button>
      ) : null}
      <Button size="sm" variant="outline" className="text-destructive" disabled={answer.isPending} onClick={() => reply('deny')}>
        Deny
      </Button>
      {question.offersAlways ? (
        <InfoTip
          text={`Allow runs it once. Always allow stops asking you for ${alwaysLabel ? `“${alwaysLabel}”` : 'this kind of action'}; remove the rule in Settings → Agentic.`}
        />
      ) : risky ? (
        <span data-slot="approval-risky" className="basis-full text-xs text-muted-foreground">
          No Always allow: a risky action asks every time. Risk: {risky}.
        </span>
      ) : null}
      {refused ? (
        <span data-slot="approval-refused" role="alert" className="basis-full text-xs text-destructive">
          {refused.text}
        </span>
      ) : null}
    </div>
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
