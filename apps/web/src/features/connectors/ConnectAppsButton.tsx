import { useContext, useState } from 'react'
import { Link } from 'react-router'
import { Category } from 'reicon-react'
import { Tip } from '@/components/common/Tip'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { useAgentStatus } from '@/features/agent/api'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { ConnectorsView } from './ConnectorsView'

/**
 * Connect apps in the chat composer: the Connectors list and gallery in a dialog, so a person connects a service
 * without leaving the chat. Only while the server runs the agents, and not for guests.
 */
export function ConnectAppsButton() {
  const workspace = useContext(WorkspaceContext)?.workspace
  const agent = useAgentStatus().data?.enabled === true
  const [open, setOpen] = useState(false)
  if (!workspace || !agent || workspace.role === 'guest') return null
  return (
    <>
      <Tip label="Connect apps">
        <Button variant="ghost" size="icon" aria-label="Connect apps" onClick={() => setOpen(true)}>
          <Category className="size-5" />
        </Button>
      </Tip>
      {open ? (
        <Dialog open onOpenChange={(next) => { if (!next) setOpen(false) }}>
          <DialogContent className="max-h-[85vh] gap-4 overflow-y-auto sm:max-w-3xl">
            <div className="flex flex-col gap-1 pr-8">
              <DialogTitle className="text-base font-semibold">Connect apps</DialogTitle>
              <DialogDescription className="text-xs">
                Give your agents your apps. Also in <Link to="/settings/connectors" className="underline underline-offset-2" onClick={() => setOpen(false)}>Settings → Connectors</Link>.
              </DialogDescription>
            </div>
            <ConnectorsView workspaceId={workspace.id} compact />
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  )
}
