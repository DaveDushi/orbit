/**
 * Siri on the iPhone (`.ai/carplay.md`): what the app gives the Siri and notification extensions, and what it tells
 * Siri about the people and channels the person writes to. Pure, so the rules are tested without the native module
 * (`siri.ts` sends them).
 *
 * The extensions run without the app: they read the accounts from a keychain item of the app group (the token stays
 * in the keychain), act as the open account in its last workspace, and ask the server which person or channel a
 * spoken name means (`GET …/siri/recipients`).
 */
import { type Accounts, accountKey, type ProxyAccess } from './accounts'

/** The keychain key of the accounts that the extensions read; the item is in the app group's access group. */
export const SHARED_ACCOUNTS_KEY = 'orbit.siri.accounts'
export const APP_GROUP = 'group.com.easytomanage.orbit'

export interface SharedAccount {
  server: string
  userId: string
  token: string
  access?: ProxyAccess
  /** The workspace Siri sends to: the one chosen last in the app. */
  workspaceId?: string
}

export interface SharedAccounts {
  /** The user id of the open account: Siri acts as this one. Null when none is open. */
  active: string | null
  accounts: SharedAccount[]
}

/**
 * The accounts as the extensions read them: those the server confirmed (they have a user id). The notification
 * extension picks the account of the push's user, Siri the open one. Null when there is none: the item is removed.
 */
export function sharedAccounts(accounts: Accounts): SharedAccounts | null {
  const list = accounts.list.flatMap((account): SharedAccount[] =>
    account.userId && account.token ? [{ server: account.server, userId: account.userId, token: account.token, ...(account.access ? { access: account.access } : {}), ...(account.workspaceId ? { workspaceId: account.workspaceId } : {}) }] : [],
  )
  if (list.length === 0) return null
  const open = accounts.list.find((account) => accountKey(account) === accounts.active)
  const active = open?.userId && list.some((account) => account.userId === open.userId && account.server === open.server) ? open.userId : null
  return { active, accounts: list }
}

/**
 * A channel's name as a person says it: "eng-backend" is "eng backend", "#design_team" is "design team". Siri gets
 * this as the group name, so "send a message to eng backend" finds the channel.
 */
export function speakableName(name: string): string {
  return name
    .replace(/[#_\-.·/]+/g, ' ')
    .replace(/[^\p{L}\p{N}' ]+/gu, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

export interface Named {
  id: string
  name: string
}

/** The most names the app gives Siri of each kind: the people and channels the person writes to most recently. */
export const MAX_VOCABULARY = 100

/**
 * The names Siri learns (INVocabulary), the most important first, as Apple asks: the people of the recent
 * conversations, then the other people; the channels the person is in. Each name once (case and accents do not
 * count), without empty names and without the person themselves.
 */
export function vocabulary(people: readonly Named[], channels: readonly Named[], recentIds: readonly string[], selfId: string): { people: Named[]; channels: Named[] } {
  const rank = new Map(recentIds.map((id, index) => [id, index]))
  const unique = (list: readonly Named[], spoken: (name: string) => string) => {
    const seen = new Set<string>()
    return list
      .map((item) => ({ id: item.id, name: spoken(item.name) }))
      .sort((a, b) => (rank.get(a.id) ?? Infinity) - (rank.get(b.id) ?? Infinity) || a.name.localeCompare(b.name) || a.id.localeCompare(b.id))
      .filter((item) => {
        const key = foldName(item.name)
        if (item.id === selfId || key === '' || seen.has(key)) return false
        seen.add(key)
        return true
      })
      .slice(0, MAX_VOCABULARY)
  }
  return { people: unique(people, (name) => name.trim()), channels: unique(channels, speakableName) }
}

/** The name without case and accents, for comparing. */
export const foldName = (name: string) => name.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().replace(/\s+/g, ' ').trim()

/** What the app tells Siri about a message the person sent (INSendMessageIntent donation), so Siri suggests them. */
export interface SentDonation {
  conversationId: string
  /** The people it went to, without the sender. */
  recipients: Named[]
  /** The channel's spoken name; absent for a DM. */
  groupName?: string
}

/**
 * The donation of a message sent in a conversation; null when there is nobody to name (a DM with oneself, a
 * conversation whose members did not load).
 */
export function sentDonation(conversation: { id: string; kind: string; name: string; member_ids: readonly string[] }, members: readonly { user_id: string; display_name: string }[], selfId: string): SentDonation | null {
  const names = new Map(members.map((member) => [member.user_id, member.display_name]))
  if (conversation.kind === 'dm') {
    const recipients = conversation.member_ids.flatMap((id): Named[] => (id !== selfId && names.get(id) ? [{ id, name: names.get(id)! }] : []))
    return recipients.length > 0 ? { conversationId: conversation.id, recipients } : null
  }
  const groupName = speakableName(conversation.name)
  return groupName ? { conversationId: conversation.id, recipients: [], groupName } : null
}

/** "Call Rachel on Orbit": the Siri extension hands the call to the app with the person and the account. */
export interface SiriCall {
  /** The account the call is for (the open account when Siri asked). */
  user_id: string
  workspace_id: string
  /** The person to call. */
  person_id: string
}

/** The call of a user activity from Siri, or null when it is not a well-formed one. */
export function siriCallOf(value: unknown): SiriCall | null {
  if (typeof value !== 'object' || value === null) return null
  const { user_id, workspace_id, person_id } = value as Record<string, unknown>
  return typeof user_id === 'string' && typeof workspace_id === 'string' && typeof person_id === 'string' && user_id && workspace_id && person_id ? { user_id, workspace_id, person_id } : null
}
