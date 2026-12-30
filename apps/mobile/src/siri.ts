/**
 * Siri on the iPhone (`.ai/carplay.md`): the names Siri learns, and the donations that make Siri suggest people.
 * "Call Rachel on Orbit" comes as a `siri_call` event of the call module (`callkit.ts`). `siri.web.ts` replaces this in the web preview; builds before
 * the Siri build have no native functions and do nothing here.
 */
import { useEffect } from 'react'
import { Platform } from 'react-native'

import { orbitCall } from '../modules/orbit-call'
import { sentDonation, vocabulary } from './data/siri'
import { useOrbit } from './orbit-context'
import { useConversations, useMembers } from './queries'

const native = Platform.OS === 'ios' && orbitCall?.siri === true ? orbitCall : null

/** Tells Siri about a message the person sent, so Siri suggests the conversation's people. */
export function donateSent(conversation: Parameters<typeof sentDonation>[0] | undefined, members: Parameters<typeof sentDonation>[1] | undefined, selfId: string) {
  if (!native || !conversation || !members) return
  const donation = sentDonation(conversation, members, selfId)
  if (donation) native.donateMessage(donation.conversationId, donation.recipients, donation.groupName ?? null).catch(() => undefined)
}

/** Tells Siri about a call the person started. */
export function donateCall(personId: string, name: string) {
  native?.donateCall(personId, name).catch(() => undefined)
}

/**
 * In the signed-in app: asks once for Siri (the system asks only while the choice is open), and keeps the names
 * Siri learns current with the workspace's people and the person's channels, the recent DMs first.
 */
export function useSiri() {
  const { user } = useOrbit()
  const conversations = useConversations().data
  const members = useMembers().data
  useEffect(() => {
    native?.requestSiri().catch(() => undefined)
  }, [])
  useEffect(() => {
    if (!native || !conversations || !members) return
    const recent = [...conversations]
      .filter((conversation) => conversation.kind === 'dm' && conversation.last_message_at)
      .sort((a, b) => (b.last_message_at ?? '').localeCompare(a.last_message_at ?? ''))
      .flatMap((conversation) => conversation.member_ids)
    const people = members.filter((member) => !member.suspended_at && !member.agent_unavailable).map((member) => ({ id: member.user_id, name: member.display_name }))
    const channels = conversations.filter((conversation) => conversation.kind !== 'dm' && !conversation.archived).map((conversation) => ({ id: conversation.id, name: conversation.name }))
    const names = vocabulary(people, channels, recent, user.id)
    native.setVocabulary(names.people.map((item) => item.name), names.channels.map((item) => item.name)).catch(() => undefined)
  }, [conversations, members, user.id])
}
