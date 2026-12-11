import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import {
  getMailSignatureFields,
  getMailWorkspaceSignature,
  previewMailWorkspaceSignature,
  putMailboxSignature,
  putMailSignatureFields,
  putMailWorkspaceSignature,
} from '@orbit/api/generated/sdk.gen'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { mailKeys } from './keys'

// The workspace signature: the template owners and admins set, each member's title and phone, shared mailbox
// signatures. Each change can change every member's effective signature, so the From addresses are read again.

const useWorkspaceId = () => useWorkspace().workspace.id
const workspaceSignatureKey = (workspaceId: string) => [...mailKeys.all(workspaceId), 'workspace-signature'] as const
const fieldsKey = (workspaceId: string, membershipId: string) => [...mailKeys.all(workspaceId), 'signature-fields', membershipId] as const

/** Who a preview is for: a member or a shared mailbox. */
export type SignatureTarget = { membershipId: string } | { mailboxId: string }

function required<T>(data: T | undefined): T {
  if (data === undefined) throw new Error('Orbit sent no answer')
  return data
}

function useRefresh() {
  const queryClient = useQueryClient()
  const workspaceId = useWorkspaceId()
  return () => {
    void queryClient.invalidateQueries({ queryKey: workspaceSignatureKey(workspaceId) })
    void queryClient.invalidateQueries({ queryKey: [...mailKeys.all(workspaceId), 'signature-fields'] })
    void queryClient.invalidateQueries({ queryKey: mailKeys.fromAddresses(workspaceId).slice(0, 3) })
  }
}

/** The template, members' titles and phones, shared mailboxes' signatures (owners and admins). */
export function useWorkspaceSignature() {
  const workspaceId = useWorkspaceId()
  return useQuery({
    queryKey: workspaceSignatureKey(workspaceId),
    queryFn: async () => required((await getMailWorkspaceSignature({ client: apiClient, path: { workspace_id: workspaceId }, throwOnError: true })).data),
  })
}

export function useSaveWorkspaceSignature() {
  const workspaceId = useWorkspaceId()
  const refresh = useRefresh()
  return useMutation({
    mutationFn: async (templateHtml: string) =>
      required((await putMailWorkspaceSignature({ client: apiClient, path: { workspace_id: workspaceId }, body: { template_html: templateHtml }, throwOnError: true })).data),
    onSettled: refresh,
  })
}

/** The signature a member or a shared mailbox gets from `templateHtml` (as typed; the server fills and sanitizes it). */
export function useSignaturePreview(templateHtml: string, target: SignatureTarget | null) {
  const workspaceId = useWorkspaceId()
  return useQuery({
    queryKey: [...workspaceSignatureKey(workspaceId), 'preview', templateHtml, target],
    queryFn: async () =>
      required(
        (
          await previewMailWorkspaceSignature({
            client: apiClient,
            path: { workspace_id: workspaceId },
            body: { template_html: templateHtml, ...(target && 'membershipId' in target ? { membership_id: target.membershipId } : { mailbox_id: target?.mailboxId }) },
            throwOnError: true,
          })
        ).data,
      ).html,
    enabled: target !== null,
    placeholderData: keepPreviousData,
  })
}

/** A member's title and phone; `me` is the caller's. */
export function useSignatureFields(membershipId: string) {
  const workspaceId = useWorkspaceId()
  return useQuery({
    queryKey: fieldsKey(workspaceId, membershipId),
    queryFn: async () => required((await getMailSignatureFields({ client: apiClient, path: { workspace_id: workspaceId, membership_id: membershipId }, throwOnError: true })).data),
  })
}

export function useSaveSignatureFields() {
  const workspaceId = useWorkspaceId()
  const refresh = useRefresh()
  return useMutation({
    mutationFn: async ({ membershipId, title, phone }: { membershipId: string; title: string; phone: string }) =>
      required((await putMailSignatureFields({ client: apiClient, path: { workspace_id: workspaceId, membership_id: membershipId }, body: { title, phone }, throwOnError: true })).data),
    onSettled: refresh,
  })
}

/** A shared mailbox's signature; an empty body removes it (the mailbox then uses the template). */
export function useSaveMailboxSignature() {
  const workspaceId = useWorkspaceId()
  const refresh = useRefresh()
  return useMutation({
    mutationFn: async ({ mailboxId, bodyHtml }: { mailboxId: string; bodyHtml: string }) =>
      required((await putMailboxSignature({ client: apiClient, path: { workspace_id: workspaceId, mailbox_id: mailboxId }, body: { body_html: bodyHtml }, throwOnError: true })).data),
    onSettled: refresh,
  })
}
