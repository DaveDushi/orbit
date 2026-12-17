// Mention logic as a reusable hook (chat composer + docs blocks):
// "@" opens user suggestions; "#" opens channel suggestions and tasks (by title or ID; recently updated ones before
// anything is typed) (substring match, cap 10), ↑/↓ wrap, Enter/Tab insert "@Name " / "#channel " / "ENG-12 ",
// Escape closes. A picked or closed trigger stays closed until a new "@" / "#" is typed (`findMentionQuery`).
import { useCallback, useRef, useState, type KeyboardEvent, type RefObject } from 'react'
import type { AvatarPerson } from '@/components/common/UserAvatar'
import { looksLikeTaskId, useTaskReferences, type TaskReference } from '@/features/tasks/taskReferences'
import { useDebouncedValue } from './useDebouncedValue'
import type { MentionChannel, MentionPerson } from './mentions'

export interface MentionState {
  start: number
  end: number
  query: string
  trigger: '@' | '#'
}

export interface MentionSuggestion {
  id: string
  label: string
  username: string
  color?: string
  /** The member behind a `user` suggestion; absent for "@channel" / "@here". */
  avatar?: AvatarPerson
  /** The task behind a `task` suggestion. */
  task?: TaskReference
  kind: 'user' | 'channel' | 'task'
}

/** With channels and tasks both listed, each gets a share of the popup. */
const SHARED_OTHERS = 4
const SHARED_TASKS = 6

/**
 * The text after "#" that may name a task, or null when it cannot: it starts with a space (`# Heading`) or is long, so
 * plain text typed after a stray "#" stops searching. Empty: nothing typed yet (recently updated tasks).
 */
export function taskSearchText(query: string): string | null {
  if (/^\s/.test(query) || query.trim().split(/\s+/).length > 4) return null
  return query.trim()
}

/**
 * The text after a trigger names a mention that is already complete: a known name, then white space, and no longer
 * name goes on with what follows ("#general f" is done; "@Ann L" may still become "@Ann Lee").
 */
function isFinishedMention(query: string, names: readonly string[]): boolean {
  const typed = query.toLowerCase()
  const lower = names.map((name) => name.toLowerCase()).filter(Boolean)
  return lower.some((name) => typed.startsWith(name) && /\s/.test(typed[name.length] ?? '')) && !lower.some((name) => name.startsWith(typed))
}

/**
 * The mention being typed before `cursor`: the later trigger, at a word start, without a new line. `dismissed` is the
 * place of a trigger whose popup was picked from or closed with Escape: it stays closed while that trigger is the
 * one before the cursor, and is forgotten (the returned `dismissed` is null) once another trigger or none is.
 */
export function findMentionQuery(
  value: string,
  cursor: number,
  names: Partial<Record<'@' | '#', readonly string[]>>,
  dismissed: number | null,
): { state: MentionState | null; dismissed: number | null } {
  const before = value.slice(0, cursor)
  const triggers = Object.keys(names) as Array<'@' | '#'>
  const start = Math.max(...triggers.map((t) => before.lastIndexOf(t)))
  if (start === -1) return { state: null, dismissed: null }
  if (start === dismissed) return { state: null, dismissed }
  const trigger = before[start] as '@' | '#'
  const query = before.slice(start + 1)
  const charBefore = start > 0 ? before[start - 1]! : ''
  if ((charBefore && !/\s/.test(charBefore)) || query.includes('\n') || query.length > 48 || isFinishedMention(query, names[trigger] ?? [])) {
    return { state: null, dismissed: null }
  }
  return { state: { start, end: cursor, query, trigger }, dismissed: null }
}

