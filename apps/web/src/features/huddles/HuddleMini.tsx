import { type PointerEvent as ReactPointerEvent, type ReactNode, useCallback, useEffect, useEffectEvent, useState, useSyncExternalStore } from 'react'
import { createPortal } from 'react-dom'
import { ExitPip, Mic, MicOff, PhoneHangup, ScreenShare, ToPip, Video, VideoOff } from 'reicon-react'
import { cn } from 'cn'
import { toast } from 'sonner'
import { Tip } from '@/components/common/Tip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import type { User } from '@/features/workspaces/models'
import { DESKTOP_MINI_URL, type DesktopHuddleView, type DesktopMiniEdge, desktopHuddleMini, desktopHuddleWindow, inDesktopApp } from '@/lib/desktopApp'
import { type ActiveCall, cameraBlocked, huddles } from './call'
import { miniFocus, miniView, nextSpeaker } from './miniView'
import { TrackVideo } from './TrackVideo'

/**
 * The huddle while Orbit is out of sight, as Zoom, Meet or Slack show it: a small dark window with the speaker's camera
 * or a shared screen (else their avatar), the person's own camera in a corner, and mute, camera, screen, leave and
 * back to Orbit on hover. The call stays in this page, and this page draws the window: its document is ours, so the
 * videos are the call's own tracks (`.ai/huddles.md`, "Out of sight").
 * - Desktop app 0.1.28+: the app's frameless always-on-top window, a popup of this page (`window.open`), while the
 *   main window is minimized or behind another app (`apps/desktop/.../mini.rs`).
 * - Desktop app 0.1.26 and 0.1.27: their own window with names only; this sends them the huddle and runs their buttons.
 * - Chromium browsers: Document Picture-in-Picture. It opens by itself when the person leaves the tab during the
 *   huddle (the Media Session `enterpictureinpicture` action, Chrome 120+) and closes when they come back; its button
 *   in the huddle bar opens it by hand.
 */
export function HuddleMini({ active, title, status, people }: { active: ActiveCall; title: string; status: string; people: readonly User[] }) {
  useDesktopWindow(active, JSON.stringify(miniView(active, title, status, people)))
  const desktop = useSyncExternalStore(desktopMini.subscribe, desktopMini.get, () => null)
  const [pip, open] = usePictureInPicture()
  const target = desktop ?? pip.window?.document ?? null
  // the mini window shows cameras and screens: they are pulled while it is open
  useEffect(() => {
    if (!target) return
    huddles.setMini(true)
    return () => huddles.setMini(false)
  }, [target])
  const app = desktop ? desktopHuddleMini() : null
  return (
    <>
      {pip.supported ? (
        <Tip label="Pop out in a small window" side="top">
          <Button type="button" variant="ghost" size="icon" className="text-muted-foreground" onClick={() => void open(false)} aria-label="Pop out in a small window">
            <ToPip size={20} />
          </Button>
        </Tip>
      ) : null}
      {target
        ? createPortal(
            <MiniStage active={active} title={title} status={status} people={people} desktop={app} onBack={() => (app ? app.op('show') : back(pip.window))} />,
            target.body,
          )
        : null}
    </>
  )
}

function runCommand(active: ActiveCall, command: string) {
  const { call, state } = active
  if (command === 'mute' && !state.microphoneError) void call.setMuted(!state.muted)
  else if (command === 'leave') void huddles.leave()
  else if (command === 'screen') void call.setScreen(!state.screen)
  else if (command === 'camera') {
    const blocked = state.camera ? null : cameraBlocked()
    if (blocked) toast(blocked)
    else void call.setCamera(!state.camera)
  }
}

/**
 * Tells the desktop app the huddle (as JSON, so an unchanged huddle is not sent again): every version takes it to know
 * that a huddle runs; 0.1.26 and 0.1.27 show it and send their buttons back.
 */
function useDesktopWindow(active: ActiveCall, json: string) {
  const run = useEffectEvent((command: string) => runCommand(active, command))
  useEffect(() => {
    const mini = desktopHuddleWindow()
    if (!mini) return
    mini.listen(run)
    return () => {
      mini.listen(null)
      mini.show(null)
    }
  }, [])
  useEffect(() => {
    desktopHuddleWindow()?.show(JSON.parse(json) as DesktopHuddleView)
  }, [json])
}

