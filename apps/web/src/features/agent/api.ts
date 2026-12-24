import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  deleteAgentMemory,
  disconnectChatgpt,
  forgetAgentMemorySummary,
  readAgentMemories,
  readAgentMemoryWake,
  readAgentModel,
  readTeamInstructions,
  saveAgentModel,
  saveHeartbeatModel,
  saveTeamInstructions,
  readAgentStatus,
  startChatgptLogin,
  createAgentProfile,
  agentPushSecret,
  createAgentToken,
  createExternalAgent,
  deleteAgentProfile,
  stopAgentRun,
  stopAllAgentRuns,
  type AgentRunTarget,
  revokeAgentCredential,
  updateExternalAgent,
  readAgentProfiles,
  setAgentProfileAvatar,
  updateAgentProfile,
  updateDefaultAgent,
  type AgentMemoryScope,
  type DefaultAgentInput,
  type AgentProfileInput,
  type ExternalAgentInput,
  readWorkspaceModelAccess,
  removeWorkspaceModelAccess,
  saveWorkspaceModelAccess,
  testWorkspaceModelAccess,
  type WorkspaceModelAccessInput,
  chooseAskAgent,
  readAskAgents,
} from '@orbit/api/agent'
import { apiClient } from '@/api/client'

const key = ['agent'] as const
const memoryKey = (workspaceId: string) => ['agent-memory', workspaceId] as const

/** The agent's state for the signed-in person. Polls while a ChatGPT sign-in waits for its code to be entered. */
export function useAgentStatus(enabled = true) {
  return useQuery({
    queryKey: key,
    queryFn: () => readAgentStatus(apiClient),
    enabled,
    refetchInterval: (query) => {
      const data = query.state.data
      return data?.enabled && data.login?.state === 'pending' && !data.chatgpt.connected ? 3_000 : false
    },
  })
}

export function useStartChatgptLogin() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => startChatgptLogin(apiClient),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: key }),
  })
}

export function useDisconnectChatgpt() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => disconnectChatgpt(apiClient),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: key }),
  })
}

/** One page of one agent's memories (`agent` null: the default agent) per scope and search; older pages load with `before`. */
export function useAgentMemories(workspaceId: string, agent: string | null, scope: AgentMemoryScope, query: string) {
  return useInfiniteQuery({
    queryKey: [...memoryKey(workspaceId), agent, scope, 'list', query],
    queryFn: ({ pageParam }) => readAgentMemories(apiClient, workspaceId, scope, { query, before: pageParam, agent }),
    initialPageParam: null as number | null,
    getNextPageParam: (page) => page.next_before,
  })
}

/** What a run of the agent reads from this memory. */
export function useAgentMemoryWake(workspaceId: string, agent: string | null, scope: AgentMemoryScope) {
  return useQuery({
    queryKey: [...memoryKey(workspaceId), agent, scope, 'wake'],
    queryFn: () => readAgentMemoryWake(apiClient, workspaceId, scope, agent),
  })
}

export function useDeleteAgentMemory(workspaceId: string, agent: string | null, scope: AgentMemoryScope) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (position: number) => deleteAgentMemory(apiClient, workspaceId, scope, position, agent),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: memoryKey(workspaceId) }),
  })
}

export function useForgetAgentMemorySummary(workspaceId: string, agent: string | null, scope: AgentMemoryScope) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ lo, hi }: { lo: number; hi: number }) => forgetAgentMemorySummary(apiClient, workspaceId, scope, lo, hi, agent),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: memoryKey(workspaceId) }),
  })
}

const modelKey = ['agent', 'model'] as const

/** Agents → Models & billing, the Default model card: the installation's model and thinking level. Installation admins only. */
export function useAgentModel() {
  return useQuery({ queryKey: modelKey, queryFn: () => readAgentModel(apiClient) })
}

export function useSaveHeartbeatModel() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (model: string | null) => saveHeartbeatModel(apiClient, model),
    onSuccess: (saved) => queryClient.setQueryData(modelKey, saved),
  })
}

export function useSaveAgentModel() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (choice: { model: string | null; thinking: string | null }) => saveAgentModel(apiClient, choice),
    onSuccess: (saved) => queryClient.setQueryData(modelKey, saved),
  })
}

const teamKey = (workspaceId: string) => ['agent', 'team', workspaceId] as const

/** Agents → Agents: the team instructions. Every member reads them. */
export function useTeamInstructions(workspaceId: string) {
  return useQuery({ queryKey: teamKey(workspaceId), queryFn: () => readTeamInstructions(apiClient, workspaceId) })
}

export function useSaveTeamInstructions(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (instructions: string) => saveTeamInstructions(apiClient, workspaceId, instructions),
    onSuccess: (saved) => queryClient.setQueryData(teamKey(workspaceId), saved),
  })
}

const profilesKey = (workspaceId: string) => ['agent', 'profiles', workspaceId] as const

/** Agents → Agents: the workspace's agents besides the default one. Every member reads them; owners and admins change them. */
export function useAgentProfiles(workspaceId: string, enabled = true, refetchInterval?: number) {
  return useQuery({ queryKey: profilesKey(workspaceId), queryFn: () => readAgentProfiles(apiClient, workspaceId), enabled, refetchInterval })
}

/** An agent's name and avatar are in the member lists too. */
function useRefreshAgents(workspaceId: string) {
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: profilesKey(workspaceId) })
    void queryClient.invalidateQueries({ predicate: (query) => query.queryKey.at(-1) === 'members' })
    // who pays and who may use an agent change the Ask bar's agents
    void queryClient.invalidateQueries({ queryKey: askKey(workspaceId) })
  }
}

