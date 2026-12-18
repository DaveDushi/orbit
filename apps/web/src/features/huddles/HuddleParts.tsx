import type { PointerEvent as ReactPointerEvent, ReactNode } from 'react'
import { Headphones, MicOff } from 'reicon-react'
import { cn } from 'cn'
import { type HuddleQuality, qualityLabel } from '@orbit/api/huddle'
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

const QUALITY_BARS = { good: 3, fair: 2, poor: 1 }

/**
 * A link's quality as three bars (green, amber, red), its numbers in the tooltip. `tip: false`: a plain title, for the
 * mini window (another document).
 */
export function QualityMark({ quality, mine, tip = true, className }: { quality: HuddleQuality; mine: boolean; tip?: boolean; className?: string }) {
  const label = qualityLabel(quality, mine)
  const mark = (
    <span data-slot="huddle-quality" data-level={quality.level} role="img" aria-label={label} title={tip ? undefined : label} tabIndex={tip ? 0 : undefined} className={cn('inline-flex h-2.5 items-end gap-px rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/50', className)}>
      {[1, 2, 3].map((bar) => (
        <span
          key={bar}
          style={{ height: `${bar * 33}%` }}
          className={cn('w-[3px] rounded-[1px] bg-current opacity-30', bar <= QUALITY_BARS[quality.level] && 'opacity-100', { good: 'text-emerald-500', fair: 'text-amber-500', poor: 'text-destructive' }[quality.level])}
        />
      ))}
    </span>
  )
  return tip ? (
    <Tip label={label} side="top">
      {mark}
    </Tip>
  ) : (
    mark
  )
}

/** A person's tile: their camera or screen (`track`), else their avatar; a ring while they speak, their name below. */
export function HuddleTile({ person, label, track, mirrored, screen, muted, speaking, quality, mine = false, tip = true, avatarSize = 48, className }: { person: User | undefined; label: string; track?: MediaStreamTrack; mirrored?: boolean; screen?: boolean; muted?: boolean; speaking: boolean; quality?: HuddleQuality; mine?: boolean; tip?: boolean; avatarSize?: number; className?: string }) {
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
      {quality ? (
        <span className="absolute top-1.5 right-1.5 flex rounded-md bg-black/60 px-1 py-0.5">
          <QualityMark quality={quality} mine={mine} tip={tip} />
        </span>
      ) : null}
    </div>
  )
}
