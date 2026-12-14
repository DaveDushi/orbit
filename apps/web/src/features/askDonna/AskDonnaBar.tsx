import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { Add, ArrowDown2 as ChevronDown, ArrowUp } from 'reicon-react'
import { cn } from 'cn'
import { Tip } from '@/components/common/Tip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useCurrentUser } from '@/features/auth/api'
import { MicButton, VoiceStatus } from '@/features/chat/components/composer/MicButton'
import { useFieldVoice, voicePlaceholder } from '@/features/chat/components/composer/useVoiceInput'
import { Shortcut } from '@/shortcuts/Shortcut'
import { useCommand, useShortcutLabel } from '@/shortcuts/useCommand'
import { askBarMode, askBarSpace, collapsedKey, isTextField, useAskBarCovered } from './askBarState'
import type { AskDonna } from './useAskDonna'

/** Chat's limit for one message. */
const MAX_LENGTH = 4000

/**
 * The small "Ask Donna…" box at the bottom center of every page but Chat. Enter sends the text to the person's DM with
 * the agent and opens the panel; Enter on an empty box opens the panel again. Shift+Enter starts a new line, and the box grows. `+` takes files to the panel's composer.
 * The mic is the chat composer's voice input: the words go into the box, and nothing sends by itself.
 *
 * The bar floats over the page: it sets `--ask-bar-space` on the content column, and the main scroll areas keep that
 * much room after their last item (`ask-bar-room`). The person can collapse it to a round button (kept per person);
 * it hides while a composer or an action bar uses the bottom of the page and while the person types in another field
 * (`askBarMode`). Mod+J opens it from any of these.
 */
export function AskDonnaBar({ ask }: { ask: AskDonna }) {
  const [text, setText] = useState('')
  const picker = useRef<HTMLInputElement>(null)
  const field = useRef<HTMLTextAreaElement>(null)
  const root = useRef<HTMLDivElement>(null)
  const voice = useFieldVoice(text, setText)
  const [collapsed, setCollapsed] = useCollapsed(useCurrentUser().data?.id ?? null)
  const covered = useAskBarCovered()
  const typing = useTypingElsewhere(root)
  // Mod+J over a hidden or collapsed bar: it shows until the focus leaves it
  const [peek, setPeek] = useState(false)
  const mode = askBarMode({ collapsed, covered: covered || typing, peek })
  // collapsed and hidden, the button keeps its place, so the room it takes does not change
  const asButton = collapsed && !peek
  // the field takes the focus once it shows
  const [focusRequest, setFocusRequest] = useState(0)
  useEffect(() => {
    if (focusRequest) field.current?.focus()
  }, [focusRequest])
  useSpaceVariable(root)

  function open() {
    if (mode !== 'bar') setPeek(true)
    setFocusRequest((count) => count + 1)
  }
  useCommand('ask.open', open)
  const shortcut = useShortcutLabel('ask.open')

  async function submit(files: File[] = []) {
    if (ask.busy) return
    if (await ask.ask(text, files)) setText('')
  }

  return (
    <div
      ref={root}
      data-slot="ask-bar"
      data-mode={mode}
      className={cn(
        'pointer-events-none absolute inset-x-0 bottom-4 z-20 flex px-4 transition-[opacity,visibility] duration-150',
        asButton ? 'justify-end' : 'justify-center',
        // a peek shows over the composers and action bars that hide it
        peek && 'z-[45]',
        mode === 'hidden' && 'invisible opacity-0',
      )}
      onBlur={(event) => {
        if (peek && !event.currentTarget.contains(event.relatedTarget)) setPeek(false)
      }}
    >
      {asButton ? (
        <Tip label={<span className="flex items-center gap-2">Ask {ask.name}<Shortcut id="ask.open" /></span>} side="left">
          <Button
            type="button"
            variant="outline"
            size="icon-lg"
            className="pointer-events-auto rounded-full bg-popover shadow-lg dark:bg-popover"
            aria-label={`Ask ${ask.name}`}
            aria-keyshortcuts={shortcut}
            onClick={() => {
              setCollapsed(false)
              setFocusRequest((count) => count + 1)
            }}
          >
            <UserAvatar user={{ name: ask.name, color: 'var(--primary)', avatarUrl: ask.agents.find((agent) => agent.user_id === ask.agentUserId)?.avatar_url ?? null }} size={26} />
          </Button>
        </Tip>
      ) : (
        <form
          aria-label={`Ask ${ask.name}`}
          className="pointer-events-auto flex w-[min(440px,100%)] items-end gap-1 rounded-[1.25rem] border bg-popover p-1 text-popover-foreground shadow-lg transition-[border-color,box-shadow] focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/50"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <AgentPicker ask={ask} />
          <Tip label="Attach files">
            <Button type="button" variant="ghost" size="icon" className="rounded-full" aria-label="Attach files" onClick={() => picker.current?.click()}>
              <Add className="size-5" />
            </Button>
          </Tip>
          <input
            ref={picker}
            type="file"
            multiple
            hidden
            onChange={(event) => {
              const files = Array.from(event.currentTarget.files ?? [])
              event.currentTarget.value = ''
              if (files.length) void submit(files)
            }}
          />
          <Textarea
            ref={field}
            aria-label={`Ask ${ask.name}`}
            placeholder={voicePlaceholder(voice) ?? `Ask ${ask.name}…`}
            value={text}
            maxLength={MAX_LENGTH}
            autoComplete="off"
            rows={1}
            className="min-h-8 min-w-0 flex-1 resize-none rounded-none border-0 bg-transparent px-1 py-1.5 shadow-none focus-visible:ring-0 dark:bg-transparent"
            onChange={(event) => setText(event.currentTarget.value)}
            onKeyDown={(event) => {
              if (event.key === 'Escape') event.currentTarget.blur()
              // Shift+Enter starts a new line; Enter sends, also on an empty box, where the disabled Send button stops the form's own Enter
              if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
                event.preventDefault()
                void submit()
              }
            }}
          />
          <VoiceStatus voice={voice} />
          <MicButton voice={voice} className="rounded-full" />
          <Tip label="Send">
            <Button type="submit" size="icon" className="rounded-full" aria-label="Send" disabled={ask.busy || !text.trim()}>
              <ArrowUp className="size-4" />
            </Button>
          </Tip>
          {/* a peek over a collapsed bar ends by itself when the focus leaves it */}
          {collapsed ? null : (
            <Tip label="Collapse to a button">
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="mb-1 rounded-full text-muted-foreground"
                aria-label="Collapse the Ask bar"
                onClick={() => {
                  setPeek(false)
                  setCollapsed(true)
                }}
              >
                <ChevronDown className="size-4" />
              </Button>
            </Tip>
          )}
        </form>
      )}
    </div>
  )
}

