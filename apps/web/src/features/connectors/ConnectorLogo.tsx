import { cn } from 'cn'
import { DocumentText, Driver, Sms } from 'reicon-react'
import { BRAND_LOGOS } from './brandLogos'

const ORBIT_ICONS = { mail: Sms, drive: Driver, tasks: DocumentText }
/** Marks that are black in Simple Icons: white on the dark tile. */
const DARK_MARKS = new Set(['#000000', '#181717'])

/** PROTOTYPE. A connector's mark on a white rounded tile (brand logos), or the pink Orbit tile for built-in apps. */
export function ConnectorLogo({ logo, size = 40, className }: { logo: string; size?: number; className?: string }) {
  const box = { width: size, height: size }
  if (logo.startsWith('orbit:')) {
    const Icon = ORBIT_ICONS[logo.slice(6) as keyof typeof ORBIT_ICONS] ?? DocumentText
    return (
      <span data-slot="connector-logo" style={box} className={cn('flex shrink-0 items-center justify-center rounded-[22%] bg-primary text-primary-foreground', className)}>
        <Icon className="size-[55%]" />
      </span>
    )
  }
  if (logo.startsWith('letter:')) {
    return (
      <span data-slot="connector-logo" style={{ ...box, fontSize: size * 0.45 }} className={cn('flex shrink-0 items-center justify-center rounded-[22%] bg-zinc-100 font-semibold text-zinc-900 ring-1 ring-black/5', className)}>
        {logo.slice(7)}
      </span>
    )
  }
  const mark = BRAND_LOGOS[logo]
  const dark = mark && DARK_MARKS.has(mark.color)
  return (
    <span data-slot="connector-logo" style={box} className={cn('flex shrink-0 items-center justify-center rounded-[22%] ring-1 ring-black/5', dark ? 'bg-zinc-900 ring-white/10' : 'bg-white', className)}>
      {mark ? (
        <svg viewBox="0 0 24 24" aria-hidden className="size-[58%]" fill={dark ? '#ffffff' : mark.color}>
          <path d={mark.path} />
        </svg>
      ) : null}
    </span>
  )
}
