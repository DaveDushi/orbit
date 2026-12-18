import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { Folder, NoteText } from 'reicon-react'
import { toast } from 'sonner'
import type { HuddleNotes } from '@orbit/api/generated/types.gen'
import { actionItemsOf } from '@orbit/api/huddleNotes'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { useCurrentUser } from '@/features/auth/api'
import { useOpenDm, useSendMessage } from '@/features/chat/api/mutations'
import { conversationPath } from '@/features/chat/chatRoutes'
import { useMembers } from '@/features/workspaces/api'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { renderMarkdownBlocks } from '@/lib/markdown'
import { useHuddleNotes } from './api'
import { huddleNotesPath, notesMinutes } from './notes'

const dateTime = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

/**
 * A "Huddle notes" message (`.ai/huddle-notes.md`) as a card: when and who, the agent's notes (collapsed after a few
 * lines), the transcript's page, the notes' folder in Drive (when the reader sees it), and "Create tasks" for the
 * action items. Notes the reader cannot load (deleted, or no
 * access any more) show the message's own text.
 */
export function HuddleNotesCard({ notesId, version, fallback }: { notesId: string; version: number | null; fallback: () => React.ReactNode }) {
  const workspaceId = useWorkspace().workspace.id
  const query = useHuddleNotes(workspaceId, notesId, version)
  const people = useMembers(workspaceId).data ?? []
  const [open, setOpen] = useState(false)
  const notes = query.data
  if (query.isError || (!notes && !query.isPending)) return <>{fallback()}</>
  const agent = people.find((person) => person.id === notes?.agent_user_id)?.name ?? 'The agent'
  const minutes = notes ? notesMinutes(notes) : null
  const summary = notes?.status === 'done' ? (notes.summary ?? '') : ''
  const lines = summary.split('\n').length
  return (
    <section data-slot="huddle-notes-card" aria-label="Huddle notes" className="mt-1 flex max-w-2xl flex-col gap-2 rounded-lg border p-3">
      <header className="flex items-center gap-2 text-[0.8125rem]">
        <NoteText size={18} className="shrink-0 text-primary" />
        <span className="font-medium">Huddle notes</span>
        {notes ? (
          <span className="min-w-0 truncate text-xs text-muted-foreground">
            {dateTime(notes.started_at)}
            {minutes ? ` · ${minutes} min` : ''} · {notes.people.length === 1 ? '1 person' : `${notes.people.length} people`}
          </span>
        ) : null}
      </header>
      {!notes ? (
        <Spinner />
      ) : notes.status === 'writing' || notes.status === 'live' ? (
        <p className="flex items-center gap-2 text-xs text-muted-foreground">
          <Spinner className="size-3" /> {notes.status === 'live' ? 'The huddle takes notes now.' : `${agent} is writing the notes…`}
        </p>
      ) : notes.status === 'done' ? (
        <div data-collapsed={!open && lines > 8 ? '' : undefined} className="text-[0.8125rem] leading-[1.5] wrap-anywhere text-foreground/85 data-collapsed:max-h-[12em] data-collapsed:overflow-hidden">
          {renderMarkdownBlocks(summary, `huddle-notes-${notes.id}`, [], { chat: true })}
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">{notes.status === 'empty' ? 'Nothing was transcribed.' : `No notes: ${notes.detail ?? 'the agent did not write them.'}`}</p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {notes?.status === 'done' && lines > 8 ? (
          <Button size="xs" variant="ghost" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? 'Show less' : 'Show all'}
          </Button>
        ) : null}
        <Button size="xs" variant="outline" render={<Link to={huddleNotesPath(notesId)} />} nativeButton={false}>
          Transcript
        </Button>
        {notes?.drive_file ? (
          <Button size="xs" variant="ghost" className="min-w-0" render={<Link to={notes.drive_file.folder_id ? `/drive/${notes.drive_file.folder_id}` : '/drive'} title={notes.drive_file.name} />} nativeButton={false}>
            <Folder size={14} />
            <span className="truncate">{['Saved to Drive', ...notes.drive_file.path].join(' › ')}</span>
          </Button>
        ) : null}
        {notes ? <CreateTasks notes={notes} /> : null}
      </div>
    </section>
  )
}

/**
 * Create tasks: the reader's own message to the agent that wrote the notes, in their DM with it, with the action
 * items. The agent creates them with its tools and asks before it writes, as always.
 */
function CreateTasks({ notes }: { notes: HuddleNotes }) {
  const user = useCurrentUser().data
  const openDm = useOpenDm()
  const { send } = useSendMessage()
  const navigate = useNavigate()
  const items = notes.status === 'done' && notes.summary ? actionItemsOf(notes.summary) : []
  if (items.length === 0 || !notes.agent_user_id || !user) return null
  const agentId = notes.agent_user_id
  return (
    <Button
      size="xs"
      variant="outline"
      disabled={openDm.isPending}
      onClick={() => {
        openDm.mutate([agentId], {
          onSuccess: (dm) => {
            const body = [`Create tasks for these action items of the huddle notes ${window.location.origin}${huddleNotesPath(notes.id)} (assign the owners, set the due dates):`, ...items.map((item) => `- ${item}`)].join('\n')
            send({ conversationId: dm.id, body })
            void navigate(conversationPath(dm.id))
          },
          onError: () => toast.error('The direct message with the agent could not be opened.'),
        })
      }}
    >
      Create tasks
    </Button>
  )
}