/**
 * The desktop app's mini window (0.1.28+), kept outside React so that a remount of the bar does not lose it. The app
 * makes the window and asks for it (`orbit-huddle-mini` event `open`); the page's `window.open` gets it as a popup.
 * Its blank page loads after the app answered: the page draws when it is there (and again into a new document after
 * a reload in it), then says `ready` and the app shows the window. `close`: the app took the window away.
 */
const desktopMini = (() => {
  let popup: Window | null = null
  let drawn: Document | null = null
  let watch: ReturnType<typeof setInterval> | undefined
  const listeners = new Set<() => void>()
  const set = (next: Document | null) => {
    drawn = next
    for (const listener of listeners) listener()
  }
  const stop = () => {
    clearInterval(watch)
    watch = undefined
    popup = null
    set(null)
  }
  const check = () => {
    if (!popup || popup.closed) return stop()
    try {
      const page = popup.document
      if (page === drawn || page.readyState !== 'complete' || popup.location.hash !== new URL(DESKTOP_MINI_URL).hash) return
      page.title = 'Orbit huddle'
      copyStyles(popup)
      set(page)
      desktopHuddleMini()?.op('ready')
    } catch {
      // not there yet
    }
  }
  if (typeof window !== 'undefined' && inDesktopApp) {
    window.addEventListener('orbit-huddle-mini', (event) => {
      const what = (event as CustomEvent<unknown>).detail
      if (what === 'close') stop()
      else if (what === 'open' && !popup && huddles.running()) {
        popup = window.open(DESKTOP_MINI_URL, 'orbit-huddle-mini')
        if (popup) watch = setInterval(check, 200)
      }
    })
  }
  return {
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    get: () => drawn,
  }
})()

interface PictureInPicture {
  requestWindow(options?: { width?: number; height?: number }): Promise<Window>
  window: Window | null
}

const pictureInPicture = () => (typeof window === 'undefined' ? undefined : (window as Window & { documentPictureInPicture?: PictureInPicture }).documentPictureInPicture)
// a media session action that this browser does not know throws
const ENTER = 'enterpictureinpicture' as MediaSessionAction

function usePictureInPicture() {
  const supported = !inDesktopApp && pictureInPicture() !== undefined
  const [state, setState] = useState<{ window: Window | null; auto: boolean }>({ window: null, auto: false })
  const open = useCallback(async (auto: boolean) => {
    const api = pictureInPicture()
    if (!api || api.window) return
    try {
      const opened = await api.requestWindow({ width: 320, height: 180 })
      opened.document.title = 'Orbit huddle'
      copyStyles(opened)
      opened.addEventListener('pagehide', () => setState({ window: null, auto: false }))
      setState({ window: opened, auto })
    } catch {
      // refused (no click, or the browser's setting is off): the bar stays in the tab
    }
  }, [])
  useEffect(() => {
    if (!supported || !('mediaSession' in navigator)) return
    try {
      navigator.mediaSession.setActionHandler(ENTER, () => void open(true))
    } catch {
      return
    }
    return () => {
      try {
        navigator.mediaSession.setActionHandler(ENTER, null)
      } catch {
        // gone with the page
      }
    }
  }, [supported, open])
  // the window that opened by itself closes when the person is back in the tab; every one closes with the huddle
  useEffect(() => {
    if (!state.window) return
    const opened = state.window
    const visible = () => {
      if (state.auto && document.visibilityState === 'visible') opened.close()
    }
    document.addEventListener('visibilitychange', visible)
    return () => {
      document.removeEventListener('visibilitychange', visible)
      opened.close()
    }
  }, [state])
  return [{ supported, window: state.window }, open] as const
}

/** The page's styles and theme in the mini window (a linked sheet as a link, others through the CSSOM). */
function copyStyles(target: Window) {
  const html = target.document.documentElement
  for (const attribute of document.documentElement.attributes) html.setAttribute(attribute.name, attribute.value)
  target.document.head.querySelectorAll('link[data-orbit-copy]').forEach((link) => link.remove())
  const sheets: CSSStyleSheet[] = []
  for (const sheet of document.styleSheets) {
    if (sheet.href) {
      const link = target.document.createElement('link')
      link.rel = 'stylesheet'
      link.href = sheet.href
      link.dataset.orbitCopy = ''
      target.document.head.append(link)
      continue
    }
    try {
      const copy = new (target as Window & typeof globalThis).CSSStyleSheet()
      copy.replaceSync([...sheet.cssRules].map((rule) => rule.cssText).join('\n'))
      sheets.push(copy)
    } catch {
      // a sheet of another origin cannot be read
    }
  }
  target.document.adoptedStyleSheets = sheets
}

