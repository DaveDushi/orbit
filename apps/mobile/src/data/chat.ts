import type { ChatFileRecord, EmojibaseData, FollowedThreadRecord, ThreadPage } from './chat-api'
import type { CategoryRecord, ConversationRecord, ConversationStateRecord, MemberRecord, MessagePage, MessageRecord } from './orbit'

export interface Person {
  id: string
  name: string
  /** An agent whose card does not list the current user: kept for names, offered in no picker. */
  unavailable?: boolean
  /** An agent: the comment pickers mark it (mentioning it in a doc comment asks it). */
  agent?: boolean
}

const isMember = (conversation: ConversationRecord, userId: string) => conversation.member_ids.includes(userId)
/** A conversation the person is in that is not archived: what the Chat list shows. */
export const isVisible = (conversation: ConversationRecord, userId: string) => isMember(conversation, userId) && !conversation.archived

/**
 * The count badge of a sidebar row, like the web: every unread message when notify is `all`, else mentions only. `unread`
 * makes the name bold.
 */
export function conversationBadge(
  conversation: ConversationRecord,
  state: ConversationStateRecord | undefined,
  userId: string,
): { count: number; unread: boolean } {
  if (!state || !isVisible(conversation, userId)) return { count: 0, unread: false }
  if (state.notify === 'muted') return { count: state.mention_count, unread: false }
  return { count: state.notify === 'all' ? state.unread_count : state.mention_count, unread: state.unread_count > 0 }
}

/** The Chat tab badge: the sum of the row badges, and `unread` while any row is unread (a dot when the count is 0). */
export function chatBadge(
  conversations: readonly ConversationRecord[],
  states: readonly ConversationStateRecord[],
  userId: string,
): { count: number; unread: boolean } {
  const stateById = new Map(states.map((state) => [state.conversation_id, state]))
  const rows = conversations.map((conversation) => conversationBadge(conversation, stateById.get(conversation.id), userId))
  const count = rows.reduce((total, row) => total + row.count, 0)
  return { count, unread: count > 0 || rows.some((row) => row.unread) }
}

export function conversationTitle(conversation: ConversationRecord, people: readonly Person[], userId: string): string {
  if (conversation.kind !== 'dm') return conversation.name
  const nameOf = (id: string) => people.find((person) => person.id === id)?.name ?? 'Unknown'
  if (conversation.self_dm) return `${nameOf(userId)} (you)`
  const peers = conversation.member_ids.filter((id) => id !== userId)
  return peers.length === 0 ? 'Former member' : peers.map(nameOf).join(', ')
}

export interface ChatSection {
  key: string
  title: string
  conversations: ConversationRecord[]
}

const lastActivity = (conversation: ConversationRecord) => conversation.last_message_at ?? conversation.created_at
const byPosition = (a: ConversationRecord, b: ConversationRecord) => a.position - b.position || a.name.localeCompare(b.name)
const byActivity = (a: ConversationRecord, b: ConversationRecord) => lastActivity(b).localeCompare(lastActivity(a)) || (a.id < b.id ? -1 : 1)

/**
 * The web sidebar: Favorites (when any), each category by position, "Channels" for channels without one, then Direct
 * messages by last activity with the DM to yourself first. Only joined, unarchived conversations, and no DM you hid;
 * empty sections are left out, as a phone cannot fill them.
 */
export function chatSections(
  conversations: readonly ConversationRecord[],
  categories: readonly CategoryRecord[],
  states: readonly ConversationStateRecord[],
  userId: string,
): ChatSection[] {
  const favoriteIds = new Set(states.filter((state) => state.favorite).map((state) => state.conversation_id))
  const hiddenIds = new Set(states.filter((state) => state.hidden).map((state) => state.conversation_id))
  const joined = conversations.filter((conversation) => isVisible(conversation, userId) && !hiddenIds.has(conversation.id))
  const favorites = joined.filter((conversation) => favoriteIds.has(conversation.id))
  const rest = joined.filter((conversation) => !favoriteIds.has(conversation.id))
  const channels = rest.filter((conversation) => conversation.kind !== 'dm')
  const categoryIds = new Set(categories.map((category) => category.id))

  const sections: ChatSection[] = [
    {
      key: 'favorites',
      title: 'Favorites',
      conversations: [
        ...favorites.filter((conversation) => conversation.kind !== 'dm').sort((a, b) => a.name.localeCompare(b.name)),
        ...favorites.filter((conversation) => conversation.kind === 'dm').sort(byActivity),
      ],
    },
    ...[...categories]
      .sort((a, b) => a.position - b.position)
      .map((category) => ({
        key: `category-${category.id}`,
        title: category.name,
        conversations: channels.filter((channel) => channel.category_id === category.id).sort(byPosition),
      })),
    {
      key: 'channels',
      title: 'Channels',
      conversations: channels.filter((channel) => !channel.category_id || !categoryIds.has(channel.category_id)).sort(byPosition),
    },
    {
      key: 'dms',
      title: 'Direct messages',
      conversations: rest
        .filter((conversation) => conversation.kind === 'dm')
        .sort((a, b) => Number(b.self_dm) - Number(a.self_dm) || byActivity(a, b)),
    },
  ]
  return sections.filter((section) => section.conversations.length > 0)
}

