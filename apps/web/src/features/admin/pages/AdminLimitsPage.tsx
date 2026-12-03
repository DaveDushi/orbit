import { useState } from 'react'
import { toast } from 'sonner'
import type { LimitsView } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { useInstanceSettings, useSaveLimits } from '@/features/admin/api'
import { FieldGrid } from '@/features/settings/components/SettingsParts'
import { LoadingText } from '@/components/ui/spinner'

function problemText(error: unknown, fallback: string) {
  return error instanceof ApiProblem ? error.detail : fallback
}

/** What one account and one workspace may use. */
export function AdminLimitsPage() {
  const settings = useInstanceSettings()
  if (settings.isPending) return <SettingsCard title="Limits"><p><LoadingText>Loading settings…</LoadingText></p></SettingsCard>
  if (settings.isError) return <SettingsCard title="Limits"><p role="alert">Settings could not be loaded. <Button variant="ghost" onClick={() => void settings.refetch()}>Retry</Button></p></SettingsCard>
  // Remount on save so the form shows what the server stored.
  return <LimitsCard key={JSON.stringify(settings.data.limits)} limits={settings.data.limits} />
}

const BYTES_PER_GB = 1_000_000_000

/** A whole number above 0, or `null` (unlimited) for an empty field or 0. `undefined` when it is not a number. */
function parseLimit(value: string, scale = 1): number | null | undefined {
  if (!value.trim()) return null
  const number = Number(value)
  if (!Number.isFinite(number) || number < 0) return undefined
  return number === 0 ? null : Math.round(number * scale)
}

const CHAT_CHARS_MIN = 100
const CHAT_CHARS_MAX = 40_000
const IMAGE_FETCHES_MAX = 256

/** A whole number in `min`–`max`; `undefined` otherwise. These limits are never off. */
function parseRange(value: string, min: number, max: number): number | undefined {
  const number = Number(value)
  return value.trim() && Number.isInteger(number) && number >= min && number <= max ? number : undefined
}

function LimitsCard({ limits }: { limits: LimitsView }) {
  const save = useSaveLimits()
  const [workspaces, setWorkspaces] = useState(limits.max_owned_workspaces ? String(limits.max_owned_workspaces) : '')
  const [storage, setStorage] = useState(limits.workspace_storage_quota_bytes ? String(limits.workspace_storage_quota_bytes / BYTES_PER_GB) : '')
  const [chatChars, setChatChars] = useState(String(limits.chat_message_max_chars))
  const [imageFetches, setImageFetches] = useState(String(limits.image_proxy_fetches))

  function submit(event: React.FormEvent) {
    event.preventDefault()
    const maxOwnedWorkspaces = parseLimit(workspaces)
    const storageQuota = parseLimit(storage, BYTES_PER_GB)
    if (maxOwnedWorkspaces === undefined || storageQuota === undefined) {
      toast.error('Enter a number, or leave the field empty for no limit.')
      return
    }
    const chatMessageMaxChars = parseRange(chatChars, CHAT_CHARS_MIN, CHAT_CHARS_MAX)
    if (chatMessageMaxChars === undefined) {
      toast.error(`Enter a chat message length from ${CHAT_CHARS_MIN} to ${CHAT_CHARS_MAX}.`)
      return
    }
    const imageProxyFetches = parseRange(imageFetches, 1, IMAGE_FETCHES_MAX)
    if (imageProxyFetches === undefined) {
      toast.error(`Enter a number of images from 1 to ${IMAGE_FETCHES_MAX}.`)
      return
    }
    const body = {
      max_owned_workspaces: maxOwnedWorkspaces,
      workspace_storage_quota_bytes: storageQuota,
      chat_message_max_chars: chatMessageMaxChars,
      image_proxy_fetches: imageProxyFetches,
    }
    save.mutate(body, {
      onSuccess: () => toast('Limits saved'),
      onError: (error) => toast.error(problemText(error, 'The limits could not be saved.')),
    })
  }

  return (
    <form onSubmit={submit}>
      <SettingsCard title="Limits" description="What one account and one workspace may use. Empty or 0 means no limit, except for chat messages and images. A lower limit removes or cuts nothing that exists.">
        <FieldGrid>
          <Field>
            <FieldLabel htmlFor="limit-workspaces">Workspaces per account</FieldLabel>
            <Input id="limit-workspaces" type="number" min={0} step={1} placeholder="No limit" value={workspaces} onChange={(event) => setWorkspaces(event.target.value)} />
            <FieldDescription>Workspaces one account may own, not counting the trash. Admins have no limit.</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="limit-storage">Storage per workspace (GB)</FieldLabel>
            <Input id="limit-storage" type="number" min={0} step="any" placeholder="No limit" value={storage} onChange={(event) => setStorage(event.target.value)} />
            <FieldDescription>Files, emoji and stickers of one workspace, each file counted once.</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="limit-chat-chars">Chat message length (characters)</FieldLabel>
            <Input id="limit-chat-chars" type="number" required min={CHAT_CHARS_MIN} max={CHAT_CHARS_MAX} step={1} value={chatChars} onChange={(event) => setChatChars(event.target.value)} />
            <FieldDescription>
              {`The most characters a new or edited chat message can have: ${CHAT_CHARS_MIN}–${CHAT_CHARS_MAX}. Existing messages keep their text; a longer one must be shortened to be edited.`}
            </FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="limit-image-fetches">Outside images loaded at once per server</FieldLabel>
            <Input id="limit-image-fetches" type="number" required min={1} max={IMAGE_FETCHES_MAX} step={1} value={imageFetches} onChange={(event) => setImageFetches(event.target.value)} />
            <FieldDescription>
              Images from other servers load through Orbit, so those servers do not learn who reads them. More wait, up to 10 seconds; one user has at most 6 at once. Every server applies a change within a minute.
            </FieldDescription>
          </Field>
        </FieldGrid>
        <div className="mt-4 flex justify-end">
          <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Saving…' : 'Save limits'}</Button>
        </div>
      </SettingsCard>
    </form>
  )
}
