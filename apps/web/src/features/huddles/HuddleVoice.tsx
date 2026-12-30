import { useEffect, useRef, useState } from 'react'
import { Sparkles } from 'reicon-react'
import { toast } from 'sonner'
import { agentFirstName, type HuddleVoiceView, TIPS_NOTE, voiceMark, voiceNotice, voiceThinking } from '@orbit/api/huddleVoice'
import type { Huddle } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { InfoTip } from '@/components/common/InfoTip'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { DropdownMenuItem, DropdownMenuSeparator } from '@/components/ui/dropdown-menu'
import type { User } from '@/features/workspaces/models'
import { listHuddleTips, setHuddleVoiceQuiet, startHuddleVoice, stopHuddleVoice, useHuddleTipSettings, useHuddleVoiceSettings, useSaveHuddleTipSettings } from './api'
import { huddles } from './call'
import type { ActiveCall } from './call'
import { playVoiceChime } from './ringtone'

/**
 * The agent that listens in the huddle (`.ai/huddle-voice.md`): its panel in the bar while it is in the huddle (the
 * mark that everybody sees, its last words or "thinking…", quiet and stop for anyone in the huddle), the sound and the
 * notice when it joins, and "Let the agent listen" in the bar's settings menu. Its voice plays as its seat's audio
 * track, with the speaking ring of its avatar.
 */

const failed = (error: unknown, fallback: string) => toast.error(error instanceof ApiProblem ? error.detail : fallback)

/** The agent's first name, from the members (its bot user is one). */
const agentName = (huddle: Huddle | null | undefined, people: readonly User[]) => agentFirstName(huddle, (id) => people.find((person) => person.id === id)?.name)

/** In the bar's settings menu: turns the agent on when it does not listen (it starts with each huddle by default). */
export function VoiceMenuItem({ active }: { active: ActiveCall }) {
  const { huddle, participantId } = active.state
  const settings = useHuddleVoiceSettings(active.workspaceId).data
  if (!huddle || !participantId || huddle.voice || !settings?.available || !settings.enabled) return null
  return (
    <>
      <DropdownMenuSeparator />
      <DropdownMenuItem
        onClick={() => void startHuddleVoice(active.workspaceId, huddle.id, participantId).catch((error: unknown) => failed(error, 'The agent could not start listening.'))}
      >
        <Sparkles className="size-4" aria-hidden="true" />
        Let the agent listen
      </DropdownMenuItem>
    </>
  )
}

/** The agent's last words, "thinking…", and its switches. */
export function VoicePanel({ active, people, view }: { active: ActiveCall; people: readonly User[]; view: HuddleVoiceView }) {
  const { huddle, participantId } = active.state
  const voice = huddle?.voice
  const [busy, setBusy] = useState(false)
  const [, tick] = useState(0)
  const thinking = voiceThinking(view)
  // "thinking…" ends by itself when no answer comes
  useEffect(() => {
    if (!thinking) return
    const timer = setInterval(() => tick((n) => n + 1), 5000)
    return () => clearInterval(timer)
  }, [thinking])
  if (!huddle || !voice || !participantId) return null
  const name = agentName(huddle, people)
  const act = async (change: () => Promise<void>, fallback: string) => {
    setBusy(true)
    try {
      await change()
    } catch (error) {
      failed(error, fallback)
    } finally {
      setBusy(false)
    }
  }
  const last = view.huddleId === huddle.id ? view.said.at(-1) : undefined
  const mark = voiceMark(huddle, name)
  return (
    <section data-slot="huddle-voice-panel" aria-label={name} className="flex flex-col gap-2 border-t pt-3 text-[0.8125rem]">
      <div className="flex items-center gap-2">
        <span data-slot="huddle-voice-on" data-state={voice.state} className="flex min-w-0 items-center gap-1 rounded-full bg-violet-500/15 px-2 py-0.5 text-xs font-medium text-violet-600 dark:text-violet-300">
          <Sparkles className="size-3 shrink-0" aria-hidden="true" />
          <span className="truncate">{mark?.text}</span>
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-1">
          {voice.state === 'on' ? (
            <Button size="xs" variant="ghost" disabled={busy} onClick={() => void act(() => setHuddleVoiceQuiet(active.workspaceId, huddle.id, participantId, !voice.quiet), 'This did not work.')}>
              {voice.quiet ? 'Allow comments' : 'Only when asked'}
            </Button>
          ) : (
            <Button
              size="xs"
              variant="ghost"
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  await stopHuddleVoice(active.workspaceId, huddle.id, participantId)
                  await startHuddleVoice(active.workspaceId, huddle.id, participantId)
                }, `${name} could not start again.`)
              }
            >
              Try again
            </Button>
          )}
          <Button size="xs" variant="outline" disabled={busy} onClick={() => void act(() => stopHuddleVoice(active.workspaceId, huddle.id, participantId), `${name} could not stop.`)}>
            Stop
          </Button>
        </span>
      </div>
      {voice.state === 'paused' ? (
        <p className="text-xs text-muted-foreground">{voice.detail ?? `${name} stopped listening.`}</p>
      ) : thinking ? (
        <p data-slot="huddle-voice-thinking" className="text-xs text-muted-foreground">
          {name} is thinking…
        </p>
      ) : last ? (
        <p data-slot="huddle-voice-said" className="leading-[1.125rem]">
          <span className="font-medium">{name}: </span>
          {last.text}
          {last.stopped ? <span className="text-muted-foreground"> (stopped)</span> : null}
        </p>
      ) : (
        <p className="text-xs text-muted-foreground">{voice.quiet ? `${name} answers when you say "${name}, …".` : `${name} speaks when asked or with something useful.`}</p>
      )}
      {voice.state === 'on' ? <TipsSection active={active} view={view} /> : null}
    </section>
  )
}

