/** How often the agent asks its driver (the web's `features/agent/approvalsApi.ts`). */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  answerApproval,
  readApprovalSettings,
  removeApprovalRule,
  saveApprovalMode,
  saveNeverAsk,
  type ApprovalButton,
  type ApprovalMode,
  type ApprovalSettings,
} from '@orbit/api/agentApprovals'

import { useOrbit } from '../orbit-context'

const key = (workspaceId: string) => ['agent', 'approvals', workspaceId] as const

/** The person's approval mode and rules, the risky list, and everyone's rules for owners and admins. */
export function useApprovalSettings() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: key(workspaceId), queryFn: () => readApprovalSettings(client, workspaceId) })
}

/** Each change answers with the new settings: they replace the cached ones. */
function useApprovalChange<T>(change: (client: ReturnType<typeof useOrbit>['client'], workspaceId: string, input: T) => Promise<ApprovalSettings>) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: T) => change(client, workspaceId, input),
    onSuccess: (settings) => queryClient.setQueryData(key(workspaceId), settings),
  })
}

export const useSaveApprovalMode = () => useApprovalChange<ApprovalMode>(saveApprovalMode)
export const useRemoveApprovalRule = () => useApprovalChange<string>(removeApprovalRule)
export const useSaveNeverAsk = () =>
  useApprovalChange<{ agent: string; on: boolean }>((client, workspaceId, { agent, on }) => saveNeverAsk(client, workspaceId, agent, on))

/** A button on a question (the web's `useAnswerApproval`): the answer comes as the question's update; Always allow reloads the rules. */
export function useAnswerApproval() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ approvalId, answer, recipients }: { approvalId: string; answer: ApprovalButton; recipients?: string[] }) => answerApproval(client, workspaceId, approvalId, answer, recipients),
    onSuccess: (_, { answer }) => {
      if (answer === 'always') void queryClient.invalidateQueries({ queryKey: key(workspaceId) })
    },
  })
}
