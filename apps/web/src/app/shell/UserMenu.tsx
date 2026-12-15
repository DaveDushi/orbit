import { useState } from 'react'
import { useNavigate } from 'react-router'
import { Brush, ChevronDown, LampCharge, Logout as LogOut, MessageEdit, Monitor, User } from 'reicon-react'
import { cn } from 'cn'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useCurrentUser, useLogout } from '@/features/auth/api'
import { userColor } from '@/features/workspaces/api'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Tip } from '@/components/common/Tip'
import { CustomStatusDialog } from '@/features/realtime/components/CustomStatusDialog'
import { CustomStatusText } from '@/features/realtime/components/CustomStatusText'
import { StatusMenuItems } from '@/features/realtime/components/StatusMenuItems'
import { useOwnStatus } from '@/features/realtime/useOwnStatus'
import { useCanSuggest, usePendingSuggestions } from '@/features/improvements/api'
import { SuggestChangeDialog } from '@/features/improvements/SuggestChangeDialog'
import { desktopAction, inDesktopApp, useDesktopApp } from '@/lib/desktopApp'
import { LegalLinks } from '@/features/legal/LegalPage'

/** The desktop app's download page (deploy/desktop-downloads.sh): Windows only for now, and not inside the app itself. */
const DESKTOP_DOWNLOADS = '/downloads/desktop/'
const offerDesktopApp = typeof window !== 'undefined' && /Windows/.test(navigator.userAgent) && !inDesktopApp

