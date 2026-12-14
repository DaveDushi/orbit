import { useContext, useEffect, useId, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { toast } from 'sonner'
import { screenshotProblem, SCREENSHOT_TYPES, type ImprovementCategory } from '@orbit/api/improvements'
import { ApiProblem } from '@orbit/api/problem'
import { Modal } from '@/components/common/Modal'
import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { currentContext, useImprovementSenderSettings, useSendImprovement } from './api'
import { pastedImage } from './logic'

declare const __ORBIT_BUILD_REVISION__: string

const MAX_TEXT_CHARS = 4000
const MAX_SCREENSHOT_BYTES = 5 * 1024 * 1024

const PLACEHOLDER = 'For example: “Show the due date on the cards of the board view.” or “Make the chat Send button easier to see in dark mode.”'

/** Someone asks for a change; an agent on this server builds it. A member's request waits for an installation admin
 *  first. Callers mount it while it is open. */
export function SuggestChangeDialog({ onClose }: { onClose: () => void }) {
  const send = useSendImprovement()
  const settings = useImprovementSenderSettings().data
  const workspaceId = useContext(WorkspaceContext)?.workspace.id
  const navigate = useNavigate()
  const [text, setText] = useState('')
  const [category, setCategory] = useState<ImprovementCategory>('idea')
  // the image and its object URL for the preview
  const [screenshot, setScreenshot] = useState<{ file: File; url: string } | null>(null)
  const [fileError, setFileError] = useState<string | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)
  const textId = useId()
  const empty = text.trim() === ''
  const maxBytes = settings?.max_screenshot_bytes ?? MAX_SCREENSHOT_BYTES
  const needsApproval = settings?.needs_approval ?? true

  // each preview URL is freed when it is replaced or the dialog closes
  useEffect(() => (screenshot ? () => URL.revokeObjectURL(screenshot.url) : undefined), [screenshot])

  const attach = (file: File | null) => {
    if (!file) return
    const problem = screenshotProblem(file, maxBytes)
    setFileError(problem)
    if (!problem) setScreenshot({ file, url: URL.createObjectURL(file) })
  }

  const submit = (event: React.FormEvent) => {
    event.preventDefault()
    if (empty || send.isPending) return
    const revision = typeof __ORBIT_BUILD_REVISION__ === 'string' ? __ORBIT_BUILD_REVISION__ : 'development'
    send.mutate(
      { text, category, context: currentContext(revision), workspaceId, screenshot: screenshot?.file },
      {
        onSuccess: (sent) => {
          onClose()
          const waits = sent.status === 'pending_approval'
          toast(waits ? 'Suggestion sent: an admin looks at it first' : 'Request sent', {
            action: waits
              ? { label: 'My suggestions', onClick: () => navigate('/profile/suggestions') }
              : { label: 'Feedback & fixes', onClick: () => navigate('/admin/feedback') },
          })
        },
      },
    )
  }

  return (
    <Modal title="Suggest a change" onClose={onClose} className="sm:max-w-lg" dismissible={!send.isPending}>
      <form
        className="grid gap-4"
        onSubmit={submit}
        onPaste={(event) => {
          const image = pastedImage(event.clipboardData.items)
          if (image) {
            event.preventDefault()
            attach(image)
          }
        }}
      >
        <ToggleGroup
          aria-label="Kind of change"
          variant="outline"
          value={[category]}
          onValueChange={(value: string[]) => {
            const next = value[0] as ImprovementCategory | undefined
            if (next) setCategory(next)
          }}
        >
          <ToggleGroupItem value="bug" className="px-3">Bug</ToggleGroupItem>
          <ToggleGroupItem value="idea" className="px-3">Idea</ToggleGroupItem>
        </ToggleGroup>
        <Field>
          <FieldLabel htmlFor={textId}>What should change?</FieldLabel>
          <Textarea
            id={textId}
            autoFocus
            rows={6}
            className="max-h-[50vh] min-h-32"
            maxLength={MAX_TEXT_CHARS}
            placeholder={PLACEHOLDER}
            value={text}
            onChange={(event) => setText(event.target.value)}
          />
          <FieldDescription className="flex justify-between gap-3">
            <span>
              {needsApproval ? 'An admin looks at it first. ' : ''}An agent builds it on this server and reports back under {needsApproval ? 'My suggestions' : 'Feedback & fixes'}.
            </span>
            <span className="shrink-0 tabular-nums">{text.length} / {MAX_TEXT_CHARS}</span>
          </FieldDescription>
        </Field>
        <div className="flex flex-col gap-2">
          {screenshot ? (
            <div className="flex items-start gap-3">
              <img src={screenshot.url} alt="Screenshot to send" className="max-h-32 max-w-48 rounded-md border object-contain" />
              <Button type="button" variant="ghost" size="sm" onClick={() => setScreenshot(null)}>Remove screenshot</Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <Button type="button" variant="outline" size="sm" onClick={() => fileInput.current?.click()}>Attach screenshot</Button>
              <span>or paste an image (PNG, JPEG or WebP, at most {Math.floor(maxBytes / (1024 * 1024))} MB)</span>
            </div>
          )}
          <input
            ref={fileInput}
            type="file"
            hidden
            accept={SCREENSHOT_TYPES.join(',')}
            aria-label="Screenshot file"
            onChange={(event) => {
              attach(event.target.files?.[0] ?? null)
              event.target.value = ''
            }}
          />
          {fileError ? <p role="alert" className="text-xs text-destructive">{fileError}</p> : null}
        </div>
        {send.isError ? (
          <p role="alert" className="text-xs text-destructive">
            {send.error instanceof ApiProblem ? send.error.detail : 'The request could not be sent. Try again.'}
          </p>
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" disabled={send.isPending} />}>Cancel</DialogClose>
          <Button type="submit" disabled={empty || send.isPending}>{send.isPending ? 'Sending…' : 'Send'}</Button>
        </DialogFooter>
      </form>
    </Modal>
  )
}
