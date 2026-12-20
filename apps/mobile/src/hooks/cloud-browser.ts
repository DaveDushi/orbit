import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type CloudPreference, clearCloudBrowserData, readCloudBrowser, saveCloudPreference } from '@orbit/api/cloudBrowser'

import { useOrbit } from '../orbit-context'

const key = ['cloud-browser'] as const

/** The web's `useCloudBrowser`: whether the person may use a cloud browser, their choice for agents, the browser now. */
export function useCloudBrowser(enabled = true) {
  const { client } = useOrbit()
  return useQuery({ queryKey: key, queryFn: () => readCloudBrowser(client), enabled, staleTime: 30_000 })
}

export function useCloudPreference() {
  const { client } = useOrbit()
  const queries = useQueryClient()
  return useMutation({ mutationFn: (preference: CloudPreference) => saveCloudPreference(client, preference), onSuccess: () => queries.invalidateQueries({ queryKey: key }) })
}

export function useClearCloudBrowser() {
  const { client } = useOrbit()
  const queries = useQueryClient()
  return useMutation({ mutationFn: () => clearCloudBrowserData(client), onSuccess: () => queries.invalidateQueries({ queryKey: key }) })
}
