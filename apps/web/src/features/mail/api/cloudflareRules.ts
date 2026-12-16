import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import {
  checkMailCloudflareRules,
  deleteMailCloudflareRules,
  listMailCloudflareRules,
  putMailCloudflareRules,
} from '@orbit/api/generated/sdk.gen'
import type { MailCloudflareRules } from '@orbit/api/generated/types.gen'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { mailKeys } from './keys'

// Fork: the Cloudflare routing rules Orbit manages for each domain that receives through Cloudflare. The key sits
// under `mailboxes`, so a mailbox or address change reads the rules again (the server syncs them on each change).

const useWorkspaceId = () => useWorkspace().workspace.id
const rulesKey = (workspaceId: string) => [...mailKeys.mailboxes(workspaceId), 'cloudflare-rules'] as const

function required<T>(data: T | undefined): T {
  if (data === undefined) throw new Error('Orbit sent no answer')
  return data
}

export function useCloudflareRules() {
  const workspaceId = useWorkspaceId()
  return useQuery({
    queryKey: rulesKey(workspaceId),
    queryFn: async () => required((await listMailCloudflareRules({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data).items,
  })
}

/** The domain's entry in the list, replaced by a fresh answer (a check's answer also lists the foreign rules). */
function useReplaceEntry() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return (entry: MailCloudflareRules) =>
    queryClient.setQueryData<MailCloudflareRules[]>(rulesKey(workspaceId), (list) =>
      list?.map((item) => (item.domain_id === entry.domain_id ? entry : item)),
    )
}

/** Saves the settings (an empty token keeps the saved one) and syncs the rules. */
export function useSaveCloudflareRules() {
  const workspaceId = useWorkspaceId()
  const replace = useReplaceEntry()
  return useMutation({
    mutationFn: async ({ domainId, zoneId, workerName, apiToken }: { domainId: string; zoneId: string; workerName: string; apiToken: string }) =>
      required(
        (
          await putMailCloudflareRules({
            client: apiClient,
            path: { workspace_id: workspaceId, domain_id: domainId },
            body: { zone_id: zoneId, worker_name: workerName, ...(apiToken.trim() ? { api_token: apiToken.trim() } : {}) },
            throwOnError: true,
          })
        ).data,
      ),
    onSuccess: replace,
  })
}

/** Check rules: syncs now and answers the addresses without a rule and the rules Orbit does not own. */
export function useCheckCloudflareRules() {
  const workspaceId = useWorkspaceId()
  const replace = useReplaceEntry()
  return useMutation({
    mutationFn: async (domainId: string) =>
      required((await checkMailCloudflareRules({ client: apiClient, path: { workspace_id: workspaceId, domain_id: domainId }, throwOnError: true })).data),
    onSuccess: replace,
  })
}

/** Stops managing the rules; they stay in Cloudflare. */
export function useTurnOffCloudflareRules() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return useMutation({
    mutationFn: async (domainId: string) => {
      await deleteMailCloudflareRules({ client: apiClient, path: { workspace_id: workspaceId, domain_id: domainId }, throwOnError: true })
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: rulesKey(workspaceId) }),
  })
}