const MENTION = /<@([^<>\s]+)>|<#([^<>\s]+)>|<!(channel|here)>/g

/** Marks around a mention in a shown message: private-use characters, so no typed text has them (as `markTaskIds`). */
const MENTION_OPEN = '\uE002'
const MENTION_CLOSE = '\uE003'
const MARKED_MENTION = /\uE002([^\uE002\uE003]*)\uE003/

/**
 * Stored body to the text shown: `<@u1>` becomes `@Ada Lovelace`, `<#c1>` becomes `#general`. `marked` puts marks
 * around each mention: they outlast markdown, so the row can show it as the web does (`splitMentions`).
 */
export function decodeMentions(body: string, people: readonly Person[], conversations: readonly Person[], marked = false): string {
  const mark = (text: string) => (marked ? `${MENTION_OPEN}${text}${MENTION_CLOSE}` : text)
  return body.replace(MENTION, (_token, userId?: string, conversationId?: string, global?: string) => {
    if (global) return mark(`@${global}`)
    if (userId) return mark(`@${people.find((person) => person.id === userId)?.name ?? 'unknown'}`)
    return mark(`#${conversations.find((conversation) => conversation.id === conversationId)?.name ?? 'unknown'}`)
  })
}

/** A marked text as parts: plain text, and mentions (`@Ada`, `#general`, `@here`). */
export function splitMentions(text: string): { text: string; mention: boolean }[] {
  return text
    .split(MARKED_MENTION)
    .map((part, index) => ({ text: part, mention: index % 2 === 1 }))
    .filter((part) => part.text !== '')
}

/** A marked text as plain text. */
export const unmarkMentions = (text: string) => text.replace(/[\uE002\uE003]/g, '')

/** The web's `data-mentioned` row: someone else's message that names you, `@channel` or `@here`. */
export const mentionsYou = (message: Pick<MessageRecord, 'author_id' | 'bot' | 'deleted' | 'mentions'>, userId: string) =>
  !message.deleted && !isOwnMessage(message, userId) && (message.mentions.user_ids.includes(userId) || message.mentions.channel || message.mentions.here)

/** The main list of a conversation holds root messages and system rows; a thread reply only when also sent to the channel. */
export const inMainList = (message: MessageRecord) => message.thread_root_id === null || message.also_in_channel

export type MessageRow =
  | { type: 'day'; key: string; at: string }
  | { type: 'message'; key: string; message: MessageRecord; groupStart: boolean }

const CONTINUE_WITHIN = 5 * 60_000
const GROUP_SPAN = 10 * 60_000

/**
 * A message that the user wrote as themself. An integration's message is nobody's own, also not of the member who set
 * the integration up (its `author_id`), as on the web.
 */
export const isOwnMessage = (message: Pick<MessageRecord, 'author_id' | 'bot'>, userId: string) => !message.bot && message.author_id === userId

/** The name a message shows: an integration's name (`bot`, or `bot_name` of a quote or reply preview), else its author's. */
/**
 * Where a tap on a reply's quote goes (the web's `openQuoted`): the quoted message in the list it is shown in, or, for
 * a thread reply also shown in the conversation, its thread at the quoted message. `null` when it quotes nothing.
 */
export function quoteJump(message: Pick<MessageRecord, 'reply_to_id' | 'thread_root_id'>, inThread: boolean): { threadRootId: string | null; messageId: string } | null {
  if (!message.reply_to_id) return null
  return { threadRootId: inThread ? null : message.thread_root_id, messageId: message.reply_to_id }
}

export const authorName = (message: { author_id: string; bot?: { name: string } | null; bot_name?: string | null }, nameOf: (userId: string) => string) =>
  message.bot?.name ?? message.bot_name ?? nameOf(message.author_id)

