import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { Global } from 'reicon-react'
import { type BrowserFrame, frameView } from '@orbit/api/agentBrowser'
import { liveSocketUrl } from '@orbit/api/cloudBrowser'
import { useCurrentUser } from '@/features/auth/api'
import { desktopAction, useDesktopApp } from '@/lib/desktopApp'

/** How long the agent's pointer stays bright after a step (T3 Code's agent cursor: 700 ms, then faded). */
const POINTER_BRIGHT_MS = 700
const EXPANDED = 'orbit.agentBrowserPreview.expanded.'

/** Whether this person wants the picture open under the chip; remembered on this device, per person. */
function useExpandedPreview(): [boolean, (next: boolean) => void] {
  const userId = useCurrentUser().data?.id ?? ''
  const [, rerender] = useState(0)
  let expanded = false
  try {
    expanded = window.localStorage.getItem(EXPANDED + userId) === '1'
  } catch {}
  const set = (next: boolean) => {
    try {
      window.localStorage.setItem(EXPANDED + userId, next ? '1' : '0')
    } catch {}
    rerender((n) => n + 1)
  }
  return [expanded, set]
}

/**
 * The agent's tab in the driver's Orbit desktop browser, under the agent's message (as T3 Code and ChatGPT do it): a
 * compact chip (the site's icon, its host, the step, a Live dot); a click opens the picture after the newest step,
 * with the agent's pointer, and closes it again (remembered). While the desktop app shows the panel, the chip is
 * enough: the page is right there. While the panel is hidden and the agent works, the chip says so and has Show.
 * While the agent works in the driver's cloud browser, a live thumbnail shows it; a click opens it full size.
 */
export function AgentBrowserPreview({ frame, working }: { frame: BrowserFrame; working: boolean }) {
  const [expanded, setExpanded] = useExpandedPreview()
  const desktop = useDesktopApp()
  // a step on the cloud browser: the desktop app's panel has nothing to do with it
  const panelOpen = desktop?.panelOpen === true && !frame.cloud
  const hidden = desktop?.panelOpen === false && working && !frame.cloud
  const { site, title, failedLoad } = frameView(frame)
  const open = expanded && !panelOpen
  const live = frame.cloud === true && working
  const failed = frame.status !== 'ok' || failedLoad
  return (
    <div data-slot="agent-browser-preview" data-working={working ? '' : undefined} data-expanded={open ? '' : undefined} className={`mt-2 min-w-0 ${open ? 'max-w-[400px]' : 'max-w-[480px]'}`}>
      <div className="flex min-w-0 items-center gap-1">
        <button
          type="button"
          data-slot="agent-browser-chip"
          aria-expanded={panelOpen ? undefined : open}
          disabled={panelOpen}
          title={panelOpen ? 'The page is in the Orbit browser beside the chat' : open ? 'Hide the picture' : 'Show the picture'}
          onClick={() => setExpanded(!expanded)}
          className="inline-flex min-w-0 items-center gap-1.5 rounded-full border border-border bg-card px-2.5 py-1 text-xs text-foreground hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none disabled:cursor-default disabled:hover:bg-card"
        >
          <SiteIcon site={site} />
          <span className="min-w-0 truncate font-medium">{failedLoad ? title : site || title}</span>
          <span className={`min-w-0 truncate ${failed ? 'text-destructive' : 'text-muted-foreground'}`}>
            · {hidden ? 'still working in the browser' : frame.step || 'Working in the browser'}
            {frame.status === 'refused' ? ' · refused' : frame.status === 'failed' ? ' · failed' : ''}
          </span>
          {working ? <span data-slot="agent-browser-live" className={`size-1.5 shrink-0 rounded-full bg-primary ${hidden ? 'animate-ping' : 'animate-pulse'}`} aria-label="Live" /> : null}
        </button>
        {frame.cloud ? (
          <Link to="/cloud-browser" data-slot="agent-browser-cloud" className="shrink-0 rounded-full px-2 py-1 text-xs text-muted-foreground hover:bg-muted hover:text-foreground">
            Open cloud browser
          </Link>
        ) : desktop?.panelOpen === undefined ? null : (
          <button type="button" onClick={() => desktopAction('togglePanel')} className="shrink-0 rounded-full px-2 py-1 text-xs text-muted-foreground hover:bg-muted hover:text-foreground" title="Ctrl+Shift+B">
            {panelOpen ? 'Hide browser' : 'Show browser'}
          </button>
        )}
      </div>
      {live ? <CloudThumbnail title={title} /> : open ? <Picture frame={frame} site={site} title={title} /> : null}
    </div>
  )
}

