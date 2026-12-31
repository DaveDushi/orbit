import { useContext, type ComponentType } from 'react'
import { ArchiveBox, Flag, UserBlock, Brush, DocumentDownload, Import, Category, Card, Chart, ClipboardText, CloudConnection, Cpu, SecurityUser, Driver, Key, Keyboard, LampCharge, Link2, Lock, MagicStar, Notification as Bell, Setting2 as Settings, ShieldTick as ShieldCheck, SmileCircle, Sms as Mail, Sticker, Danger as TriangleAlert, User, People as Users, UserTag, TaskSquare, Global, Routing, DirectInbox, Send2, Headphones, Monitor } from 'reicon-react'
import type { Permission } from '@orbit/api/generated/types.gen'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useBillingEnabled } from '@/features/workspaces/billing'
import { useCanSuggest, useImprovementSettings, useImprovementsEnabled } from '@/features/improvements/api'
import { guestMayOpen } from '@/app/shell/productNavigation'
import { useAgentStatus } from '@/features/agent/api'
import { useMailEnabled } from '@/features/mail/enabled'

/** The API & MCP page: MCP setup, API tokens and connected apps. `/settings/api-tokens` redirects here. */
const API_MCP_PATH = '/settings/api'
/** Settings → Connectors: the services agents use, and the advanced editor that was Agentic → Workspace → Connected services. */
const CONNECTORS_PATH = '/settings/connectors'

export interface SettingsNavItem {
  to: string
  label: string
  icon: ComponentType<{ className?: string }>
  end?: boolean
  /** Shown only to roles that hold this permission. */
  permission?: Permission
  /** Shown only in Orbit Cloud (billing on). */
  cloud?: boolean
  /** Shown only while Suggest a change is on (Admin → General). */
  improvements?: boolean
  /** Shown only to people who may suggest a change (My suggestions). */
  suggestions?: boolean
  /** A count of things that wait for the user (Feedback & fixes: suggestions to approve). */
  badge?: number
  /** Hidden when the server says that it does not run the team agent (shown while that answer loads or fails). */
  agent?: boolean
  /** Shown only while Mail is on for the server. */
  mail?: boolean
  /** Shown only to owners and admins, who manage mail (fork: `mail.manage` is not a published permission). */
  mailManage?: boolean
}

export interface SettingsNavSection {
  label: string
  items: SettingsNavItem[]
}

export type SettingsAreaName = 'settings' | 'profile' | 'admin'

interface SettingsArea {
  title: string
  icon: SettingsNavItem['icon']
  sections: SettingsNavSection[]
}

