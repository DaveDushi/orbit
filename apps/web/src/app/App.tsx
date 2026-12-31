import { ConnectionScreen } from './ConnectionScreen'
import { lazy, Suspense, useEffect } from 'react'
import { ConfirmationModalHost } from '@/components/common/ConfirmationModal'
import { Toaster } from '@/components/ui/sonner'
import { NewVersionNotice } from '@/app/NewVersionNotice'
import { Navigate, Outlet, Route, Routes, useNavigate } from 'react-router'
import { MailGate } from '@/features/mail/MailGate'
import { MovedTo } from '@/app/MovedTo'
import { setAppNavigate } from '@/lib/navigateBridge'
import { chatEnabled } from '@/app/shell/productNavigation'
import { AuthGate, GuestGate } from '@/features/auth/AuthGate'
import { AcceptInvitationPage } from '@/features/auth/pages/AcceptInvitationPage'
import { OAuthConsentPage } from '@/features/auth/pages/OAuthConsentPage'
import { AgentSignInPage } from '@/features/agentIntegrations/AgentSignInPage'
import { LoginPage } from '@/features/auth/pages/LoginPage'
import { RecoveryPage } from '@/features/auth/pages/RecoveryPage'
import { ConfirmEmailPage } from '@/features/auth/pages/ConfirmEmailPage'
import { RegisterPage } from '@/features/auth/pages/RegisterPage'
import { SetupPage } from '@/features/auth/pages/SetupPage'
import { WorkspaceProvider } from '@/features/workspaces/WorkspaceProvider'
import { PublicSharePage } from '@/features/drive/pages/PublicSharePage'
import { LegalPage } from '@/features/legal/LegalPage'
import { GuestWorkspaceGate } from '@/features/workspaces/GuestWorkspaceGate'

