import { useState } from 'react'
import { toast } from 'sonner'
import { TickCircle } from 'reicon-react'
import type { OAuthApp } from '@orbit/api/connectors'
import { confirmAction } from '@/components/common/confirmAction'
import { CopyCodeButton } from '@/components/common/CopyCodeButton'
import { InfoTip } from '@/components/common/InfoTip'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { PasswordInput } from '@/components/ui/password-input'
import { useDeleteOAuthApp, useSaveOAuthApp } from './api'

/**
 * The workspace's OAuth app of a service whose sign-in needs one (Google): owners and admins paste the client ID and
 * secret of the app they made in the service's console; members see whether it is set up.
 */
export function OAuthAppSetup({ workspaceId, app, canManage }: { workspaceId: string; app: OAuthApp; canManage: boolean }) {
  const save = useSaveOAuthApp(workspaceId)
  const remove = useDeleteOAuthApp(workspaceId)
  const [editing, setEditing] = useState(false)
  const [clientId, setClientId] = useState('')
  const [clientSecret, setClientSecret] = useState('')

  if (!canManage) {
    return app.configured ? null : (
      <p className="rounded-lg bg-muted/50 px-3 py-2.5 text-[0.8125rem]">{app.name} sign-in is not set up yet. Ask an owner or admin to set it up.</p>
    )
  }
  if (app.configured && !editing) {
    const removeIt = async () => {
      const confirmed = await confirmAction({
        title: `Remove the ${app.name} OAuth app?`,
        description: `Every ${app.name} sign-in made with it stops working within the hour.`,
        confirmLabel: 'Remove',
        danger: true,
      })
      if (confirmed) remove.mutate(app.id, { onSuccess: () => toast(`The ${app.name} OAuth app is removed.`) })
    }
    return (
      <div className="flex items-center gap-2 rounded-lg border px-3 py-2 text-[0.8125rem]">
        <TickCircle className="size-4 shrink-0 text-emerald-500" />
        <span className="flex min-w-0 flex-1 flex-col">
          <span>{app.name} sign-in is set up</span>
          <span className="truncate text-xs text-muted-foreground" title={app.client_id}>{app.client_id}</span>
        </span>
        <Button size="sm" variant="outline" className="shrink-0" onClick={() => setEditing(true)}>Change</Button>
        <Button size="sm" variant="outline" className="shrink-0 text-destructive" disabled={remove.isPending} onClick={() => void removeIt()}>Remove</Button>
      </div>
    )
  }
  const submit = () => save.mutate({ appId: app.id, clientId, clientSecret }, {
    onSuccess: () => {
      toast(`${app.name} sign-in is set up.`)
      setEditing(false)
      setClientId('')
      setClientSecret('')
    },
    onError: (error) => toast.error(error instanceof Error ? error.message : 'It could not be saved.'),
  })
  return (
    <form className="flex flex-col gap-3 rounded-lg border p-3" onSubmit={(event) => { event.preventDefault(); submit() }}>
      <p className="text-[0.8125rem] font-medium">
        Set up {app.name} sign-in{' '}
        <InfoTip text={`${app.name} lets only apps that you register sign in. Make an OAuth client of type “Web application” in the ${app.name} Cloud console, add the redirect URI below, then paste its client ID and secret here. Do this once: every ${app.name} connector of this workspace uses it.`} />
      </p>
      <Field>
        <FieldLabel>Authorized redirect URI <InfoTip text="Paste this in the OAuth client’s “Authorized redirect URIs”, exactly as it is." /></FieldLabel>
        <div className="group flex items-center gap-2 rounded-md border bg-muted/40 px-2 py-1.5">
          <code className="min-w-0 flex-1 truncate text-xs">{app.redirect_uri}</code>
          <CopyCodeButton getText={() => app.redirect_uri} className="hover-fine:opacity-100" />
        </div>
      </Field>
      <Field>
        <FieldLabel htmlFor={`oauth-app-${app.id}-id`}>Client ID</FieldLabel>
        <Input id={`oauth-app-${app.id}-id`} value={clientId} autoComplete="off" onChange={(event) => setClientId(event.target.value)} placeholder="1234-abc.apps.googleusercontent.com" />
      </Field>
      <Field>
        <FieldLabel htmlFor={`oauth-app-${app.id}-secret`}>Client secret <InfoTip text="Orbit keeps it encrypted and never shows it again." /></FieldLabel>
        <PasswordInput id={`oauth-app-${app.id}-secret`} value={clientSecret} autoComplete="off" onChange={(event) => setClientSecret(event.target.value)} />
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" size="sm" disabled={save.isPending || !clientId.trim() || !clientSecret.trim()}>Save</Button>
        {app.configured ? <Button type="button" size="sm" variant="outline" onClick={() => setEditing(false)}>Cancel</Button> : null}
        <a href={app.console} target="_blank" rel="noreferrer" className="text-xs text-primary underline-offset-4 hover:underline">Open the {app.name} Cloud console</a>
      </div>
    </form>
  )
}
