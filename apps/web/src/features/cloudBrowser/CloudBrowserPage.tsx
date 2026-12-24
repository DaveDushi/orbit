import { type FormEvent, type KeyboardEvent, type PointerEvent, useEffect, useRef, useState } from 'react'
import { Add, ArrowLeft, ArrowRight, CloseCircle, Global, Refresh } from 'reicon-react'
import { toast } from 'sonner'
import { agentHoldsFront, type CloudControl, type CloudState, type CloudTab, type FieldKind, fieldKeyboard, keyInput, liveInput, modifierBits, needsYouText, pagePoint, takeOverInputs } from '@orbit/api/cloudBrowser'
import { ApiProblem } from '@orbit/api/problem'
import { confirmAction } from '@/components/common/confirmAction'
import { Pane, PaneHeader, PaneTitle } from '@/components/common/Pane'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { UserAvatar } from '@/components/common/UserAvatar'
import { useMembers } from '@/features/workspaces/api'
import { LoadingText } from '@/components/ui/spinner'
import { useClearCloudBrowser, useCloudBrowser, useStopCloudBrowser } from './api'
import { useCloudLive } from './useCloudLive'

/**
 * `/cloud-browser`: the person's browser on the Orbit server (.ai/cloud-browser.md). Opening the page starts it;
 * the picture is its screen, and clicks, the wheel, keys and paste go to it. An agent works in its own tab (marked with
 * its avatar): the person uses their other tabs meanwhile; in the agent's tab a bar says so with Take over and Stop.
 * "Needs you" (a captcha or a one-time code) shows here too.
 */
export function CloudBrowserPage() {
  const view = useCloudBrowser()
  if (view.isPending) return <Pane className="items-center justify-center"><LoadingText>Loading…</LoadingText></Pane>
  if (view.isError || !view.data.available) {
    return (
      <Pane className="items-center justify-center p-6 text-center">
        <h1 className="m-0 text-base font-semibold">Cloud browser</h1>
        <p className="m-0 mt-1 max-w-md text-muted-foreground">
          {view.isError ? 'The cloud browser could not be loaded.' : view.data.reason}
        </p>
      </Pane>
    )
  }
  return <LiveBrowser />
}

function LiveBrowser() {
  const live = useCloudLive(true)
  const stop = useStopCloudBrowser()
  const clear = useClearCloudBrowser()
  const { state, control, send } = live
  // while the field has focus it shows what the person types, else the page's address
  const [address, setAddress] = useState('')
  const [editing, setEditing] = useState(false)
  const shown = editing ? address : state?.url && state.url !== 'about:blank' ? state.url : ''
  // the agent's tab in front while it works: input there waits for Take over; the person's other tabs stay theirs
  const agentWorks = agentHoldsFront(control, state)
  const go = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setEditing(false)
    event.currentTarget.querySelector('input')?.blur()
    if (address.trim()) send(liveInput.navigate(address.trim()))
  }
  const clearData = async () => {
    const yes = await confirmAction({
      title: 'Clear cloud browser data?',
      description: 'This signs you out of every site in your cloud browser and deletes its cookies, site data and downloads.',
      confirmLabel: 'Clear data',
      danger: true,
    })
    if (!yes) return
    clear.mutate(undefined, {
      onSuccess: () => {
        toast('Cloud browser data cleared')
        live.reconnect()
      },
      onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The data could not be cleared.'),
    })
  }
  return (
    <Pane>
      <PaneHeader>
        <Global className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <PaneTitle render={<h1 className="m-0" />}>Cloud browser</PaneTitle>
        <div className="ml-auto flex items-center gap-2">
          <Button type="button" size="sm" variant="ghost" disabled={live.status !== 'live' || stop.isPending} onClick={() => stop.mutate()}>
            Stop browser
          </Button>
          <Button type="button" size="sm" variant="ghost" disabled={clear.isPending} onClick={() => void clearData()}>
            Clear data
          </Button>
        </div>
      </PaneHeader>
      <div className="flex items-center gap-1 border-b border-border px-2 py-1.5">
        <Button type="button" size="icon-sm" variant="ghost" aria-label="Back" disabled={agentWorks} onClick={() => send(liveInput.back())}><ArrowLeft className="size-4" /></Button>
        <Button type="button" size="icon-sm" variant="ghost" aria-label="Forward" disabled={agentWorks} onClick={() => send(liveInput.forward())}><ArrowRight className="size-4" /></Button>
        <Button type="button" size="icon-sm" variant="ghost" aria-label="Reload" disabled={agentWorks} onClick={() => send(liveInput.reload())}><Refresh className={state?.loading ? 'size-4 animate-spin' : 'size-4'} /></Button>
        <form onSubmit={go} className="min-w-0 flex-1">
          <Input
            aria-label="Address"
            placeholder="Search or enter an address"
            value={shown}
            disabled={agentWorks}
            onFocus={(event) => {
              setAddress(shown)
              setEditing(true)
              event.currentTarget.select()
            }}
            onBlur={() => setEditing(false)}
            onChange={(event) => setAddress(event.target.value)}
            className="h-8"
          />
        </form>
      </div>
      <Tabs state={state} control={control} send={send} />
      <ControlBars control={control} state={state} send={send} />
      {state?.dialog && !agentWorks ? <DialogBar dialog={state.dialog} send={send} /> : null}
      <div className="relative min-h-0 flex-1 bg-muted/40">
        {live.status === 'live' && live.frame && state ? (
          <Screen frame={live.frame} state={state} blocked={agentWorks} send={send} />
        ) : (
          <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center text-sm text-muted-foreground">
            {live.status === 'connecting' || (live.status === 'live' && !live.frame) ? (
              <LoadingText>Starting your cloud browser…</LoadingText>
            ) : (
              <>
                <p className="m-0 max-w-md">{live.message || 'The cloud browser is not running.'}</p>
                <Button type="button" size="sm" onClick={live.reconnect}>Start cloud browser</Button>
              </>
            )}
          </div>
        )}
      </div>
      {live.status === 'live' && state?.focus && !agentWorks && touchScreen() ? <TypeBar focus={state.focus} send={send} /> : null}
    </Pane>
  )
}

