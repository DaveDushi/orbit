import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { type BrowserSite, deleteBrowserSite, readBrowserSites, saveBrowserSite } from '@orbit/api/agentBrowser'
import { apiClient } from '@/api/client'
import { InfoTip } from '@/components/common/InfoTip'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { useIsGuest } from '@/features/workspaces/permissions'
import { useAgentStatus } from './api'

const key = ['agent', 'browser-sites'] as const

/**
 * Agentic → You → Your Orbit browser: the sites agents may use in the person's Orbit desktop browser without asking
 * ("Always allow this site" there), and the ones they may never use. Every other site asks in the desktop app at the
 * agent's first visit in a run. The list is the person's own, in every workspace.
 */
export function BrowserSitesCard() {
  const guest = useIsGuest()
  const agent = useAgentStatus(!guest).data?.enabled === true
  const client = useQueryClient()
  const sites = useQuery({ queryKey: key, queryFn: () => readBrowserSites(apiClient), enabled: agent && !guest })
  const [host, setHost] = useState('')
  const save = useMutation({
    mutationFn: ({ host, rule, readData }: { host: string; rule: BrowserSite['rule']; readData?: boolean }) => saveBrowserSite(apiClient, host, rule, readData),
    onSuccess: () => {
      setHost('')
      return client.invalidateQueries({ queryKey: key })
    },
    onError: () => toast.error('Give a host such as example.com.'),
  })
  const remove = useMutation({
    mutationFn: (host: string) => deleteBrowserSite(apiClient, host),
    onSuccess: () => client.invalidateQueries({ queryKey: key }),
    onError: () => toast.error('The site could not be removed.'),
  })
  if (guest || !agent || !sites.data) return null
  const add = (rule: BrowserSite['rule']) => host.trim() && save.mutate({ host: host.trim(), rule })
  return (
    <SettingsCard
      title="Your Orbit browser"
      description="Agents can use the browser of the Orbit desktop app (0.1.13 or newer) when you turn on “Let Orbit agents use this browser” in its menu. You allow each run there, and the agent asks before it opens a new site: “Always allow this site” adds the site here. Agents never get a denied site, never type passwords or payment details, and never see Orbit’s own sign-in. While an agent works, the browser shows a bar with Take control and Stop, and its message here shows a live picture."
    >
      <form
        className="mb-3 flex flex-wrap items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault()
          add('allow')
        }}
      >
        <Input aria-label="Site" placeholder="example.com" value={host} onChange={(event) => setHost(event.target.value)} className="h-8 w-56" />
        <Button type="submit" size="sm" variant="outline" disabled={!host.trim() || save.isPending}>Always allow</Button>
        <Button type="button" size="sm" variant="outline" disabled={!host.trim() || save.isPending} onClick={() => add('deny')}>Never allow</Button>
      </form>
      {sites.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">No sites yet: agents ask before each new site.</p>
      ) : (
        <ul data-slot="browser-sites" className="-mx-2 flex flex-col">
          {sites.data.map((site) => (
            <li key={site.host} className="flex items-center gap-3 rounded-md px-2 py-2 text-sm not-last:border-b not-last:border-border">
              <span className="min-w-0 flex-1 truncate font-medium text-foreground">{site.host}</span>
              {site.rule === 'allow' ? (
                <label className="flex items-center gap-1.5 text-xs text-muted-foreground">
                  <Switch
                    size="sm"
                    checked={site.read_data}
                    disabled={save.isPending}
                    onCheckedChange={(on) => save.mutate({ host: site.host, rule: 'allow', readData: on })}
                    aria-label={`Let agents read the data responses of ${site.host}`}
                  />
                  Read data
                  <InfoTip text="Let agents read this site's data responses: they may list the site's requests and read its JSON and text answers (passwords, tokens, keys, card numbers and cookies are removed), and ask you to run JavaScript there (you see the code and say yes each time)." />
                </label>
              ) : null}
              <span className={site.rule === 'allow' ? 'text-xs text-muted-foreground' : 'text-xs text-destructive'}>{site.rule === 'allow' ? 'Always allowed' : 'Never allowed'}</span>
              <Button type="button" size="sm" variant="ghost" aria-label={`Remove ${site.host}`} disabled={remove.isPending} onClick={() => remove.mutate(site.host)}>
                Remove
              </Button>
            </li>
          ))}
        </ul>
      )}
    </SettingsCard>
  )
}
