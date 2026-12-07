import { useRef, useState } from 'react'
import { Add, ArrowUp } from 'reicon-react'
import { Tip } from '@/components/common/Tip'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { MicButton, VoiceStatus } from '@/features/chat/components/composer/MicButton'
import { useFieldVoice, voicePlaceholder } from '@/features/chat/components/composer/useVoiceInput'
import type { AskDonna } from './useAskDonna'

/** Chat's limit for one message. */
const MAX_LENGTH = 4000

/**
 * The small "Ask Donna…" box at the bottom center of every page but Chat. Enter sends the text to the person's DM with
 * the agent and opens the panel; Enter on an empty box opens the panel again. Shift+Enter starts a new line, and the box grows. `+` takes files to the panel's composer.
 * The mic is the chat composer's voice input: the words go into the box, and nothing sends by itself.
 */
export function AskDonnaBar({ ask }: { ask: AskDonna }) {
  const [text, setText] = useState('')
  const picker = useRef<HTMLInputElement>(null)
  const voice = useFieldVoice(text, setText)

  async function submit(files: File[] = []) {
    if (ask.busy) return
    if (await ask.ask(text, files)) setText('')
  }

  return (
    <form
      data-slot="ask-bar"
      aria-label={`Ask ${ask.name}`}
      className="absolute inset-x-0 bottom-4 z-20 mx-auto flex w-[min(440px,calc(100%-2rem))] items-end gap-1 rounded-[1.25rem] border bg-popover p-1 text-popover-foreground shadow-lg transition-[border-color,box-shadow] focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/50"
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
    </form>
  )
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
