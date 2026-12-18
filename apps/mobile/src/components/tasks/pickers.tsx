/**
 * The contents of the task sheets: each picker renders its rows into the one `Sheet` of its screen. Shared by the
 * task detail page and the New task dialog.
 */
import { driveFileKind } from '@orbit/api/drive'
import { useQuery } from '@tanstack/react-query'
import { router } from 'expo-router'
import { type ReactNode, useDeferredValue, useState } from 'react'
import { Platform, Pressable, View } from 'react-native'

import type { Person } from '../../data/chat'
import { driveChildren, driveNode, type DriveNode, searchNodes } from '../../data/drive'
import { keys } from '../../data/keys'
import type { TaskRecurrence, TaskRecurrenceBase } from '@orbit/api/generated/types.gen'
import { DEFAULT_RECURRENCE, MAX_RECURRENCE_INTERVAL, normalizeRecurrence, RECURRENCE_FREQUENCIES, RECURRENCE_WEEKDAYS, recurrenceUnit } from '@orbit/api/recurrence'

import { canIn } from '@orbit/api/permissions'
import type { LabelRecord, ProjectRecord, StatusRecord, TaskRecord } from '../../data/orbit'
import {
  cycleDates,
  cycleLabel,
  cyclesForPicker,
  cycleTiming,
  DEFAULT_DUE_TIME,
  dayAfter,
  dueOn,
  type DueRange,
  dueWeek,
  ESTIMATE_CHOICES,
  estimateLabel,
  fileSize,
  identifier,
  LABEL_PALETTE,
  labelChoices,
  nextLabelColor,
  PRIORITY_CHOICES,
  PRIORITY_LABEL,
  type Priority,
  progressLabel,
  projectLabels,
  sortMilestones,
  sourceValue,
  taskCandidates,
  timeOf,
  toggleId,
} from '../../data/tasks'
import { useCreateLabel, useTaskSearch } from '../../hooks/tasks'
import { useOrbit } from '../../orbit-context'
import { useCycles, useLabels, useMilestones, usePages, useProjects, useStatuses } from '../../queries'
import { useTheme } from '../../theme'
import { Avatar, Button, Icon, type IconName, Input, PriorityIcon, StatusIcon, Text } from '../../ui'
import { DayPicker } from './DayPicker'
import { SheetList, SheetNote, SheetRow, SheetSearch } from './Sheet'
import { ProjectMark } from '../../ui/ProjectMark'
import { KIND_ICONS } from '../drive/kindIcons'

export function PriorityChoices({ value, onSelect }: { value: string; onSelect: (priority: Priority) => void }) {
  return (
    <SheetList>
      {PRIORITY_CHOICES.map((priority) => (
        <SheetRow key={priority} label={PRIORITY_LABEL[priority]} leading={<PriorityIcon priority={priority} />} checked={priority === value} onPress={() => onSelect(priority)} />
      ))}
    </SheetList>
  )
}

export function StatusChoices({ statuses, value, onSelect }: { statuses: readonly StatusRecord[]; value: string | undefined; onSelect: (statusId: string) => void }) {
  return (
    <SheetList>
      {statuses.map((status) => (
        <SheetRow key={status.id} label={status.name} leading={<StatusIcon status={status} />} checked={status.id === value} onPress={() => onSelect(status.id)} />
      ))}
    </SheetList>
  )
}

/** Opens the project's milestones and cycles from an empty milestone or cycle picker. */
function SettingsLink({ projectId, onOpen }: { projectId: string; onOpen: () => void }) {
  return (
    <SheetRow
      label="Manage milestones and cycles"
      icon="settings"
      onPress={() => {
        onOpen()
        router.push(`/tasks/settings/${projectId}`)
      }}
    />
  )
}