const groupable = (message: MessageRecord) => message.kind === 'message' && !message.deleted && !message.also_in_channel && !message.forwarded
const localDay = (iso: string) => new Date(iso).toDateString()

/**
 * Messages (oldest first) to rows, like the web: a day separator before the first message of each local day, and for
 * each message whether it starts a group (avatar, name, time) or continues the one above. A reply always starts one.
 */
export function buildMessageRows(messages: readonly MessageRecord[]): MessageRow[] {
  const rows: MessageRow[] = []
  let previous: MessageRecord | null = null
  let groupStartedAt = 0
  for (const message of messages) {
    const at = Date.parse(message.created_at)
    const dayChanged = !previous || localDay(previous.created_at) !== localDay(message.created_at)
    if (dayChanged) rows.push({ type: 'day', key: `day-${message.created_at}`, at: message.created_at })
    const continues =
      previous !== null &&
      !dayChanged &&
      groupable(previous) &&
      groupable(message) &&
      !message.reply_to_id &&
      previous.author_id === message.author_id &&
      previous.bot?.webhook_id === message.bot?.webhook_id &&
      previous.bot?.name === message.bot?.name &&
      at - Date.parse(previous.created_at) < CONTINUE_WITHIN &&
      at - groupStartedAt < GROUP_SPAN
    if (!continues) groupStartedAt = at
    rows.push({ type: 'message', key: message.nonce ?? message.id, message, groupStart: !continues })
    previous = message
  }
  return rows
}

/** The cached pages of one conversation, oldest page first, as TanStack Query keeps an infinite query. */
export interface MessagePages {
  pages: MessagePage[]
  pageParams: unknown[]
}

/**
 * Puts a new or changed message into the cached pages. A changed one replaces its copy wherever it is. A new one is
 * appended to the newest page, but only when that page reaches the present (`after` is null): otherwise it lies beyond
 * what is loaded. Thread replies stay out of the main list.
 */
export function upsertMessage(data: MessagePages, message: MessageRecord): MessagePages {
  if (!inMainList(message)) return data
  const known = data.pages.some((page) => page.items.some((item) => item.id === message.id))
  if (known) {
    return { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.map((item) => (item.id === message.id ? message : item)) })) }
  }
  const last = data.pages.at(-1)
  if (!last || last.after !== null) return data
  // in id order: a message moved back out of a thread (Undo) is older than the newest ones
  const items = [...last.items, message].sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
  return { ...data, pages: [...data.pages.slice(0, -1), { ...last, items }] }
}

export function removeMessage(data: MessagePages, messageId: string): MessagePages {
  return { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.filter((item) => item.id !== messageId) })) }
}

/** The list with `state` in place of the old state of its conversation. */
export function upsertState(states: readonly ConversationStateRecord[], state: ConversationStateRecord): ConversationStateRecord[] {
  return states.some((item) => item.conversation_id === state.conversation_id)
    ? states.map((item) => (item.conversation_id === state.conversation_id ? state : item))
    : [...states, state]
}

/** Ties a sent message to its echo, so sending twice (a retry) stores it once. Hermes has no `crypto.randomUUID`. */
export const newNonce = () => `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`

// ---- who may do what

/** Workspace owners and admins, and custom roles with `chat.manage`, manage every channel and the shared categories. */
export const isChatAdmin = (role: MemberRecord['role'] | undefined, granted = false) => granted || role === 'owner' || role === 'admin'

/** The web's `dmWithUnavailableAgent`: a DM with an agent whose card does not list you stays readable, but takes no new message. */
export function dmWithUnavailableAgent(conversation: ConversationRecord, people: readonly Person[], userId: string): boolean {
  return conversation.kind === 'dm' && conversation.member_ids.some((id) => id !== userId && people.some((person) => person.id === id && person.unavailable === true))
}

export const UNAVAILABLE_AGENT_NOTICE = "Only the people on this agent's list can use it. You can read this conversation, but you cannot send messages."

/**
 * The web's `dmPeersGone`: everyone else in a DM is removed from the workspace, deleted or suspended (a deleted agent is
 * suspended too). Only then may a workspace owner or admin delete it for good; the server checks again.
 */
export function dmPeersGone(conversation: ConversationRecord, members: readonly MemberRecord[], userId: string): boolean {
  if (conversation.kind !== 'dm' || conversation.self_dm) return false
  return conversation.member_ids
    .filter((id) => id !== userId)
    .every((id) => {
      const member = members.find((item) => item.user_id === id)
      return !member || Boolean(member.suspended_at)
    })
}