// The signed-in app loads on first use, one chunk per area, so the sign-in pages load only what they need.
const loadShell = () => import('@/app/shell/AppShell')
const loadChat = () => import('@/features/chat/pages/ChatPage')
const loadTasks = () => import('./taskPages')
const loadHome = () => import('@/features/home/pages/HomePage')
const loadDocs = () => import('@/features/docs/pages/DocsPage')
const loadDrive = () => import('@/features/drive/pages/DrivePage')
const loadSettings = () => import('./settingsPages')
const loadApps = () => import('@/features/apps/AppPage')
const loadInbox = () => import('@/features/inbox/pages/InboxPage')
const loadOnboarding = () => import('@/features/onboarding/OnboardingPage')
const loadPulls = () => import('@/features/pulls/pages/PullListPage')
const loadPullRedirect = () => import('@/features/pulls/PullOverlay')
const ChatPage = lazy(() => loadChat().then((module) => ({ default: module.ChatPage })))
const PullListPage = lazy(() => loadPulls().then((module) => ({ default: module.PullListPage })))
const PullRedirect = lazy(() => loadPullRedirect().then((module) => ({ default: module.PullRedirect })))
const GithubAccountPage = lazy(() => loadSettings().then((module) => ({ default: module.GithubAccountPage })))
const ProjectSettingsPage = lazy(() => loadTasks().then((module) => ({ default: module.ProjectSettingsPage })))
const TasksPage = lazy(() => loadTasks().then((module) => ({ default: module.TasksPage })))
const HomePage = lazy(() => loadHome().then((module) => ({ default: module.HomePage })))
const TaskTrashPage = lazy(() => loadTasks().then((module) => ({ default: module.TaskTrashPage })))
const TrashedTaskPage = lazy(() => loadTasks().then((module) => ({ default: module.TrashedTaskPage })))
const TrashedProjectPage = lazy(() => loadTasks().then((module) => ({ default: module.TrashedProjectPage })))
const DocsPage = lazy(() => loadDocs().then((module) => ({ default: module.DocsPage })))
const DrivePage = lazy(() => loadDrive().then((module) => ({ default: module.DrivePage })))
const HuddleNotesPage = lazy(() => import('@/features/huddles/HuddleNotesPage').then((module) => ({ default: module.HuddleNotesPage })))
const BrowserPage = lazy(() => import('@/features/browser/BrowserPage').then((module) => ({ default: module.BrowserPage })))
const AccountLayout = lazy(() => loadSettings().then((module) => ({ default: module.AccountLayout })))
const AdminLayout = lazy(() => loadSettings().then((module) => ({ default: module.AdminLayout })))
const SettingsLayout = lazy(() => loadSettings().then((module) => ({ default: module.SettingsLayout })))
const AdminAuditPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminAuditPage })))
const AdminBackupsPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminBackupsPage })))
const AdminEmailPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminEmailPage })))
const AdminMailPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminMailPage })))
const AdminMailProvidersPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminMailProvidersPage })))
const MailDomainsPage = lazy(() => loadSettings().then((module) => ({ default: module.MailDomainsPage })))
const MailProvidersPage = lazy(() => loadSettings().then((module) => ({ default: module.MailProvidersPage })))
const MailMailboxesPage = lazy(() => loadSettings().then((module) => ({ default: module.MailMailboxesPage })))
const MailLabelsPage = lazy(() => loadSettings().then((module) => ({ default: module.MailLabelsPage })))
const FailedMailPage = lazy(() => loadSettings().then((module) => ({ default: module.FailedMailPage })))
const MailSendingPage = lazy(() => loadSettings().then((module) => ({ default: module.MailSendingPage })))
const MailSuppressionsPage = lazy(() => loadSettings().then((module) => ({ default: module.MailSuppressionsPage })))
const MyMailPage = lazy(() => loadSettings().then((module) => ({ default: module.MyMailPage })))
const MailTabs = lazy(() => loadSettings().then((module) => ({ default: module.MailTabs })))
const AskBarPage = lazy(() => loadSettings().then((module) => ({ default: module.AskBarPage })))
const WorkspaceSignaturePage = lazy(() => loadSettings().then((module) => ({ default: module.WorkspaceSignaturePage })))
const MailPage = lazy(() => import('@/features/mail/pages/MailPage').then((module) => ({ default: module.MailPage })))
const AdminJobsPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminJobsPage })))
const AdminLimitsPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminLimitsPage })))
const AdminHuddlesPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminHuddlesPage })))
const AdminCloudBrowserPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminCloudBrowserPage })))
const AdminCodeWorkspacesPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminCodeWorkspacesPage })))
const CloudBrowserPage = lazy(() => import('@/features/cloudBrowser/CloudBrowserPage').then((module) => ({ default: module.CloudBrowserPage })))
const AdminStoragePage = lazy(() => loadSettings().then((module) => ({ default: module.AdminStoragePage })))
const AdminSettingsPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminSettingsPage })))
const AdminUsersPage = lazy(() => loadSettings().then((module) => ({ default: module.AdminUsersPage })))
const FeedbackPage = lazy(() => loadSettings().then((module) => ({ default: module.FeedbackPage })))
const MySuggestionsPage = lazy(() => loadSettings().then((module) => ({ default: module.MySuggestionsPage })))
const GeneralPage = lazy(() => loadSettings().then((module) => ({ default: module.GeneralPage })))
const GithubPage = lazy(() => loadSettings().then((module) => ({ default: module.GithubPage })))
const EmojiPage = lazy(() => loadSettings().then((module) => ({ default: module.EmojiPage })))
const DangerZonePage = lazy(() => loadSettings().then((module) => ({ default: module.DangerZonePage })))
const ExportPage = lazy(() => loadSettings().then((module) => ({ default: module.ExportPage })))
const ImportPage = lazy(() => loadSettings().then((module) => ({ default: module.ImportPage })))
const BillingPage = lazy(() => loadSettings().then((module) => ({ default: module.BillingPage })))
const MembersPage = lazy(() => loadSettings().then((module) => ({ default: module.MembersPage })))
const RolesPage = lazy(() => loadSettings().then((module) => ({ default: module.RolesPage })))
const WebhooksPage = lazy(() => loadSettings().then((module) => ({ default: module.WebhooksPage })))
const TaskFieldsPage = lazy(() => loadSettings().then((module) => ({ default: module.TaskFieldsPage })))
const SecurityPage = lazy(() => loadSettings().then((module) => ({ default: module.SecurityPage })))
const SessionsPage = lazy(() => loadSettings().then((module) => ({ default: module.SessionsPage })))
const AgenticTabs = lazy(() => loadSettings().then((module) => ({ default: module.AgenticTabs })))
const AgenticRoutines = lazy(() => loadSettings().then((module) => ({ default: module.AgenticRoutines })))
const AgenticSkills = lazy(() => loadSettings().then((module) => ({ default: module.AgenticSkills })))
const AgenticAgents = lazy(() => loadSettings().then((module) => ({ default: module.AgenticAgents })))
const AgenticInternetAccess = lazy(() => loadSettings().then((module) => ({ default: module.AgenticInternetAccess })))
const AgenticModels = lazy(() => loadSettings().then((module) => ({ default: module.AgenticModels })))
const AgenticSafety = lazy(() => loadSettings().then((module) => ({ default: module.AgenticSafety })))
const AgenticMemory = lazy(() => loadSettings().then((module) => ({ default: module.AgenticMemory })))
const ShortcutsPage = lazy(() => loadSettings().then((module) => ({ default: module.ShortcutsPage })))
const StickersPage = lazy(() => loadSettings().then((module) => ({ default: module.StickersPage })))
const BlockedPeoplePage = lazy(() => loadSettings().then((module) => ({ default: module.BlockedPeoplePage })))
const ReportsPage = lazy(() => loadSettings().then((module) => ({ default: module.ReportsPage })))
const StoragePage = lazy(() => loadSettings().then((module) => ({ default: module.StoragePage })))
const NotificationsPage = lazy(() => loadSettings().then((module) => ({ default: module.NotificationsPage })))
const ApiMcpPage = lazy(() => loadSettings().then((module) => ({ default: module.ApiMcpPage })))
const ConnectorsPage = lazy(() => loadSettings().then((module) => ({ default: module.ConnectorsPage })))
const FileStoragePage = lazy(() => loadSettings().then((module) => ({ default: module.FileStoragePage })))
const ProfilePage = lazy(() => loadSettings().then((module) => ({ default: module.ProfilePage })))
const AppearancePage = lazy(() => loadSettings().then((module) => ({ default: module.AppearancePage })))
const AppPage = lazy(() => loadApps().then((module) => ({ default: module.AppPage })))
const BookmarkPage = lazy(() => import('@/features/apps/BookmarkPage').then((module) => ({ default: module.BookmarkPage })))
const AppsSettingsPage = lazy(() => loadSettings().then((module) => ({ default: module.AppsSettingsPage })))
const InboxPage = lazy(() => loadInbox().then((module) => ({ default: module.InboxPage })))
const OnboardingPage = lazy(() => loadOnboarding().then((module) => ({ default: module.OnboardingPage })))
const ViewsPage = lazy(() => loadTasks().then((module) => ({ default: module.ViewsPage })))

