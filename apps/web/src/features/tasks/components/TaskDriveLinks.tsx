import { Link } from 'react-router'
import { ArrowUpRight, Folder, Lock, Xmark as X } from 'reicon-react'
import type { DriveNode, LinkedDriveItem } from '@orbit/api/generated/types.gen'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import { formatBytes } from '@/lib/formatBytes'
import { NodeIcon } from '@/features/drive/components/NodeIcon'

/** Ghost button beside Add doc: opens the Drive picker. */
export function LinkDriveButton({ onClick }: { onClick: () => void }) {
  return (
    <Button type="button" variant="ghost" className="text-xs text-muted-foreground/70" onClick={onClick}>
      <Folder className="size-3.5" aria-hidden="true" />
      Link from Drive
    </Button>
  )
}

/** The Drive page that shows the item: a folder itself, a file's folder. */
function driveHref(node: Pick<DriveNode, 'id' | 'kind' | 'parent_id'>): string {
  if (node.kind === 'folder') return `/drive/${node.id}`
  return node.parent_id ? `/drive/${node.parent_id}` : '/drive'
}

const rowClass = 'flex min-w-0 flex-1 items-center gap-2 self-stretch rounded-md px-2 text-left text-xs outline-none focus-visible:ring-2 focus-visible:ring-ring/50'

/**
 * Main-column section like "Docs": the Drive files and folders linked to the task. A file opens in the Drive preview,
 * a folder opens in Drive; an item the reader cannot see in Drive is greyed with "No access" and does not open.
 */
export function TaskDriveLinksSection({ items, removingId, onPreview, onRemove }: {
  items: LinkedDriveItem[]
  removingId: string | undefined
  onPreview: (node: DriveNode) => void
  onRemove: (nodeId: string) => void
}) {
  if (items.length === 0) return null
  return (
    <section aria-label="Drive" className="mt-6 border-t pt-4">
      <h3 className="mb-2 flex items-baseline gap-1.5 text-xs font-semibold text-muted-foreground">
        Drive
        <span className="font-normal text-muted-foreground/60 tabular-nums">{items.length}</span>
      </h3>
      {/* -mx-2 lets the hover fill bleed past the text edge, as in Docs */}
      <ul className="-mx-2 m-0 grid list-none gap-y-px p-0">
        {items.map((item) => {
          const node = item.accessible ? item.node : null
          const detail = node
            ? [node.kind === 'folder' ? 'Folder' : node.size != null ? formatBytes(node.size) : '', item.folder_path || 'My Drive'].filter(Boolean).join(' · ')
            : 'No access'
          const content = (
            <>
              {node ? <NodeIcon node={node} className="size-4" /> : <Lock className="size-4 shrink-0 text-muted-foreground/60" aria-hidden="true" />}
              <span className={cn('truncate', node ? 'text-foreground' : 'text-muted-foreground/60')}>{item.name}</span>
              <span className="shrink-0 truncate text-muted-foreground/70">{detail}</span>
            </>
          )
          return (
            <li key={item.node_id} className={cn('group/drive flex min-h-8 items-center rounded-md transition-colors duration-150 ease-out', node && 'hover:bg-muted')}>
              {!node ? (
                <span className={rowClass} title="You do not have access to this item in Drive">{content}</span>
              ) : node.kind === 'folder' ? (
                <Link to={driveHref(node)} className={rowClass}>{content}</Link>
              ) : (
                <button type="button" className={rowClass} onClick={() => onPreview(node)}>{content}</button>
              )}
              {node ? (
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`Open ${item.name} in Drive`}
                  className="shrink-0 text-muted-foreground hover-fine:opacity-0 hover-fine:group-hover/drive:opacity-100 focus-visible:opacity-100"
                  render={<Link to={driveHref(node)} />}
                  nativeButton={false}
                >
                  <ArrowUpRight className="size-3" />
                </Button>
              ) : null}
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={`Unlink ${item.name}`}
                disabled={removingId === item.node_id}
                className="mr-1 shrink-0 text-muted-foreground hover-fine:opacity-0 hover-fine:group-hover/drive:opacity-100 focus-visible:opacity-100"
                onClick={() => onRemove(item.node_id)}
              >
                <X className="size-3" />
              </Button>
            </li>
          )
        })}
      </ul>
    </section>
  )
}
