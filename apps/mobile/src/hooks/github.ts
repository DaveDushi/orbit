/** The member's GitHub connection, over `data/github-api.ts`. */
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as WebBrowser from 'expo-web-browser'

import { ApiProblem } from '@orbit/api/problem'

import { githubWorkspaceSettings } from '@orbit/api/generated/sdk.gen'

import * as api from '../data/github-api'
import { useOrbit } from '../orbit-context'

export function useGithubConnection(enabled = true) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ enabled, queryKey: api.githubKeys.connection(workspaceId), queryFn: () => api.connection(client, workspaceId) })
}

/** Opens GitHub in the system browser; resolves with the outcome, or `null` when the person closed the browser. */
export function useConnectGithub() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (): Promise<api.ConnectResult | null> => {
      // the one return URL the server accepts for the app
      const returnUrl = 'orbit://auth/callback'
      const url = await api.startConnection(client, workspaceId, returnUrl)
      const session = await WebBrowser.openAuthSessionAsync(url, returnUrl)
      if (session.type !== 'success') return null
      const back = api.githubReturn(session.url)
      if (!back) return null
      if (back.kind === 'failed') return 'failed'
      try {
        await api.finishConnection(client, workspaceId, back.token)
        return 'connected'
      } catch (error) {
        return api.finishResult(error instanceof ApiProblem ? error.code : undefined)
      }
    },
    onSettled: () => void queryClient.invalidateQueries({ queryKey: api.githubKeys.connection(workspaceId) }),
  })
}

export function useDisconnectGithub() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => api.disconnect(client, workspaceId),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: api.githubKeys.connection(workspaceId) }),
  })
}

/** The workspace's GitHub settings (the same query as Settings → GitHub). */
export function useGithubSettings(enabled = true) {
  const { client, workspaceId } = useOrbit()
  return useQuery({
    enabled,
    queryKey: ['github-workspace', workspaceId],
    queryFn: async () => (await githubWorkspaceSettings({ client, path: { workspace_id: workspaceId }, throwOnError: true })).data,
  })
}