// A signed-in start URL loads its code while the session check runs, not after it, and the shell waits for the start
// page, so the first screen shows at once and not in parts. The editor is not loaded here: on a phone its download
// delayed the session check by seconds (the editor still starts when the page shows it).
const startPath = window.location.pathname
const startAreas: Record<string, () => Promise<unknown>> = {
  '': loadHome, tasks: loadTasks, 'tasks-trash': loadTasks, views: loadTasks, docs: loadDocs, drive: loadDrive, chat: loadChat, apps: loadApps,
  activity: loadInbox, onboarding: loadOnboarding, profile: loadSettings, admin: loadSettings, settings: loadSettings,
}
const signedInStart = !/^\/(setup|login|recovery|register|oauth|accept-invitation|confirm-email|s|terms|privacy)(\/|$)/.test(startPath)
const startPage = signedInStart ? startAreas[startPath.split('/')[1]]?.() : undefined
if (signedInStart) void loadShell()
const AppShell = lazy(async () => {
  const [module] = await Promise.all([loadShell(), startPage])
  return { default: module.AppShell }
})

/** Hands the router's navigate function to non-component code (markdown links). */
function NavigateBridge() {
  const navigate = useNavigate()
  useEffect(() => {
    setAppNavigate((to) => void navigate(to))
  }, [navigate])
  return null
}