/** The project's milestones in their order, with their progress, and No milestone. One tap picks and closes. */
export function MilestoneChoices({ projectId, value, onSelect, onOpenSettings }: { projectId: string; value: string | null; onSelect: (milestoneId: string | null) => void; /** Offers project settings when the list is empty (not in the New task dialog, which would lose its draft). */ onOpenSettings?: () => void }) {
  const { colors } = useTheme()
  const milestones = useMilestones(projectId)
  const rows = sortMilestones(milestones.data ?? [])
  return (
    <SheetList>
      {rows.map((milestone) => (
        <SheetRow
          key={milestone.id}
          label={milestone.name}
          subtitle={progressLabel(milestone)}
          leading={<Icon name="target" size={18} color={colors.mutedForeground} />}
          checked={milestone.id === value}
          onPress={() => onSelect(milestone.id)}
        />
      ))}
      {value ? <SheetRow label="No milestone" icon="close" onPress={() => onSelect(null)} /> : null}
      {milestones.isPending ? <SheetNote>Loading milestones…</SheetNote> : null}
      {milestones.isError ? <SheetNote tone="destructive">Could not load the milestones.</SheetNote> : null}
      {milestones.isSuccess && rows.length === 0 ? (
        <>
          <SheetNote>This project has no milestones yet. Add them in the project settings.</SheetNote>
          {onOpenSettings ? <SettingsLink projectId={projectId} onOpen={onOpenSettings} /> : null}
        </>
      ) : null}
    </SheetList>
  )
}

/** The project's cycles, the current one first and marked, then the upcoming and past ones, and No cycle. */
export function CycleChoices({ projectId, value, onSelect, onOpenSettings }: { projectId: string; value: string | null; onSelect: (cycleId: string | null) => void; onOpenSettings?: () => void }) {
  const { colors } = useTheme()
  const cycles = useCycles(projectId)
  const now = new Date()
  const rows = cyclesForPicker(cycles.data ?? [], now)
  return (
    <SheetList>
      {rows.map((cycle) => {
        const timing = cycleTiming(cycle, now)
        return (
          <SheetRow
            key={cycle.id}
            label={timing === 'current' ? `${cycleLabel(cycle)} · Current` : cycleLabel(cycle)}
            subtitle={timing === 'past' ? `${cycleDates(cycle)} · Ended` : cycleDates(cycle)}
            leading={<Icon name="refresh" size={18} color={timing === 'current' ? colors.primary : colors.mutedForeground} />}
            checked={cycle.id === value}
            onPress={() => onSelect(cycle.id)}
          />
        )
      })}
      {value ? <SheetRow label="No cycle" icon="close" onPress={() => onSelect(null)} /> : null}
      {cycles.isPending ? <SheetNote>Loading cycles…</SheetNote> : null}
      {cycles.isError ? <SheetNote tone="destructive">Could not load the cycles.</SheetNote> : null}
      {cycles.isSuccess && rows.length === 0 ? (
        <>
          <SheetNote>This project has no cycles yet. Add them in the project settings.</SheetNote>
          {onOpenSettings ? <SettingsLink projectId={projectId} onOpen={onOpenSettings} /> : null}
        </>
      ) : null}
    </SheetList>
  )
}

/** The estimate points, a value set elsewhere (an import's 4) at the top, and No estimate. */
export function EstimateChoices({ value, onSelect }: { value: number | null; onSelect: (estimate: number | null) => void }) {
  const choices = value !== null && !ESTIMATE_CHOICES.includes(value) ? [value, ...ESTIMATE_CHOICES] : ESTIMATE_CHOICES
  return (
    <SheetList>
      {choices.map((points) => (
        <SheetRow key={points} label={estimateLabel(points)} icon="chart" checked={points === value} onPress={() => onSelect(points)} />
      ))}
      {value !== null ? <SheetRow label="No estimate" icon="close" onPress={() => onSelect(null)} /> : null}
    </SheetList>
  )
}

/** The workspace members with a check each: every tap changes the assignees and the sheet stays open. An agent you may not
 * use shows only while it is assigned (to take it off). */
export function PeopleChoices({ people, value, onChange }: { people: readonly Person[]; value: readonly string[]; onChange: (ids: string[]) => void }) {
  const [query, setQuery] = useState('')
  const needle = query.trim().toLowerCase()
  const shown = people.filter((person) => (!person.unavailable || value.includes(person.id)) && (!needle || person.name.toLowerCase().includes(needle)))
  return (
    <>
      <SheetSearch value={query} onChange={setQuery} placeholder="Change assignees…" />
      <SheetList>
        {shown.map((person) => (
          <SheetRow key={person.id} label={person.name} leading={<Avatar id={person.id} name={person.name} size={20} />} checked={value.includes(person.id)} onPress={() => onChange(toggleId(value, person.id))} />
        ))}
        {shown.length === 0 ? <SheetNote>No members match.</SheetNote> : null}
      </SheetList>
    </>
  )
}

/**
 * The project's labels with a check each, like the web's label picker: the labels the task had when the sheet
 * opened come first, a name no label has becomes a "Create" row with the palette under it (preset to the colour
 * the project uses least), and the new label is added at once. Creating needs `projects.manage` in the project; without
 * it the sheet only picks existing labels.
 */