export function useMentionAutocomplete<Person extends MentionPerson>(
  users: Person[],
  text: string,
  setText: (next: string) => void,
  inputRef: RefObject<HTMLTextAreaElement | null>,
  afterInsert?: () => void,
  /** Label color per user (the highest role color); undefined keeps the default text color. */
  colorOf?: (user: Person) => string | undefined,
  /** When given, "#" suggests these channels. */
  channels?: MentionChannel[],
  /** When given, "#" also finds the tasks of this workspace. */
  taskWorkspaceId?: string,
) {
  const [mentionState, setMentionState] = useState<MentionState | null>(null)
  const [activeIndex, setActiveIndex] = useState(0)
  // the trigger that was picked from or closed with Escape (see `findMentionQuery`)
  const dismissedRef = useRef<number | null>(null)
  const taskQuery = mentionState?.trigger === '#' && taskWorkspaceId ? taskSearchText(mentionState.query) : null
  const debouncedTaskQuery = useDebouncedValue(taskQuery, 150)
  const taskResults = useTaskReferences(taskWorkspaceId ?? '', debouncedTaskQuery ?? '', Boolean(taskWorkspaceId) && debouncedTaskQuery !== null)
  const fresh = taskQuery !== null && debouncedTaskQuery === taskQuery && !taskResults.isPlaceholderData
  // the last hits stay (dimmed) while the next search loads, so the popup keeps its size; only the "#" gone clears them
  const tasks: MentionSuggestion[] = taskQuery !== null
    ? (taskResults.data ?? []).map((task) => ({ id: `task_${task.id}`, label: task.title, username: task.identifier, task, kind: 'task' as const }))
    : []
  // a task search is still on its way: the popup stays open (and says so) even before anything matches
  const searchingTasks = taskQuery !== null && (!fresh || taskResults.isPending)

  const all: MentionSuggestion[] =
    mentionState?.trigger === '#'
      ? (channels ?? []).map((channel) => ({ id: channel.id, label: channel.name, username: '', kind: 'channel' as const }))
      : users.map((user) => ({
          id: user.id,
          label: user.name,
          username: user.handle,
          color: colorOf ? colorOf(user) : undefined,
          avatar: user.color ? { name: user.name, color: user.color, avatarUrl: user.avatarUrl } : undefined,
          kind: 'user' as const,
        }))
  const query = mentionState?.query.trim().toLowerCase() ?? ''
  const matching = (
    query
      ? all.filter((s) => s.label.toLowerCase().includes(query) || s.username.toLowerCase().includes(query))
      : all
  )
  const suggestions = mixSuggestions(matching, tasks, query)
  const open = mentionState !== null && (suggestions.length > 0 || searchingTasks)
  // task hits arrive later and can shorten the list under the highlight
  const active = Math.max(0, Math.min(activeIndex, suggestions.length - 1))

  function update(value: string, cursor: number) {
    // "#" (channels and tasks) only when provided; the later of "@" and "#" wins
    const names: Partial<Record<'@' | '#', string[]>> = { '@': users.map((user) => user.name) }
    if ((channels && channels.length > 0) || taskWorkspaceId) names['#'] = (channels ?? []).map((channel) => channel.name)
    const found = findMentionQuery(value, cursor, names, dismissedRef.current)
    dismissedRef.current = found.dismissed
    const next = found.state
    if (!next) {
      setMentionState(null)
      return
    }
    // `onSelect` also runs on ↑/↓: the highlight goes back to the top only when the query changes
    if (mentionState?.start !== next.start || mentionState.query !== next.query || mentionState.trigger !== next.trigger) setActiveIndex(0)
    setMentionState(next)
  }

  function insert(suggestion: MentionSuggestion) {
    if (!mentionState) return
    const el = inputRef.current
    // a task goes in as its identifier, which the message shows as the task's chip
    const insertion = suggestion.kind === 'task' ? `${suggestion.username} ` : `${suggestion.kind === 'channel' ? '#' : '@'}${suggestion.label} `
    const next = `${text.slice(0, mentionState.start)}${insertion}${text.slice(mentionState.end)}`
    const cursor = mentionState.start + insertion.length
    // a channel or person stays at this trigger: text typed after it must not reopen the popup
    dismissedRef.current = mentionState.start
    setText(next)
    setMentionState(null)
    requestAnimationFrame(() => {
      if (!el) return
      el.focus()
      el.selectionStart = cursor
      el.selectionEnd = cursor
      afterInsert?.()
    })
  }

  const close = useCallback(() => setMentionState(null), [])

  /** Returns true when the key was consumed by the popup. */
  function handleKeyDown(e: KeyboardEvent<HTMLTextAreaElement>): boolean {
    // During IME composition the keys belong to the IME.
    if (!open || e.nativeEvent.isComposing) return false
    if (e.key === 'Escape') {
      e.preventDefault()
      if (mentionState) dismissedRef.current = mentionState.start
      setMentionState(null)
      return true
    }
    // only "Searching tasks…" so far: Enter/Tab wait for the hits instead of sending the half-typed "#query"
    if (suggestions.length === 0) {
      if (e.key !== 'Enter' && e.key !== 'Tab') return false
      e.preventDefault()
      return true
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActiveIndex((active + 1) % suggestions.length)
      return true
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActiveIndex((active - 1 + suggestions.length) % suggestions.length)
      return true
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault()
      // a task listed for an earlier query may not match this one: Enter waits for the fresh hits
      if (!(searchingTasks && suggestions[active]!.kind === 'task')) insert(suggestions[active]!)
      return true
    }
    return false
  }

  return {
    open,
    suggestions,
    activeIndex: active,
    setActiveIndex,
    update,
    insert,
    close,
    handleKeyDown,
    searchingTasks,
    /** "#" with nothing typed yet and tasks on offer: the popup can say how to find a task. */
    emptyTaskQuery: Boolean(taskWorkspaceId) && mentionState?.trigger === '#' && query === '',
  }
}

/**
 * Channels (or people) and tasks in one list of at most 10: tasks first when the query looks like an identifier
 * (`ENG-12`, `12`), the others first otherwise. A kind that has fewer hits leaves its room to the other.
 */
export function mixSuggestions(others: MentionSuggestion[], tasks: MentionSuggestion[], query: string): MentionSuggestion[] {
  if (tasks.length === 0) return others.slice(0, 10)
  const othersRoom = Math.max(SHARED_OTHERS, 10 - Math.min(tasks.length, SHARED_TASKS))
  const shownOthers = others.slice(0, othersRoom)
  const shownTasks = tasks.slice(0, 10 - shownOthers.length)
  return looksLikeTaskId(query) ? [...shownTasks, ...shownOthers] : [...shownOthers, ...shownTasks]
}
