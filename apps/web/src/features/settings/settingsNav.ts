import { useContext, type ComponentType } from 'react'
import { ArchiveBox, Flag, UserBlock, Brush, DocumentDownload, Import, Category, Card, Chart, ClipboardText, CloudConnection, Cpu, SecurityUser, Driver, Key, Keyboard, LampCharge, Link2, Lock, MagicStar, Notification as Bell, Setting2 as Settings, ShieldTick as ShieldCheck, SmileCircle, Sms as Mail, Sticker, Danger as TriangleAlert, User, People as Users, UserTag, TaskSquare, Global, Routing, DirectInbox, Tag, SmsTracking, Send2, ShieldCross, Edit2, Headphones, Monitor } from 'reicon-react'
import type { Permission } from '@orbit/api/generated/types.gen'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useBillingEnabled } from '@/features/workspaces/billing'
import { useCanSuggest, useImprovementSettings, useImprovementsEnabled } from '@/features/improvements/api'
import { guestMayOpen } from '@/app/shell/productNavigation'
import { useAgentStatus } from '@/features/agent/api'
import { useMailEnabled } from '@/features/mail/enabled'
import { connectorsPreview } from '@/features/connectors/preview'

/** The API & MCP page: MCP setup, API tokens and connected apps. `/settings/api-tokens` redirects here. */
const API_MCP_PATH = '/settings/api'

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
  /** PROTOTYPE: shown only with the `orbit.connectorsPreview` flag in this browser (.ai/connectors-ux.md). */
  connectorsPreview?: boolean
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
        items: [
          { to: '/settings/mail/domains', label: 'Domains', icon: Global, mailManage: true, mail: true },
          { to: '/settings/mail/providers', label: 'Providers', icon: Routing, mailManage: true, mail: true },
          { to: '/settings/mail/mailboxes', label: 'Mailboxes', icon: DirectInbox, mailManage: true, mail: true },
          { to: '/settings/mail/labels', label: 'Mail labels', icon: Tag, mailManage: true, mail: true },
          { to: '/settings/mail/signature', label: 'Workspace signature', icon: Edit2, mailManage: true, mail: true },
          { to: '/settings/mail/sending', label: 'Sending', icon: Send2, mailManage: true, mail: true },
          { to: '/settings/mail/suppressions', label: 'Suppressions', icon: ShieldCross, mailManage: true, mail: true },
          { to: '/settings/mail/failed', label: 'Failed messages', icon: SmsTracking, mailManage: true, mail: true },
          { to: '/settings/mail/me', label: 'Mail preferences', icon: Mail, mail: true },
        ],
      },
      {
        label: 'Integrations',
        items: [
          { to: '/settings/connectors', label: 'Connectors', icon: Category, connectorsPreview: true },
          { to: '/settings/file-storage', label: 'File storage', icon: CloudConnection },
          { to: '/settings/github', label: 'GitHub', icon: Link2 },
          // MCP setup and connected apps for everyone; API tokens for owners and admins
          { to: '/settings/api', label: 'API & MCP', icon: Key },
          { to: '/settings/agentic', label: 'Agentic', icon: MagicStar, agent: true },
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
        ],
      },
      {
        label: 'Advanced',
        items: [
          { to: '/profile/agentic', label: 'Agentic', icon: MagicStar },
          { to: '/profile/storage', label: 'Storage', icon: Driver },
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
          { to: '/admin/email', label: 'Email', icon: Mail },
          // the Mail app's server switch and the instance's incoming mail providers
          { to: '/admin/mail/server', label: 'Mail server', icon: DirectInbox },
          { to: '/admin/mail/providers', label: 'Mail providers', icon: Routing, mail: true },
          { to: '/admin/limits', label: 'Limits', icon: Chart },
          { to: '/admin/huddles', label: 'Huddles', icon: Headphones },
          { to: '/admin/cloud-browser', label: 'Cloud browser', icon: Monitor },
          { to: '/admin/feedback', label: 'Feedback & fixes', icon: LampCharge, improvements: true },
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

/** A section of the Agentic page. */
export interface AgenticTab {
  to: string
  label: string
  /** Shown only when the server runs the team agent. */
  agent?: boolean
}

export const AGENTIC_TABS: readonly AgenticTab[] = [
  { to: '/settings/agentic', label: 'You' },
  { to: '/settings/agentic/workspace', label: 'Workspace', agent: true },
  { to: '/settings/agentic/agents', label: 'Agents', agent: true },
  { to: '/settings/agentic/routines', label: 'Routines', agent: true },
  { to: '/settings/agentic/skills', label: 'Skills', agent: true },
]

/** Sections that moved: the Admin tab's default model is on the Agents tab now. */
const AGENTIC_MOVED: Readonly<Record<string, string>> = {
  '/settings/agentic/admin': '/settings/agentic/agents',
}

/**
 * The Agentic page's tabs (a page below a tab is that tab's), and where an address that is not a tab goes: its new section, else the first one. With the
 * agent off its tabs hide, but a direct link still opens: the section answers for itself, as these pages always did.
 * `agent`: the server's answer, `null` when it failed. Only an "off" answer sends You (the first tab) to API & MCP, which
 * has the MCP setup that You had: with the agent off You has nothing.
 */
export function agenticTabsView(tabs: readonly AgenticTab[], agent: boolean | null, pathname: string) {
  const path = pathname.replace(/\/+$/, '')
  // A page inside a section (an agent's Internet access) keeps its section's tab.
  const current = tabs.find((tab) => tab.to === path) ?? tabs.slice(1).find((tab) => path.startsWith(`${tab.to}/`))
  const first = agent === false ? API_MCP_PATH : tabs[0].to
  const redirect = current ? (agent === false && current === tabs[0] ? API_MCP_PATH : null) : (AGENTIC_MOVED[path] ?? first)
  return { tabs: tabs.filter((tab) => !tab.agent || agent === true), current, redirect }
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
  const preview = connectorsPreview()
  const mailManager = workspace?.role === 'owner' || workspace?.role === 'admin'
  const area = AREAS[name]
  const sections = area.sections
    .map((section) => ({
      ...section,
      items: section.items.map((item) => (item.improvements ? { ...item, badge: pendingSuggestions } : item)).filter((item) => (!item.permission || permissions.includes(item.permission)) && (!item.cloud || cloud) && (!item.improvements || improvements) && (!item.suggestions || suggestions) && (!item.agent || !agentOff) && (!item.mail || mail) && (!item.mailManage || mailManager) && (!profileOnly || item.to === '/profile') && (!guest || guestMayOpen(item.to)) && (!item.connectorsPreview || preview)),
    }))
    .filter((section) => section.items.length > 0)
  return { ...area, sections }
}