export function LabelChoices({ projectId, value, onChange }: { projectId: string; value: readonly string[]; onChange: (ids: string[]) => void }) {
  const { colors } = useTheme()
  const labels = useLabels()
  const create = useCreateLabel()
  const { workspace } = useOrbit()
  const canCreate = canIn(workspace, 'projects.manage', projectId)
  const [pinned] = useState(value)
  const [query, setQuery] = useState('')
  const [picked, setPicked] = useState<string>()
  const all = labels.data ?? []
  const choices = labelChoices(all, projectId, query, pinned)
  const rows = choices.rows
  const name = canCreate ? choices.create : null
  const color = picked ?? nextLabelColor(projectLabels(all, projectId))
  const own = projectLabels(all, projectId)
  const toggle = (id: string) => {
    if (!create.isPending) onChange(toggleId(value, id))
  }
  const add = () => {
    if (!name || create.isPending) return
    create.mutate(
      { projectId, name, color },
      {
        onSuccess: (label) => {
          onChange(value.includes(label.id) ? [...value] : [...value, label.id])
          setQuery('')
          setPicked(undefined)
        },
      },
    )
  }
  return (
    <>
      <SheetSearch value={query} onChange={setQuery} placeholder={own.length > 0 || !canCreate ? 'Change labels…' : 'New label name…'} />
      <SheetList>
        {rows.map((label) => (
          <SheetRow key={label.id} label={label.name} leading={<Dot color={label.color} />} checked={value.includes(label.id)} onPress={() => toggle(label.id)} />
        ))}
        {name ? (
          <>
            <SheetRow label={`${create.isPending ? 'Creating' : 'Create'} “${name}”`} leading={<Icon name="plus" size={18} color={colors.mutedForeground} />} onPress={add} />
            <Swatches value={color} onChange={setPicked} />
          </>
        ) : null}
        {own.length === 0 && !query.trim() ? <SheetNote>{canCreate ? 'This project has no labels yet. Type a name to create one.' : 'This project has no labels yet.'}</SheetNote> : null}
        {query.trim() && rows.length === 0 && !name ? <SheetNote>No labels match.</SheetNote> : null}
        {create.isError ? <SheetNote tone="destructive">The label could not be created. Try again.</SheetNote> : null}
      </SheetList>
    </>
  )
}

/** The label palette as round swatches; the chosen one wears a ring in its own colour. */
export function Swatches({ value, onChange, label = 'Label color', className = 'px-4 pt-1 pb-3' }: { value: string; onChange: (color: string) => void; label?: string; className?: string }) {
  return (
    <View accessibilityRole="radiogroup" accessibilityLabel={label} className={`flex-row flex-wrap gap-2.5 ${className}`}>
      {LABEL_PALETTE.map((swatch) => {
        const checked = swatch.color === value
        return (
          <Pressable
            key={swatch.color}
            accessibilityRole="radio"
            accessibilityLabel={swatch.name}
            accessibilityState={{ checked }}
            hitSlop={4}
            onPress={() => onChange(swatch.color)}
            className="size-6.5 rounded-full items-center justify-center border-[1.5px]" style={{ borderColor: checked ? swatch.color : 'transparent' }}
          >
            <View className="size-4.5 rounded-full" style={{ backgroundColor: swatch.color }} />
          </Pressable>
        )
      })}
    </View>
  )
}

/**
 * Another task to pick (parent, relation, duplicate target): recently updated tasks, or the server search as the
 * user types. `excludeDuplicates` leaves out tasks that are duplicates themselves.
 */
export function TaskChoices({ excludeIds, excludeDuplicates = false, onSelect }: { excludeIds: readonly string[]; excludeDuplicates?: boolean; onSelect: (task: TaskRecord) => void }) {
  const [query, setQuery] = useState('')
  const search = useTaskSearch(query, true)
  const projects = useProjects()
  const statuses = useStatuses()
  const duplicateStatusIds = excludeDuplicates ? (statuses.data ?? []).filter((status) => status.category === 'duplicate').map((status) => status.id) : undefined
  const candidates = taskCandidates(search.data ?? [], projects.data ?? [], { query, excludeIds, duplicateStatusIds })
  return (
    <>
      <SheetSearch value={query} onChange={setQuery} placeholder="Search tasks…" autoFocus={Platform.OS !== 'web'} />
      <SheetList>
        {candidates.map((task) => (
          <SheetRow
            key={task.id}
            label={task.title || 'Untitled'}
            subtitle={`${identifier(task, projects.data ?? [])} · ${projects.data?.find((project) => project.id === task.project_id)?.name ?? ''}`}
            leading={<StatusIcon status={statuses.data?.find((status) => status.id === task.status_id)} />}
            onPress={() => onSelect(task)}
          />
        ))}
        {candidates.length === 0 ? <SheetNote>{search.isFetching || search.isPending ? 'Searching…' : search.isError ? 'Could not search the tasks.' : 'No matching tasks'}</SheetNote> : null}
      </SheetList>
    </>
  )
}

