import { useEffect, useState } from 'react'
import { Global } from 'reicon-react'
import { Pane, PaneHeader, PaneTitle } from '@/components/common/Pane'
import { UserAvatar } from '@/components/common/UserAvatar'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useApps, useBookmarks } from '@/features/apps/api'
import { appIcon } from '@/features/apps/appIcons'
import { type OpenItem, useOpenItem } from '@/features/apps/openItem'
import { useMembers } from '@/features/workspaces/api'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { desktopAppState, desktopBrowser, useDesktopApp } from '@/lib/desktopApp'
import { BrowserSlot } from './BrowserSlot'

/**
 * `/browser`: the desktop app's browser as an Orbit page (0.1.22). Under Orbit's header, the panel fills the content
 * area right of the sidebar (full mode). Without an open tab: the open tabs, the apps and bookmarks, and an address.
 * Leaving the page hides the panel (its tabs stay, an agent goes on); coming back shows it again.
 */
export function BrowserPage() {
  const desktop = useDesktopApp()
  const open = desktop?.panelOpen === true && desktop.panelMode === 'full'
  const tabs = desktop?.browserTabs ?? []
  useEffect(() => {
    desktopBrowser({ op: 'mode', mode: 'full' })
    return () => {
      const state = desktopAppState()
      if (state?.panelOpen && state.panelMode === 'full') desktopBrowser({ op: 'mode', mode: 'hide' })
    }
  }, [])
  if (!desktop?.browserArea) {
    return (
      <Pane className="items-center justify-center p-6 text-center">
        <h1 className="m-0 text-base font-semibold">Browser</h1>
        <p className="m-0 mt-1 text-muted-foreground">The Orbit browser is part of the Orbit desktop app (0.1.22 or newer).</p>
      </Pane>
    )
  }
  return (
    <Pane>
      <PaneHeader>
        <Global className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <PaneTitle render={<h1 className="m-0" />}>Browser</PaneTitle>
        {tabs.length ? <span className="text-xs text-muted-foreground">{tabs.length === 1 ? '1 tab' : `${tabs.length} tabs`}</span> : null}
        <div className="ml-auto flex items-center gap-2">
          {!open && tabs.length ? (
            <Button type="button" size="sm" variant="outline" onClick={() => desktopBrowser({ op: 'mode', mode: 'full' })}>
              Show browser
            </Button>
          ) : null}
          {open ? (
            <Button type="button" size="sm" variant="ghost" title="Side panel: the browser beside your last page" onClick={() => desktopBrowser({ op: 'mode', mode: 'side' })}>
              Beside a page
            </Button>
          ) : null}
        </div>
      </PaneHeader>
      {open ? <BrowserSlot className="flex-1" /> : <BrowserStart />}
    </Pane>
  )
}

/** No tab in front: the open tabs, an address, and the apps and bookmarks. */
function BrowserStart() {
  const desktop = useDesktopApp()
  const { workspace } = useWorkspace()
  const apps = useApps(workspace.id).data ?? []
  const bookmarks = useBookmarks(workspace.id).data ?? []
  const [address, setAddress] = useState('')
  const tabs = desktop?.browserTabs ?? []
  const go = () => {
    const text = address.trim()
    if (!text) return
    // the desktop app reads it as its address bar does (an address, else a search)
    desktopBrowser({ op: 'open', url: text })
    setAddress('')
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto p-6">
      <form
        className="flex max-w-xl gap-2"
        onSubmit={(event) => {
          event.preventDefault()
          go()
        }}
      >
        <Input aria-label="Web address" placeholder="Search or type a web address" value={address} onChange={(event) => setAddress(event.target.value)} />
        <Button type="submit" variant="outline" disabled={!address.trim()}>Open</Button>
      </form>
      {tabs.length ? (
        <section aria-label="Open tabs" className="flex max-w-xl flex-col gap-1">
          <h2 className="m-0 text-xs font-medium text-muted-foreground">Open tabs</h2>
          {tabs.map((tab) => (
            <button key={tab.id} type="button" className="flex min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-muted" onClick={() => desktopBrowser({ op: 'select', id: tab.id })}>
              <Global className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <span className="min-w-0 truncate font-medium">{tab.title}</span>
              {tab.agent ? <AgentTabMark name={tab.agentName} agentId={tab.agentId} /> : null}
              <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{tab.url}</span>
            </button>
          ))}
        </section>
      ) : null}
      {apps.length || bookmarks.length ? (
        <section aria-label="Apps and bookmarks" className="flex flex-col gap-2">
          <h2 className="m-0 text-xs font-medium text-muted-foreground">Apps and bookmarks</h2>
          <div className="grid max-w-3xl grid-cols-[repeat(auto-fill,minmax(150px,1fr))] gap-2">
            {apps.map((app) => <StartItem key={app.slug} item={{ ...app, key: `app:${workspace.id}:${app.slug}` }} icon={app.icon} />)}
            {bookmarks.map((bookmark) => <StartItem key={bookmark.id} item={{ ...bookmark, key: `bookmark:${bookmark.id}` }} icon={bookmark.icon} />)}
          </div>
        </section>
      ) : null}
    </div>
  )
}

/** The agent's tab: its avatar and "<name>'s tab" (it works there while the person uses other tabs). */
function AgentTabMark({ name, agentId }: { name?: string; agentId?: string }) {
  const { workspace } = useWorkspace()
  const member = (useMembers(workspace.id).data ?? []).find((candidate) => candidate.id === agentId)
  return (
    <span className="flex shrink-0 items-center gap-1 text-xs text-primary">
      <UserAvatar user={member} name={name || 'Agent'} size={16} />
      {name ? `${name}'s tab` : 'agent'}
    </span>
  )
}

function StartItem({ item, icon }: { item: OpenItem; icon: string }) {
  const { onClick } = useOpenItem(item)
  const Icon = appIcon(icon)
  return (
    <a href={item.url} onClick={onClick} className="flex min-w-0 items-center gap-2 rounded-lg border border-border bg-card px-3 py-2 text-sm hover:bg-muted">
      <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <span className="min-w-0 truncate font-medium">{item.name}</span>
    </a>
  )
}