/** Signed-in profile and account actions shared by both sidebars. */
export function UserMenu({ collapsed = false, topbar = false }: { collapsed?: boolean; /** The phone top bar's look: avatar and chevron, the menu opens below. */ topbar?: boolean }) {
  const user = useCurrentUser()
  const logout = useLogout()
  const navigate = useNavigate()
  const me = user.data
  // the user's own status is what they chose, not what the others see
  const status = useOwnStatus()
  const hasCustomStatus = status.emoji !== null || status.text !== null
  const [editingStatus, setEditingStatus] = useState(false)
  // installation admins and members of a workspace, while the switch in Admin → General is on
  const canSuggest = useCanSuggest()
  // installation admins: members' suggestions that wait for their approval
  const pendingSuggestions = usePendingSuggestions()
  const [suggesting, setSuggesting] = useState(false)
  // the desktop app's tray items, here too: Windows 11 hides new tray icons behind the ^
  const desktop = useDesktopApp()

  const userName = me?.display_name ?? 'Account'

  return (
    <>
      <DropdownMenu>
        <Tip label={collapsed ? userName : undefined} side="right">
          <DropdownMenuTrigger
            render={
              <Button
                variant="outline"
                className={cn('h-8 w-full min-w-0 flex-1 justify-start gap-2 rounded-lg px-2 aria-expanded:border-primary aria-expanded:bg-primary/5 dark:border-sidebar-tint/24 dark:bg-primary/14 dark:text-sidebar-nav-active dark:[--button-depth:color-mix(in_oklab,var(--primary)_35%,transparent)] dark:hover:border-sidebar-tint/34 dark:hover:bg-primary/18 dark:aria-expanded:border-primary dark:aria-expanded:bg-primary/18 dark:[&_svg]:text-sidebar-tint', collapsed && 'w-8 flex-none justify-center px-0', topbar && 'h-9 w-auto flex-none gap-1.5')}
                aria-label={`Account menu for ${userName}`}
              />
            }
          >
            <UserAvatar
              user={me ? { name: me.display_name || me.email, color: userColor(me.id), avatarUrl: me.avatar_url } : null}
              name={userName}
              size={topbar ? 24 : 20}
              status={me ? status.presence : undefined}
              className="shrink-0"
            />
            {!collapsed && !topbar ? (
              <span className="flex min-w-0 flex-1 text-left">
                <span className="min-w-0 truncate text-xs font-medium text-foreground">{userName}</span>
              </span>
            ) : null}
            {!collapsed ? <ChevronDown className="size-3.5 shrink-0 text-muted-foreground/70 transition-transform group-aria-expanded/button:rotate-180" /> : null}
          </DropdownMenuTrigger>
        </Tip>
        {/* the pink tint of the sidebar it opens from */}
        <DropdownMenuContent side={topbar ? 'bottom' : 'top'} align={topbar ? 'end' : 'start'} sideOffset={4} className="w-52 max-w-[calc(100vw-32px)] rounded-[10px] dark:bg-sidebar-popover dark:ring-sidebar-tint/22 dark:**:data-[slot$=-item]:focus:bg-sidebar-tint/10 dark:**:data-[slot$=-item]:data-highlighted:bg-sidebar-tint/10">
          <div className="min-w-0 px-2 py-1.5">
            <div className="truncate text-[0.8125rem] font-semibold text-foreground">{userName}</div>
            {hasCustomStatus ? (
              <div className="truncate text-[0.6875rem] text-muted-foreground">
                <CustomStatusText emoji={status.emoji} text={status.text} />
              </div>
            ) : (
              <div className="truncate text-[0.6875rem] text-muted-foreground/70">{me?.email}</div>
            )}
          </div>
          <DropdownMenuSeparator />
          {me ? (
            <>
              <StatusMenuItems onEditCustom={() => setEditingStatus(true)} />
              <DropdownMenuSeparator />
            </>
          ) : null}
          <DropdownMenuItem onClick={() => navigate('/profile')}>
            <User />
            Account settings
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => navigate('/profile/appearance')}>
            <Brush />
            Appearance
          </DropdownMenuItem>
          {offerDesktopApp ? (
            <DropdownMenuItem onClick={() => window.open(DESKTOP_DOWNLOADS, '_blank', 'noopener')}>
              <Monitor />
              Download desktop app
            </DropdownMenuItem>
          ) : null}
          {desktop ? (
            <DropdownMenuSub>
              <DropdownMenuSubTrigger>
                <Monitor />
                Desktop app
                {desktop.update ? <span className="ml-auto size-1.5 rounded-full bg-primary" aria-label="Update available" /> : null}
              </DropdownMenuSubTrigger>
              <DropdownMenuSubContent className="min-w-52">
                {desktop.update ? (
                  <DropdownMenuItem disabled={desktop.updating} onClick={() => desktopAction('update')}>
                    {desktop.updating ? `Downloading Orbit ${desktop.update}…` : desktop.install ? `Restart to update to ${desktop.update}` : `Download Orbit ${desktop.update}`}
                  </DropdownMenuItem>
                ) : (
                  <DropdownMenuItem onClick={() => desktopAction('check')}>Check for updates</DropdownMenuItem>
                )}
                <DropdownMenuCheckboxItem checked={desktop.autostart} onCheckedChange={(on) => desktopAction('autostart', on)}>
                  {desktop.autostartLabel}
                </DropdownMenuCheckboxItem>
                {/* 0.1.23: links in the Orbit browser, agents' use of it and saved passwords are always on (no switches) */}
                {desktop.links === undefined || desktop.browserAlwaysOn ? null : (
                  <DropdownMenuCheckboxItem checked={desktop.links} onCheckedChange={(on) => desktopAction('links', on)}>
                    Open links in Orbit browser
                  </DropdownMenuCheckboxItem>
                )}
                {desktop.agentBrowser === undefined || desktop.browserAlwaysOn ? null : (
                  <DropdownMenuCheckboxItem checked={desktop.agentBrowser} onCheckedChange={(on) => desktopAction('agentBrowser', on)}>
                    Let Orbit agents use this browser
                  </DropdownMenuCheckboxItem>
                )}
                {desktop.savePasswords === undefined ? null : (
                  <>
                    {desktop.browserAlwaysOn ? null : (
                      <DropdownMenuCheckboxItem checked={desktop.savePasswords} onCheckedChange={(on) => desktopAction('savePasswords', on)}>
                        Save passwords in Orbit browser
                      </DropdownMenuCheckboxItem>
                    )}
                    <DropdownMenuItem onClick={() => desktopAction('clearPasswords')}>Clear saved passwords</DropdownMenuItem>
                  </>
                )}
                <DropdownMenuItem onClick={() => desktopAction('server')}>Change server…</DropdownMenuItem>
                <DropdownMenuItem onClick={() => desktopAction('diagnostics')}>Open diagnostics log</DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={() => desktopAction('quit')}>Quit Orbit</DropdownMenuItem>
                <div className="px-2 py-1 text-[0.6875rem] text-muted-foreground">Version {desktop.app}</div>
              </DropdownMenuSubContent>
            </DropdownMenuSub>
          ) : null}
          {canSuggest ? (
            <>
              <DropdownMenuItem onClick={() => setSuggesting(true)}>
                <MessageEdit />
                Suggest a change
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => navigate('/profile/suggestions')}>
                <LampCharge />
                My suggestions
              </DropdownMenuItem>
              {pendingSuggestions > 0 ? (
                <DropdownMenuItem className="text-xs text-primary" onClick={() => navigate('/admin/feedback')}>
                  {pendingSuggestions === 1 ? '1 suggestion waits' : `${pendingSuggestions} suggestions wait`} for approval
                </DropdownMenuItem>
              ) : null}
            </>
          ) : null}
          <LegalLinks className="px-2 py-1 text-[0.6875rem] text-muted-foreground" />
          <DropdownMenuSeparator />
          {/* data-danger, not variant="destructive": the preset menu popup forces destructive items to the accent color */}
          <DropdownMenuItem
            className="data-[danger=true]:text-destructive data-[danger=true]:focus:bg-destructive/10 data-[danger=true]:focus:text-destructive data-[danger=true]:focus:**:text-destructive"
            data-danger="true"
            disabled={logout.isPending}
            closeOnClick={false}
            onClick={() => logout.mutate(undefined, { onSuccess: () => navigate('/login', { replace: true }) })}
          >
            <LogOut />
            {logout.isPending ? 'Logging out…' : 'Log out'}
          </DropdownMenuItem>
          {logout.isError ? <p className="px-2 py-1.5 text-xs text-destructive" role="alert">Could not log out. Please try again.</p> : null}
        </DropdownMenuContent>
      </DropdownMenu>
      {editingStatus ? <CustomStatusDialog onClose={() => setEditingStatus(false)} /> : null}
      {suggesting ? <SuggestChangeDialog onClose={() => setSuggesting(false)} /> : null}
    </>
  )
}
