import { useEffect, useId, useState, type ReactNode } from 'react'
import { Navigate, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import type { ImprovementRequest, ImprovementStatus } from '@orbit/api/improvements'
import { ApiProblem } from '@orbit/api/problem'
import { confirmAction } from '@/components/common/confirmAction'
import { Modal } from '@/components/common/Modal'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Textarea } from '@/components/ui/textarea'
import { SettingsRow } from '@/features/settings/components/SettingsParts'
import { adminOrder } from './logic'
import { useApproveImprovement, useDeclineImprovement, useImprovementSettings, useImprovements, useWithdrawImprovement } from './api'

const STATUS_LABELS: Record<ImprovementStatus, string> = {
  pending_approval: 'Waits for approval',
  new: 'New',
  building: 'Building',
  review: 'In review',
  live: 'Live',
  declined: 'Declined',
}

const STATUS_VARIANTS: Record<ImprovementStatus, 'default' | 'secondary' | 'outline' | 'destructive'> = {
  pending_approval: 'outline',
  new: 'outline',
  building: 'secondary',
  review: 'secondary',
  live: 'default',
  declined: 'destructive',
}

function date(value: string) {
  return new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
}

/** Admin → Feedback & fixes: the requests sent with "Suggest a change", members' requests to approve, and what the
 *  agent reported. */
export function FeedbackPage() {
  const settings = useImprovementSettings()
  if (settings.isPending) return <SettingsCard title="Feedback & fixes"><p role="status">Loading…</p></SettingsCard>
  if (settings.isError) return <SettingsCard title="Feedback & fixes"><p role="alert">Settings could not be loaded. <Button variant="ghost" onClick={() => void settings.refetch()}>Retry</Button></p></SettingsCard>
  // the page is there only while the switch is on (Admin → General)
  if (!settings.data.enabled) return <Navigate to="/admin" replace />
  return <FeedbackList />
}

function FeedbackList() {
  const requests = useImprovements()
  // an admin's inbox item or push opens the page at the request to approve (`?request=<id>`)
  const focused = useSearchParams()[0].get('request')
  const loaded = requests.data !== undefined
  useEffect(() => {
    if (focused && loaded) document.getElementById(`request-${focused}`)?.scrollIntoView({ block: 'center' })
  }, [focused, loaded])
  return (
    <SettingsCard
      title="Feedback & fixes"
      description="Changes asked for with Suggest a change. A member's request waits here until you approve it; then an agent on this server builds it and reports the status here."
      flush
    >
      <div className="flex flex-col divide-y text-[0.8125rem]">
        {requests.isPending ? <SettingsRow role="status">Loading requests…</SettingsRow> : null}
        {requests.isError ? <SettingsRow role="alert">Requests could not be loaded. <Button variant="ghost" onClick={() => void requests.refetch()}>Retry</Button></SettingsRow> : null}
        {requests.data?.length === 0 ? <SettingsRow className="text-muted-foreground">No requests yet. Open your account menu and choose Suggest a change.</SettingsRow> : null}
        {requests.data ? adminOrder(requests.data).map((request) => <RequestRow key={request.id} request={request} actions={<AdminActions request={request} />} showAuthor focused={request.id === focused} />) : null}
      </div>
    </SettingsCard>
  )
}

function problemText(error: unknown, fallback: string) {
  return error instanceof ApiProblem ? error.detail : fallback
}

function AdminActions({ request }: { request: ImprovementRequest }) {
  const approve = useApproveImprovement()
  const withdraw = useWithdrawImprovement()
  const [declining, setDeclining] = useState(false)

  if (request.status === 'pending_approval') {
    return (
      <div className="ml-auto flex gap-2">
        <Button variant="outline" size="sm" onClick={() => setDeclining(true)}>Decline</Button>
        <Button
          size="sm"
          disabled={approve.isPending}
          onClick={() => approve.mutate(request.id, { onError: (error) => toast.error(problemText(error, 'The request could not be approved.')) })}
        >
          {approve.isPending ? 'Approving…' : 'Approve'}
        </Button>
        {declining ? <DeclineDialog request={request} onClose={() => setDeclining(false)} /> : null}
      </div>
    )
  }
  if (request.status !== 'new') return null
  const onWithdraw = async () => {
    const confirmed = await confirmAction({
      title: 'Withdraw this request?',
      description: 'The agent will not build it. You cannot undo this.',
      confirmLabel: 'Withdraw',
      danger: true,
    })
    if (!confirmed) return
    withdraw.mutate(request.id, { onError: (error) => toast.error(problemText(error, 'The request could not be withdrawn.')) })
  }
  return (
    <Button variant="ghost" size="sm" className="ml-auto" disabled={withdraw.isPending} onClick={() => void onWithdraw()}>
      {withdraw.isPending ? 'Withdrawing…' : 'Withdraw'}
    </Button>
  )
}