const counted = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : 's'}`

/** The confirm of a permanent DM delete, as on the web. */
export function dmDeletionText(counts: { messages: number; files: number }): string {
  return `This deletes ${counted(counts.messages, 'message')} and ${counted(counts.files, 'file')} for everyone. This cannot be undone.`
}

export interface ConversationPermissions {
  /** Edit name, topic, category and visibility. The creator, or an admin. */
  canManage: boolean
  /** `#general` cannot be archived. */
  canArchive: boolean
  /** Every workspace member is in a public channel: only a private one can be left. */
  canLeave: boolean
  /** Members of a public channel; those who manage a private one. Never `#general` or a DM. */
  canAddPeople: boolean
  /** Those who manage a private channel that is not the default one. */
  canRemovePeople: boolean
  /** Every member hides a DM in their own list. */
  canHide: boolean
  /** Owners and admins delete a DM for good once everyone else in it is gone (`dmPeersGone`). */
  canDelete: boolean
}

export function conversationPermissions(
  conversation: ConversationRecord,
  userId: string,
  admin: boolean,
  /** An owner or admin, and `dmPeersGone`. */
  deletableDm = false,
): ConversationPermissions {
  const channel = conversation.kind !== 'dm'
  const member = isMember(conversation, userId)
  const manager = channel && (admin || conversation.created_by === userId)
  const canManage = manager && !conversation.archived
  const open = channel && !conversation.is_default && !conversation.archived
  return {
    canManage,
    canArchive: canManage && !conversation.is_default,
    canLeave: conversation.kind === 'private' && member,
    canAddPeople: open && (conversation.kind === 'private' ? manager : member),
    canRemovePeople: open && conversation.kind === 'private' && manager,
    canHide: conversation.kind === 'dm' && member,
    canDelete: conversation.kind === 'dm' && member && deletableDm,
  }
}

/** What a conversation's `…` sheet offers, in order. The UI holds one label, icon and handler for each. */
export type ConversationAction = 'mark-read' | 'favorite' | 'notify' | 'threads' | 'pins' | 'files' | 'members' | 'edit' | 'integrations' | 'hide' | 'delete' | 'leave' | 'archive'

/**
 * The web's `ConversationMenuItems`. The sidebar row has "Mark as read"; the conversation header has Threads, Pinned
 * messages and Files (side panes on a wide screen) and Members instead. Without a state (not a member) only what a
 * visitor can do remains.
 */
export function conversationActions(
  placement: 'row' | 'header',
  state: ConversationStateRecord | undefined,
  permissions: ConversationPermissions,
): ConversationAction[] {
  const actions: ConversationAction[] = []
  if (placement === 'header') actions.push('threads', 'pins', 'files', 'members')
  if (state) {
    if (placement === 'row' && (state.unread_count > 0 || state.mention_count > 0)) actions.push('mark-read')
    actions.push('favorite', 'notify')
  }
  // the web's Edit channel dialog has Settings and Integrations (incoming webhooks) tabs
  if (permissions.canManage) actions.push('edit', 'integrations')
  if (permissions.canHide && state) actions.push('hide')
  if (permissions.canDelete) actions.push('delete')
  if (permissions.canLeave) actions.push('leave')
  if (permissions.canArchive) actions.push('archive')
  return actions
}

/** What the long-press sheet of a message offers, in the web's order. */
export type MessageAction = 'reply' | 'thread' | 'forward' | 'link' | 'copy' | 'select' | 'task' | 'pin' | 'unpin' | 'unread' | 'move' | 'report' | 'block' | 'unblock' | 'edit' | 'delete'

/**
 * The web's `actionsFor`: system rows have none; a deleted message keeps "Reply in thread" and "Copy link"; forward for
 * any message that is not deleted; "Create task" where the reader may make tasks (`canCreateTask`); edit is for your own text
 * (not a forward, not a sticker alone, not an integration's); delete for your own message or a moderator, and an
 * integration's message for a moderator or the channel's creator (`channelCreator`). Reactions sit above the list.
 * "Select text" (the row takes the long press, so its text cannot be selected in place) follows "Copy text" when the
 * message has text.
 */
