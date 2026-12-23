/** The queries the screens share. Each one reads its workspace and client from `useOrbit()`. */
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useMemo } from 'react'

import { chatBadge, type Person } from './data/chat'
import { keys } from './data/keys'
import * as api from './data/orbit'
import * as taskApi from './data/task-api'
import { useAgentStatus, useAskAgents } from './hooks/agent'
import { useIsGuest, useOrbit } from './orbit-context'

/** `enabled` is off for a guest: it has no tasks. */
export function useProjects(enabled = true) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.projects(workspaceId), queryFn: () => api.projects(client, workspaceId), enabled })
}

/** The statuses of every project. Reads the project list through the cache, so a refresh of one refreshes both. */
export function useStatuses() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return useQuery({
    queryKey: keys.statuses(workspaceId),
    queryFn: async () => {
      const projects = await queryClient.ensureQueryData({ queryKey: keys.projects(workspaceId), queryFn: () => api.projects(client, workspaceId) })
      return api.statuses(client, workspaceId, projects.map((project) => project.id))
    },
  })
}

/** Every task, or a server view's tasks (`mine`, `my_week`, `overdue` …). */
export function useTasks(view?: string) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: view ? keys.taskView(workspaceId, view) : keys.tasks(workspaceId), queryFn: () => api.tasks(client, workspaceId, view) })
}

export function useLabels() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.labels(workspaceId), queryFn: () => api.labels(client, workspaceId) })
}

/** One project's milestones; off (`null`) on a page across projects. */
export function useMilestones(projectId: string | null) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.milestones(workspaceId, projectId ?? ''), queryFn: () => taskApi.milestones(client, workspaceId, projectId!), enabled: projectId !== null })
}

/** One project's cycles; off (`null`) on a page across projects. */
export function useCycles(projectId: string | null) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.cycles(workspaceId, projectId ?? ''), queryFn: () => taskApi.cycles(client, workspaceId, projectId!), enabled: projectId !== null })
}

export function useMembers() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.members(workspaceId), queryFn: () => api.members(client, workspaceId) })
}

/** Members as `{ id, name }` by user id. Empty while they load. */
export function usePeople(): Person[] {
  const members = useMembers()
  return useMemo(() => (members.data ?? []).map((member) => ({ id: member.user_id, name: member.display_name, unavailable: member.agent_unavailable })), [members.data])
}

/** Who `@` offers in a task or page comment: members who are not suspended, not you, not an agent you may not use. */
export function useMentionPeople(): Person[] {
  const { user } = useOrbit()
  const members = useMembers()
  return useMemo(
    () => (members.data ?? []).filter((member) => !member.suspended_at && !member.agent_unavailable && member.user_id !== user.id).map((member) => ({ id: member.user_id, name: member.display_name })),
    [members.data, user.id],
  )
}

/**
 * Who `@` offers in a doc comment: the people of `useMentionPeople` (nobody on a private page, which only its owner
 * sees), and on every page the agents the user may use, as the Ask bar lists them, marked as agents.
 */
export function useCommentMentionPeople(privatePage: boolean): Person[] {
  const people = useMentionPeople()
  const guest = useIsGuest()
  const status = useAgentStatus(!guest).data
  const agents = useAskAgents(!guest && status?.enabled === true, status?.enabled === true && status.chatgpt.connected).data
  return useMemo(() => {
    const agentIds = new Set((agents?.agents ?? []).map((agent) => agent.user_id))
    const humans = privatePage ? [] : people.filter((person) => !agentIds.has(person.id))
    return [...humans, ...(agents?.agents ?? []).map((agent) => ({ id: agent.user_id, name: agent.name, agent: true }))]
  }, [people, agents, privatePage])
}

export function useConversations() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.conversations(workspaceId), queryFn: () => api.conversations(client, workspaceId) })
}

export function useChatCategories() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.chatCategories(workspaceId), queryFn: () => api.chatCategories(client, workspaceId) })
}

export function useChatStates() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.chatStates(workspaceId), queryFn: () => api.chatStates(client, workspaceId) })
}

/** The Chat badge. Nothing while the data loads. */
export function useChatBadge(): { count: number; unread: boolean } {
  const { user } = useOrbit()
  const conversations = useConversations()
  const states = useChatStates()
  return chatBadge(conversations.data ?? [], states.data ?? [], user.id)
}

export function useNotifications() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.notifications(workspaceId), queryFn: () => api.notifications(client, workspaceId) })
}

/** `enabled` is off for a guest: it has no Activity. */
export function useUnreadNotifications(enabled = true) {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.unreadNotifications(workspaceId), queryFn: () => api.unreadNotifications(client, workspaceId), enabled })
}

export function usePages() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.pages(workspaceId), queryFn: () => api.pages(client, workspaceId) })
}

export function useTeamspaces() {
  const { client, workspaceId } = useOrbit()
  return useQuery({ queryKey: keys.teamspaces(workspaceId), queryFn: () => api.teamspaces(client, workspaceId) })
}