/**
 * The driver's cloud browser, live and small (the server sends one frame every 2 s at most) while the agent works
 * there; a click opens the full cloud browser with Take over and Stop. Only the owner's socket gets frames.
 */
function CloudThumbnail({ title }: { title: string }) {
  const [image, setImage] = useState<string | null>(null)
  useEffect(() => {
    const ws = new WebSocket(liveSocketUrl(window.location.href, true))
    ws.binaryType = 'blob'
    let current: string | null = null
    ws.onmessage = (event) => {
      if (!(event.data instanceof Blob)) return
      const previous = current
      current = URL.createObjectURL(event.data)
      setImage(current)
      if (previous) window.setTimeout(() => URL.revokeObjectURL(previous), 1000)
    }
    return () => {
      ws.close()
      if (current) URL.revokeObjectURL(current)
    }
  }, [])
  return (
    <Link to="/cloud-browser" data-slot="agent-browser-live-thumb" title="Open the cloud browser" className="mt-1.5 block max-w-[320px] overflow-hidden rounded-lg border border-border bg-muted hover:ring-2 hover:ring-ring focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none">
      {image ? (
        <img src={image} alt={`The agent's cloud browser, live: ${title}`} className="block w-full" draggable={false} />
      ) : (
        <span className="flex aspect-video items-center justify-center text-xs text-muted-foreground">Connecting to the cloud browser…</span>
      )}
    </Link>
  )
}

/** The site's own icon, without a request to anyone else; a globe when it has none. */
function SiteIcon({ site }: { site: string }) {
  const [broken, setBroken] = useState(false)
  if (!site || broken) return <Global size={13} aria-hidden="true" className="shrink-0 text-muted-foreground" />
  return <img src={`https://${site}/favicon.ico`} alt="" referrerPolicy="no-referrer" className="size-3.5 shrink-0 rounded-sm" onError={() => setBroken(true)} />
}

/** The picture after the newest step, with the agent's pointer (bright for a moment, then faded). */
function Picture({ frame, site, title }: { frame: BrowserFrame; site: string; title: string }) {
  const [dimAt, setDimAt] = useState<number | null>(null)
  useEffect(() => {
    const timer = window.setTimeout(() => setDimAt(frame.at), POINTER_BRIGHT_MS)
    return () => window.clearTimeout(timer)
  }, [frame.at])
  return (
    <figure data-slot="agent-browser-picture" className="m-0 mt-1.5 overflow-hidden rounded-lg border border-border bg-muted">
      <div className="relative">
        {frame.image ? (
          <img src={frame.image} alt={`The agent's browser${site ? ` at ${site}` : ''}: ${title}`} className="block w-full" draggable={false} />
        ) : (
          <span className="flex aspect-video items-center justify-center text-xs text-muted-foreground">No picture yet</span>
        )}
        {frame.image && frame.pointer ? (
          <span
            data-slot="agent-browser-pointer"
            aria-hidden="true"
            className="pointer-events-none absolute transition-opacity duration-150 motion-reduce:transition-none"
            style={{ left: `${frame.pointer.x * 100}%`, top: `${frame.pointer.y * 100}%`, opacity: dimAt === frame.at ? 0.35 : 1 }}
          >
            <span className="absolute -top-3 -left-3 size-6 rounded-full border-2 border-primary bg-primary/20" />
            <svg viewBox="0 0 16 16" className="relative size-4 drop-shadow" aria-hidden="true">
              <path d="M2 1l11 6.5-4.6 1.1L11 14l-2.1 1-2.6-5.4L2 13z" fill="white" stroke="black" strokeWidth="1" strokeLinejoin="round" />
            </svg>
          </span>
        ) : null}
      </div>
      <figcaption className="truncate px-2.5 py-1 text-xs text-muted-foreground" title={frame.url}>{title}</figcaption>
    </figure>
  )
}