export default function App() {
  return (
    <>
      <NavigateBridge />
      <ConfirmationModalHost />
      <Toaster />
      <NewVersionNotice />
      <ConnectionScreen />
      {/* blank while the first screen's code loads, as before the split */}
      <Suspense fallback={null}>
      <Routes>
        <Route element={<GuestGate />}>
          <Route path="setup" element={<SetupPage />} />
          <Route path="login" element={<LoginPage />} />
          <Route path="recovery" element={<RecoveryPage />} />
          <Route path="register" element={<RegisterPage />} />
        </Route>
        <Route path="oauth/consent" element={<OAuthConsentPage />} />
        <Route path="accept-invitation" element={<AcceptInvitationPage />} />
        <Route path="confirm-email" element={<ConfirmEmailPage />} />
        {/* A public Drive link: no account, no session. */}
        <Route path="s/:token" element={<PublicSharePage />} />
        {/* Terms and privacy: public for everyone, signed in or not (the apps link here). */}
        <Route path="terms" element={<LegalPage page="terms" />} />
        <Route path="privacy" element={<LegalPage page="privacy" />} />
        <Route element={<AuthGate />}>
          <Route path="onboarding" element={<OnboardingPage />} />
          {/* The agent's sign-in card: a popup (iPhone: the in-app browser) without the app shell. */}
          <Route path="agent-sign-in" element={<AgentSignInPage />} />
          <Route element={<WorkspaceProvider><Outlet /></WorkspaceProvider>}>
            <Route element={<AppShell />}>
              <Route element={<GuestWorkspaceGate />}>
                <Route index element={<HomePage />} />
                <Route path="apps/:slug" element={<AppPage />} />
                <Route path="bookmarks/:id" element={<BookmarkPage />} />
                <Route path="tasks" element={<TasksPage />} />
                <Route path="tasks/projects/:projectId/settings/:section?" element={<ProjectSettingsPage />} />
                <Route path="tasks/projects/:projectId/pulls" element={<PullListPage />} />
                <Route path="tasks/pulls/:owner/:repo/:number" element={<PullRedirect />} />
                <Route path="tasks/:taskId" element={<TasksPage />} />
                <Route path="tasks-trash" element={<TaskTrashPage />} />
                <Route path="tasks-trash/task/:taskId" element={<TrashedTaskPage />} />
                <Route path="tasks-trash/project/:projectId" element={<TrashedProjectPage />} />
                <Route path="views" element={<ViewsPage />} />
                <Route path="views/:viewId" element={<TasksPage />} />
                <Route path="views/:viewId/:taskId" element={<TasksPage />} />
                <Route path="docs/trash" element={<DocsPage view="trash" />} />
                <Route path="docs/trash/:pageId" element={<DocsPage view="trash" />} />
                <Route path="docs/import/csv" element={<DocsPage view="csv-import" />} />
                <Route path="docs/import/:importId?" element={<DocsPage view="import" />} />
                <Route path="docs/:pageId/form/:viewId" element={<DocsPage view="form" />} />
                <Route path="docs/:pageId?" element={<DocsPage />} />
                <Route path="mail/*" element={<MailGate fallback="/"><MailPage /></MailGate>} />
                <Route path="drive" element={<DrivePage />} />
                <Route path="browser" element={<BrowserPage />} />
                <Route path="cloud-browser" element={<CloudBrowserPage />} />
                <Route path="drive/trash" element={<DrivePage view="trash" />} />
                <Route path="drive/:folderId" element={<DrivePage />} />
                <Route path="mail/*" element={<Navigate to="/tasks" replace />} />
                {chatEnabled ? (
                  <>
                    <Route path="chat" element={<ChatPage />} />
                    <Route path="chat/unreads" element={<ChatPage />} />
                    <Route path="chat/threads" element={<ChatPage />} />
                    <Route path="chat/huddle-notes/:notesId" element={<HuddleNotesPage />} />
                    <Route path="chat/:conversationId" element={<ChatPage />} />
                    <Route path="chat/:conversationId/thread/:messageId" element={<ChatPage />} />
                  </>
                ) : (
                  <Route path="chat/*" element={<Navigate to="/tasks" replace />} />
                )}
                <Route path="dm/*" element={<Navigate to={chatEnabled ? '/chat' : '/tasks'} replace />} />
                <Route path="activity" element={<InboxPage />} />
                <Route path="inbox" element={<MovedTo path="/activity" />} />
                {/* the Agentic page moved to the workspace settings (Settings → Agents); old links, bookmarks and agent messages still work */}
                <Route path="agentic/*" element={<MovedTo path="/settings/agentic" />} />
                <Route path="agentic/workspace" element={<MovedTo path="/settings/agentic/workspace" />} />
                <Route path="agentic/admin" element={<MovedTo path="/settings/agentic/models" />} />
                <Route path="profile" element={<AccountLayout />}>
                  <Route index element={<ProfilePage />} />
                  <Route path="general" element={<ProfilePage />} />
                  <Route path="appearance" element={<AppearancePage />} />
                  <Route path="notifications" element={<NotificationsPage />} />
                  <Route path="security" element={<SecurityPage />} />
                  <Route path="github" element={<GithubAccountPage />} />
                  <Route path="sessions" element={<SessionsPage />} />
                  <Route path="blocked" element={<BlockedPeoplePage />} />
                  <Route path="suggestions" element={<MySuggestionsPage />} />
                  <Route path="shortcuts" element={<ShortcutsPage />} />
                  <Route path="storage" element={<StoragePage />} />
                  {/* personal choices that were in the workspace Settings (UX audit 2026-12-28): mail and the Ask bar's agent */}
                  <Route path="mail" element={<MailGate fallback="/profile"><MyMailPage /></MailGate>} />
                  <Route path="ask-bar" element={<AskBarPage />} />
                  {/* Account → Agentic is gone: the ChatGPT sign-in is on Settings → Agents → Models, the memory on
                      its Memory tab, the MCP cards on Settings → API & MCP; old links, bookmarks and agent messages still work */}
                  <Route path="agentic" element={<MovedTo path="/settings/agentic/models" />} />
                  <Route path="agent/*" element={<MovedTo path="/settings/agentic/models" />} />
                  <Route path="agent-memory" element={<MovedTo path="/settings/agentic/memory" />} />
                </Route>
                <Route path="admin" element={<AdminLayout />}>
                  <Route index element={<AdminSettingsPage />} />
                  <Route path="general" element={<AdminSettingsPage />} />
                  <Route path="users" element={<AdminUsersPage />} />
                  <Route path="email" element={<AdminEmailPage />} />
                  <Route path="limits" element={<AdminLimitsPage />} />
                  <Route path="huddles" element={<AdminHuddlesPage />} />
                  <Route path="cloud-browser" element={<AdminCloudBrowserPage />} />
                  <Route path="code-workspaces" element={<AdminCodeWorkspacesPage />} />
                  <Route path="audit" element={<AdminAuditPage />} />
                  <Route path="storage" element={<AdminStoragePage />} />
                  <Route path="backups" element={<AdminBackupsPage />} />
                  <Route path="jobs" element={<AdminJobsPage />} />
                  <Route path="mail">
                    <Route index element={<Navigate to="server" replace />} />
                    <Route path="server" element={<AdminMailPage />} />
                    <Route path="providers" element={<AdminMailProvidersPage />} />
                  </Route>
                  <Route path="feedback" element={<FeedbackPage />} />
                  <Route path="agent" element={<MovedTo path="/settings/agentic/models" />} />
                </Route>
                <Route path="settings" element={<SettingsLayout />}>
                  <Route index element={<GeneralPage />} />
                  <Route path="general" element={<GeneralPage />} />
                  {/* labels belong to a project now: each project's settings has them */}
                  <Route path="labels" element={<Navigate to="/tasks" replace />} />
                  <Route path="emoji" element={<EmojiPage />} />
                  <Route path="stickers" element={<StickersPage />} />
                  <Route path="reports" element={<ReportsPage />} />
                  <Route path="github" element={<GithubPage />} />
                  <Route path="api" element={<ApiMcpPage />} />
                  <Route path="connectors" element={<ConnectorsPage />} />
                  {/* Settings → Agents (`.ai/agentic-settings.md`); AgenticTabs sends the old You, Workspace and Admin tabs on */}
                  <Route path="agentic" element={<AgenticTabs />}>
                    <Route index element={null} />
                    <Route path="workspace" element={null} />
                    <Route path="admin" element={null} />
                    <Route path="agents" element={<AgenticAgents />} />
                    <Route path="agents/:agentId/internet" element={<AgenticInternetAccess />} />
                    <Route path="routines" element={<AgenticRoutines />} />
                    <Route path="skills" element={<AgenticSkills />} />
                    <Route path="models" element={<AgenticModels />} />
                    <Route path="safety" element={<AgenticSafety />} />
                    <Route path="memory" element={<AgenticMemory />} />
                  </Route>
                  <Route path="billing" element={<BillingPage />} />
                  <Route path="import" element={<ImportPage />} />
                  <Route path="export" element={<ExportPage />} />
                  <Route path="danger-zone" element={<DangerZonePage />} />
                  <Route path="members" element={<MembersPage />} />
                  <Route path="agent/*" element={<MovedTo path="/settings/connectors" />} />
                  <Route path="agent-tools" element={<MovedTo path="/settings/connectors" />} />
                  <Route path="roles" element={<RolesPage />} />
                  <Route path="task-fields" element={<TaskFieldsPage />} />
                  <Route path="invitations" element={<Navigate to="/settings/members" replace />} />
                  {/* these moved to the account settings; old links and bookmarks still work */}
                  <Route path="sessions" element={<MovedTo path="/profile/sessions" />} />
                  <Route path="shortcuts" element={<MovedTo path="/profile/shortcuts" />} />
                  <Route path="notifications" element={<MovedTo path="/profile/notifications" />} />
                  {/* API tokens are on the API & MCP page now; old links and bookmarks still work */}
                  <Route path="api-tokens" element={<MovedTo path="/settings/api" />} />
                  <Route path="webhooks" element={<WebhooksPage />} />
                  <Route path="file-storage" element={<FileStoragePage />} />
                  <Route element={<MailGate fallback="/settings" />}>
                    {/* Settings → Mail: one page with tabs (MailTabs); the tabs keep the old sidebar links' addresses */}
                    <Route path="mail" element={<MailTabs />}>
                      <Route index element={null} />
                      <Route path="domains" element={<MailDomainsPage />} />
                      <Route path="providers" element={<MailProvidersPage />} />
                      <Route path="mailboxes" element={<MailMailboxesPage />} />
                      <Route path="labels" element={<MailLabelsPage />} />
                      <Route path="signature" element={<WorkspaceSignaturePage />} />
                      <Route path="failed" element={<FailedMailPage />} />
                      <Route path="sending" element={<MailSendingPage />} />
                      <Route path="suppressions" element={<MailSuppressionsPage />} />
                    </Route>
                    {/* each person's mail choices moved to Account settings → Mail */}
                    <Route path="mail/me" element={<MovedTo path="/profile/mail" />} />
                  </Route>
                  <Route path="apps/*" element={<AppsSettingsPage />} />
                </Route>
                <Route path="*" element={<Navigate to="/tasks" replace />} />
              </Route>
            </Route>
          </Route>
        </Route>
      </Routes>
      </Suspense>
    </>
  )
}
