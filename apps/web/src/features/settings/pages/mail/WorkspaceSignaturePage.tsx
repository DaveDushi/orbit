import { useId, useState, type FormEvent } from 'react'
import { toast } from 'sonner'
import type { MailSharedMailboxSignature, MailSignatureFields, MailWorkspaceSignature } from '@orbit/api/generated/types.gen'
import { Modal } from '@/components/common/Modal'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { useSaveMailboxSignature, useSaveSignatureFields, useSaveWorkspaceSignature, useSignaturePreview, useWorkspaceSignature, type SignatureTarget } from '@/features/mail/api/workspaceSignature'
import { SignatureHtmlField, SignaturePreview } from '@/features/mail/components/SignatureHtml'
import { SettingsRow } from '@/features/settings/components/SettingsParts'
import { useCanManageMail } from '@/features/workspaces/permissions'
import { useDebouncedValue } from '@/lib/useDebouncedValue'
import { MailManagersOnly } from './MailDomainsPage'
import { mailProblem } from './mailSettingsLib'

/**
 * Settings → Mail → Workspace signature (owners and admins): one template for everyone's mail, each member's title
 * and phone for it, and the signature of each shared mailbox.
 */
export function WorkspaceSignaturePage() {
  if (!useCanManageMail()) return <MailManagersOnly title="Workspace signature" />
  return <WorkspaceSignature />
}

function WorkspaceSignature() {
  const signature = useWorkspaceSignature()
  if (signature.isPending) return <SettingsCard title="Workspace signature"><p role="status" className="m-0 text-sm text-muted-foreground">Loading…</p></SettingsCard>
  if (signature.isError) {
    return <SettingsCard title="Workspace signature"><p role="alert" className="m-0 text-sm text-destructive">{mailProblem(signature.error, 'The workspace signature could not be loaded.')}</p></SettingsCard>
  }
  return (
    <div className="flex flex-col gap-6">
      {/* a saved template starts the editor again from it */}
      <TemplateCard key={signature.data.template_html} data={signature.data} />
      <MemberFieldsCard members={signature.data.members} />
      <MailboxSignaturesCard mailboxes={signature.data.mailboxes} />
    </div>
  )
}

/** The value of the "Preview for" picker: `m:<membership>` or `b:<mailbox>`. */
const targetOf = (value: string | null): SignatureTarget | null =>
  value?.startsWith('m:') ? { membershipId: value.slice(2) } : value?.startsWith('b:') ? { mailboxId: value.slice(2) } : null

