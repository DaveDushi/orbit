import { useQueryClient } from '@tanstack/react-query'
import { router } from 'expo-router'

import { splitMentions } from '../../data/chat'
import { keys } from '../../data/keys'
import * as api from '../../data/orbit'
import { loadedTask, splitTaskIds } from '../../data/task-links'
import { showError } from '../../hooks/chat'
import { useOrbit } from '../../orbit-context'
import { useTheme } from '../../theme'
import { Text } from '../../ui'

/**
 * Opens the task of an identifier (`GEN-12`): the loaded task list has it, else the server finds it by identifier.
 * A task that is gone or hidden shows the server's reason.
 */
export function useOpenTaskId() {
  const { client, workspaceId } = useOrbit()
  const queryClient = useQueryClient()
  return async (identifier: string) => {
    const tasks = queryClient.getQueryData<api.TaskRecord[]>(keys.tasks(workspaceId)) ?? []
    const projects = queryClient.getQueryData<api.ProjectRecord[]>(keys.projects(workspaceId)) ?? []
    try {
      const task = loadedTask(identifier, tasks, projects) ?? (await api.task(client, workspaceId, identifier))
      router.push(`/tasks/${task.id}`)
    } catch (error) {
      showError(`Could not open ${identifier.toUpperCase()}`, error)
    }
  }
}

/** One task identifier as a link, inside a `Text`. */
export function TaskLink({ identifier, children, className = '' }: { identifier: string; children: string; className?: string }) {
  const open = useOpenTaskId()
  return (
    <Text accessibilityRole="link" onPress={() => void open(identifier)} className={`font-noto-medium text-primary ${className}`}>
      {children}
    </Text>
  )
}

/**
 * A shown text with its marked mentions (`decodeMentions`) as the web shows them, primary text on a primary tint, and
 * its marked task identifiers (`markTaskIds`) as links, inside a `Text`.
 */
export function TaskLinkedText({ text }: { text: string }) {
  const { scheme } = useTheme()
  return splitMentions(text).map((mention, mentionIndex) =>
    mention.mention ? (
      <Text key={mentionIndex} className={`font-noto-medium text-primary ${scheme === 'dark' ? 'bg-primary/20' : 'bg-primary/10'}`}>
        {mention.text}
      </Text>
    ) : (
      splitTaskIds(mention.text).map((part, index) =>
        part.task ? (
          <TaskLink key={`${mentionIndex}-${index}`} identifier={part.text}>
            {part.text}
          </TaskLink>
        ) : (
          part.text
        ),
      )
    ),
  )
}
