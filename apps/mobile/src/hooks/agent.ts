/** The team agent's queries and writes for the signed-in person (the web's `features/agent/api.ts`). */
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  deleteAgentMemory,
  disconnectChatgpt,
  forgetAgentMemorySummary,
  readAgentMemories,
  readAgentMemoryWake,
  readAgentModel,
  readAgentProfiles,
  readTeamInstructions,
  saveAgentModel,
  saveHeartbeatModel,
  saveTeamInstructions,
  readAgentStatus,
  startChatgptLogin,
  createAgentProfile,
  deleteAgentProfile,
  stopAgentRun,
  stopAllAgentRuns,
  type AgentRunTarget,
  updateAgentProfile,
  updateDefaultAgent,
  updateExternalAgent,
  type AgentMemoryScope,
  type AgentProfile,
  type DefaultAgentInput,
  readWorkspaceModelAccess,
  removeWorkspaceModelAccess,
  saveWorkspaceModelAccess,
  testWorkspaceModelAccess,
  type WorkspaceModelAccessInput,
  chooseAskAgent,
  readAskAgents,
  readThreadAgentFollowers,
  stopThreadAgentFollows,
} from '@orbit/api/agent'
import { cancelFollowup, createTrigger, deleteTrigger, listTriggers, rotateTrigger, updateTrigger, type NewTrigger, type TriggerChange, deleteRoutine, deleteScript, listFollowups, listHeartbeats, listRoutineRuns, listRoutines, listScripts, readTeamPA, readWorkDays, saveTeamPA, saveWorkDays, setHeartbeat, setHeartbeatDefault, testRoutine, updateRoutine, updateScript, type HeartbeatChange, type RoutineChange, type TeamPAChange, type ScriptChange } from '@orbit/api/scheduled'

import { agentSave, setAgentAvatar, type AgentForm } from '../data/agentic'
import { keys } from '../data/keys'
import { useOrbit } from '../orbit-context'

const key = ['agent'] as const

/** The agents that follow a chat thread (the web's `useThreadAgentFollowers`); a new reply reads them again. */
export function useThreadAgentFollowers(rootId: string, replyCount: number) {
  const { client, workspaceId } = useOrbit()
  return useQuery({
    queryKey: ['agent-thread-follows', workspaceId, rootId, replyCount],
    queryFn: () => readThreadAgentFollowers(client, workspaceId, rootId),
  })
}

/** "Stop agent replies in this thread". */
export function useStopThreadAgents(rootId: string) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => stopThreadAgentFollows(client, workspaceId, rootId),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ['agent-thread-follows', workspaceId, rootId] }),
  })
}

/** Stops a running agent run (the web's `useStopAgentRun`); answers how many runs stopped. */
export function useStopAgentRun() {
  const { client, workspaceId } = useOrbit()
  return useMutation({ mutationFn: (target: AgentRunTarget) => stopAgentRun(client, workspaceId, target) })
}

/** The emergency stop of every run of an agent here (owners and admins); `id` "default": the default agent. */
export function useStopAllAgentRuns() {
  const { client, workspaceId } = useOrbit()
  return useMutation({ mutationFn: (id: string) => stopAllAgentRuns(client, workspaceId, id) })
}

/** Polls while a ChatGPT sign-in waits for its code to be entered. `enabled: false` skips it (a guest's Ask Donna). */
export function useAgentStatus(enabled = true) {
  const { client } = useOrbit()
  return useQuery({
    queryKey: key,
    enabled,
    queryFn: () => readAgentStatus(client),
    refetchInterval: (query) => {
      const data = query.state.data
      return data?.enabled && data.login?.state === 'pending' && !data.chatgpt.connected ? 3_000 : false
    },
  })
}

export function useStartChatgptLogin() {
  const { client } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({ mutationFn: () => startChatgptLogin(client), onSettled: () => void queryClient.invalidateQueries({ queryKey: key }) })
}

export function useDisconnectChatgpt() {
  const { client } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({ mutationFn: () => disconnectChatgpt(client), onSettled: () => void queryClient.invalidateQueries({ queryKey: key }) })
}

const memoryKey = (workspaceId: string) => ['agent-memory', workspaceId] as const

