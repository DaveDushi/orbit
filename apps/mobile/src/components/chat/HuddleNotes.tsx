import type { ActiveCall } from '@orbit/api/huddleStore'
import { actionItemsOf, NOTES_CONSENT } from '@orbit/api/huddleNotes'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { router } from 'expo-router'
import { Alert, View } from 'react-native'

import { openDm } from '../../data/chat-api'
import { getHuddleNotes, getNotesDraft, saveNotesDraft, startHuddleNotes, stopHuddleNotes } from '../../data/huddles'
import { newNonce } from '../../data/chat'
import { sendMessage } from '../../data/orbit'
import { notesRecorderAvailable, setVoiceIncluded, useNotesLocal } from '../../huddle-notes'
import { useOrbit } from '../../orbit-context'
import { usePeople } from '../../queries'
import { Button, Input, LabelTip, Text } from '../../ui'
import { Toggle } from '../settings/Shell'
import { FormSheet } from './Sheet'

/**
 * Huddle notes in the iPhone's huddle bar (`.ai/huddle-notes.md`), as on the web: start them after the text about
 * them, and while they are on a sheet with who started them, "Include my voice" (off by default on the iPhone), the
 * person's own rough notes, and Stop.
 */

/** Asks before notes start, then starts them. */
export function askToStartNotes(start: () => Promise<void>) {
  Alert.alert('Take notes of this huddle?', NOTES_CONSENT, [
    { text: 'Cancel', style: 'cancel' },
    {
      text: 'Start notes',
      onPress: () => void start().catch((error: unknown) => Alert.alert('Notes could not start', error instanceof Error ? error.message : '')),
    },
  ])
}

export async function startNotes(client: Parameters<typeof startHuddleNotes>[0], active: ActiveCall) {
  const { huddle, participantId } = active.state
  if (huddle && participantId) await startHuddleNotes(client, active.workspaceId, huddle.id, participantId)
}