function back(target: Window | null) {
  window.focus()
  target?.close()
}

const EDGES: { edge: DesktopMiniEdge; className: string }[] = [
  { edge: 'n', className: 'inset-x-2 top-0 h-1.5 cursor-ns-resize' },
  { edge: 's', className: 'inset-x-2 bottom-0 h-1.5 cursor-ns-resize' },
  { edge: 'w', className: 'inset-y-2 left-0 w-1.5 cursor-ew-resize' },
  { edge: 'e', className: 'inset-y-2 right-0 w-1.5 cursor-ew-resize' },
  { edge: 'nw', className: 'top-0 left-0 size-2.5 cursor-nwse-resize' },
  { edge: 'se', className: 'right-0 bottom-0 size-2.5 cursor-nwse-resize' },
  { edge: 'ne', className: 'top-0 right-0 size-2.5 cursor-nesw-resize' },
  { edge: 'sw', className: 'bottom-0 left-0 size-2.5 cursor-nesw-resize' },
]

/**
 * The mini window's content: the large picture (`miniFocus`), the person's own camera in a corner, the name and a
 * speaking ring, and the controls on hover. In the desktop app the window has no title bar: the picture moves it, the
 * edges resize it, a double click goes back to Orbit.
 */
function MiniStage({ active, title, status, people, desktop, onBack }: { active: ActiveCall; title: string; status: string; people: readonly User[]; desktop: ReturnType<typeof desktopHuddleMini>; onBack: () => void }) {
  const { state } = active
  const [speaker, setSpeaker] = useState<string | null>(null)
  const next = nextSpeaker(speaker, active)
  if (next !== speaker) setSpeaker(next)
  const { focus, self } = miniFocus(active, next)
  const participants = state.huddle?.participants ?? []
  const shown = focus ? participants.find((participant) => participant.id === focus.participantId) : undefined
  const person = focus ? people.find((candidate) => candidate.id === focus.userId) : undefined
  const name = focus?.mine ? 'You' : (person?.name ?? 'Member')
  const speaking = focus !== null && state.speaking.includes(focus.participantId)
  const onPointerDown = (event: ReactPointerEvent) => {
    if (!desktop || event.button !== 0 || (event.target as Element).closest('button, [data-edge]')) return
    desktop.op('drag')
  }
  return (
    <section
      data-slot="huddle-mini"
      data-speaking={speaking || undefined}
      aria-label={`Huddle in ${title}`}
      className="dark group/mini relative h-svh w-full overflow-hidden bg-background text-foreground select-none"
      onPointerDown={onPointerDown}
      onDoubleClick={(event) => {
        if (desktop && !(event.target as Element).closest('button')) onBack()
      }}
      onContextMenu={(event) => event.preventDefault()}
    >
      {focus?.track ? (
        <TrackVideo key={focus.track.id} track={focus.track} mirrored={focus.mine && focus.kind === 'video'} className={focus.kind === 'screen' ? 'object-contain' : 'object-cover'} />
      ) : focus ? (
        <AvatarTile person={person} name={name} speaking={speaking} />
      ) : null}
      {/* the speaking ring of the large picture */}
      <span aria-hidden className="pointer-events-none absolute inset-0 ring-2 ring-primary ring-inset opacity-0 transition-opacity duration-150 group-data-speaking/mini:opacity-100" />

      {self ? (
        <span className="absolute top-2 right-2 aspect-video w-[28%] min-w-16 overflow-hidden rounded-md shadow-lg ring-1 ring-white/20">
          <TrackVideo track={self} mirrored className="object-cover" />
        </span>
      ) : null}

      {/* the top: what the huddle is; on hover */}
      <header className="pointer-events-none absolute inset-x-0 top-0 flex items-center gap-2 bg-linear-to-b from-black/70 to-transparent px-2.5 pt-2 pb-5 text-xs text-white opacity-0 transition-opacity duration-150 group-hover/mini:opacity-100 group-focus-within/mini:opacity-100">
        <span className="min-w-0 truncate font-medium">{title}</span>
        <span className={cn('shrink-0 text-white/70', self && 'mr-[30%]')}>{status}</span>
      </header>

      {/* the name of the large picture; the controls take its place on hover */}
      <span className="pointer-events-none absolute bottom-2 left-2 flex max-w-[calc(100%-1rem)] items-center gap-1 rounded-md bg-black/60 px-1.5 py-0.5 text-xs text-white transition-opacity duration-150 group-hover/mini:opacity-0 group-focus-within/mini:opacity-0">
        {shown?.muted ? <MicOff className="size-3 shrink-0" aria-label="Muted" /> : null}
        <span className="truncate">{focus?.kind === 'screen' ? `${name}’s screen` : name}</span>
      </span>
      {state.muted ? (
        <span title="You are muted" className="pointer-events-none absolute right-2 bottom-2 flex size-6 items-center justify-center rounded-full bg-destructive text-white transition-opacity duration-150 group-hover/mini:opacity-0 group-focus-within/mini:opacity-0">
          <MicOff className="size-3.5" aria-label="You are muted" />
        </span>
      ) : null}

      <div className="absolute inset-x-0 bottom-0 flex items-center justify-center gap-1.5 bg-linear-to-t from-black/70 to-transparent px-2 pt-6 pb-2 opacity-0 transition-opacity duration-150 group-hover/mini:opacity-100 group-focus-within/mini:opacity-100">
        <MiniButton label={state.muted ? 'Unmute' : 'Mute'} pressed={state.muted} danger={state.muted} disabled={Boolean(state.microphoneError)} onClick={() => runCommand(active, 'mute')}>
          {state.muted ? <MicOff size={16} /> : <Mic size={16} />}
        </MiniButton>
        <MiniButton label={state.camera ? 'Turn the camera off' : 'Turn the camera on'} pressed={state.camera} onClick={() => runCommand(active, 'camera')}>
          {state.camera ? <Video size={16} /> : <VideoOff size={16} />}
        </MiniButton>
        {/* A popup's click does not count as a click in the page that shares, so in the desktop app the share starts in Orbit's window; it can stop here. */}
        {!desktop || state.screen ? (
          <MiniButton label={state.screen ? 'Stop sharing your screen' : 'Share your screen'} pressed={state.screen} onClick={() => runCommand(active, 'screen')}>
            <ScreenShare size={16} />
          </MiniButton>
        ) : null}
        <MiniButton label="Leave the huddle" danger onClick={() => runCommand(active, 'leave')}>
          <PhoneHangup size={16} />
        </MiniButton>
        <MiniButton label="Back to Orbit" onClick={onBack}>
          <ExitPip size={16} />
        </MiniButton>
      </div>

      {desktop ? EDGES.map(({ edge, className }) => <span key={edge} data-edge={edge} aria-hidden className={cn('absolute z-10', className)} onPointerDown={() => desktop.op('resize', edge)} />) : null}
    </section>
  )
}