/** The workspace's agents (the default one and the others), for the memory's agent picker. */
export function useAgentProfiles() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: profilesKey(workspaceId), queryFn: () => readAgentProfiles(client, workspaceId) })
}

/** One agent's memory (`agent` null: the default agent) in the current workspace, newest first; older pages load with `before`. */
export function useAgentMemories(agent: string | null, scope: AgentMemoryScope, query: string) {
  const { client, workspaceId } = useOrbit()
  return useInfiniteQuery({
    queryKey: [...memoryKey(workspaceId), agent, scope, 'list', query],
    queryFn: ({ pageParam }) => readAgentMemories(client, workspaceId, scope, { query, before: pageParam, agent }),
    initialPageParam: null as number | null,
    getNextPageParam: (page) => page.next_before,
  })
}

/** What a run of the agent reads from this memory. */
export function useAgentMemoryWake(agent: string | null, scope: AgentMemoryScope) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: [...memoryKey(workspaceId), agent, scope, 'wake'], queryFn: () => readAgentMemoryWake(client, workspaceId, scope, agent) })
}

export function useDeleteAgentMemory(agent: string | null, scope: AgentMemoryScope) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (position: number) => deleteAgentMemory(client, workspaceId, scope, position, agent),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: memoryKey(workspaceId) }),
  })
}

export function useForgetAgentMemorySummary(agent: string | null, scope: AgentMemoryScope) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ lo, hi }: { lo: number; hi: number }) => forgetAgentMemorySummary(client, workspaceId, scope, lo, hi, agent),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: memoryKey(workspaceId) }),
  })
}

const modelKey = ['agent', 'model'] as const

/** Admin → AI agent: the model and thinking level. Installation admins only. */
export function useAgentModel() {
  const { client } = useOrbit()
  return useQuery({ queryKey: modelKey, queryFn: () => readAgentModel(client) })
}

export function useSaveHeartbeatModel() {
  const { client } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (model: string | null) => saveHeartbeatModel(client, model),
    onSuccess: (saved) => queryClient.setQueryData(modelKey, saved),
  })
}

export function useSaveAgentModel() {
  const { client } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (choice: { model: string | null; thinking: string | null }) => saveAgentModel(client, choice),
    onSuccess: (saved) => queryClient.setQueryData(modelKey, saved),
  })
}

const teamKey = (workspaceId: string) => ['agent', 'team', workspaceId] as const

/** Workspace settings → AI agent: the team instructions. Every member reads them. */
export function useTeamInstructions() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: teamKey(workspaceId), queryFn: () => readTeamInstructions(client, workspaceId) })
}

export function useSaveTeamInstructions() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (instructions: string) => saveTeamInstructions(client, workspaceId, instructions),
    onSuccess: (saved) => queryClient.setQueryData(teamKey(workspaceId), saved),
  })
}

const profilesKey = (workspaceId: string) => ['agent', 'profiles', workspaceId] as const

/** An agent's name and avatar are in the member lists too. */
function useRefreshAgents() {
  const { workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: profilesKey(workspaceId) })
    void queryClient.invalidateQueries({ queryKey: keys.members(workspaceId) })
    // who pays and who may use an agent change the Ask bar's agents
    void queryClient.invalidateQueries({ queryKey: askKey(workspaceId) })
  }
}

/** Creates (`id` null) or changes a custom agent; `avatar` undefined keeps the picture, null removes it. */
export function useSaveAgentProfile() {
  const { client, workspaceId } = useOrbit()
  const refresh = useRefreshAgents()
  return useMutation({
    mutationFn: async ({ agent, form, avatar }: { agent: AgentProfile | null; form: AgentForm; avatar?: Blob | null }) => {
      const save = agentSave(agent, form)
      const saved = save.external
        ? await updateExternalAgent(client, workspaceId, agent?.id ?? '', save.input)
        : agent
          ? await updateAgentProfile(client, workspaceId, agent.id, save.input)
          : await createAgentProfile(client, workspaceId, save.input)
      if (avatar !== undefined) await setAgentAvatar(client, workspaceId, saved.id, avatar)
      return saved
    },
    onSettled: refresh,
  })
}

