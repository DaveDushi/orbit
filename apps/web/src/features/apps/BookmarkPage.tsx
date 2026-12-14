import { useNavigate, useParams } from 'react-router'
import { appHost, bookmarkFrameUrl } from '@orbit/api/apps'
import { Pane, PaneHeader, PaneTitle } from '@/components/common/Pane'
import { Button } from '@/components/ui/button'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useBookmarks, useRemoveBookmark } from './api'
import { startAppFrame } from './appReady'
import { OpenedElsewhere } from './OpenedElsewhere'
import { useOpenItem } from './openItem'

/** `/bookmarks/:id`: one of the person's own bookmarks in Orbit's frame (when the site allows it), with Remove. */
export function BookmarkPage() {
  const { id = '' } = useParams()
  const { workspace } = useWorkspace()
  const bookmarks = useBookmarks(workspace.id)
  const bookmark = bookmarks.data?.find((item) => item.id === id)
  if (bookmarks.isPending) return <Pane />
  if (!bookmark) {
    return (
      <Pane className="items-center justify-center p-6 text-center">
        <h1 className="m-0 text-base font-semibold">Bookmark not found</h1>
        <p className="m-0 mt-1 text-muted-foreground">It was removed, or it is in another workspace.</p>
      </Pane>
    )
  }
  return <BookmarkView key={bookmark.id} workspaceId={workspace.id} bookmark={bookmark} />
}

function BookmarkView({ workspaceId, bookmark }: { workspaceId: string; bookmark: { id: string; name: string; url: string; frame: 'allowed' | 'blocked' | 'unknown' } }) {
  const navigate = useNavigate()
  const remove = useRemoveBookmark(workspaceId)
  const item = { ...bookmark, key: `bookmark:${bookmark.id}` }
  const { plan } = useOpenItem(item)
  if (plan === 'desktop' || plan === 'blocked') return <OpenedElsewhere item={item} where={plan} />
  return (
    <Pane className="relative">
      <PaneHeader>
        <PaneTitle className="min-w-0" render={<h1 className="m-0" />}>{bookmark.name}</PaneTitle>
        <span className="min-w-0 truncate text-xs text-muted-foreground" title={bookmark.url}>{appHost(bookmark.url)}</span>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          <Button variant="ghost" size="sm" type="button" disabled={remove.isPending} onClick={() => remove.mutate(bookmark.id, { onSuccess: () => void navigate('/') })}>Remove bookmark</Button>
          <Button variant="outline" size="sm" nativeButton={false} render={<a href={bookmark.url} target="_blank" rel="noopener noreferrer" />}>Open in a new tab</Button>
        </div>
      </PaneHeader>
      <div className="ask-bar-room relative flex min-h-0 flex-1 flex-col">
        {/* the wrapper sets no src itself (frameHTML): startAppFrame loads its data-src */}
        <iframe
          data-slot="bookmark-frame"
          className="min-h-0 w-full flex-1 border-0"
          src={bookmarkFrameUrl(workspaceId, bookmark.id)}
          title={bookmark.name}
          allow="fullscreen; clipboard-write"
          onLoad={(event) => startAppFrame(event.currentTarget.contentDocument, { loaded: () => {}, blocked: () => {} })}
        />
      </div>
    </Pane>
  )
}