export function NotesSheet({ active, onClose }: { active: ActiveCall; onClose: () => void }) {
  const { client, user } = useOrbit()
  const people = usePeople()
  const { included, gaps } = useNotesLocal()
  const [busy, setBusy] = useState(false)
  const { huddle, participantId } = active.state
  const notes = huddle?.notes
  const draft = useQuery({ queryKey: ['huddle-notes', active.workspaceId, notes?.id, 'draft'], queryFn: () => getNotesDraft(client, active.workspaceId, notes!.id), enabled: Boolean(notes), staleTime: Infinity })
  const [text, setText] = useState<string | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const pending = useRef<string | null>(null)
  const flush = () => {
    clearTimeout(timer.current)
    const body = pending.current
    pending.current = null
    if (body !== null && notes) void saveNotesDraft(client, active.workspaceId, notes.id, body).catch(() => {})
  }
  useEffect(() => flush, [notes?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  if (!huddle || !notes || !participantId) return null
  const starter = notes.started_by === user.id ? 'you' : (people.find((person) => person.id === notes.started_by)?.name ?? 'somebody')
  return (
    <FormSheet
      visible
      title="Huddle notes"
      description={`Notes started by ${starter}. After the huddle, an agent writes them into the conversation.`}
      submitLabel={busy ? 'Stopping…' : 'Stop notes'}
      busy={busy}
      onSubmit={() => {
        setBusy(true)
        flush()
        void stopHuddleNotes(client, active.workspaceId, huddle.id, participantId)
          .then(onClose, () => Alert.alert('Notes could not stop'))
          .finally(() => setBusy(false))
      }}
      onClose={() => {
        flush()
        onClose()
      }}
    >
      <View className="gap-4">
        <View className="flex-row items-center gap-3">
          <View className="flex-1">
            <LabelTip label="Include my voice" text="Your microphone is recorded in short pieces and turned into text on the Orbit server; no audio is kept. On the iPhone this is off until you turn it on." />
          </View>
          <Toggle label="Include my voice" value={included} disabled={!notesRecorderAvailable()} onChange={setVoiceIncluded} />
        </View>
        {!notesRecorderAvailable() ? <Text className="text-[13px] leading-[18px] text-muted-foreground">Update the app to include your voice.</Text> : null}
        {gaps > 0 ? <Text className="text-[13px] leading-[18px] text-muted-foreground">{gaps === 1 ? 'One piece of what you said did not reach the notes.' : `${gaps} pieces of what you said did not reach the notes.`}</Text> : null}
        <Input
          label="Your notes"
          help={notes.started_by === user.id ? 'Only you see them. You started the notes: the agent uses yours as the frame of its notes.' : 'Only you see them.'}
          multiline
          placeholder="Points to remember…"
          value={text ?? draft.data?.body ?? ''}
          onChangeText={(value) => {
            setText(value)
            pending.current = value
            clearTimeout(timer.current)
            timer.current = setTimeout(flush, 800)
          }}
          onBlur={flush}
        />
      </View>
    </FormSheet>
  )
}

/**
 * Under a "Huddle notes" message (its text is the agent's notes): the transcript in a sheet, the notes' folder in
 * Drive (when the person sees it), and "Create tasks", which sends the person's own message with the action items to
 * the agent that wrote the notes, in their DM with it. `version` (the message's `edited_at`) loads the notes again after
 * the server changed the message (the notes, then their Drive link).
 */
export function NotesActions({ notesId, version }: { notesId: string; version: string | null }) {
  const { client, workspaceId } = useOrbit()
  const people = usePeople()
  const [open, setOpen] = useState(false)
  const notes = useQuery({ queryKey: ['huddle-notes', workspaceId, notesId, version], queryFn: () => getHuddleNotes(client, workspaceId, notesId), retry: false })
  const data = notes.data
  if (!data) return null
  const items = data.status === 'done' && data.summary ? actionItemsOf(data.summary) : []
  const name = (userId: string | null) => people.find((person) => person.id === userId)?.name ?? 'Someone'
  const createTasks = async () => {
    if (!data.agent_user_id) return
    try {
      const dm = await openDm(client, workspaceId, [data.agent_user_id])
      const body = [`Create tasks for these action items of the huddle notes ${notesId} (assign the owners, set the due dates):`, ...items.map((item) => `- ${item}`)].join('\n')
      await sendMessage(client, workspaceId, dm.result.id, body, newNonce())
      router.push(`/chat/${dm.result.id}`)
    } catch {
      Alert.alert('The direct message with the agent could not be opened.')
    }
  }
  return (
    <View className="flex-row flex-wrap gap-2 pt-1">
      <Button label="Transcript" size="sm" variant="outline" onPress={() => setOpen(true)} />
      {data.drive_file ? (
        <Button
          label={['Drive', ...data.drive_file.path].join(' › ')}
          icon="folder"
          size="sm"
          variant="ghost"
          onPress={() => router.push(data.drive_file?.folder_id ? `/drive/${data.drive_file.folder_id}` : '/drive')}
        />
      ) : null}
      {items.length > 0 && data.agent_user_id ? <Button label="Create tasks" size="sm" variant="outline" onPress={() => void createTasks()} /> : null}
      {open ? (
        <FormSheet visible title="Transcript" description={`People: ${data.people.map(name).join(', ')}`} onClose={() => setOpen(false)}>
          <View className="gap-2">
            {(data.segments ?? []).length === 0 ? <Text className="text-[13px] text-muted-foreground">No words were transcribed.</Text> : null}
            {(data.segments ?? []).map((segment) => (
              <Text key={segment.id} className="text-[14px] leading-[20px]">
                <Text className="font-noto-medium text-[14px]">{name(segment.user_id)}: </Text>
                {segment.text}
              </Text>
            ))}
          </View>
        </FormSheet>
      ) : null}
    </View>
  )
}