/** The default agent's card. Its name is also in the agent status (Ask Donna). */
export function useSaveDefaultAgent() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const refresh = useRefreshAgents()
  return useMutation({
    mutationFn: async ({ input, avatar }: { input: DefaultAgentInput; avatar?: Blob | null }) => {
      const saved = await updateDefaultAgent(client, workspaceId, input)
      if (avatar !== undefined) await setAgentAvatar(client, workspaceId, 'default', avatar)
      return saved
    },
    onSettled: () => {
      refresh()
      void queryClient.invalidateQueries({ queryKey: key, exact: true })
    },
  })
}

export function useDeleteAgentProfile() {
  const { client, workspaceId } = useOrbit()
  const refresh = useRefreshAgents()
  return useMutation({ mutationFn: (id: string) => deleteAgentProfile(client, workspaceId, id), onSettled: refresh })
}

const routinesKey = (workspaceId: string) => ['workspace', workspaceId, 'routines'] as const
const runsKey = (workspaceId: string, routineId: string) => ['workspace', workspaceId, 'routines', routineId, 'runs'] as const
const scriptsKey = (workspaceId: string) => ['workspace', workspaceId, 'scripts'] as const

/** The person's routines; every routine of the workspace for owners and admins. A run moves the times, so it refreshes each minute. */
export function useRoutines() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: routinesKey(workspaceId), queryFn: () => listRoutines(client, workspaceId), refetchInterval: 60_000 })
}

export function useUpdateRoutine() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, change }: { id: string; change: RoutineChange }) => updateRoutine(client, workspaceId, id, change),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: scriptsKey(workspaceId) })
    },
  })
}

export function useDeleteRoutine() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({ mutationFn: (id: string) => deleteRoutine(client, workspaceId, id), onSettled: () => void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId) }) })
}

const followupsKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-followups'] as const
const heartbeatsKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-heartbeats'] as const

/** The follow-ups agents set for themselves in the person's runs (the web's Routines → Set by the agent). */
export function useFollowups() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: followupsKey(workspaceId), queryFn: () => listFollowups(client, workspaceId), refetchInterval: 60_000 })
}

export function useCancelFollowup() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({ mutationFn: (id: string) => cancelFollowup(client, workspaceId, id), onSettled: () => void queryClient.invalidateQueries({ queryKey: followupsKey(workspaceId) }) })
}

/** The person's heartbeat with each agent that may wake up for them (the web's Agents → Routines → Heartbeat). */
export function useHeartbeats(enabled: boolean) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: heartbeatsKey(workspaceId), queryFn: () => listHeartbeats(client, workspaceId), enabled, refetchInterval: 60_000 })
}

const teamPAKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-team-pa'] as const
const workDaysKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-work-days'] as const

/** The person's work days for the heartbeat (the web's Agents → Routines → Heartbeat → Work days). */
export function useWorkDays(enabled: boolean) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: workDaysKey(workspaceId), queryFn: () => readWorkDays(client, workspaceId), enabled })
}

export function useSaveWorkDays() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (days: number[] | null) => saveWorkDays(client, workspaceId, days),
    onSuccess: (saved) => queryClient.setQueryData(workDaysKey(workspaceId), saved),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: teamPAKey(workspaceId) })
    },
  })
}

/** The web's Agents → Agents → Team PA. */
export function useTeamPA(enabled: boolean) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: teamPAKey(workspaceId), queryFn: () => readTeamPA(client, workspaceId), enabled })
}

export function useSaveTeamPA() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (change: TeamPAChange) => saveTeamPA(client, workspaceId, change),
    onSuccess: (saved) => queryClient.setQueryData(teamPAKey(workspaceId), saved),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) }),
  })
}

export function useSetHeartbeatDefault() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ agentUserId, enabled }: { agentUserId: string; enabled: boolean }) => setHeartbeatDefault(client, workspaceId, agentUserId, enabled),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) }),
  })
}

export function useSetHeartbeat() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ agentUserId, change }: { agentUserId: string; change: HeartbeatChange }) => setHeartbeat(client, workspaceId, agentUserId, change),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) }),
  })
}

