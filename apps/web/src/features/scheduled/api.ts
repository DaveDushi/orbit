import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  cancelFollowup,
  createTrigger,
  deleteRoutine,
  deleteTrigger,
  listTriggers,
  rotateTrigger,
  updateTrigger,
  type NewTrigger,
  deleteScheduled,
  deleteScript,
  listFollowups,
  listHeartbeats,
  listRoutineRuns,
  listRoutines,
  listScheduled,
  listScripts,
  scheduleMessage,
  setHeartbeat,
  setHeartbeatDefault,
  readTeamPA,
  readWorkDays,
  saveWorkDays,
  saveTeamPA,
  type TeamPAChange,
  testRoutine,
  updateRoutine,
  updateScheduled,
  updateScript,
  type HeartbeatChange,
  type RoutineChange,
  type ScriptChange,
} from '@orbit/api/scheduled'
import { apiClient } from '@/api/client'

const routinesKey = (workspaceId: string) => ['workspace', workspaceId, 'routines'] as const
const runsKey = (workspaceId: string, routineId: string) => ['workspace', workspaceId, 'routines', routineId, 'runs'] as const
const scriptsKey = (workspaceId: string) => ['workspace', workspaceId, 'scripts'] as const
const scheduledKey = (workspaceId: string) => ['workspace', workspaceId, 'scheduled-messages'] as const
const followupsKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-followups'] as const
const heartbeatsKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-heartbeats'] as const

/** The follow-ups agents set for themselves in the person's runs. A run moves the times, so it refreshes each minute. */
export function useFollowups(workspaceId: string) {
  return useQuery({ queryKey: followupsKey(workspaceId), queryFn: () => listFollowups(apiClient, workspaceId), refetchInterval: 60_000 })
}

export function useCancelFollowup(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => cancelFollowup(apiClient, workspaceId, id),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: followupsKey(workspaceId) }),
  })
}

/** The person's heartbeat with each agent that may wake up for them. */
export function useHeartbeats(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: heartbeatsKey(workspaceId), queryFn: () => listHeartbeats(apiClient, workspaceId), enabled, refetchInterval: 60_000 })
}

const teamPAKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-team-pa'] as const
const workDaysKey = (workspaceId: string) => ['workspace', workspaceId, 'agent-work-days'] as const

/** The person's work days for the heartbeat (their choice, else their time zone's). */
export function useWorkDays(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: workDaysKey(workspaceId), queryFn: () => readWorkDays(apiClient, workspaceId), enabled })
}

export function useSaveWorkDays(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (days: number[] | null) => saveWorkDays(apiClient, workspaceId, days),
    onSuccess: (saved) => queryClient.setQueryData(workDaysKey(workspaceId), saved),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: teamPAKey(workspaceId) })
    },
  })
}

/** The workspace's Team PA; every member reads it, owners and admins change it. */
export function useTeamPA(workspaceId: string, enabled = true) {
  return useQuery({ queryKey: teamPAKey(workspaceId), queryFn: () => readTeamPA(apiClient, workspaceId), enabled })
}

export function useSaveTeamPA(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (change: TeamPAChange) => saveTeamPA(apiClient, workspaceId, change),
    onSuccess: (saved) => queryClient.setQueryData(teamPAKey(workspaceId), saved),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) }),
  })
}

export function useSetHeartbeatDefault(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ agentUserId, enabled }: { agentUserId: string; enabled: boolean }) => setHeartbeatDefault(apiClient, workspaceId, agentUserId, enabled),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) }),
  })
}

export function useSetHeartbeat(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ agentUserId, change }: { agentUserId: string; change: HeartbeatChange }) => setHeartbeat(apiClient, workspaceId, agentUserId, change),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: heartbeatsKey(workspaceId) }),
  })
}

/** The person's routines; every routine of the workspace for owners and admins. A run moves the times, so it refreshes each minute. */
export function useRoutines(workspaceId: string) {
  return useQuery({ queryKey: routinesKey(workspaceId), queryFn: () => listRoutines(apiClient, workspaceId), refetchInterval: 60_000 })
}

export function useUpdateRoutine(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, change }: { id: string; change: RoutineChange }) => updateRoutine(apiClient, workspaceId, id, change),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: scriptsKey(workspaceId) })
    },
  })
}