/** "Add doc": the Docs pages the member sees (the page tree), filtered by title; pages the task links are left out. */
export function DocChoices({ excludeIds, onSelect }: { excludeIds: readonly string[]; onSelect: (pageId: string) => void }) {
  const { colors } = useTheme()
  const [query, setQuery] = useState('')
  const pages = usePages()
  const wanted = query.trim().toLowerCase()
  const candidates = (pages.data ?? []).filter((page) => !excludeIds.includes(page.id) && (!wanted || (page.title || 'Untitled').toLowerCase().includes(wanted)))
  return (
    <>
      <SheetSearch value={query} onChange={setQuery} placeholder="Search pages…" autoFocus={Platform.OS !== 'web'} />
      <SheetList>
        {candidates.map((page) => (
          <SheetRow
            key={page.id}
            label={page.title || 'Untitled'}
            subtitle={page.teamspace_id ? undefined : 'Private'}
            leading={page.icon ? <Text className="text-[16px]">{page.icon}</Text> : <Icon name="docs" size={18} color={colors.mutedForeground} />}
            onPress={() => onSelect(page.id)}
          />
        ))}
        {candidates.length === 0 ? <SheetNote>{pages.isPending ? 'Loading…' : pages.isError ? 'Could not load the pages.' : 'No pages found'}</SheetNote> : null}
      </SheetList>
    </>
  )
}

/**
 * "Link from Drive": walk the Drive's folders or search all of it, and pick a file, or the open folder. Items the task
 * links already carry a check and are not picked again.
 */
export function DriveChoices({ linkedIds, onSelect }: { linkedIds: readonly string[]; onSelect: (node: DriveNode) => void }) {
  const { colors } = useTheme()
  const { client, workspaceId } = useOrbit()
  const [query, setQuery] = useState('')
  const [folderId, setFolderId] = useState<string | null>(null)
  const wanted = useDeferredValue(query.trim())
  const children = useQuery({ queryKey: [...keys.driveChildren(workspaceId, folderId), 'name', 'asc'], queryFn: () => driveChildren(client, workspaceId, folderId) })
  const found = useQuery({ queryKey: [...keys.drive(workspaceId), 'search', wanted], queryFn: () => searchNodes(client, workspaceId, wanted), enabled: wanted.length > 0 })
  const folder = useQuery({ queryKey: keys.driveNode(workspaceId, folderId ?? ''), queryFn: () => driveNode(client, workspaceId, folderId ?? ''), enabled: folderId !== null })
  const active = wanted ? found : children
  const rows = wanted ? (found.data ?? []).map((entry) => ({ node: entry.node, where: entry.folder_path || 'Drive' })) : (children.data ?? []).map((node) => ({ node, where: '' }))
  const pick = (node: DriveNode) => {
    if (!linkedIds.includes(node.id)) onSelect(node)
  }
  const open = folder.data?.node
  return (
    <>
      <SheetSearch value={query} onChange={setQuery} placeholder="Search Drive…" autoFocus={Platform.OS !== 'web'} />
      <SheetList>
        {!wanted && folderId !== null ? <SheetRow label="Back" icon="back" onPress={() => setFolderId(open?.parent_id ?? null)} /> : null}
        {!wanted && open ? <SheetRow label={`Link folder “${open.name}”`} icon="folderOpen" checked={linkedIds.includes(open.id)} onPress={() => pick(open)} /> : null}
        {rows.map(({ node, where }) => (
          <SheetRow
            key={node.id}
            label={node.name}
            subtitle={[where, node.kind === 'folder' ? 'Folder' : fileSize(node.size ?? 0)].filter(Boolean).join(' · ')}
            leading={<Icon name={KIND_ICONS[driveFileKind(node)]} size={18} color={node.kind === 'folder' ? colors.primary : colors.mutedForeground} />}
            checked={linkedIds.includes(node.id)}
            onPress={() => {
              if (node.kind === 'file') return pick(node)
              setQuery('')
              setFolderId(node.id)
            }}
          />
        ))}
        {rows.length === 0 ? <SheetNote>{active.isPending ? 'Loading…' : active.isError ? 'Could not load Drive.' : wanted ? 'Nothing found' : 'This folder is empty'}</SheetNote> : null}
      </SheetList>
    </>
  )
}

