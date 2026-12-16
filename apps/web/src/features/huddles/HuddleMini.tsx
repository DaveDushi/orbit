import { useCallback, useEffect, useEffectEvent, useState } from 'react'
import { createPortal } from 'react-dom'
import { Mic, MicOff, PhoneHangup, ToPip, Video, VideoOff } from 'reicon-react'
import { toast } from 'sonner'
import { Tip } from '@/components/common/Tip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import type { User } from '@/features/workspaces/models'
import { type DesktopHuddleView, desktopHuddleWindow, inDesktopApp } from '@/lib/desktopApp'
import { type ActiveCall, cameraBlocked, huddles } from './call'
import { miniView } from './miniView'

/**
 * The huddle while Orbit is out of sight, as in Zoom or Slack: who is in it, who speaks, mute, camera, leave and back
 * to Orbit. The call stays in this page.
 * - Desktop app (0.1.26+): its own small always-on-top window while the main window is minimized or behind another app
 *   (`apps/desktop/.../mini.rs`); this sends it the huddle and runs its buttons.
 * - Chromium browsers: Document Picture-in-Picture. It opens by itself when the person leaves the tab during the
 *   huddle (the Media Session `enterpictureinpicture` action, Chrome 120+) and closes when they come back; its button
 *   in the huddle bar opens it by hand.
 */
export function HuddleMini({ active, title, status, people }: { active: ActiveCall; title: string; status: string; people: readonly User[] }) {
  useDesktopWindow(active, JSON.stringify(miniView(active, title, status, people)))
  const [pip, open] = usePictureInPicture()
  if (!pip.supported) return null
  return (
    <>
      <Tip label="Pop out in a small window" side="top">
        <Button type="button" variant="ghost" size="icon" className="text-muted-foreground" onClick={() => void open(false)} aria-label="Pop out in a small window">
          <ToPip size={20} />
        </Button>
      </Tip>
      {pip.window ? createPortal(<MiniCard active={active} title={title} status={status} people={people} onBack={() => back(pip.window)} />, pip.window.document.body) : null}
    </>
  )
}

function runCommand(active: ActiveCall, command: string) {
  const { call, state } = active
  if (command === 'mute' && !state.microphoneError) void call.setMuted(!state.muted)
  else if (command === 'leave') void huddles.leave()
  else if (command === 'camera') {
    const blocked = state.camera ? null : cameraBlocked()
    if (blocked) toast(blocked)
    else void call.setCamera(!state.camera)
  }
}

/** Sends the huddle to the desktop app's mini window (as JSON, so an unchanged huddle is not sent again). */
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
      const opened = await api.requestWindow({ width: 320, height: 176 })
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

/** The page's styles and theme in the picture-in-picture window (a linked sheet as a link, others through the CSSOM). */
function copyStyles(target: Window) {
  const html = target.document.documentElement
  for (const attribute of document.documentElement.attributes) html.setAttribute(attribute.name, attribute.value)
  const sheets: CSSStyleSheet[] = []
  for (const sheet of document.styleSheets) {
    if (sheet.href) {
      const link = target.document.createElement('link')
      link.rel = 'stylesheet'
      link.href = sheet.href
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

function MiniCard({ active, title, status, people, onBack }: { active: ActiveCall; title: string; status: string; people: readonly User[]; onBack: () => void }) {
  const { state } = active
  const participants = state.huddle?.participants ?? []
  return (
    <section data-slot="huddle-mini" aria-label={`Huddle in ${title}`} className="flex h-svh flex-col gap-2.5 bg-popover p-3 text-popover-foreground">
      <header className="flex items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-[0.8125rem] font-medium">{title}</span>
        <span className="shrink-0 text-xs text-muted-foreground">{status}</span>
      </header>
      <ul aria-label="People in the huddle" className="flex items-center gap-2.5 overflow-hidden p-1">
        {participants.map((participant) => {
          const person = people.find((candidate) => candidate.id === participant.user_id)
          return (
            <li
              key={participant.id}
              data-speaking={state.speaking.includes(participant.id) || undefined}
              title={person?.name ?? 'Member'}
              className="flex shrink-0 rounded-full ring-2 ring-transparent ring-offset-2 ring-offset-popover transition-shadow data-speaking:ring-primary"
            >
              <UserAvatar user={person} name={person?.name ?? 'Member'} size={28} />
            </li>
          )
        })}
      </ul>
      <div className="mt-auto flex items-center gap-1">
        <Button type="button" size="icon" variant={state.muted ? 'secondary' : 'ghost'} aria-pressed={state.muted} aria-label={state.muted ? 'Unmute' : 'Mute'} title={state.muted ? 'Unmute' : 'Mute'} disabled={Boolean(state.microphoneError)} onClick={() => runCommand(active, 'mute')}>
          {state.muted ? <MicOff size={20} /> : <Mic size={20} />}
        </Button>
        <Button type="button" size="icon" variant={state.camera ? 'secondary' : 'ghost'} aria-pressed={state.camera} aria-label={state.camera ? 'Turn the camera off' : 'Turn the camera on'} title={state.camera ? 'Turn the camera off' : 'Turn the camera on'} onClick={() => runCommand(active, 'camera')}>
          {state.camera ? <Video size={20} /> : <VideoOff size={20} />}
        </Button>
        <Button type="button" size="icon" variant="destructive" aria-label="Leave the huddle" title="Leave the huddle" onClick={() => runCommand(active, 'leave')}>
          <PhoneHangup size={20} />
        </Button>
        <Button type="button" size="sm" variant="outline" className="ml-auto" onClick={onBack}>
          Back to Orbit
        </Button>
      </div>
    </section>
  )
}
