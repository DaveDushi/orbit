import { BrowserSide, ShowBrowserTab } from '@/features/browser/BrowserSide'
import { useSidePane } from '@/features/browser/sidePanes'
import { useBrowserRoute } from '@/features/browser/useBrowserRoute'
import { ShortcutProvider } from '@/shortcuts/ShortcutProvider'
import { useShortcutBindings } from '@/shortcuts/useShortcutBindings'
import { SequenceHint } from '@/shortcuts/SequenceHint'
import { ShortcutHelpDialog } from '@/shortcuts/ShortcutHelpDialog'
import { NavigationCommands, useGlobalCommands } from './globalCommands'
import { NewTaskProvider } from '@/features/tasks/newTask'
import { useCommand } from '@/shortcuts/useCommand'
import { lazy, Suspense, useContext, useEffect, useLayoutEffect, useState, useSyncExternalStore } from 'react'
import { useWorkspaceEvents } from '@/features/realtime/useWorkspaceEvents'
import { ChatProvider } from '@/features/chat/api/ChatProvider'
import { HuddleDock, HuddleDockError } from '@/features/huddles/HuddleDock'
import { emitMailEvent, resyncMail } from '@/features/mail/api/events'
import { useMailInboxUnread } from '@/features/mail/api/queries'
import { useMailEnabled } from '@/features/mail/enabled'
import { ComposerDock, ComposerDockError } from '@/features/mail/compose/ComposerDock'
import { useChatBadges } from '@/features/chat/api/queries'
import { useHasUnreadNotifications } from '@/features/inbox/api'
import { startPushWorker } from '@/features/realtime/push'
import { preloadPageEditorWhenIdle } from '@/features/docs/editor/loadPageEditor'
import { useUnreadFavicon } from '@/lib/favicon'
import { chatEnabled } from './productNavigation'
import { decideStartPage } from '@/features/home/startPage'
import { Outlet, useLocation } from 'react-router'
import { LoadingScreen } from '@/components/common/LoadingScreen'
import { SidebarLeft as PanelLeft } from 'reicon-react'
import { cn } from 'cn'
import { SideSheet, SideSheetContent } from '@/components/common/SideSheet'
import { ErrorBoundary } from '@/components/common/ErrorBoundary'
import { Tip } from '@/components/common/Tip'
import { useWorkspace, WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useIsGuest, useIsInstallationAdmin } from '@/features/workspaces/permissions'
import { WorkspaceSwitcher } from './WorkspaceSwitcher'
import { ActivityBell } from './ActivityBell'
import { CommandPalette } from './CommandPalette'
import { ConnectionBanner } from './ConnectionBanner'
import { MailServerBanner } from './MailServerBanner'
import { ReadOnlyBanner } from './ReadOnlyBanner'
import { SidebarNav } from './SidebarNav'
import { Topbar } from './Topbar'
import { UserMenu } from './UserMenu'
import { SidebarResizeHandle, usePageListWidth } from './pageListWidth'
import { MobileDock } from './MobileDock'
import { ProfilePopoverProvider } from './ProfilePopover'
import { NoWorkspaceShell } from './NoWorkspaceShell'
import { setOpenPage, useAppSidebarTheme } from '@/lib/customTheme'
import { MenuSurfaceContext } from '@/components/ui/menuSurface'
import { useSidebarMenuSurface } from './sidebarMenu'
import { drawerHostsPageList, hostsPageList, SidebarSlotContext } from './sidebarSlot'
import { AskDonnaBar } from '@/features/askDonna/AskDonnaBar'
import { useAskDonna } from '@/features/askDonna/useAskDonna'
import { AskDonnaContext } from '@/features/askDonna/askDonnaContext'

// the chat list and composer load on the first open of the Ask panel
const AskDonnaPanel = lazy(() => import('@/features/askDonna/AskDonnaPanel'))
import { PullOverlay } from '@/features/pulls/PullOverlay'
import { CloudBrowserNotice } from '@/features/cloudBrowser/CloudBrowserNotice'

const desktopQuery = '(min-width: 900px)'
const subscribeDesktop = (onChange: () => void) => {
  const media = window.matchMedia(desktopQuery)
  media.addEventListener('change', onChange)
  return () => media.removeEventListener('change', onChange)
}
const isDesktop = () => window.matchMedia(desktopQuery).matches

/** The signed-in app. With no workspace, `WorkspaceProvider` lets in only Admin (operators) and account settings. */
export function AppShell() {
  return useContext(WorkspaceContext) ? <WorkspaceShell /> : <NoWorkspaceShell />
}

