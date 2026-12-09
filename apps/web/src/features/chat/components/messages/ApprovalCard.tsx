import { useContext, useEffect, useState } from 'react'
import { toast } from 'sonner'
import { APPROVAL_LIFETIME_MS, APPROVAL_REPLIES, approvalText, mayAnswer, type ApprovalQuestion } from '@orbit/api/agentApprovals'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { Button } from '@/components/ui/button'
import { useAlwaysAllow } from '@/features/agent/approvalsApi'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useChatContext } from '../../api/chatContext'
import { useSendMessage } from '../../api/mutations'
import type { Message } from '../../api/types'

type Answer = 'allow' | 'always' | 'deny'

const ANSWERED: Record<Answer, string> = { allow: 'Allowed once.', always: 'Always allowed.', deny: 'Denied.' }

/**
 * The buttons under the agent's question, for its driver only and until it expires: Allow · Always allow · Deny. Allow
 * and Deny reply "yes" or "no" in the thread, as typing them does (the server reads only the driver's "yes"). Always
 * allow first saves the rule the server stored with the question, then replies "yes"; its tip names the rule. A risky
 * action has no Always allow, and the card says why. Someone else sees no buttons.
 */
export function ApprovalCard({ message, question }: { message: Message; question: ApprovalQuestion }) {
  const workspaceId = useContext(WorkspaceContext)?.workspace.id ?? ''
  const { currentUserId } = useChatContext()
  const { send } = useSendMessage()
  const always = useAlwaysAllow(workspaceId)
  const [answered, setAnswered] = useState<Answer | null>(null)
  const now = useNow(message.createdAt + APPROVAL_LIFETIME_MS)
  if (!workspaceId || !mayAnswer(question, currentUserId, message.createdAt, now)) return null
  const { alwaysLabel, risky } = approvalText(message.body)

  const reply = (answer: Answer) => {
    setAnswered(answer)
    send({ conversationId: message.conversationId, threadRootId: message.threadRootId, body: answer === 'deny' ? APPROVAL_REPLIES.deny : APPROVAL_REPLIES.allow })
  }
  const allowAlways = () =>
    always.mutate(question.approvalId, {
      onSuccess: () => reply('always'),
      onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The rule could not be saved.'),
    })

  return (
    <div data-slot="approval-card" className="mt-1.5 flex max-w-[640px] min-w-0 flex-wrap items-center gap-2 rounded-lg border bg-card p-3">
      {answered ? (
        <span className="text-xs text-muted-foreground">{ANSWERED[answered]}</span>
      ) : (
        <>
          <Button size="sm" disabled={always.isPending} onClick={() => reply('allow')}>
            Allow
          </Button>
          {question.offersAlways ? (
            <Button size="sm" variant="outline" disabled={always.isPending} onClick={allowAlways}>
              Always allow
            </Button>
          ) : null}
          <Button size="sm" variant="outline" className="text-destructive" disabled={always.isPending} onClick={() => reply('deny')}>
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
        </>
      )}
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
