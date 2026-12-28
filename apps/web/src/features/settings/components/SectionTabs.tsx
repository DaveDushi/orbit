import { Outlet, useNavigate } from 'react-router'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import type { AgenticTab } from '../settingsNav'

/** A settings page's sections as tabs, each its own address (Settings → Agents, Settings → Mail). */
export function SectionTabs({ tabs, current }: { tabs: readonly AgenticTab[]; current: AgenticTab }) {
  const navigate = useNavigate()
  return (
    <Tabs className="gap-5" value={current.to} onValueChange={(to) => void navigate(to as string)}>
      <TabsList variant="line" className="sticky top-0 z-10 min-h-10 w-full justify-start gap-1.5 overflow-x-auto border-b bg-background [scrollbar-width:none] group-data-horizontal/tabs:h-auto">
        {tabs.map((tab) => <TabsTrigger key={tab.to} value={tab.to} className="h-7 flex-none px-2.5 text-[0.8125rem]">{tab.label}</TabsTrigger>)}
      </TabsList>
      <TabsContent value={current.to} className="flex min-w-0 flex-col gap-6"><Outlet /></TabsContent>
    </Tabs>
  )
}
