import { Link, useParams } from 'react-router'
import { NoteText } from 'reicon-react'
import { Pane, PaneHeader, PaneTitle } from '@/components/common/Pane'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { conversationPath } from '@/features/chat/chatRoutes'
import { useMembers } from '@/features/workspaces/api'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { renderMarkdownBlocks } from '@/lib/markdown'
import { useHuddleNotes } from './api'
import { notesMinutes } from './notes'

const time = (iso: string) => new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' })

/** `/chat/huddle-notes/:notesId`: huddle notes with their whole transcript (`.ai/huddle-notes.md`). */
export function HuddleNotesPage() {
  const { notesId = '' } = useParams()
  const workspaceId = useWorkspace().workspace.id
  const query = useHuddleNotes(workspaceId, notesId)
  const people = useMembers(workspaceId).data ?? []
  const name = (userId: string | null) => people.find((person) => person.id === userId)?.name ?? 'Someone'
  const notes = query.data
  const minutes = notes ? notesMinutes(notes) : null
  return (
    <Pane aria-label="Huddle notes">
      <PaneHeader>
        <NoteText size={18} className="text-primary" />
        <PaneTitle render={<h1 />}>Huddle notes</PaneTitle>
        {notes ? (
          <span className="truncate text-xs text-muted-foreground">
            {new Date(notes.started_at).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}
            {minutes ? ` · ${minutes} min` : ''}
          </span>
        ) : null}
        {notes ? (
          <Button size="sm" variant="ghost" className="ml-auto" render={<Link to={conversationPath(notes.conversation_id)} />} nativeButton={false}>
            Conversation
          </Button>
        ) : null}
      </PaneHeader>
      <div className="min-h-0 flex-1 overflow-y-auto p-4">
        {query.isPending ? (
          <Spinner />
        ) : !notes ? (
          <p className="text-[0.8125rem] text-muted-foreground">These notes are not available.</p>
        ) : (
          <div className="mx-auto flex max-w-3xl flex-col gap-6">
            <section aria-label="Notes" className="text-[0.8125rem] leading-[1.5] text-foreground/85">
              {notes.status === 'done' && notes.summary ? (
                renderMarkdownBlocks(notes.summary, `notes-${notes.id}`, [], { chat: true })
              ) : (
                <p className="text-muted-foreground">
                  {notes.status === 'writing' ? 'The agent is writing the notes…' : notes.status === 'live' ? 'The huddle takes notes now.' : notes.status === 'empty' ? 'Nothing was transcribed.' : `No notes: ${notes.detail ?? 'the agent did not write them.'}`}
                </p>
              )}
            </section>
            <section aria-label="Transcript" className="flex flex-col gap-2">
              <h2 className="text-[0.8125rem] font-semibold">Transcript</h2>
              <p className="text-xs text-muted-foreground">People: {notes.people.map(name).join(', ') || '—'}</p>
              {(notes.segments ?? []).length === 0 ? <p className="text-xs text-muted-foreground">No words were transcribed.</p> : null}
              <ol className="flex flex-col gap-1.5">
                {(notes.segments ?? []).map((segment) => (
                  <li key={segment.id} className="grid grid-cols-[5rem_8rem_1fr] gap-2 text-[0.8125rem] leading-[1.25rem] max-md:grid-cols-[4.5rem_1fr]">
                    <span className="text-xs tabular-nums text-muted-foreground">{time(segment.started_at)}</span>
                    <span className="truncate font-medium max-md:col-start-2">{name(segment.user_id)}</span>
                    <span className="wrap-anywhere text-foreground/85 max-md:col-span-2">{segment.text}</span>
                  </li>
                ))}
              </ol>
            </section>
          </div>
        )}
      </div>
    </Pane>
  )
}