/** A phone or tablet: its keyboard opens only for a real input (the picture is no input). */
const touchScreen = () => typeof window !== 'undefined' && window.matchMedia?.('(pointer: coarse)').matches === true

/**
 * On a touch screen, while the page has a focused field: a field whose keyboard matches it (a password field: a
 * hidden password input with the browser's password AutoFill). What it types or pastes goes to the page's field;
 * Backspace and Return are keys. The text goes only over the live socket.
 */
function TypeBar({ focus, send }: { focus: FieldKind; send: (input: object) => void }) {
  const field = fieldKeyboard(focus)
  const [value, setValue] = useState('')
  const key = (name: string) => {
    for (const type of ['down', 'up'] as const) {
      const input = keyInput(type, { key: name })
      if (input) send(input)
    }
  }
  return (
    <form
      data-slot="cloud-type-bar"
      className="flex items-center gap-2 border-t border-border px-3 py-2"
      onSubmit={(event) => {
        event.preventDefault()
        key('Enter')
      }}
    >
      <Input
        key={field.kind}
        type={field.secure ? 'password' : 'text'}
        aria-label={field.secure ? 'Type the password on the page' : 'Type on the page'}
        placeholder={field.placeholder}
        autoComplete={field.autoComplete}
        inputMode={field.inputMode}
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        value={value}
        onChange={(event) => {
          if (event.target.value) send(liveInput.text(event.target.value))
          setValue('')
        }}
        onKeyDown={(event) => {
          if (event.key === 'Backspace' && !value) key('Backspace')
        }}
        className="h-9 flex-1"
      />
      <Button type="button" size="sm" variant="outline" onClick={() => key('Tab')}>Tab</Button>
    </form>
  )
}