/**
 * The due date at phone size: Today, Tomorrow, the web's This week / Next week shortcuts, a day from the system
 * calendar, and No due date. A pick keeps the time the task had (else 09:00) and closes the sheet.
 */
export function DueDateChoices({ dueAt, onChange }: { dueAt: string | null | undefined; onChange: (due: DueRange | null) => void }) {
  const [picking, setPicking] = useState(false)
  const time = dueAt ? timeOf(new Date(dueAt)) : DEFAULT_DUE_TIME
  const now = new Date()
  const rows: { key: string; label: string; icon: IconName; due: () => DueRange }[] = [
    { key: 'today', label: 'Today', icon: 'calendar', due: () => dueOn(dayAfter(now, 0), time) },
    { key: 'tomorrow', label: 'Tomorrow', icon: 'calendar', due: () => dueOn(dayAfter(now, 1), time) },
    { key: 'week', label: 'This week', icon: 'calendarTick', due: () => dueWeek(0, time, now) },
    { key: 'next', label: 'Next week', icon: 'calendarTick', due: () => dueWeek(1, time, now) },
  ]
  return (
    <SheetList>
      {rows.map((row) => (
        <SheetRow key={row.key} label={row.label} icon={row.icon} onPress={() => onChange(row.due())} />
      ))}
      <SheetRow label="Pick a date…" icon="calendar" checked={picking} onPress={() => setPicking((value) => !value)} />
      {picking ? <DayPicker value={dueAt ? new Date(dueAt) : now} onPick={(day) => onChange(dueOn(day, time))} onCancel={() => setPicking(false)} /> : null}
      {dueAt ? <SheetRow label="No due date" icon="close" onPress={() => onChange(null)} /> : null}
    </SheetList>
  )
}

/** The source URL form of the web's "Add source" popover: Save sets it, an empty field (or Remove) clears it. */
export function SourceForm({ value, onSave }: { value: string | null | undefined; onSave: (url: string | null) => void }) {
  const [draft, setDraft] = useState(value ?? '')
  return (
    <View className="px-4 pb-2 gap-3">
      <Input
        label="Source URL"
        value={draft}
        onChangeText={setDraft}
        placeholder="https://..."
        keyboardType="url"
        autoCapitalize="none"
        autoCorrect={false}
        autoFocus
        returnKeyType="done"
        onSubmitEditing={() => onSave(sourceValue(draft))}
      />
      <View className="flex-row justify-end gap-2">
        {value ? <Button label="Remove" variant="ghost" onPress={() => onSave(null)} /> : null}
        <Button label="Save" onPress={() => onSave(sourceValue(draft))} />
      </View>
    </View>
  )
}

/**
 * The web's Repeat popover: every N days, weeks, months or years, the weekdays of a weekly rule counted from the due
 * date, and whether the next date counts from the due date or from completion. Save sends it; Stop repeating removes it.
 */
