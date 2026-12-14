import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { deleteRoutineBrowserGrant, grantSitesFromText, readRoutineBrowserGrant, saveRoutineBrowserGrant } from '@orbit/api/agentBrowser'
import type { Routine } from '@orbit/api/scheduled'
import { apiClient } from '@/api/client'
import { Modal } from '@/components/common/Modal'
import { TitleTip } from '@/components/common/TitleTip'
import { Button } from '@/components/ui/button'
import { DialogClose, DialogFooter } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { problemDetail } from '@/features/scheduled/problem'
import { useWorkspace } from '@/features/workspaces/workspaceContext'

/**
 * A routine's browser access (desktop 0.1.21): its creator lets its runs read the given sites in their Orbit desktop
 * browser without a question each run. Only the creator sees and changes it: the browser is theirs.
 */
export function RoutineBrowserAccess({ routine }: { routine: Routine }) {
  const { workspace } = useWorkspace()
  const client = useQueryClient()
  const key = ['agent', 'routine-browser-grant', workspace.id, routine.id]
  const grant = useQuery({ queryKey: key, queryFn: () => readRoutineBrowserGrant(apiClient, workspace.id, routine.id) })
  const [granting, setGranting] = useState(false)
  const revoke = useMutation({
    mutationFn: () => deleteRoutineBrowserGrant(apiClient, workspace.id, routine.id),
    onSuccess: () => client.invalidateQueries({ queryKey: key }),
    onError: (error) => toast.error(problemDetail(error, 'The browser access could not be removed.')),
  })
  if (grant.isPending) return null
  const sites = grant.data?.sites ?? []
  return (
    <section data-slot="routine-browser-access" aria-label={`Browser access of ${routine.name}`} className="flex flex-col gap-2 rounded-md bg-muted/40 p-2 text-xs">
      <div className="flex items-center gap-2">
        <TitleTip
          as="h4"
          title="Browser access"
          className="text-xs font-medium"
          text="With browser access, this routine's runs may read the sites below in your Orbit desktop browser without asking you each time: open them, read pages and tables, follow links, tabs and pages. They never type, submit forms or run JavaScript without your yes. It works only while your desktop app is open with “Let Orbit agents use this browser” on; else the run reports “desktop offline” and skips the browser part."
        />
        <span className="flex-1" />
        <Button type="button" size="sm" variant="outline" onClick={() => setGranting(true)}>
          {sites.length ? 'Change sites' : 'Give browser access…'}
        </Button>
        {sites.length ? (
          <Button type="button" size="sm" variant="ghost" className="text-destructive" disabled={revoke.isPending} onClick={() => revoke.mutate()}>
            Remove
          </Button>
        ) : null}
      </div>
      <p className="text-muted-foreground">{sites.length ? `Reads without asking: ${sites.join(', ')}` : 'None: each run asks you in the desktop app before it uses the browser.'}</p>
      {granting ? <GrantDialog routine={routine} sites={sites} onClose={() => setGranting(false)} queryKey={key} /> : null}
    </section>
  )
}

/** The clear card: what the routine may do in the browser without a question, and what it never does. */
function GrantDialog({ routine, sites, onClose, queryKey }: { routine: Routine; sites: string[]; onClose: () => void; queryKey: unknown[] }) {
  const { workspace } = useWorkspace()
  const client = useQueryClient()
  const [text, setText] = useState(sites.join('\n'))
  const list = grantSitesFromText(text)
  const save = useMutation({
    mutationFn: () => saveRoutineBrowserGrant(apiClient, workspace.id, routine.id, list),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey })
      onClose()
    },
    onError: (error) => toast.error(problemDetail(error, 'Give 1 to 20 sites such as sellercentral.amazon.com.')),
  })
  return (
    <Modal title={`Browser access for “${routine.name}”`} onClose={onClose} className="sm:max-w-lg">
      <form
        className="flex flex-col gap-3 text-sm"
        onSubmit={(event) => {
          event.preventDefault()
          if (list.length) save.mutate()
        }}
      >
        <div data-slot="grant-card" className="rounded-md border border-border bg-muted/40 p-3">
          <p className="font-medium">Each run of this routine may, in your Orbit desktop browser, without asking you:</p>
          <ul className="mt-1 list-disc pl-5 text-muted-foreground">
            <li>open these sites and read their pages, tables and (where you turned on Read data) data responses;</li>
            <li>click links, tabs and page controls (Next, page numbers) and scroll.</li>
          </ul>
          <p className="mt-2 font-medium">It never, without your yes:</p>
          <ul className="mt-1 list-disc pl-5 text-muted-foreground">
            <li>types, submits a form, presses other buttons, uploads, or runs JavaScript;</li>
            <li>opens another site.</li>
          </ul>
          <p className="mt-2 text-muted-foreground">
            It runs only while your desktop app is open with “Let Orbit agents use this browser” on, with a bar “Routine … is using your browser” and Stop. Every step is in the audit log.
          </p>
        </div>
        <label className="flex flex-col gap-1">
          <span className="font-medium">Sites, one per line</span>
          <Textarea rows={4} value={text} placeholder={'sellercentral.amazon.com\nseller-us.tiktok.com'} onChange={(event) => setText(event.target.value)} />
        </label>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="ghost" />}>Cancel</DialogClose>
          <Button type="submit" disabled={!list.length || list.length > 20 || save.isPending}>
            Give browser access
          </Button>
        </DialogFooter>
      </form>
    </Modal>
  )
}