/** The person's choice to show the bar as its round button, kept in this browser per person. */
function useCollapsed(userId: string | null): [boolean, (collapsed: boolean) => void] {
  const [state, setState] = useState<{ userId: string | null; collapsed: boolean }>(() => ({ userId, collapsed: readCollapsed(userId) }))
  // the user is known after the first render
  if (state.userId !== userId) setState({ userId, collapsed: readCollapsed(userId) })
  return [
    state.userId === userId ? state.collapsed : readCollapsed(userId),
    (collapsed) => {
      setState({ userId, collapsed })
      if (userId) window.localStorage.setItem(collapsedKey(userId), String(collapsed))
    },
  ]
}

const readCollapsed = (userId: string | null) => (userId ? window.localStorage.getItem(collapsedKey(userId)) === 'true' : false)

/** Whether the focus is in a text field outside the bar (`root`). */
function useTypingElsewhere(root: RefObject<HTMLElement | null>) {
  const [typing, setTyping] = useState(false)
  useEffect(() => {
    const update = () => {
      const active = document.activeElement
      setTyping(isTextField(active) && !root.current?.contains(active))
    }
    update()
    document.addEventListener('focusin', update)
    document.addEventListener('focusout', update)
    return () => {
      document.removeEventListener('focusin', update)
      document.removeEventListener('focusout', update)
    }
  }, [root])
  return typing
}

/** Sets `--ask-bar-space` on the content column (the bar's parent) to the bar's height, and removes it on unmount. */
function useSpaceVariable(root: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const element = root.current
    const column = element?.parentElement
    if (!element || !column) return
    const update = () => column.style.setProperty('--ask-bar-space', askBarSpace(element.offsetHeight))
    update()
    const observer = new ResizeObserver(update)
    observer.observe(element)
    return () => {
      observer.disconnect()
      column.style.removeProperty('--ask-bar-space')
    }
  }, [root])
}

/** "Automatic" in the picker's radio group (the person's choice `null`). */
const AUTOMATIC = 'automatic'

/**
 * Which agent the bar asks, when the person may use two or more: Automatic (the server's pick) or one agent, kept for
 * this person in this workspace. An agent that cannot run for them now is shown, disabled, with the reason.
 */
function AgentPicker({ ask }: { ask: AskDonna }) {
  if (ask.agents.length < 2) return null
  const current = ask.agents.find((agent) => agent.user_id === ask.agentUserId)
  return (
    <DropdownMenu>
      <Tip label={`Asking ${ask.name}. Change the agent`}>
        <DropdownMenuTrigger render={<Button type="button" variant="ghost" size="icon" className="rounded-full" aria-label={`Agent: ${ask.name}. Change the agent`} />}>
          <UserAvatar user={{ name: ask.name, color: 'var(--primary)', avatarUrl: current?.avatar_url ?? null }} size={24} />
        </DropdownMenuTrigger>
      </Tip>
      <DropdownMenuContent side="top" align="start" className="w-72">
        <DropdownMenuGroup>
          <DropdownMenuLabel>Ask bar agent</DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuRadioGroup value={ask.choice ?? AUTOMATIC} onValueChange={(value: string) => ask.choose(value === AUTOMATIC ? null : value)}>
          <DropdownMenuRadioItem value={AUTOMATIC}>
            <span className="flex flex-col">
              <span>Automatic</span>
              <span className="text-xs text-muted-foreground">{ask.choice ? 'Picks an agent that can run for you' : `Now ${ask.name}`}</span>
            </span>
          </DropdownMenuRadioItem>
          {ask.agents.map((agent) => (
            <DropdownMenuRadioItem key={agent.user_id} value={agent.user_id} disabled={!agent.ready}>
              <span className="flex flex-col">
                <span>{agent.name}</span>
                <span className="text-xs text-muted-foreground">{agent.ready ? (agent.billing === 'workspace' ? 'Paid by the workspace' : 'With your ChatGPT') : agent.reason}</span>
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