export function RecurrenceForm({ value, onSave }: { value: TaskRecurrence | null | undefined; onSave: (rule: TaskRecurrence | null) => void }) {
  const [draft, setDraft] = useState<TaskRecurrence>(value ?? DEFAULT_RECURRENCE)
  const [intervalText, setIntervalText] = useState(String(draft.interval))
  const update = (changes: Partial<TaskRecurrence>) => setDraft((current) => normalizeRecurrence({ ...current, ...changes }))
  const showsWeekdays = draft.frequency === 'weekly' && draft.base === 'due'
  return (
    <View className="px-4 pb-2 gap-4">
      <View className="flex-row items-end gap-2">
        <View className="w-20">
          <Input
            label="Every"
            keyboardType="number-pad"
            value={intervalText}
            maxLength={String(MAX_RECURRENCE_INTERVAL).length}
            onChangeText={(text) => {
              setIntervalText(text)
              const count = Number(text)
              if (Number.isInteger(count) && count >= 1) update({ interval: count })
            }}
            onBlur={() => setIntervalText(String(draft.interval))}
          />
        </View>
        <Toggles
          label="Frequency"
          options={RECURRENCE_FREQUENCIES.map((frequency) => ({ value: frequency, label: recurrenceUnit(frequency, draft.interval) }))}
          selected={[draft.frequency]}
          onToggle={(frequency) => update({ frequency })}
        />
      </View>
      {showsWeekdays ? (
        <Toggles
          label="On"
          options={RECURRENCE_WEEKDAYS.map((day) => ({ value: day.value, label: day.letter, accessibilityLabel: day.label }))}
          selected={draft.weekdays}
          onToggle={(day) => update({ weekdays: draft.weekdays.includes(day) ? draft.weekdays.filter((item) => item !== day) : [...draft.weekdays, day] })}
        />
      ) : null}
      <Toggles<TaskRecurrenceBase>
        label="Next date from"
        options={[
          { value: 'due', label: 'Due date' },
          { value: 'completion', label: 'Completion date' },
        ]}
        selected={[draft.base]}
        onToggle={(base) => update({ base })}
      />
      <Text className="text-[12px] leading-[17px] text-muted-foreground">
        Due date: a fixed calendar, such as every Monday. Completing late skips the missed dates. Completion date: the next due date counts from the day you complete the task.
      </Text>
      <View className="flex-row justify-end gap-2">
        {value ? <Button label="Stop repeating" variant="ghost" onPress={() => onSave(null)} /> : null}
        <Button label={value ? 'Save' : 'Repeat'} onPress={() => onSave(draft)} />
      </View>
    </View>
  )
}

/** A row of toggle buttons (the web's toggle groups). */
function Toggles<V extends string>({ label, options, selected, onToggle }: { label: string; options: readonly { value: V; label: string; accessibilityLabel?: string }[]; selected: readonly V[]; onToggle: (value: V) => void }) {
  return (
    <View className="gap-1.5 flex-1">
      <Text className="font-noto-medium text-[12px] text-muted-foreground">{label}</Text>
      <View accessibilityRole="radiogroup" accessibilityLabel={label} className="flex-row flex-wrap gap-1">
        {options.map((option) => {
          const on = selected.includes(option.value)
          return (
            <Pressable
              key={option.value}
              accessibilityRole="button"
              accessibilityLabel={option.accessibilityLabel ?? option.label}
              accessibilityState={{ selected: on }}
              onPress={() => onToggle(option.value)}
              className={`h-8 min-w-8 px-2.5 items-center justify-center rounded-md border ${on ? 'bg-primary border-primary' : 'border-border active:bg-muted'}`}
            >
              <Text className={`text-[13px] ${on ? 'text-primary-foreground' : 'text-foreground'}`}>{option.label}</Text>
            </Pressable>
          )
        })}
      </View>
    </View>
  )
}

/** The projects the task can move to (the web's "Move to project"); the current one has a check. */
export function ProjectChoices({ value, onSelect }: { value: string; onSelect: (project: ProjectRecord) => void }) {
  const projects = useProjects()
  return (
    <SheetList>
      {(projects.data ?? []).map((project) => (
        <SheetRow key={project.id} label={project.name} leading={<ProjectMark project={project} />} checked={project.id === value} onPress={() => onSelect(project)} />
      ))}
    </SheetList>
  )
}

/** Rows that each run an action (the web's dropdown menus). */
export function MenuChoices<K extends string>({ items, onSelect }: { items: readonly { key: K; label: string; icon?: IconName }[]; onSelect: (key: K) => void }) {
  return (
    <SheetList>
      {items.map((item) => (
        <SheetRow key={item.key} label={item.label} icon={item.icon} onPress={() => onSelect(item.key)} />
      ))}
    </SheetList>
  )
}

export function Dot({ color, size = 8 }: { color: string; size?: number }) {
  return <View className="rounded-full" style={{ width: size, height: size, backgroundColor: color }} />
}

/** A label: the round outline pill with its colour dot, as on the web. */
export function LabelPill({ label, children }: { label: Pick<LabelRecord, 'name' | 'color'>; children?: ReactNode }) {
  return (
    <View className="h-5 max-w-full flex-row items-center gap-1 px-2 rounded-full border border-input bg-input/30">
      <Dot color={label.color} size={6} />
      {/* shrinks so a long name ends in an ellipsis instead of leaving the screen */}
      <Text numberOfLines={1} className="shrink font-noto-medium text-[12px] leading-[16px]">
        {label.name}
      </Text>
      {children}
    </View>
  )
}