export function useSaveAgentProfile(workspaceId: string) {
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({
    mutationFn: async ({ id, input, avatar }: { id: string | null; input: AgentProfileInput; avatar?: Blob | null }) => {
      const saved = id ? await updateAgentProfile(apiClient, workspaceId, id, input) : await createAgentProfile(apiClient, workspaceId, input)
      // `undefined`: the avatar stays as it is.
      if (avatar !== undefined) await setAgentProfileAvatar(apiClient, workspaceId, saved.id, avatar)
      return saved
    },
    onSettled: refresh,
  })
}

/** The default agent's card. Its name is also in the agent status (the Ask bar, account page) and member lists. */
export function useSaveDefaultAgent(workspaceId: string) {
  const queryClient = useQueryClient()
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({
    mutationFn: async ({ input, avatar }: { input: DefaultAgentInput; avatar?: Blob | null }) => {
      const saved = await updateDefaultAgent(apiClient, workspaceId, input)
      if (avatar !== undefined) await setAgentProfileAvatar(apiClient, workspaceId, 'default', avatar)
      return saved
    },
    onSettled: () => {
      refresh()
      void queryClient.invalidateQueries({ queryKey: key, exact: true })
    },
  })
}

export function useDeleteAgentProfile(workspaceId: string) {
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({ mutationFn: (id: string) => deleteAgentProfile(apiClient, workspaceId, id), onSettled: refresh })
}

/** An external agent (`New agent → External`); the avatar is uploaded after it is saved. */
export function useSaveExternalAgent(workspaceId: string) {
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({
    mutationFn: async ({ id, input, avatar }: { id: string | null; input: ExternalAgentInput; avatar?: Blob | null }) => {
      const saved = id ? await updateExternalAgent(apiClient, workspaceId, id, input) : await createExternalAgent(apiClient, workspaceId, input)
      if (avatar !== undefined) await setAgentProfileAvatar(apiClient, workspaceId, saved.id, avatar)
      return saved
    },
    onSettled: refresh,
  })
}

/** A new agent token: the result holds the token, shown once. */
export function useCreateAgentToken(workspaceId: string) {
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({ mutationFn: ({ id, days }: { id: string; days: 30 | 90 | 365 }) => createAgentToken(apiClient, workspaceId, id, days), onSettled: refresh })
}

/** Reveals (or with `rotate`, replaces) the signing secret of an external agent's pushes. */
export function useAgentPushSecret(workspaceId: string) {
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({ mutationFn: ({ id, rotate }: { id: string; rotate: boolean }) => agentPushSecret(apiClient, workspaceId, id, rotate), onSettled: refresh })
}

export function useRevokeAgentCredential(workspaceId: string) {
  const refresh = useRefreshAgents(workspaceId)
  return useMutation({
    mutationFn: ({ id, kind, credentialId }: { id: string; kind: 'tokens' | 'connections'; credentialId: string }) => revokeAgentCredential(apiClient, workspaceId, id, kind, credentialId),
    onSettled: refresh,
  })
}

const modelAccessKey = (workspaceId: string) => ['agent', 'model-access', workspaceId] as const

/** The workspace's Anthropic key, budget and this month's use (owners and admins). */
export function useWorkspaceModelAccess(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: modelAccessKey(workspaceId), queryFn: () => readWorkspaceModelAccess(apiClient, workspaceId), enabled })
}

/** Each change answers the whole view; the agent cards show the key's model, so they reload too. */
export function useSaveWorkspaceModelAccess(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: WorkspaceModelAccessInput | null) => (input ? saveWorkspaceModelAccess(apiClient, workspaceId, input) : removeWorkspaceModelAccess(apiClient, workspaceId)),
    onSuccess: (view) => {
      queryClient.setQueryData(modelAccessKey(workspaceId), view)
      void queryClient.invalidateQueries({ queryKey: profilesKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: askKey(workspaceId) })
    },
  })
}

export function useTestWorkspaceModelAccess(workspaceId: string) {
  return useMutation({ mutationFn: (apiKey?: string) => testWorkspaceModelAccess(apiClient, workspaceId, apiKey) })
}

const askKey = (workspaceId: string) => ['agent', 'ask', workspaceId] as const

/**
 * The Ask bar's agents and the one it uses. `connected` (the person's ChatGPT sign-in) is in the key, so signing in
 * or out picks again.
 */
export function useAskAgents(workspaceId: string, enabled: boolean, connected: boolean) {
  return useQuery({ queryKey: [...askKey(workspaceId), connected], queryFn: () => readAskAgents(apiClient, workspaceId), enabled })
}

/** `null`: automatic. The answer is the new view. */
export function useChooseAskAgent(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (agentUserId: string | null) => chooseAskAgent(apiClient, workspaceId, agentUserId),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: askKey(workspaceId) }),
  })
}

/** Stops a running agent run (Stop, Esc); answers how many runs stopped. */
export function useStopAgentRun(workspaceId: string) {
  return useMutation({ mutationFn: (target: AgentRunTarget) => stopAgentRun(apiClient, workspaceId, target) })
}

/** The emergency stop of every run of an agent in the workspace (owners and admins); `id` "default": the default agent. */
export function useStopAllAgentRuns(workspaceId: string) {
  return useMutation({ mutationFn: (id: string) => stopAllAgentRuns(apiClient, workspaceId, id) })
}