const AREAS: Record<SettingsAreaName, SettingsArea> = {
  /** The workspace's settings. */
  settings: {
    title: 'Settings',
    icon: Settings,
    sections: [
      {
        label: 'Workspace',
        items: [
          { to: '/settings', label: 'General', icon: Settings, end: true },
          { to: '/settings/members', label: 'Members', icon: Users },
          { to: '/settings/roles', label: 'Roles', icon: UserTag, permission: 'roles.manage' },
          { to: '/settings/billing', label: 'Billing', icon: Card, cloud: true },
        ],
      },
      {
        label: 'Tasks',
        items: [{ to: '/settings/task-fields', label: 'Task fields', icon: TaskSquare }],
      },
      {
        label: 'Chat',
        items: [
          { to: '/settings/emoji', label: 'Emoji', icon: SmileCircle, permission: 'chat.manage' },
          { to: '/settings/stickers', label: 'Stickers', icon: Sticker, permission: 'chat.manage' },
          { to: '/settings/reports', label: 'Reports', icon: Flag, permission: 'chat.manage' },
        ],
      },
      {
        label: 'Mail',
        // the workspace's mail setup, in tabs (MAIL_TABS); each person's own mail choices are in Account → Mail
        items: [{ to: '/settings/mail', label: 'Mail', icon: Mail, mailManage: true, mail: true }],
      },
      {
        label: 'AI',
        items: [
          // the agents and everything about them, in tabs (AGENTIC_TABS)
          { to: '/settings/agentic', label: 'Agents', icon: MagicStar, agent: true },
          // the services the agents use: each person's own sign-ins and the team's
          { to: '/settings/connectors', label: 'Connectors', icon: Category, agent: true },
        ],
      },
      {
        label: 'Integrations',
        items: [
          { to: '/settings/file-storage', label: 'File storage', icon: CloudConnection },
          { to: '/settings/github', label: 'GitHub', icon: Link2 },
          // MCP setup and connected apps for everyone; API tokens for owners and admins
          { to: '/settings/api', label: 'API & MCP', icon: Key },
          { to: '/settings/webhooks', label: 'Webhooks', icon: Global, permission: 'integrations.manage' },
          { to: '/settings/apps', label: 'Apps', icon: Category, permission: 'apps.manage' },
        ],
      },
      {
        label: 'Advanced',
        items: [
          { to: '/settings/import', label: 'Import', icon: Import },
          { to: '/settings/export', label: 'Export', icon: DocumentDownload, permission: 'workspace.export' },
          { to: '/settings/danger-zone', label: 'Danger zone', icon: TriangleAlert, permission: 'workspace.delete' },
        ],
      },
    ],
  },
  /** What belongs to the signed-in person, in every workspace. */
  profile: {
    title: 'Account settings',
    icon: User,
    sections: [
      {
        label: 'Account',
        items: [
          { to: '/profile', label: 'Profile', icon: User, end: true },
          { to: '/profile/security', label: 'Security', icon: Lock },
          { to: '/profile/sessions', label: 'Sessions', icon: ShieldCheck },
          { to: '/profile/github', label: 'GitHub', icon: Link2 },
          { to: '/profile/blocked', label: 'Blocked people', icon: UserBlock },
          { to: '/profile/suggestions', label: 'My suggestions', icon: LampCharge, suggestions: true },
        ],
      },
      {
        label: 'Preferences',
        items: [
          { to: '/profile/appearance', label: 'Appearance', icon: Brush },
          { to: '/profile/notifications', label: 'Notifications', icon: Bell },
          { to: '/profile/shortcuts', label: 'Keyboard shortcuts', icon: Keyboard },
          // personal choices that were in the workspace Settings (UX audit 2026-12-28)
          { to: '/profile/mail', label: 'Mail', icon: Mail, mail: true },
          { to: '/profile/ask-bar', label: 'Ask bar', icon: MagicStar, agent: true },
        ],
      },
      {
        label: 'Advanced',
        items: [
          { to: '/profile/storage', label: 'Device storage', icon: Driver },
        ],
      },
    ],
  },
  /** What belongs to the whole Orbit instance. Only the root user (the account created at setup) sees it. */
  admin: {
    title: 'Admin',
    icon: SecurityUser,
    sections: [
      {
        label: 'Instance',
        items: [
          { to: '/admin', label: 'General', icon: Settings, end: true },
          { to: '/admin/users', label: 'Users', icon: Users },
          { to: '/admin/limits', label: 'Limits', icon: Chart },
          { to: '/admin/huddles', label: 'Huddles', icon: Headphones },
          { to: '/admin/cloud-browser', label: 'Cloud browser', icon: Monitor },
          { to: '/admin/code-workspaces', label: 'Code workspaces', icon: Cpu },
          { to: '/admin/feedback', label: 'Feedback & fixes', icon: LampCharge, improvements: true },
        ],
      },
      {
        label: 'Mail',
        items: [
          // Orbit's own mail (sign-up, invitations, notices); the Mail app's server switch; its incoming providers
          { to: '/admin/email', label: 'Outgoing email (SMTP)', icon: Send2 },
          { to: '/admin/mail/server', label: 'Mail server', icon: DirectInbox },
          { to: '/admin/mail/providers', label: 'Mail providers', icon: Routing, mail: true },
        ],
      },
      {
        label: 'Data',
        items: [
          { to: '/admin/storage', label: 'Storage', icon: CloudConnection },
          { to: '/admin/backups', label: 'Backups', icon: ArchiveBox },
        ],
      },
      {
        label: 'Monitoring',
        items: [
          { to: '/admin/audit', label: 'Audit log', icon: ClipboardText },
          { to: '/admin/jobs', label: 'Background jobs', icon: Cpu },
        ],
      },
    ],
  },
}

/**
 * Where a link opens on a phone. There the area's root (`/settings`) is its menu, so the root page (`end`) has its
 * own path below it.
 */
export const phonePath = (item: SettingsNavItem) => (item.end ? `${item.to}/general` : item.to)

const under = (pathname: string, root: string) => pathname === root || pathname.startsWith(`${root}/`)

/** The settings area a route belongs to; the sidebar shows that area's links instead of the app links. */
export function settingsAreaOf(pathname: string): SettingsAreaName | null {
  if (under(pathname, '/settings')) return 'settings'
  if (under(pathname, '/profile')) return 'profile'
  if (under(pathname, '/admin')) return 'admin'
  return null
}

/** A section (tab) of Settings → Agents. */
export interface AgenticTab {
  to: string
  label: string
  /** Shown only when the server runs the team agent. */
  agent?: boolean
}

