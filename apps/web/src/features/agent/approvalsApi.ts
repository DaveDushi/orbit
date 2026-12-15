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
import { apiClient } from '@/api/client'

const key = (workspaceId: string) => ['agent', 'approvals', workspaceId] as const

/** The person's approval mode and rules in the workspace, the risky list, and everyone's rules for owners and admins. */
export function useApprovalSettings(workspaceId: string) {
  return useQuery({ queryKey: key(workspaceId), queryFn: () => readApprovalSettings(apiClient, workspaceId), enabled: workspaceId !== '' })
}

/** Each change answers with the new settings: they replace the cached ones. */
function useApprovalChange<T>(workspaceId: string, change: (input: T) => Promise<ApprovalSettings>) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: change,
    onSuccess: (settings) => queryClient.setQueryData(key(workspaceId), settings),
  })
}

export const useSaveApprovalMode = (workspaceId: string) =>
  useApprovalChange(workspaceId, (mode: ApprovalMode) => saveApprovalMode(apiClient, workspaceId, mode))

export const useSaveNeverAsk = (workspaceId: string) =>
  useApprovalChange(workspaceId, ({ agent, on }: { agent: string; on: boolean }) => saveNeverAsk(apiClient, workspaceId, agent, on))

export const useRemoveApprovalRule = (workspaceId: string) =>
  useApprovalChange(workspaceId, (ruleId: string) => removeApprovalRule(apiClient, workspaceId, ruleId))

/**
 * A button on a question. The answer comes to every device as the question's update; Always allow also changes the
 * rules, which then reload.
 */
export function useAnswerApproval(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ approvalId, answer, recipients }: { approvalId: string; answer: ApprovalButton; recipients?: string[] }) => answerApproval(apiClient, workspaceId, approvalId, answer, recipients),
    onSuccess: (_, { answer }) => {
      if (answer === 'always') void queryClient.invalidateQueries({ queryKey: key(workspaceId) })
    },
  })
}
