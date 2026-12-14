import { useEffect } from 'react'
import { appHost } from '@orbit/api/apps'
import { Pane } from '@/components/common/Pane'
import { Button } from '@/components/ui/button'
import { desktopOpenApp } from '@/lib/desktopApp'
import { blockedNote, type OpenItem } from './openItem'

/**
 * The page of an app or bookmark that opens elsewhere: the desktop app's browser panel (opened at once, for an
 * address typed or followed in Orbit), or a new tab because the site refuses frames.
 */
export function OpenedElsewhere({ item, where }: { item: OpenItem; where: 'desktop' | 'blocked' }) {
  useEffect(() => {
    if (where === 'desktop') desktopOpenApp(item.key, item.name, item.url)
  }, [where, item.key, item.name, item.url])
  const again = () => (where === 'desktop' ? desktopOpenApp(item.key, item.name, item.url) : window.open(item.url, '_blank', 'noopener,noreferrer'))
  return (
    <Pane className="items-center justify-center gap-3 p-6 text-center">
      <h1 className="m-0 text-base font-semibold">{item.name}</h1>
      <p className="m-0 max-w-md text-muted-foreground" data-slot="opened-elsewhere">
        {where === 'desktop' ? `${item.name} is open in the Orbit browser, beside Orbit. Its sign-ins stay there.` : blockedNote(item.name)}
      </p>
      <p className="m-0 text-xs text-muted-foreground">{appHost(item.url)}</p>
      <Button type="button" variant="outline" onClick={again}>{where === 'desktop' ? 'Show it again' : 'Open in a new tab'}</Button>
    </Pane>
  )
}