function DeclineDialog({ request, onClose }: { request: ImprovementRequest; onClose: () => void }) {
  const decline = useDeclineImprovement()
  const [note, setNote] = useState('')
  const noteId = useId()
  return (
    <Modal title="Decline this suggestion?" onClose={onClose} className="sm:max-w-md" dismissible={!decline.isPending}>
      <form
        className="grid gap-4"
        onSubmit={(event) => {
          event.preventDefault()
          decline.mutate({ id: request.id, note }, { onSuccess: onClose })
        }}
      >
        <Field>
          <FieldLabel htmlFor={noteId}>Note for {request.author.name} (optional)</FieldLabel>
          <Textarea id={noteId} rows={3} maxLength={2000} value={note} onChange={(event) => setNote(event.target.value)} />
        </Field>
        {decline.isError ? <p role="alert" className="text-xs text-destructive">{problemText(decline.error, 'The request could not be declined.')}</p> : null}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" disabled={decline.isPending} />}>Cancel</DialogClose>
          <Button type="submit" variant="destructive" disabled={decline.isPending}>{decline.isPending ? 'Declining…' : 'Decline'}</Button>
        </DialogFooter>
      </form>
    </Modal>
  )
}

/** One request. The text and the note are untrusted: React renders them as plain text, never as HTML or markdown. */
export function RequestRow({ request, actions, showAuthor = false, focused = false }: { request: ImprovementRequest; actions?: ReactNode; showAuthor?: boolean; focused?: boolean }) {
  const changed = request.updated_at !== request.created_at
  return (
    <SettingsRow id={`request-${request.id}`} className={`flex-col items-stretch gap-2 ${focused ? 'bg-primary/8 ring-2 ring-primary ring-inset' : ''}`} data-status={request.status} aria-current={focused ? 'true' : undefined}>
      <div className="flex min-w-0 items-start gap-3">
        <p className="min-w-0 flex-1 text-[0.8125rem] break-words whitespace-pre-wrap text-foreground">{request.text}</p>
        <Badge variant="outline">{request.category === 'bug' ? 'Bug' : 'Idea'}</Badge>
        <Badge variant={STATUS_VARIANTS[request.status]}>{STATUS_LABELS[request.status]}</Badge>
      </div>
      {request.screenshot ? (
        <a href={request.screenshot.url} target="_blank" rel="noreferrer" className="w-fit">
          <img src={request.screenshot.url} alt="Screenshot sent with the request" loading="lazy" className="max-h-40 max-w-64 rounded-md border object-contain" />
        </a>
      ) : null}
      {request.note || request.link ? (
        <div className="flex flex-col gap-1 rounded-md bg-muted/50 px-3 py-2 text-xs text-muted-foreground">
          {request.note ? <p className="break-words whitespace-pre-wrap"><span className="font-medium text-foreground">Note: </span>{request.note}</p> : null}
          {request.link ? <p className="truncate font-mono">{request.link}</p> : null}
        </div>
      ) : null}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
        {showAuthor ? <span>{request.author.name}</span> : null}
        <span>Sent <time dateTime={request.created_at}>{date(request.created_at)}</time></span>
        {changed ? <span>Updated <time dateTime={request.updated_at}>{date(request.updated_at)}</time></span> : null}
        <span className="truncate font-mono" title="Page and window size when it was sent">{request.context.path} · {request.context.viewport}</span>
        {actions}
      </div>
    </SettingsRow>
  )
}
