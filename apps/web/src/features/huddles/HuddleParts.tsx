import type { PointerEvent as ReactPointerEvent, ReactNode } from 'react'
import { Headphones, MicOff } from 'reicon-react'
import { cn } from 'cn'
import { Tip } from '@/components/common/Tip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import type { User } from '@/features/workspaces/models'
import { TrackVideo } from './TrackVideo'

/** The parts of the huddle window that the bar in the app (`HuddleDock`) and the mini window (`HuddleMini`) share. */

/** The window's top: headphones, the conversation (`title`), marks (`children`), the status. */
export function HuddleHeader({ title, status, onPointerDown, className, children }: { title: ReactNode; status: string; onPointerDown?: (event: ReactPointerEvent) => void; className?: string; children?: ReactNode }) {
  return (
    <header className={cn('flex items-center gap-2', className)} onPointerDown={onPointerDown}>
      <Headphones size={18} className="shrink-0 text-primary" />
      {title}
      {children}
      <span role="status" className="ml-auto shrink-0 text-xs text-muted-foreground">
        {status}
      </span>
    </header>
  )
}

/**
 * A huddle button. `tip: false` gives a plain title instead of the tooltip: the mini window is another document, and
 * the tooltip would open in Orbit's.
 */
export function ControlButton({ label, pressed, danger, disabled, tip = true, onClick, children }: { label: string; pressed?: boolean; danger?: boolean; disabled?: boolean; tip?: boolean; onClick: () => void; children: ReactNode }) {
  const button = (
    <Button
      type="button"
      variant={danger ? 'destructive' : pressed ? 'secondary' : 'ghost'}
      size="icon"
      aria-label={label}
      aria-pressed={pressed}
      title={tip ? undefined : label}
      disabled={disabled}
      className={cn(!danger && !pressed && 'text-muted-foreground')}
      onClick={onClick}
    >
      {children}
    </Button>
  )
  return tip ? (
    <Tip label={label} side="top">
      {button}
    </Tip>
  ) : (
    button
  )
}

/** A person's tile: their camera or screen (`track`), else their avatar; a ring while they speak, their name below. */
export function HuddleTile({ person, label, track, mirrored, screen, muted, speaking, avatarSize = 48, className }: { person: User | undefined; label: string; track?: MediaStreamTrack; mirrored?: boolean; screen?: boolean; muted?: boolean; speaking: boolean; avatarSize?: number; className?: string }) {
  return (
    <div
      data-slot="huddle-tile"
      data-speaking={speaking || undefined}
      className={cn('relative flex items-center justify-center overflow-hidden rounded-lg bg-secondary/60 ring-2 ring-transparent data-speaking:ring-primary', className)}
    >
      {track ? <TrackVideo key={track.id} track={track} mirrored={mirrored} className={screen ? undefined : 'object-cover'} /> : <UserAvatar user={person} name={person?.name ?? 'Member'} size={avatarSize} />}
      <span className="absolute bottom-1.5 left-1.5 flex max-w-[calc(100%-0.75rem)] items-center gap-1 rounded-md bg-black/60 px-1.5 py-0.5 text-xs text-white">
        {muted ? <MicOff className="size-3 shrink-0" aria-label="Muted" /> : null}
        <span className="truncate">{label}</span>
      </span>
    </div>
  )
}