/** When the agent joins: the sound, and the notice until the person closes it (once per huddle). */
export function VoiceNotice({ active, people }: { active: ActiveCall; people: readonly User[] }) {
  const huddle = active.state.huddle
  const chimed = useRef<string | null>(null)
  const [closed, setClosed] = useState<string | null>(null)
  const key = huddle?.voice ? `${huddle.id}:${huddle.voice.started_at}` : null
  const listening = huddle?.voice?.state === 'on'
  // once for each start of the agent, also when the person joins a huddle where it listens already
  useEffect(() => {
    if (!key || !listening || chimed.current === key) return
    chimed.current = key
    playVoiceChime()
  }, [key, listening])
  if (!key || huddle?.voice?.state !== 'on' || closed === key) return null
  return (
    <div role="alert" data-slot="huddle-voice-notice" className="flex flex-col gap-2 rounded-lg bg-violet-500/10 p-2 text-xs leading-[1.125rem]">
      <p>{voiceNotice(agentName(huddle, people))}</p>
      <div className="flex justify-end">
        <Button size="xs" onClick={() => setClosed(key)}>
          OK
        </Button>
      </div>
    </div>
  )
}

/**
 * The person's own private tips: their switch (remembered per person) and the last tips of their own agent. The server
 * sends a tip only to its person; nothing here is shared with the call.
 */
function TipsSection({ active, view }: { active: ActiveCall; view: HuddleVoiceView }) {
  const settings = useHuddleTipSettings(active.workspaceId).data
  const save = useSaveHuddleTipSettings(active.workspaceId)
  const huddleId = active.state.huddle?.id
  const enabled = settings?.enabled === true
  // the tips of this huddle that came before (a reload, a missed event)
  useEffect(() => {
    if (!enabled || !huddleId) return
    void listHuddleTips(active.workspaceId, huddleId)
      .then((tips) => huddles.sawTips(active.workspaceId, huddleId, tips))
      .catch(() => {})
  }, [enabled, active.workspaceId, huddleId])
  if (!settings?.available) return null
  const mine = (settings.agent_name ?? 'Your agent').split(/\s+/)[0]
  const tips = view.huddleId === huddleId ? view.tips : []
  return (
    <div data-slot="huddle-voice-tips" className="flex flex-col gap-1.5 rounded-lg bg-secondary/60 p-2">
      <label className="flex items-center gap-2 text-xs">
        <Switch checked={enabled} disabled={save.isPending} onCheckedChange={(checked) => save.mutate(checked, { onError: (error) => failed(error, 'This did not work.') })} />
        <span className="flex-1">Private tips from {mine}</span>
        <InfoTip text={`${mine}, your own agent, reads this call and may write you a short tip from what only you can see (your notes, mail, chats). ${TIPS_NOTE}`} />
      </label>
      {enabled ? (
        <>
          <p className="text-[0.6875rem] text-muted-foreground">{TIPS_NOTE}</p>
          {tips.map((tip) => (
            <p key={tip.id} data-slot="huddle-voice-tip" className="text-xs leading-4">
              🔒 {tip.text}
            </p>
          ))}
        </>
      ) : null}
    </div>
  )
}
