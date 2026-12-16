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
