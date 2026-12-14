import { useEffect, useState } from 'react'
import { Global } from 'reicon-react'
import { type BrowserFrame, browserSite } from '@orbit/api/agentBrowser'

/** How long the agent's pointer stays bright after a step (T3 Code's agent cursor: 700 ms, then faded). */
const POINTER_BRIGHT_MS = 700

/**
 * The agent's tab in the driver's Orbit desktop browser, under the agent's message: the picture after its newest step,
 * where it clicked (a pointer mark that fades), the step and the address. Only the driver gets frames (their own
 * sites). A click on the picture makes it larger; the page itself is in the desktop app's browser panel, where the
 * driver can take control or stop the agent.
 */
export function AgentBrowserPreview({ frame, working }: { frame: BrowserFrame; working: boolean }) {
  const [large, setLarge] = useState(false)
  const [dimAt, setDimAt] = useState<number | null>(null)
  useEffect(() => {
    const timer = window.setTimeout(() => setDimAt(frame.at), POINTER_BRIGHT_MS)
    return () => window.clearTimeout(timer)
  }, [frame.at])
  const site = frame.url ? browserSite(frame.url) : ''
  const failed = frame.status !== 'ok'
  return (
    <figure
      data-slot="agent-browser-preview"
      data-working={working ? '' : undefined}
      className={`mt-2 min-w-0 overflow-hidden rounded-lg border border-border bg-card ${large ? 'max-w-[720px]' : 'max-w-[400px]'}`}
    >
      <div className="flex min-w-0 items-center gap-1.5 border-b border-border px-2.5 py-1.5 text-xs">
        <Global size={13} aria-hidden="true" className="shrink-0 text-muted-foreground" />
        <span className="min-w-0 truncate font-medium text-foreground">{frame.title.trim() || site || 'Browser'}</span>
        <span className="ml-auto flex shrink-0 items-center gap-1 text-muted-foreground">
          {working ? (
            <>
              <span className="size-1.5 animate-pulse rounded-full bg-primary" aria-hidden="true" />
              Live
            </>
          ) : (
            'Last picture'
          )}
        </span>
      </div>
      <button
        type="button"
        onClick={() => setLarge(!large)}
        aria-label={large ? 'Make the browser picture smaller' : 'Make the browser picture larger'}
        className="relative block w-full cursor-zoom-in bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      >
        {frame.image ? (
          <img src={frame.image} alt={`The agent's browser${site ? ` at ${site}` : ''}`} className="block w-full" draggable={false} />
        ) : (
          <span className="flex aspect-video items-center justify-center text-xs text-muted-foreground">Waiting for the first picture…</span>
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
      </button>
      <figcaption className="flex min-w-0 items-center gap-1.5 px-2.5 py-1.5 text-xs">
        <span className={`min-w-0 truncate ${failed ? 'text-destructive' : 'text-foreground/85'}`}>
          {frame.step || 'Working in the browser'}
          {frame.status === 'refused' ? ' · refused' : frame.status === 'failed' ? ' · failed' : ''}
        </span>
        {site ? <span className="ml-auto shrink-0 truncate text-muted-foreground" title={frame.url}>{site}</span> : null}
      </figcaption>
    </figure>
  )
}