/** A person without a camera: their avatar on a soft wash of their colour, with a ring that breathes while they speak. */
function AvatarTile({ person, name, speaking }: { person: User | undefined; name: string; speaking: boolean }) {
  return (
    <div className="flex size-full items-center justify-center" style={{ backgroundImage: `radial-gradient(circle at 50% 45%, color-mix(in oklab, ${person?.color ?? 'var(--primary)'} 32%, transparent), transparent 72%)` }}>
      <span data-speaking={speaking || undefined} className="relative flex rounded-full ring-2 ring-transparent ring-offset-2 ring-offset-background transition-shadow duration-150 data-speaking:ring-primary">
        {speaking ? <span aria-hidden className="absolute -inset-1.5 animate-ping rounded-full bg-primary/30 [animation-duration:1.4s]" /> : null}
        <UserAvatar user={person} name={name} size={56} />
      </span>
    </div>
  )
}

function MiniButton({ label, pressed, danger, disabled, onClick, children }: { label: string; pressed?: boolean; danger?: boolean; disabled?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <Button
      type="button"
      size="icon-sm"
      variant={danger ? 'destructive' : 'secondary'}
      aria-label={label}
      aria-pressed={pressed}
      title={label}
      disabled={disabled}
      className={cn('rounded-full shadow-sm', !danger && 'bg-white/15 text-white backdrop-blur-sm hover:bg-white/25', danger && 'bg-destructive text-white hover:bg-destructive/85 dark:bg-destructive dark:hover:bg-destructive/85')}
      onClick={onClick}
    >
      {children}
    </Button>
  )
}

