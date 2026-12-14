import { useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { problemDetail } from '@/features/scheduled/problem'
import { useAddBookmark } from './api'

/** "Add bookmark": a site of the person's own in the sidebar's Apps (only they see it). */
export function AddBookmarkDialog({ workspaceId, onClose }: { workspaceId: string; onClose: () => void }) {
  const [open, setOpen] = useState(true)
  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const add = useAddBookmark(workspaceId)
  const save = () => {
    const address = url.trim() && !/^[a-z][a-z0-9+.-]*:/i.test(url.trim()) ? `https://${url.trim()}` : url.trim()
    add.mutate(
      { name: name.trim(), url: address },
      { onSuccess: () => setOpen(false), onError: (error) => toast.error(problemDetail(error, 'The bookmark could not be added.')) },
    )
  }
  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) setOpen(false) }} onOpenChangeComplete={(next) => { if (!next) onClose() }}>
      <DialogContent className="sm:max-w-md">
        <form
          onSubmit={(event) => {
            event.preventDefault()
            save()
          }}
        >
          <DialogHeader>
            <DialogTitle>Add bookmark</DialogTitle>
            <DialogDescription>A site of your own under Apps. Only you see it.</DialogDescription>
          </DialogHeader>
          <div className="mt-4 grid gap-3">
            <Input aria-label="Name" placeholder="Name" value={name} maxLength={80} onChange={(event) => setName(event.target.value)} autoFocus />
            <Input aria-label="Address" placeholder="https://example.com" value={url} onChange={(event) => setUrl(event.target.value)} />
          </div>
          <DialogFooter className="mt-4">
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>Cancel</Button>
            <Button type="submit" disabled={!name.trim() || !url.trim() || add.isPending}>Add</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
