import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import {
  addMailMyAddress,
  deleteMailMyAddress,
  listMailMyAddresses,
  listMailTrustedSenders,
  setMailTrustedSender,
  verifyMailMyAddress,
} from '@orbit/api/generated/sdk.gen'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { mailKeys } from './keys'

// Fork: the caller's other email addresses (confirmed by a code mailed to them) and the senders the caller marked as
// not a lookalike. Both change the Lookalike name banner, so they read the open threads again.

const useWorkspaceId = () => useWorkspace().workspace.id
const myAddressesKey = (workspaceId: string) => [...mailKeys.all(workspaceId), 'my-addresses'] as const
const trustedSendersKey = (workspaceId: string) => [...mailKeys.all(workspaceId), 'trusted-senders'] as const

function required<T>(data: T | undefined): T {
  if (data === undefined) throw new Error('Orbit sent no answer')
  return data
}

export function useMyAddresses() {
  const workspaceId = useWorkspaceId()
  return useQuery({
    queryKey: myAddressesKey(workspaceId),
    queryFn: async () => required((await listMailMyAddresses({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data).items,
  })
}

/** Adds the address (or sends a new code to it): Orbit mails a 6-digit code. */
export function useAddMyAddress() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return useMutation({
    mutationFn: async (address: string) =>
      required((await addMailMyAddress({ client: apiClient, path: { workspace_id: workspaceId }, body: { address }, throwOnError: true })).data),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: myAddressesKey(workspaceId) }),
  })
}

export function useVerifyMyAddress() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return useMutation({
    mutationFn: async ({ aliasId, code }: { aliasId: string; code: string }) =>
      required((await verifyMailMyAddress({ client: apiClient, path: { workspace_id: workspaceId, alias_id: aliasId }, body: { code }, throwOnError: true })).data),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: myAddressesKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: mailKeys.threadDetails(workspaceId) })
    },
  })
}

export function useDeleteMyAddress() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return useMutation({
    mutationFn: async (aliasId: string) => {
      await deleteMailMyAddress({ client: apiClient, path: { workspace_id: workspaceId, alias_id: aliasId }, throwOnError: true })
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: myAddressesKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: mailKeys.threadDetails(workspaceId) })
    },
  })
}

export function useTrustedSenders() {
  const workspaceId = useWorkspaceId()
  return useQuery({
    queryKey: trustedSendersKey(workspaceId),
    queryFn: async () => required((await listMailTrustedSenders({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data).items,
  })
}

/** Hides (trusted) or shows again the caller's Lookalike name banner for one sender. */
export function useSetTrustedSender() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return useMutation({
    mutationFn: async ({ address, trusted }: { address: string; trusted: boolean }) =>
      required((await setMailTrustedSender({ client: apiClient, path: { workspace_id: workspaceId }, body: { address, trusted }, throwOnError: true })).data),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: trustedSendersKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: mailKeys.threadDetails(workspaceId) })
    },
  })
}