export function messageActions(
  message: MessageRecord,
  userId: string,
  moderator: boolean,
  options: { inThread: boolean; canWrite: boolean; channelCreator?: boolean; canCreateTask?: boolean; /** You blocked the author. */ authorBlocked: boolean; /** "Move to thread…" (`thread-move.ts`). */ canMove?: boolean },
): MessageAction[] {
  if (message.kind !== 'message') return []
  const own = isOwnMessage(message, userId)
  const actions: MessageAction[] = []
  if (options.canWrite && !message.deleted) actions.push('reply')
  if (!options.inThread) actions.push('thread')
  if (!message.deleted) actions.push('forward')
  actions.push('link')
  if (message.deleted) return actions
  actions.push('copy')
  if (message.body.trim() !== '') actions.push('select')
  if (options.canCreateTask) actions.push('task')
  actions.push(message.pinned ? 'unpin' : 'pin', 'unread')
  if (options.canMove && !options.inThread) actions.push('move')
  // an integration posts as the member who set it up: its message can be reported, but blocking it would block that member
  if (!own || message.bot) actions.push('report')
  if (!own && !message.bot) actions.push(options.authorBlocked ? 'unblock' : 'block')
  const stickerOnly = Boolean(message.sticker_id) && message.body === ''
  if (own && !message.forwarded && !stickerOnly) actions.push('edit')
  if (own || moderator || (message.bot && options.channelCreator)) actions.push('delete')
  return actions
}

// ---- channels and people

export const CHANNEL_NAME_MAX = 80