export const AGENTIC_TABS: readonly AgenticTab[] = [
  { to: '/settings/agentic/agents', label: 'Agents', agent: true },
  { to: '/settings/agentic/routines', label: 'Routines', agent: true },
  { to: '/settings/agentic/skills', label: 'Skills', agent: true },
  { to: '/settings/agentic/models', label: 'Models', agent: true },
  { to: '/settings/agentic/safety', label: 'Safety', agent: true },
  { to: '/settings/agentic/memory', label: 'Memory', agent: true },
]

/**
 * Sections that moved (`.ai/agentic-settings.md`): the Workspace tab's model key is on Models (its links were
 * about the key and the budget), the Admin tab's default model too. The old You tab (the page's own address, its cards
 * are on the tabs above) opens the first tab.
 */
/** A tab of Settings → Mail (owners and admins). The paths are the old sidebar links', so old links still open. */
export const MAIL_TABS: readonly AgenticTab[] = [
  { to: '/settings/mail/domains', label: 'Domains' },
  { to: '/settings/mail/providers', label: 'Providers' },
  { to: '/settings/mail/mailboxes', label: 'Mailboxes' },
  { to: '/settings/mail/labels', label: 'Labels' },
  { to: '/settings/mail/signature', label: 'Signature' },
  { to: '/settings/mail/sending', label: 'Sending' },
  { to: '/settings/mail/suppressions', label: 'Suppressions' },
  { to: '/settings/mail/failed', label: 'Failed messages' },
]

const AGENTIC_MOVED: Readonly<Record<string, string>> = {
  '/settings/agentic/workspace': '/settings/agentic/models',
  '/settings/agentic/admin': '/settings/agentic/models',
}

/**
 * The Agents page's tabs (a page below a tab is that tab's), and where an address that is not a tab goes: its new
 * section, else the first one. With the agent off its tabs hide, but a direct link to a tab still opens: the section
 * answers for itself, as these pages always did. `agent`: the server's answer, `null` when it failed. Only an "off"
 * answer sends the page's own address (or an unknown one) to API & MCP, which has the MCP setup: nothing else is here then.
 * `search`: the old Connected services sign-in came back to the Workspace tab with `agent_tool_connect`; that card is
 * on Connectors now.
 */
export function agenticTabsView(tabs: readonly AgenticTab[], agent: boolean | null, pathname: string, search = '') {
  const path = pathname.replace(/\/+$/, '')
  // A page inside a section (an agent's Internet access) keeps its section's tab.
  const current = tabs.find((tab) => tab.to === path) ?? tabs.find((tab) => path.startsWith(`${tab.to}/`))
  const moved = path === '/settings/agentic/workspace' && new URLSearchParams(search).has('agent_tool_connect') ? CONNECTORS_PATH : AGENTIC_MOVED[path]
  const first = agent === false ? API_MCP_PATH : tabs[0].to
  const redirect = current ? null : (moved ?? first)
  return { tabs: tabs.filter((tab) => !tab.agent || agent !== false), current, redirect }
}

/** An area's title, icon and the links this person may open. */
/** `profileOnly`: just the Profile page, all that someone with no workspace who is not an operator may open. */
export function useSettingsArea(name: SettingsAreaName, profileOnly = false): SettingsArea {
  const workspace = useContext(WorkspaceContext)?.workspace
  const permissions = workspace?.permissions ?? []
  // a guest sees only the pages it may open (`guestMayOpen`)
  const guest = workspace?.role === 'guest'
  const cloud = useBillingEnabled()
  const improvements = useImprovementsEnabled()
  const suggestions = useCanSuggest()
  const pendingSuggestions = useImprovementSettings().data?.pending_count ?? 0
  const agentOff = useAgentStatus().data?.enabled === false
  const mail = useMailEnabled()
  const mailManager = workspace?.role === 'owner' || workspace?.role === 'admin'
  const area = AREAS[name]
  const sections = area.sections
    .map((section) => ({
      ...section,
      items: section.items.map((item) => (item.improvements ? { ...item, badge: pendingSuggestions } : item)).filter((item) => (!item.permission || permissions.includes(item.permission)) && (!item.cloud || cloud) && (!item.improvements || improvements) && (!item.suggestions || suggestions) && (!item.agent || !agentOff) && (!item.mail || mail) && (!item.mailManage || mailManager) && (!profileOnly || item.to === '/profile') && (!guest || guestMayOpen(item.to))),
    }))
    .filter((section) => section.items.length > 0)
  return { ...area, sections }
}
