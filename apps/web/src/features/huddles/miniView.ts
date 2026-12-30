import { type ReconnectView, reconnectText } from '@orbit/api/huddleReconnect'
import type { ActiveCall } from '@orbit/api/huddleStore'
import type { User } from '@/features/workspaces/models'
import type { DesktopHuddleView } from '@/lib/desktopApp'

/** The huddle as the desktop app's mini window shows it. */
export function miniView(active: ActiveCall, title: string, status: string, people: readonly User[]): DesktopHuddleView {
  const { state } = active
  return {
    title,
    status,
    muted: state.muted,
    camera: state.camera,
    people: (state.huddle?.participants ?? []).map((participant) => ({
      name: participant.id === state.participantId ? 'You' : (people.find((person) => person.id === participant.user_id)?.name ?? 'Member'),
      speaking: state.speaking.includes(participant.id),
      muted: participant.muted,
    })),
  }
}

/** What the mini window shows large: a person's screen, their camera, or their avatar (`track` absent). */
export interface MiniFocus {
  participantId: string
  userId: string
  kind: 'screen' | 'video' | 'avatar'
  track?: MediaStreamTrack
  mine: boolean
}

/**
 * The person the mini window follows: the one of the others who spoke last, while they are still in the huddle and
 * until another one of the others speaks. The person's own voice does not move it.
 */
export function nextSpeaker(current: string | null, active: ActiveCall): string | null {
  const { participantId, speaking, huddle } = active.state
  const present = (id: string | null) => id !== null && id !== participantId && (huddle?.participants ?? []).some((participant) => participant.id === id)
  const others = speaking.filter((id) => present(id))
  if (current !== null && others.includes(current)) return current
  return others[0] ?? (present(current) ? current : null)
}

/**
 * The mini window's large picture, as in Zoom or Meet: a screen of the others wins (the person's own screen is not
 * shown back to them), then the last speaker, then the first of the others with a camera, then the first of the
 * others; alone, the person themselves. `self`: the person's own camera in a small corner, when it is on and the large
 * picture is somebody else.
 */
export function miniFocus(active: ActiveCall, speaker: string | null): { focus: MiniFocus | null; self?: MediaStreamTrack } {
  const { participantId, huddle, remote, local } = active.state
  const participants = huddle?.participants ?? []
  const others = participants.filter((participant) => participant.id !== participantId)
  const screen = others.find((participant) => remote[participant.id]?.screen)
  const chosen = screen ?? others.find((participant) => participant.id === speaker) ?? others.find((participant) => remote[participant.id]?.video) ?? others[0] ?? participants.find((participant) => participant.id === participantId)
  if (!chosen) return { focus: null }
  const mine = chosen.id === participantId
  const track = screen ? remote[screen.id]?.screen : mine ? local.video : remote[chosen.id]?.video
  const focus: MiniFocus = { participantId: chosen.id, userId: chosen.user_id, kind: screen ? 'screen' : track ? 'video' : 'avatar', track, mine }
  return { focus, self: !mine && local.video ? local.video : undefined }
}

/** The huddle's status line: connecting, reconnecting (the person or another one), listening only, or how many people. */
export function statusText(active: ActiveCall, count: number, reconnect: ReconnectView | null, name: (userId: string) => string): string {
  const { status, microphoneError } = active.state
  if (status === 'joining') return 'Connecting…'
  if (status === 'reconnecting') return 'Reconnecting…'
  if (reconnect) return reconnectText(reconnect, name)
  if (microphoneError) return 'Listening only'
  return count === 1 ? 'Only you' : `${count} people`
}