/** The tab strip; switching, new and close always work, also while an agent works in its tab. */
function Tabs({ state, control, send }: { state: CloudState | null; control: CloudControl | null; send: (input: object) => void }) {
  if (!state || state.tabs.length === 0) return null
  return (
    <div role="tablist" aria-label="Tabs" className="flex items-center gap-1 overflow-x-auto border-b border-border px-2 py-1">
      {state.tabs.map((tab) => (
        <div key={tab.id} className="flex max-w-56 shrink-0 items-center rounded-md data-[active=true]:bg-secondary" data-active={tab.active}>
          <button
            type="button"
            role="tab"
            aria-selected={tab.active}
            title={`${tab.agent ? `${control?.agent?.agent ?? 'The agent'}'s tab\n` : ''}${tab.title}\n${tab.url}`}
            className="flex min-w-0 items-center gap-1.5 px-2 py-1 text-xs"
            onClick={() => send(liveInput.tab('switch', tab.id))}
          >
            {tab.agent ? <AgentMark control={control} /> : null}
            <span className="min-w-0 truncate">{tab.title || tab.url || 'New tab'}</span>
          </button>
          <button type="button" aria-label={`Close ${tab.title || 'tab'}`} className="px-1 text-muted-foreground" onClick={() => send(liveInput.tab('close', tab.id))}>
            <CloseCircle className="size-3.5" />
          </button>
        </div>
      ))}
      <Button type="button" size="icon-sm" variant="ghost" aria-label="New tab" onClick={() => send(liveInput.tab('new'))}><Add className="size-4" /></Button>
    </div>
  )
}

/** The agent's avatar on its tab (the default agent, or before the first step of a run: a plain mark). */
function AgentMark({ control }: { control: CloudControl | null }) {
  const agent = control?.agent
  const members = useMembers(agent?.agent_id ? agent.workspace_id : null).data ?? []
  const member = agent?.agent_id ? members.find((candidate) => candidate.id === agent.agent_id) : undefined
  return <UserAvatar user={member} name={agent?.agent ?? 'Agent'} size={16} className="shrink-0" />
}

/** The agent's bar and "Needs you" (its questions are approval cards in the chat). */
function ControlBars({ control, state, send }: { control: CloudControl | null; state: CloudState | null; send: (input: object) => void }) {
  if (!control) return null
  const takeOver = () => takeOverInputs(state).forEach(send)
  // the person is in another tab: the agent works on in its own
  const agentTab: CloudTab | undefined = state?.tabs.find((tab) => tab.agent)
  const elsewhere = Boolean(agentTab && !agentTab.active)
  return (
    <>
      {control.agent ? (
        <div data-slot="cloud-agent-bar" className="flex flex-wrap items-center gap-2 border-b border-primary/30 bg-primary/10 px-3 py-1.5 text-sm">
          <span className="min-w-0 flex-1 truncate">
            {control.taken_over ? 'You have control. The agent waits until you give it back.' : <><strong>{control.agent.agent}</strong> is working{elsewhere ? ' in its own tab' : ''}{control.agent.step ? ` · ${control.agent.step}` : ''}</>}
          </span>
          {!control.taken_over && elsewhere && agentTab ? (
            <Button type="button" size="sm" variant="ghost" onClick={() => send(liveInput.tab('switch', agentTab.id))}>Watch</Button>
          ) : null}
          {control.taken_over ? (
            <Button type="button" size="sm" variant="outline" onClick={() => send(liveInput.control('give'))}>Give back</Button>
          ) : (
            <Button type="button" size="sm" variant="outline" onClick={takeOver}>Take over</Button>
          )}
          <Button type="button" size="sm" variant="ghost" onClick={() => send(liveInput.control('stop'))}>Stop</Button>
        </div>
      ) : control.taken_over ? (
        <div className="flex items-center gap-2 border-b border-border px-3 py-1.5 text-sm">
          <span className="flex-1">You have control.</span>
          <Button type="button" size="sm" variant="outline" onClick={() => send(liveInput.control('give'))}>Give back</Button>
        </div>
      ) : null}
      {control.needs_you ? (
        <div data-slot="cloud-needs-you" role="alert" className="flex flex-wrap items-center gap-2 border-b border-border bg-amber-500/15 px-3 py-2 text-sm">
          <span className="min-w-0 flex-1">{needsYouText(control.needs_you)}</span>
          {!control.taken_over ? <Button type="button" size="sm" variant="outline" onClick={takeOver}>Take over</Button> : null}
          <Button type="button" size="sm" onClick={() => send(liveInput.control('done'))}>Done</Button>
        </div>
      ) : null}
    </>
  )
}

function DialogBar({ dialog, send }: { dialog: NonNullable<CloudState['dialog']>; send: (input: object) => void }) {
  const [text, setText] = useState(dialog.default)
  return (
    <div role="alertdialog" aria-label="The page asks" className="flex flex-wrap items-center gap-2 border-b border-border bg-secondary px-3 py-2 text-sm">
      <span className="min-w-0 flex-1 whitespace-pre-wrap">{dialog.message}</span>
      {dialog.type === 'prompt' ? <Input aria-label="Answer" value={text} onChange={(event) => setText(event.target.value)} className="h-8 w-48" /> : null}
      {dialog.type !== 'alert' ? <Button type="button" size="sm" variant="outline" onClick={() => send(liveInput.dialog(false))}>Cancel</Button> : null}
      <Button type="button" size="sm" onClick={() => send(liveInput.dialog(true, text))}>OK</Button>
    </div>
  )
}

/** The page's picture, fitted to the room; mouse, wheel, keys and paste go to the page. */
function Screen({ frame, state, blocked, send }: { frame: string; state: CloudState; blocked: boolean; send: (input: object) => void }) {
  const room = useRef<HTMLDivElement>(null)
  const surface = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState({ width: 0, height: 0 })
  const lastMove = useRef(0)
  const { viewport } = state
  useEffect(() => {
    const element = room.current
    if (!element) return
    const fit = () => {
      const scale = Math.min(element.clientWidth / viewport.width, element.clientHeight / viewport.height)
      setSize({ width: Math.floor(viewport.width * scale), height: Math.floor(viewport.height * scale) })
    }
    fit()
    const observer = new ResizeObserver(fit)
    observer.observe(element)
    return () => observer.disconnect()
  }, [viewport.width, viewport.height])
  // the wheel must not scroll Orbit's page: a listener that may prevent it
  useEffect(() => {
    const element = surface.current
    if (!element) return
    const wheel = (event: WheelEvent) => {
      event.preventDefault()
      if (blocked) return
      const rect = element.getBoundingClientRect()
      send(liveInput.wheel(pagePoint(event.clientX - rect.left, event.clientY - rect.top, rect, viewport), event.deltaX, event.deltaY))
    }
    element.addEventListener('wheel', wheel, { passive: false })
    return () => element.removeEventListener('wheel', wheel)
  }, [blocked, send, viewport])
  const point = (event: PointerEvent<HTMLDivElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    return pagePoint(event.clientX - rect.left, event.clientY - rect.top, rect, viewport)
  }
  const button = (event: PointerEvent) => (event.button === 2 ? 'right' : event.button === 1 ? 'middle' : 'left')
  const key = (type: 'down' | 'up') => (event: KeyboardEvent<HTMLDivElement>) => {
    if (blocked) return
    // paste goes through the paste event (the clipboard's text)
    if (type === 'down' && (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'v') return
    const input = keyInput(type, event)
    if (!input) return
    event.preventDefault()
    send(input)
  }
  return (
    <div ref={room} className="flex h-full w-full items-center justify-center overflow-hidden">
      <div
        ref={surface}
        tabIndex={0}
        role="application"
        aria-label="Cloud browser page"
        data-slot="cloud-screen"
        className="relative touch-none bg-background outline-none select-none focus-visible:ring-2 focus-visible:ring-primary"
        style={{ width: size.width, height: size.height }}
        onContextMenu={(event) => event.preventDefault()}
        onPointerDown={(event) => {
          event.currentTarget.focus()
          if (blocked) return
          event.currentTarget.setPointerCapture(event.pointerId)
          send(liveInput.mouse('down', point(event), button(event), event.detail || 1, modifierBits(event)))
        }}
        onPointerUp={(event) => {
          if (blocked) return
          send(liveInput.mouse('up', point(event), button(event), event.detail || 1, modifierBits(event)))
        }}
        onPointerMove={(event) => {
          const now = Date.now()
          if (blocked || now - lastMove.current < 50) return
          lastMove.current = now
          send({ ...liveInput.mouse('move', point(event), event.buttons ? 'left' : 'none', 0, modifierBits(event)), buttons: event.buttons })
        }}
        onKeyDown={key('down')}
        onKeyUp={key('up')}
        onPaste={(event) => {
          const text = event.clipboardData.getData('text')
          if (!blocked && text) {
            event.preventDefault()
            send(liveInput.text(text))
          }
        }}
      >
        <img src={frame} alt={state.title || 'The cloud browser page'} draggable={false} className="pointer-events-none size-full" />
        {blocked ? <div className="absolute inset-0 cursor-not-allowed" title="An agent is working: Take over to use the browser" /> : null}
      </div>
    </div>
  )
}