/** A routine's last runs; while one runs the list refreshes every 5 seconds. */
export function useRoutineRuns(routineId: string) {
  const { client, workspaceId } = useOrbit()
  return useQuery({
    queryKey: runsKey(workspaceId, routineId),
    queryFn: () => listRoutineRuns(client, workspaceId, routineId),
    refetchInterval: (query) => (query.state.data?.some((run) => run.status === 'started') ? 5_000 : false),
  })
}

export function useTestRoutine() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({ mutationFn: (id: string) => testRoutine(client, workspaceId, id), onSettled: (_run, _error, id) => void queryClient.invalidateQueries({ queryKey: runsKey(workspaceId, id) }) })
}

/** The person's saved scripts; every script of the workspace for owners and admins. */
export function useScripts() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: scriptsKey(workspaceId), queryFn: () => listScripts(client, workspaceId) })
}

/** A new script changes which routines may write: both lists refresh. */
export function useUpdateScript() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, change }: { id: string; change: ScriptChange }) => updateScript(client, workspaceId, id, change),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: scriptsKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId), exact: true })
    },
  })
}

export function useDeleteScript() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteScript(client, workspaceId, id),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: scriptsKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId), exact: true })
    },
  })
}

const modelAccessKey = (workspaceId: string) => ['agent', 'model-access', workspaceId] as const

/** Agents → Models & billing: the workspace's Anthropic key, budget and this month's use (owners and admins). */
export function useWorkspaceModelAccess(enabled = true) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: modelAccessKey(workspaceId), queryFn: () => readWorkspaceModelAccess(client, workspaceId), enabled })
}

/** `null` removes the key. The agent cards show the key's model, so they reload too. */
export function useSaveWorkspaceModelAccess() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: WorkspaceModelAccessInput | null) => (input ? saveWorkspaceModelAccess(client, workspaceId, input) : removeWorkspaceModelAccess(client, workspaceId)),
    onSuccess: (view) => {
      queryClient.setQueryData(modelAccessKey(workspaceId), view)
      void queryClient.invalidateQueries({ queryKey: profilesKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: askKey(workspaceId) })
    },
  })
}

export function useTestWorkspaceModelAccess() {
  const { client, workspaceId } = useOrbit()
  return useMutation({ mutationFn: (apiKey?: string) => testWorkspaceModelAccess(client, workspaceId, apiKey) })
}

const askKey = (workspaceId: string) => ['agent', 'ask', workspaceId] as const

/** The Ask bar's agents and the one it uses; the ChatGPT sign-in is in the key, so signing in or out picks again. */
export function useAskAgents(enabled: boolean, connected: boolean) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: [...askKey(workspaceId), connected], queryFn: () => readAskAgents(client, workspaceId), enabled })
}

/** `null`: automatic; remembered per person and workspace. */
export function useChooseAskAgent() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (agentUserId: string | null) => chooseAskAgent(client, workspaceId, agentUserId),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: askKey(workspaceId) }),
  })
}

const triggersKey = (workspaceId: string, routineId: string) => ['workspace', workspaceId, 'routines', routineId, 'triggers'] as const

/** A routine's event triggers with their last events (the web's Routines → Triggers); events come at any time. */
export function useRoutineTriggers(routineId: string) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: triggersKey(workspaceId, routineId), queryFn: () => listTriggers(client, workspaceId, routineId), refetchInterval: 15_000 })
}

/** Create, change, rotate and delete a routine's triggers; each refreshes the list and the routine's runs. */
export function useTriggerActions(routineId: string) {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  const onSettled = () => {
    void queryClient.invalidateQueries({ queryKey: triggersKey(workspaceId, routineId) })
    void queryClient.invalidateQueries({ queryKey: runsKey(workspaceId, routineId) })
  }
  return {
    create: useMutation({ mutationFn: (input: NewTrigger) => createTrigger(client, workspaceId, routineId, input), onSettled }),
    update: useMutation({ mutationFn: ({ id, change }: { id: string; change: TriggerChange }) => updateTrigger(client, workspaceId, routineId, id, change), onSettled }),
    rotate: useMutation({ mutationFn: ({ id, newSecret }: { id: string; newSecret: boolean }) => rotateTrigger(client, workspaceId, routineId, id, newSecret), onSettled }),
    remove: useMutation({ mutationFn: (id: string) => deleteTrigger(client, workspaceId, routineId, id), onSettled }),
  }
}