/** Shortcuts exist only here, with the user's own keys; the sign-in pages have none. */
function WorkspaceShell() {
  const { overrides } = useShortcutBindings()
  return (
    <ShortcutProvider overrides={overrides}>
      {/* mail shares the live socket: app/ wires its handlers, so chat does not import mail */}
      <ChatProvider enabled={chatEnabled} onMailEvent={emitMailEvent} onResync={resyncMail}>
        <Shell />
      </ChatProvider>
    </ShortcutProvider>
  )
}

function Shell() {
  const { workspace } = useWorkspace()
  const guest = useIsGuest()
  const live = useWorkspaceEvents(workspace.id)
  const { total: chatBadge, unread: chatUnread } = useChatBadges()
  const mailEnabled = useMailEnabled()
  const mailBadge = useMailInboxUnread()
  // The tab icon gets a dot while chat, mail or the Inbox has something unread. A guest has only chat.
  const inboxUnread = useHasUnreadNotifications(workspace.id, !guest).data === true
  const isRoot = useIsInstallationAdmin()
  useUnreadFavicon(chatBadge + mailBadge + (inboxUnread ? 1 : 0))
  // Signed in: the worker that shows notifications may run. This asks for no permission.
  useEffect(() => startPushWorker(), [])
  // The rich text editor (tasks, comments, docs, the new task dialog) is ready before its first use. A guest
  // never opens them.
  useEffect(() => (guest ? undefined : preloadPageEditorWhenIdle()), [guest])
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [paletteOpen, setPaletteOpen] = useState(false)
  // One saved preference for every page, so collapsing the sidebar in chat keeps it collapsed in tasks too.
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => window.localStorage.getItem('orbit:sidebar_collapsed') === 'true')
  const toggleSidebar = () => setSidebarCollapsed((collapsed) => !collapsed)
  // Coolify's content-aware sidebar: the open sidebar holds the page's own list (docs, chat) instead of the app links.
  // Collapsed or on a phone, the page keeps its list beside the content.
  const desktop = useSyncExternalStore(subscribeDesktop, isDesktop)
  const { pathname, search } = useLocation()
  // Orbit opened on another page than Home: it stays there, and Home no longer sends it to the start page
  useEffect(() => {
    if (pathname !== '/') decideStartPage()
  }, [pathname])
  // Any move to another page closes the mobile drawer: sidebar links, the account menu (Appearance…), Back and the rest
  const [drawerPage, setDrawerPage] = useState(pathname + search)
  if (drawerPage !== pathname + search) {
    setDrawerPage(pathname + search)
    setDrawerOpen(false)
  }
  const hostsList = desktop && !sidebarCollapsed && hostsPageList(pathname)
  // One width for the open sidebar on every page, so the content does not jump between areas. A long page tree needs
  // room: the sidebar can be dragged wider.
  const [sidebarWidth, setSidebarWidth] = usePageListWidth()
  const [resizing, setResizing] = useState(false)
  const [pageListSlot, setPageListSlot] = useState<HTMLElement | null>(null)
  // on a phone the drawer holds the mail folders; the slot exists only while the drawer is open
  const drawerHostsList = !desktop && drawerHostsPageList(pathname)
  const [drawerListSlot, setDrawerListSlot] = useState<HTMLElement | null>(null)
  // Account settings → Appearance → Custom colours the sidebar too, not only chat
  const sidebarTheme = useAppSidebarTheme()
  // Appearance → Per app colours docs, chat and tasks each in their own way; before paint, so no page shows wrong colours
  useLayoutEffect(() => {
    setOpenPage(pathname)
    return () => setOpenPage(null)
  }, [pathname])
  // the sidebar menus share one look and the custom theme
  const menuSurface = useSidebarMenuSurface()
  // The Ask bar and its panel: on a computer, on every page but Chat (`pageContextFor`), never for a guest
  const askDonna = useAskDonna()
  const ask = desktop && askDonna?.context ? askDonna : null
  const askConversation = ask?.panel.open ? ask.panel.conversationId : null
  const askContext = { ask, enabled: askDonna !== null }
  // the Ask panel is a side pane: it and the desktop browser beside the page replace each other
  useSidePane(askConversation !== null, () => ask?.close())

  useLayoutEffect(() => {
    const viewport = window.visualViewport
    const resetDocumentScroll = () => {
      // The shell scrolls inside panes. Safari can also pan the outer document
      // when any input opens the keyboard, even after the shell has mounted.
      // Leave panning alone while the user is pinch-zoomed.
      if (viewport && viewport.scale > 1) return
      if (window.scrollX || window.scrollY || document.body.scrollTop || viewport?.offsetTop) {
        window.scrollTo({ top: 0, left: 0, behavior: 'instant' })
        document.body.scrollTop = 0
      }
    }
    resetDocumentScroll()
    window.addEventListener('scroll', resetDocumentScroll)
    viewport?.addEventListener('resize', resetDocumentScroll)
    viewport?.addEventListener('scroll', resetDocumentScroll)
    return () => {
      window.removeEventListener('scroll', resetDocumentScroll)
      viewport?.removeEventListener('resize', resetDocumentScroll)
      viewport?.removeEventListener('scroll', resetDocumentScroll)
    }
  }, [])

  const browser = useBrowserRoute()
  useCommand('palette.open', () => setPaletteOpen((open) => !open))
  const [helpOpen, setHelpOpen] = useState(false)
  useGlobalCommands({ openPalette: () => setPaletteOpen(true), openHelp: () => setHelpOpen(true) })

  useEffect(() => {
    const onOpen = () => setPaletteOpen(true)
    // an app page has no top bar on a phone: its own bar opens the drawer (`features/apps/AppPage.tsx`)
    const onOpenSidebar = () => setDrawerOpen(true)
    window.addEventListener('open-command-palette', onOpen)
    window.addEventListener('open-sidebar', onOpenSidebar)
    return () => {
      window.removeEventListener('open-command-palette', onOpen)
      window.removeEventListener('open-sidebar', onOpenSidebar)
    }
  }, [])

  useEffect(() => {
    window.localStorage.setItem('orbit:sidebar_collapsed', String(sidebarCollapsed))
  }, [sidebarCollapsed])

  return (
    <ProfilePopoverProvider>
    <NewTaskProvider>
    <SidebarSlotContext value={hostsList ? pageListSlot : drawerHostsList ? drawerListSlot : null}>
    {/* Floating navigation (Account settings → Appearance, desktop): framed panels on a dotted backdrop */}
    <div className="flex h-[var(--app-height,100svh)] w-full overflow-hidden bg-background pt-[env(safe-area-inset-top,0px)] pl-[env(safe-area-inset-left,0px)] pr-[env(safe-area-inset-right,0px)] min-[900px]:floating:gap-2 min-[900px]:floating:p-2">
      <aside
        className={cn(
          sidebarTheme.scheme,
          'relative flex shrink-0 flex-col overflow-hidden border-r border-sidebar-edge bg-sidebar bg-linear-to-b from-sidebar-wash to-transparent to-[520px] px-3 text-sidebar-foreground transition-[width,padding] duration-200 ease-out max-[899px]:hidden floating:rounded-lg floating:border',
          sidebarCollapsed && 'w-16',
          resizing && 'transition-none select-none',
        )}
        data-collapsed={sidebarCollapsed || undefined}
        style={sidebarCollapsed ? sidebarTheme.style : { ...sidebarTheme.style, width: sidebarWidth }}
      >
        {sidebarCollapsed ? null : <SidebarResizeHandle width={sidebarWidth} onResize={setSidebarWidth} onDragging={setResizing} />}
        <MenuSurfaceContext value={menuSurface}>
          <div
            className={cn(
              'mb-2 flex h-12 shrink-0 items-center gap-2',
              // collapsed, the bell sits under the workspace letter
              sidebarCollapsed ? 'h-auto flex-col justify-center gap-1 px-0 pt-2' : 'justify-between px-1.5',
            )}
          >
            <WorkspaceSwitcher collapsed={sidebarCollapsed} />
            {/* a guest has no Activity page */}
            {guest ? null : <ActivityBell unread={inboxUnread} />}
          </div>
          <SidebarNav collapsed={sidebarCollapsed} chatBadge={chatBadge} chatUnread={chatUnread} mailBadge={mailBadge} mailEnabled={mailEnabled} isRoot={isRoot} pageListRef={hostsList ? setPageListSlot : undefined} />
          <div
            className={cn(
              'flex shrink-0 items-center justify-between gap-1 py-2',
              sidebarCollapsed && 'flex-col justify-center',
            )}
          >
            <UserMenu collapsed={sidebarCollapsed} />
            <Tip label={sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'} side={sidebarCollapsed ? 'right' : undefined}>
              <button
                type="button"
                className="flex size-8 shrink-0 items-center justify-center rounded-md text-sidebar-nav transition-colors outline-none hover:bg-sidebar-foreground/5 hover:text-sidebar-nav-active focus-visible:outline-1 focus-visible:outline-solid focus-visible:outline-primary"
                aria-label={sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}
                onClick={toggleSidebar}
              >
                <PanelLeft className={cn('size-[18px] opacity-90', sidebarCollapsed && 'rotate-180')} />
              </button>
            </Tip>
          </div>
        </MenuSurfaceContext>
      </aside>

      <div className="relative flex min-h-0 min-w-0 flex-1 flex-col bg-background min-[900px]:floating:overflow-hidden min-[900px]:floating:rounded-lg min-[900px]:floating:border">
        <ConnectionBanner live={live} />
        <MailServerBanner />
        <ReadOnlyBanner />
        <Topbar onOpenDrawer={() => setDrawerOpen(true)} inboxUnread={inboxUnread} />
        <div className="relative flex min-h-0 min-w-0 flex-1">
          <div className={cn('flex min-h-0 min-w-0 flex-1 flex-col', browser.side && 'max-[899px]:hidden')}>
            <ErrorBoundary resetKey={pathname}>
              {/* a page's code loads on first use (App.tsx); the shell stays while it does */}
              <Suspense fallback={<LoadingScreen />}>
                <AskDonnaContext value={askContext}>
                  <Outlet />
                </AskDonnaContext>
              </Suspense>
            </ErrorBoundary>
          </div>
          {/* the desktop app's browser beside the page (side mode, 0.1.22): its panel lies on this room */}
          {browser.side ? <BrowserSide /> : <ShowBrowserTab />}
        </div>
        <MobileDock chatBadge={chatBadge} chatUnread={chatUnread} mailEnabled={mailEnabled} mailBadge={mailBadge} />
        {ask && !askConversation ? <AskDonnaBar ask={ask} /> : null}
      </div>

      {ask && askConversation ? (
        <ErrorBoundary resetKey={askConversation}>
          <Suspense fallback={null}>
            <AskDonnaPanel ask={ask} conversationId={askConversation} />
          </Suspense>
        </ErrorBoundary>
      ) : null}

      <SideSheet open={drawerOpen} onOpenChange={setDrawerOpen}>
        <SideSheetContent
          side="right"
          aria-label="Navigation"
          className={cn(sidebarTheme.scheme, 'z-[41] w-[min(280px,84vw)] overflow-hidden rounded-l-2xl border-l border-sidebar-edge bg-sidebar bg-linear-to-b from-sidebar-wash to-transparent to-[520px] px-3 pt-[calc(12px+env(safe-area-inset-top,0px))] pb-[calc(12px+env(safe-area-inset-bottom,0px))] text-sidebar-foreground')}
          style={sidebarTheme.style}
        >
          <MenuSurfaceContext value={menuSurface}>
            <SidebarNav backShowsMenu onNavigate={() => setDrawerOpen(false)} pageListRef={drawerHostsList ? setDrawerListSlot : undefined} chatBadge={chatBadge} chatUnread={chatUnread} mailBadge={mailBadge} mailEnabled={mailEnabled} isRoot={isRoot} />
          </MenuSurfaceContext>
        </SideSheetContent>
      </SideSheet>

      {/* a guest has nothing the palette searches (tasks, docs) */}
      {paletteOpen && !guest ? <CommandPalette key={workspace.id} onClose={() => setPaletteOpen(false)} /> : null}
      {helpOpen ? <ShortcutHelpDialog onClose={() => setHelpOpen(false)} mailEnabled={mailEnabled} /> : null}
      <NavigationCommands />
      {/* a pull request opens over any page (`?pr=owner/repo/n`) */}
      {!guest ? <PullOverlay /> : null}
      <SequenceHint />
      {!guest ? <CloudBrowserNotice /> : null}
      {/* the huddle of this tab stays on every page: its audio, its bar and the Join card */}
      {/* its own boundary: an error in the huddle bar must not take the whole app down with it */}
      {chatEnabled ? (
        <ErrorBoundary fallback={<HuddleDockError />}>
          <HuddleDock />
        </ErrorBoundary>
      ) : null}
      {/* the floating mail composers stay open on every page (Mail on; a guest has no mailbox) */}
      {mailEnabled && !guest ? (
        <ErrorBoundary resetKey={workspace.id} fallback={<ComposerDockError />}>
          <ComposerDock key={workspace.id} />
        </ErrorBoundary>
      ) : null}
    </div>
    </SidebarSlotContext>
    </NewTaskProvider>
    </ProfilePopoverProvider>
  )
}