export function useDeleteRoutine(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteRoutine(apiClient, workspaceId, id),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId) }),
  })
}

/** A routine's last runs. A run that is going ends on its own, so the list refreshes every 5 seconds while one is. */
export function useRoutineRuns(workspaceId: string, routineId: string, enabled: boolean) {
  return useQuery({
    queryKey: runsKey(workspaceId, routineId),
    queryFn: () => listRoutineRuns(apiClient, workspaceId, routineId),
    enabled,
    refetchInterval: (query) => (query.state.data?.some((run) => run.status === 'started') ? 5_000 : false),
  })
}

export function useTestRoutine(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => testRoutine(apiClient, workspaceId, id),
    onSettled: (_run, _error, id) => void queryClient.invalidateQueries({ queryKey: runsKey(workspaceId, id) }),
  })
}

/** The person's saved scripts; every script of the workspace for owners and admins. */
export function useScripts(workspaceId: string) {
  return useQuery({ queryKey: scriptsKey(workspaceId), queryFn: () => listScripts(apiClient, workspaceId) })
}

/** A new script changes which routines may write: both lists refresh. */
export function useUpdateScript(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, change }: { id: string; change: ScriptChange }) => updateScript(apiClient, workspaceId, id, change),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: scriptsKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId), exact: true })
    },
  })
}

export function useDeleteScript(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteScript(apiClient, workspaceId, id),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: scriptsKey(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: routinesKey(workspaceId), exact: true })
    },
  })
}

/** The person's scheduled messages and reminders. A sent one leaves the list, so it refreshes each minute while there are any. */
export function useScheduledMessages(workspaceId: string, enabled = true) {
  return useQuery({
    queryKey: scheduledKey(workspaceId),
    queryFn: () => listScheduled(apiClient, workspaceId),
    enabled,
    refetchInterval: (query) => ((query.state.data?.length ?? 0) > 0 ? 60_000 : false),
  })
}

export function useScheduleMessage(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ conversationId, body, sendAt }: { conversationId: string; body: string; sendAt: Date }) =>
      scheduleMessage(apiClient, workspaceId, conversationId, body, sendAt.toISOString()),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: scheduledKey(workspaceId) }),
  })
}

export function useUpdateScheduled(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, body, sendAt }: { id: string; body?: string; sendAt?: Date }) =>
      updateScheduled(apiClient, workspaceId, id, { body, send_at: sendAt?.toISOString() }),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: scheduledKey(workspaceId) }),
  })
}

export function useDeleteScheduled(workspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteScheduled(apiClient, workspaceId, id),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: scheduledKey(workspaceId) }),
  })
}

const triggersKey = (workspaceId: string, routineId: string) => ['workspace', workspaceId, 'routines', routineId, 'triggers'] as const

/** A routine's event triggers with their last events. Events come in at any time, so the list refreshes every 15 seconds. */
export function useRoutineTriggers(workspaceId: string, routineId: string) {
  return useQuery({ queryKey: triggersKey(workspaceId, routineId), queryFn: () => listTriggers(apiClient, workspaceId, routineId), refetchInterval: 15_000 })
}

/** Create, change, rotate and delete a routine's triggers; each refreshes the list (and the runs an event started). */
export function useTriggerActions(workspaceId: string, routineId: string) {
  const queryClient = useQueryClient()
  const onSettled = () => {
    void queryClient.invalidateQueries({ queryKey: triggersKey(workspaceId, routineId) })
    void queryClient.invalidateQueries({ queryKey: runsKey(workspaceId, routineId) })
  }
  return {
    create: useMutation({ mutationFn: (input: NewTrigger) => createTrigger(apiClient, workspaceId, routineId, input), onSettled }),
    update: useMutation({
      mutationFn: ({ id, change }: { id: string; change: { name?: string; enabled?: boolean; topics?: string[] } }) => updateTrigger(apiClient, workspaceId, routineId, id, change),
      onSettled,
    }),
    rotate: useMutation({ mutationFn: ({ id, newSecret }: { id: string; newSecret: boolean }) => rotateTrigger(apiClient, workspaceId, routineId, id, newSecret), onSettled }),
    remove: useMutation({ mutationFn: (id: string) => deleteTrigger(apiClient, workspaceId, routineId, id), onSettled }),
  }
}
