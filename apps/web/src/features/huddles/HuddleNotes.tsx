import { useEffect, useRef, useState } from 'react'
import { NoteText } from 'reicon-react'
import { cn } from 'cn'
import { toast } from 'sonner'
import { NOTES_CONSENT } from '@orbit/api/huddleNotes'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { Tip } from '@/components/common/Tip'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useCurrentUser } from '@/features/auth/api'
import type { User } from '@/features/workspaces/models'
import { saveHuddleNotesDraft, startHuddleNotes, stopHuddleNotes, useHuddleNotesDraft } from './api'
import type { ActiveCall } from './call'
import { acceptNotes, setNotesPaused, useNotesLocal } from './notes'

/**
 * Huddle notes in the huddle bar (`.ai/huddle-notes.md`): the Notes button, the "Notes on" mark that everybody in the
 * huddle sees, the first-time text about notes, and the panel with the person's own switch and rough notes.
 */

const failed = (error: unknown, fallback: string) => toast.error(error instanceof ApiProblem ? error.detail : fallback)

/** "Notes on" in the bar's header. */
export function NotesMark({ active }: { active: ActiveCall }) {
  const { paused } = useNotesLocal()
  if (!active.state.huddle?.notes) return null
  return (
    <span data-slot="huddle-notes-on" className="flex shrink-0 items-center gap-1 rounded-full bg-primary/15 px-2 py-0.5 text-xs font-medium text-primary">
      <span className="size-1.5 rounded-full bg-primary" aria-hidden="true" />
      {paused ? 'Notes on · yours paused' : 'Notes on'}
    </span>
  )
}

/** The Notes button: starts notes (after the text about them), or opens the panel while they are on. */
export function NotesButton({ active, open, onOpen }: { active: ActiveCall; open: boolean; onOpen: (open: boolean) => void }) {
  const [asking, setAsking] = useState(false)
  const [starting, setStarting] = useState(false)
  const { huddle, participantId } = active.state
  const on = Boolean(huddle?.notes)
  const start = async () => {
    if (!huddle || !participantId) return
    setStarting(true)
    try {
      acceptNotes()
      await startHuddleNotes(active.workspaceId, huddle.id, participantId)
      onOpen(true)
      setAsking(false)
    } catch (error) {
      failed(error, 'Notes could not start.')
    } finally {
      setStarting(false)
    }
  }
  const label = on ? (open ? 'Hide the notes' : 'Notes') : 'Take notes'
  return (
    <>
      <Tip label={label} side="top">
        <Button type="button" variant={on ? 'secondary' : 'ghost'} size="icon" aria-label={label} aria-pressed={on ? open : undefined} className={cn(!on && 'text-muted-foreground')} onClick={() => (on ? onOpen(!open) : setAsking(true))}>
          <NoteText size={20} />
        </Button>
      </Tip>
      {asking ? (
        <Dialog open onOpenChange={(next) => !next && setAsking(false)}>
          <DialogContent className="sm:max-w-md">
            <DialogHeader>
              <DialogTitle>Take notes of this huddle?</DialogTitle>
              <DialogDescription>{NOTES_CONSENT}</DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="ghost" onClick={() => setAsking(false)}>
                Cancel
              </Button>
              <Button disabled={starting} onClick={() => void start()}>
                {starting ? 'Starting…' : 'Start notes'}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  )
}

/** The first time a person is in a huddle with notes on: what that means, and their own switch. */
export function NotesNotice({ active }: { active: ActiveCall }) {
  const { consented } = useNotesLocal()
  if (!active.state.huddle?.notes || consented) return null
  return (
    <div role="alert" data-slot="huddle-notes-notice" className="flex flex-col gap-2 rounded-lg bg-secondary/60 p-2 text-xs leading-[1.125rem]">
      <p>{NOTES_CONSENT}</p>
      <div className="flex justify-end gap-2">
        <Button
          size="xs"
          variant="ghost"
          onClick={() => {
            setNotesPaused(true)
            acceptNotes()
          }}
        >
          Pause mine
        </Button>
        <Button size="xs" onClick={acceptNotes}>
          OK
        </Button>
      </div>
    </div>
  )
}

/** While notes are on: who started them, the person's own switch, their rough notes, and Stop. */
export function NotesPanel({ active, people }: { active: ActiveCall; people: readonly User[] }) {
  const { paused, gaps } = useNotesLocal()
  const user = useCurrentUser().data
  const [stopping, setStopping] = useState(false)
  const { huddle, participantId } = active.state
  const notes = huddle?.notes
  if (!huddle || !notes || !participantId) return null
  const starter = notes.started_by === user?.id ? 'you' : (people.find((person) => person.id === notes.started_by)?.name ?? 'somebody')
  const stop = async () => {
    setStopping(true)
    try {
      await stopHuddleNotes(active.workspaceId, huddle.id, participantId)
      toast('Notes stopped. The agent writes them now and posts them in the conversation.')
    } catch (error) {
      failed(error, 'Notes could not stop.')
    } finally {
      setStopping(false)
    }
  }
  return (
    <section data-slot="huddle-notes-panel" aria-label="Huddle notes" className="flex flex-col gap-2 border-t pt-3">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <span className="min-w-0 flex-1">Notes started by {starter}</span>
        <Button size="xs" variant="outline" disabled={stopping} onClick={() => void stop()}>
          {stopping ? 'Stopping…' : 'Stop notes'}
        </Button>
      </div>
      <label className="flex items-center gap-2 text-[0.8125rem]">
        <Switch checked={!paused} onCheckedChange={(checked) => setNotesPaused(!checked)} />
        <span className="flex-1">Transcribe me</span>
        <InfoTip text="Your own microphone is turned into text, on this device or on the Orbit server; no audio is kept. While it is off or you are muted, nothing you say is in the notes." />
      </label>
      {gaps > 0 ? <p className="text-xs text-muted-foreground">{gaps === 1 ? 'One piece of what you said did not reach the notes.' : `${gaps} pieces of what you said did not reach the notes.`}</p> : null}
      <DraftField workspaceId={active.workspaceId} notesId={notes.id} starter={notes.started_by === user?.id} />
    </section>
  )
}

/** The person's own rough notes, saved as they type. Only they read them; the starter's go into the agent's notes. */
function DraftField({ workspaceId, notesId, starter }: { workspaceId: string; notesId: string; starter: boolean }) {
  const saved = useHuddleNotesDraft(workspaceId, notesId).data
  const [text, setText] = useState<string | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const pending = useRef<string | null>(null)
  const value = text ?? saved?.body ?? ''
  const flush = () => {
    clearTimeout(timer.current)
    const body = pending.current
    pending.current = null
    if (body !== null) void saveHuddleNotesDraft(workspaceId, notesId, body).catch(() => toast.error('Your notes could not be saved.'))
  }
  useEffect(() => flush, [workspaceId, notesId]) // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="flex flex-col gap-1">
      <span className="flex items-center gap-1 text-xs text-muted-foreground">
        Your notes
        <InfoTip text={starter ? 'Only you see them. You started the notes: the agent uses your notes as the frame of the notes it writes.' : 'Only you see them.'} />
      </span>
      <Textarea
        aria-label="Your notes"
        value={value}
        placeholder="Points to remember…"
        className="max-h-40 min-h-20 text-[0.8125rem]"
        onChange={(event) => {
          setText(event.target.value)
          pending.current = event.target.value
          clearTimeout(timer.current)
          timer.current = setTimeout(flush, 800)
        }}
        onBlur={flush}
      />
    </div>
  )
}