/** A channel name while it is typed: lowercase, spaces become hyphens. A hyphen at the end stays for the next word. */
export function channelNameInput(value: string): string {
  return value
    .toLowerCase()
    .replace(/\s+/g, '-')
    .replace(/-{2,}/g, '-')
    .replace(/^[-#]+/, '')
    .slice(0, CHANNEL_NAME_MAX)
}

/** The name that is sent: no hyphen at the end. Empty when there is nothing to send. */
export const channelNameFinal = (value: string) => channelNameInput(value).replace(/-+$/, '')

/** People a picker offers: not you, not suspended, not an agent you may not use, not in `excludeIds`; by name. */
export function pickablePeople(members: readonly MemberRecord[], userId: string, excludeIds: readonly string[] = []): Person[] {
  return members
    .filter((member) => member.user_id !== userId && !member.suspended_at && !member.agent_unavailable && !excludeIds.includes(member.user_id))
    .map((member) => ({ id: member.user_id, name: member.display_name }))
    .sort((a, b) => a.name.localeCompare(b.name))
}

/** Who "Add people" offers for a channel: the people not in it yet, and never a guest for a public channel. */
export function addablePeople(conversation: Pick<ConversationRecord, 'kind' | 'member_ids'>, members: readonly MemberRecord[], userId: string): Person[] {
  const allowed = conversation.kind === 'public' ? members.filter((member) => member.role !== 'guest') : members
  return pickablePeople(allowed, userId, conversation.member_ids)
}

/** A channel that has a guest in it (an outside person); a DM says nothing. */
export function hasGuests(conversation: Pick<ConversationRecord, 'kind' | 'member_ids'>, members: readonly MemberRecord[]): boolean {
  if (conversation.kind === 'dm') return false
  const guests = new Set(members.filter((member) => member.role === 'guest').map((member) => member.user_id))
  return conversation.member_ids.some((id) => guests.has(id))
}

/**
 * A new message can go to yourself first, as "Name (you)" (your notes), then `pickablePeople`. As the server requires, a
 * guest is offered only when it shares an open channel with you (and, when you are a guest, everybody is).
 */
export function messageablePeople(members: readonly MemberRecord[], conversations: readonly ConversationRecord[], userId: string): Person[] {
  const me = members.find((member) => member.user_id === userId)
  const shared = new Set(conversations.filter((conversation) => conversation.kind !== 'dm' && !conversation.archived && isMember(conversation, userId)).flatMap((conversation) => conversation.member_ids))
  const reachable = members.filter((member) => (me?.role !== 'guest' && member.role !== 'guest') || shared.has(member.user_id))
  const others = pickablePeople(reachable, userId)
  return me ? [{ id: me.user_id, name: `${me.display_name} (you)` }, ...others] : others
}

export const matchPeople = (people: readonly Person[], text: string) => {
  const query = text.trim().toLowerCase().replace(/^@/, '')
  return query ? people.filter((person) => person.name.toLowerCase().includes(query)) : [...people]
}

// ---- reactions

export function hasReaction(message: MessageRecord, emoji: string, userId: string): boolean {
  return message.reactions.some((reaction) => reaction.emoji === emoji && reaction.user_ids.includes(userId))
}

/** Adds the user's reaction or takes it back; a reaction nobody holds any more is dropped. The optimistic copy of a tap. */
export function toggleReaction(message: MessageRecord, emoji: string, userId: string): MessageRecord {
  const existing = message.reactions.find((reaction) => reaction.emoji === emoji)
  if (!existing) return { ...message, reactions: [...message.reactions, { emoji, user_ids: [userId] }] }
  const userIds = existing.user_ids.includes(userId) ? existing.user_ids.filter((id) => id !== userId) : [...existing.user_ids, userId]
  return {
    ...message,
    reactions: message.reactions.flatMap((reaction) => (reaction !== existing ? [reaction] : userIds.length > 0 ? [{ emoji, user_ids: userIds }] : [])),
  }
}

const DEFAULT_QUICK_REACTIONS = ['👍', '👀', '😂']

/**
 * The quick reactions of the action sheet: the ones the user used most in the loaded messages, then the defaults. A
 * workspace emoji that is no longer in `customEmoji` (deleted) is left out.
 */
export function quickReactions(messages: readonly MessageRecord[], userId: string, customEmoji: ReadonlyMap<string, unknown>, count = 3): string[] {
  const counts = new Map<string, number>()
  for (const message of messages) {
    for (const reaction of message.reactions) {
      const name = customEmojiName(reaction.emoji)
      if (name !== null && !customEmoji.has(name)) continue
      if (reaction.user_ids.includes(userId)) counts.set(reaction.emoji, (counts.get(reaction.emoji) ?? 0) + 1)
    }
  }
  const used = [...counts.entries()].sort((a, b) => b[1] - a[1]).map(([emoji]) => emoji)
  return [...new Set([...used, ...DEFAULT_QUICK_REACTIONS])].slice(0, count)
}

/** `:party_parrot:` → `party_parrot`; anything else is a Unicode emoji. */
export const customEmojiName = (emoji: string) => /^:([a-z0-9_]{2,32}):$/.exec(emoji)?.[1] ?? null

// ---- unreads and threads

export interface UnreadConversation {
  conversation: ConversationRecord
  state: ConversationStateRecord
}

/**
 * A group of the Unreads view: a conversation's unread messages, or a thread's unread replies. `channel` is the state of
 * the thread's conversation when that conversation has its own group too.
 */
export type UnreadGroup =
  | ({ kind: 'conversation' } & UnreadConversation)
  | { kind: 'thread'; conversation: ConversationRecord; thread: FollowedThreadRecord; channel: ConversationStateRecord | null }

/** A reply that was also sent to the channel and that the channel's group shows: its thread group leaves it out. */
export function inChannelGroup(reply: MessageRecord, channel: ConversationStateRecord | null): boolean {
  return reply.also_in_channel && channel !== null && (channel.last_read_message_id === null || reply.id > channel.last_read_message_id)
}

const threadActivity = (thread: FollowedThreadRecord) => thread.last_reply?.created_at ?? thread.root.last_reply_at ?? thread.root.created_at
const groupActivity = (group: UnreadGroup) => (group.kind === 'thread' ? threadActivity(group.thread) : lastActivity(group.conversation))

/**
 * The groups of the Unreads view, newest activity first: unread conversations, and threads with unread replies (followed
 * or not, from `unreadThreads`) in conversations you are a member of. Muted and archived conversations never show here,
 * nor do their threads: the list is checked again against the live states.
 */
export function unreadGroups(
  conversations: readonly ConversationRecord[],
  states: readonly ConversationStateRecord[],
  threads: readonly FollowedThreadRecord[],
  userId: string,
): UnreadGroup[] {
  const stateById = new Map(states.map((state) => [state.conversation_id, state]))
  const conversationGroups = conversations.flatMap((conversation): UnreadGroup[] => {
    const state = stateById.get(conversation.id)
    return state && conversationBadge(conversation, state, userId).unread ? [{ kind: 'conversation', conversation, state }] : []
  })
  const threadGroups = threads.flatMap((thread): UnreadGroup[] => {
    if (thread.state.unread_replies === 0) return []
    const conversation = conversations.find((item) => item.id === thread.conversation_id)
    const state = stateById.get(thread.conversation_id)
    if (!conversation || !state || !isVisible(conversation, userId) || state.notify === 'muted') return []
    const channel = conversationGroups.some((group) => group.conversation.id === conversation.id) ? state : null
    return [{ kind: 'thread', conversation, thread, channel }]
  })
  return [...conversationGroups, ...threadGroups].sort((a, b) => groupActivity(b).localeCompare(groupActivity(a)))
}

/**
 * The newest unread messages of a group: after the read cursor (ids sort by time), not your own, not system rows. Takes
 * a conversation's `last_read_message_id` or a thread's `last_read_reply_id`.
 */
export function unreadMessages(messages: readonly MessageRecord[], cursor: string | null, userId: string, limit = 5): MessageRecord[] {
  return messages
    .filter((message) => message.kind === 'message' && !message.deleted && !isOwnMessage(message, userId) && (cursor === null || message.id > cursor))
    .slice(-limit)
}

/** The Threads view: followed threads with unread replies first, then the newest reply first. */
export function sortFollowedThreads(threads: readonly FollowedThreadRecord[]): FollowedThreadRecord[] {
  const lastReplyAt = (thread: FollowedThreadRecord) => thread.last_reply?.created_at ?? thread.root.last_reply_at ?? thread.root.created_at
  return threads
    .filter((thread) => thread.state.following)
    .sort(
      (a, b) =>
        Number(b.state.unread_replies > 0) - Number(a.state.unread_replies > 0) ||
        lastReplyAt(b).localeCompare(lastReplyAt(a)) ||
        (a.root.id < b.root.id ? 1 : -1),
    )
}

/** The Threads row's badge: followed threads with unread replies. */
export const unreadThreadCount = (threads: readonly FollowedThreadRecord[]) => threads.filter((thread) => thread.state.following && thread.state.unread_replies > 0).length

/** The cached pages of a thread, oldest page first. */
export interface ThreadPages {
  pages: ThreadPage[]
  pageParams: unknown[]
}

/**
 * Puts a message into a cached thread: the root itself, or a reply of it. A new reply joins the newest page when that
 * page reaches the present.
 */
export function upsertThreadMessage(data: ThreadPages, message: MessageRecord): ThreadPages {
  const rootId = data.pages[0]?.root.id
  if (message.id === rootId) return { ...data, pages: data.pages.map((page) => ({ ...page, root: message })) }
  if (message.thread_root_id !== rootId) return data
  const known = data.pages.some((page) => page.items.some((item) => item.id === message.id))
  if (known) return { ...data, pages: data.pages.map((page) => ({ ...page, items: page.items.map((item) => (item.id === message.id ? message : item)) })) }
  const last = data.pages.at(-1)
  if (!last || last.after !== null) return data
  return { ...data, pages: [...data.pages.slice(0, -1), { ...last, items: [...last.items, message] }] }
}

// ---- search

export interface TextSegment {
  text: string
  match: boolean
}

/** Cuts the body at the `[start, end)` ranges of a search hit (UTF-16 offsets, as JavaScript counts). Overlaps merge. */
export function splitByRanges(text: string, ranges: readonly (readonly number[])[]): TextSegment[] {
  const sorted = ranges
    .map(([start = 0, end = 0]) => [Math.max(0, start), Math.min(text.length, end)] as const)
    .filter(([start, end]) => end > start)
    .sort((a, b) => a[0] - b[0])
  const segments: TextSegment[] = []
  let at = 0
  for (const [start, end] of sorted) {
    const last = segments.at(-1)
    if (start <= at && last?.match) {
      if (end > at) {
        segments[segments.length - 1] = { text: last.text + text.slice(at, end), match: true }
        at = end
      }
      continue
    }
    const from = Math.max(start, at)
    if (end <= from) continue
    if (from > at) segments.push({ text: text.slice(at, from), match: false })
    segments.push({ text: text.slice(from, end), match: true })
    at = end
  }
  if (at < text.length) segments.push({ text: text.slice(at), match: false })
  return segments
}

/** A long lead before the first match is cut to its last `lead` characters, from a word start, behind `…`. */
export function leadToFirstMatch(segments: readonly TextSegment[], lead = 60): TextSegment[] {
  const [first, ...rest] = segments
  if (!first || first.match || rest.length === 0 || first.text.length <= lead) return [...segments]
  const tail = first.text.slice(-lead)
  const wordStart = tail.search(/\s/)
  return [{ text: `…${wordStart >= 0 ? tail.slice(wordStart + 1) : tail}`, match: false }, ...rest]
}

// ---- files

export const isImage = (file: ChatFileRecord) => file.mime_type.startsWith('image/')

/** `512 B`, `12 KB`, `3.4 MB`. */
/**
 * The line under a chat file's name: its size, "in Drive" for a file larger than the chat limit, and that the
 * server still makes the playable copy of a video.
 */
export function fileNote(file: ChatFileRecord): string {
  const parts = [fileSize(file.size_bytes)]
  if (file.drive_node_id) parts.push('in Drive')
  if (file.preview?.kind === 'video' && file.preview.status === 'pending') parts.push('Processing the video…')
  return parts.join(' · ')
}

/**
 * What to open for a chat file: a file in Drive through a Drive download URL (its chat URL sends to the bucket, which
 * refuses the session's token), a video through its playable copy once it is made, else the file itself.
 */
export function fileToOpen(file: ChatFileRecord): { kind: 'drive'; nodeId: string } | { kind: 'url'; url: string } {
  if (file.drive_node_id) return { kind: 'drive', nodeId: file.drive_node_id }
  if (file.preview?.kind === 'video' && file.preview.status === 'ready' && file.preview.play_url) return { kind: 'url', url: file.preview.play_url }
  return { kind: 'url', url: file.url }
}

export function fileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

// ---- emoji

export interface EmojiEntry {
  emoji: string
  /** Shortcodes and label words the search matches. */
  names: string[]
}

export interface EmojiGroup {
  key: string
  title: string
  emojis: EmojiEntry[]
}

/** The newest emoji the server's images cover (the web's `EMOJI_VERSION`). */
export const EMOJI_VERSION = 17

/**
 * The web picker's groups from the emojibase files: by group and order, without skin-tone components and without
 * emoji newer than `EMOJI_VERSION`. Search names are the GitHub shortcodes, then the label.
 */
export function emojiGroups(data: EmojibaseData): EmojiGroup[] {
  const titled = (message: string) => message.charAt(0).toUpperCase() + message.slice(1)
  return [...data.groups]
    .filter((group) => group.key !== 'component')
    .sort((a, b) => a.order - b.order)
    .map((group) => ({
      key: group.key,
      title: titled(group.message),
      emojis: data.emojis
        .filter((entry) => entry.group === group.order && entry.version <= EMOJI_VERSION)
        .sort((a, b) => (a.order ?? 0) - (b.order ?? 0))
        .map((entry) => {
          const codes = data.shortcodes[entry.hexcode]
          return { emoji: entry.emoji, names: [...(Array.isArray(codes) ? codes : codes ? [codes] : []), entry.label.toLowerCase()] }
        }),
    }))
    .filter((group) => group.emojis.length > 0)
}

/** Names that start with the query first, then names that contain it; one result per emoji. */
export function searchEmoji(groups: readonly EmojiGroup[], query: string, limit = 64): EmojiEntry[] {
  const text = query.trim().toLowerCase().replace(/^:/, '')
  if (!text) return []
  const all = groups.flatMap((group) => group.emojis)
  const seen = new Set<string>()
  const results: EmojiEntry[] = []
  for (const starts of [true, false]) {
    for (const entry of all) {
      if (results.length >= limit) return results
      if (seen.has(entry.emoji)) continue
      if (entry.names.some((name) => (starts ? name.startsWith(text) : name.includes(text)))) {
        seen.add(entry.emoji)
        results.push(entry)
      }
    }
  }
  return results
}

const BUILT_IN = '😀 😃 😄 😁 😆 😅 😂 🙂 😉 😊 😇 😍 🤩 😘 😋 😜 🤔 🤨 😐 😑 😶 🙄 😏 😬 😌 😴 😷 🤯 😎 🤓 😕 😟 😮 😲 😳 🥺 😢 😭 😱 😤 😡 👍 👎 👏 🙌 🙏 💪 👀 👋 🤝 ✌️ 👌 ❤️ 🧡 💛 💚 💙 💜 🔥 ✨ ⭐ 🎉 🎊 ✅ ❌ ⚠️ 💯 🚀 💡 📌 📎 ☕ 🍕 🎂'

/** The picker's set when the server's emoji data cannot load. */
/** The standard emoji of a shortcode (`ghost`), as the web's `emojiNamed`; `null` when none has it. */
export function emojiNamed(groups: readonly EmojiGroup[], name: string): string | null {
  const text = name.toLowerCase()
  for (const group of groups) {
    const found = group.emojis.find((entry) => entry.names.includes(text))
    if (found) return found.emoji
  }
  return null
}

export const BUILT_IN_EMOJI: EmojiGroup[] = [{ key: 'common', title: 'Common', emojis: BUILT_IN.split(' ').map((emoji) => ({ emoji, names: [] })) }]