function TemplateCard({ data }: { data: MailWorkspaceSignature }) {
  const fieldId = useId()
  const save = useSaveWorkspaceSignature()
  const [template, setTemplate] = useState(data.template_html)
  const [previewFor, setPreviewFor] = useState<string | null>(data.members[0] ? `m:${data.members[0].membership_id}` : null)
  const preview = useSignaturePreview(useDebouncedValue(template, 400), targetOf(previewFor))
  const options = [
    ...data.members.map((member) => ({ value: `m:${member.membership_id}`, label: member.name })),
    ...data.mailboxes.map((mailbox) => ({ value: `b:${mailbox.mailbox_id}`, label: `${mailbox.name} (shared)` })),
  ]
  const changed = template !== data.template_html

  function submit(event: FormEvent) {
    event.preventDefault()
    if (save.isPending) return
    save.mutate(template, {
      onSuccess: (saved) => toast(saved.template_html ? 'Workspace signature saved' : 'Workspace signature removed'),
    })
  }

  return (
    <SettingsCard
      title="Workspace signature"
      description={`Added to new mail of every member who has no signature of their own for the address. {name}, {title}, {email}, {phone} and {company} (${data.company}) are filled for each member; for a shared mailbox, {name} is the mailbox name. A line whose only placeholder is empty goes.`}
    >
      <form className="grid gap-4" onSubmit={submit}>
        <SignatureHtmlField id={fieldId} label="Signature template (HTML)" value={template} onChange={setTemplate} placeholders />
        <div className="grid gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[0.8125rem] font-medium text-foreground">Preview for</span>
            <Select items={options} value={previewFor} onValueChange={(value) => setPreviewFor(value)}>
              <SelectTrigger aria-label="Preview for" className="w-60"><SelectValue placeholder="Pick a member" /></SelectTrigger>
              <SelectContent>
                {options.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
              </SelectContent>
            </Select>
          </div>
          {preview.isError ? <p role="alert" className="m-0 text-sm text-destructive">{mailProblem(preview.error, 'The preview could not be made.')}</p> : null}
          <SignaturePreview html={preview.data ?? ''} label="Signature preview" />
        </div>
        {save.error ? <p role="alert" className="m-0 text-sm text-destructive">{mailProblem(save.error, 'The workspace signature could not be saved.')}</p> : null}
        <div className="flex gap-2">
          <Button type="submit" disabled={!changed || save.isPending}>{save.isPending ? 'Saving…' : 'Save'}</Button>
          {changed ? <Button type="button" variant="ghost" onClick={() => setTemplate(data.template_html)}>Undo changes</Button> : null}
        </div>
      </form>
    </SettingsCard>
  )
}

function MemberFieldsCard({ members }: { members: MailSignatureFields[] }) {
  return (
    <SettingsCard title="Titles and phones" description="The {title} and {phone} of each member. Members can also set their own in Account settings → Mail." flush>
      <ul className="m-0 flex list-none flex-col divide-y p-0">
        {members.map((member) => <MemberFieldsRow key={`${member.membership_id}:${member.title}:${member.phone}`} member={member} />)}
      </ul>
    </SettingsCard>
  )
}

function MemberFieldsRow({ member }: { member: MailSignatureFields }) {
  const save = useSaveSignatureFields()
  const [title, setTitle] = useState(member.title)
  const [phone, setPhone] = useState(member.phone)
  const changed = title.trim() !== member.title || phone.trim() !== member.phone

  function submit(event: FormEvent) {
    event.preventDefault()
    if (!changed || save.isPending) return
    save.mutate({ membershipId: member.membership_id, title, phone }, {
      onSuccess: () => toast(`Saved for ${member.name}`),
      onError: (error) => toast.error(mailProblem(error, 'The title and phone could not be saved.')),
    })
  }

  return (
    <li>
      <form className="flex flex-wrap items-center gap-3 px-4 py-3" onSubmit={submit}>
        <div className="flex min-w-48 flex-1 flex-col gap-0.5">
          <span className="truncate text-[0.8125rem] font-medium text-foreground">{member.name}</span>
          <span className="truncate font-mono text-xs text-muted-foreground">{member.email}</span>
        </div>
        <Input className="w-44" aria-label={`Title of ${member.name}`} placeholder="Title" maxLength={100} value={title} onChange={(event) => setTitle(event.target.value)} />
        <Input className="w-44" aria-label={`Phone of ${member.name}`} placeholder="Phone" maxLength={100} value={phone} onChange={(event) => setPhone(event.target.value)} />
        <Button type="submit" variant="outline" size="sm" disabled={!changed || save.isPending}>Save</Button>
      </form>
    </li>
  )
}

function MailboxSignaturesCard({ mailboxes }: { mailboxes: MailSharedMailboxSignature[] }) {
  const [editing, setEditing] = useState<MailSharedMailboxSignature | null>(null)
  return (
    <>
      <SettingsCard title="Shared mailbox signatures" description="A shared mailbox's own signature, for example your team's name. Without one, the mailbox uses the workspace signature with {name} = the mailbox name." flush>
        {mailboxes.length === 0 ? <SettingsRow className="text-muted-foreground">No shared mailboxes.</SettingsRow> : null}
        <ul className="m-0 flex list-none flex-col divide-y p-0">
          {mailboxes.map((mailbox) => (
            <li key={mailbox.mailbox_id} className="flex items-center gap-3 px-4 py-3">
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-[0.8125rem] font-medium text-foreground">
                  {mailbox.name} <span className="font-mono text-xs font-normal text-muted-foreground">&lt;{mailbox.address}&gt;</span>
                </span>
                <span className="truncate text-xs text-muted-foreground">{mailbox.body_html ? 'Own signature' : 'Uses the workspace signature'}</span>
              </div>
              <Button type="button" variant="outline" size="sm" aria-label={`Signature for ${mailbox.name}`} onClick={() => setEditing(mailbox)}>
                {mailbox.body_html ? 'Change' : 'Set signature'}
              </Button>
            </li>
          ))}
        </ul>
      </SettingsCard>
      {editing ? <MailboxSignatureForm mailbox={editing} onClose={() => setEditing(null)} /> : null}
    </>
  )
}

function MailboxSignatureForm({ mailbox, onClose }: { mailbox: MailSharedMailboxSignature; onClose: () => void }) {
  const fieldId = useId()
  const save = useSaveMailboxSignature()
  const [html, setHtml] = useState(mailbox.body_html)

  function submit(event: FormEvent, bodyHtml: string) {
    event.preventDefault()
    if (save.isPending) return
    save.mutate({ mailboxId: mailbox.mailbox_id, bodyHtml }, {
      onSuccess: (saved) => { toast(saved.body_html ? 'Mailbox signature saved' : 'Mailbox signature removed'); onClose() },
    })
  }

  return (
    <Modal title={`Signature for ${mailbox.name}`} onClose={onClose} dismissible={!save.isPending}>
      <form className="grid gap-4" onSubmit={(event) => submit(event, html)}>
        <SignatureHtmlField id={fieldId} label={`Signature for ${mailbox.name} (HTML)`} value={html} onChange={setHtml} />
        <SignaturePreview html={html} label="Signature preview" />
        {save.error ? <p role="alert" className="m-0 text-sm text-destructive">{mailProblem(save.error, 'The signature could not be saved.')}</p> : null}
        <DialogFooter>
          {mailbox.body_html ? <Button type="button" variant="ghost" className="mr-auto" disabled={save.isPending} onClick={(event) => submit(event, '')}>Use the workspace signature</Button> : null}
          <DialogClose render={<Button type="button" variant="outline" />}>Cancel</DialogClose>
          <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Saving…' : 'Save'}</Button>
        </DialogFooter>
      </form>
    </Modal>
  )
}
