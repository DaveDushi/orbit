import { useState } from 'react'
import { toast } from 'sonner'
import { cn } from 'cn'
import { instructionsLength, instructionsPreview, instructionsSummary, type TeamInstructions } from '@orbit/api/agent'
import { ApiProblem } from '@orbit/api/problem'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { renderMarkdownBlocks } from '@/lib/markdown'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import { useAgentStatus, useSaveTeamInstructions, useTeamInstructions } from './api'

const TITLE = 'Team instructions'
const COLLAPSE = { id: 'agentic.team-instructions', defaultOpen: true }

/** Agentic → Workspace: the team's instructions for every agent run in this workspace. */
export function TeamInstructionsPage() {
  const { workspace } = useWorkspace()
  const team = useTeamInstructions(workspace.id)
  const status = useAgentStatus().data
  const name = status?.enabled ? status.name : 'the agent'
  if (status?.enabled === false) return <SettingsCard title="Agent">The agent is not set up on this server.</SettingsCard>
  if (team.isPending) return <SettingsCard title={TITLE} collapse={COLLAPSE}><p role="status">Loading the team instructions…</p></SettingsCard>
  if (team.isError) return <SettingsCard title={TITLE} collapse={COLLAPSE}><p role="alert">The team instructions could not be loaded. <Button variant="ghost" onClick={() => void team.refetch()}>Retry</Button></p></SettingsCard>
  return <TeamCard key={workspace.id} workspaceId={workspace.id} team={team.data} agentName={name} />
}

function TeamCard({ workspaceId, team, agentName }: { workspaceId: string; team: TeamInstructions; agentName: string }) {
  const [expanded, setExpanded] = useState(false)
  const [editing, setEditing] = useState(false)
  const preview = instructionsPreview(team.instructions)
  const description = `@${agentName} follows these in every run in this workspace. Every member can read them. They cannot override the agent's built-in safety rules.`
  const changedBy = team.updated_at ? `Last changed by ${team.updated_by_name ?? 'a former member'} on ${new Date(team.updated_at).toLocaleDateString()}` : null

  return (
    <SettingsCard
      title={TITLE}
      description={description}
      collapse={{ ...COLLAPSE, summary: instructionsSummary(team) }}
      actions={team.can_edit ? <Button variant="outline" type="button" onClick={() => setEditing(true)}>Edit</Button> : null}
    >
      {team.instructions ? (
        <>
          {/* the full text scrolls in its own box, so it never takes the page */}
          <Rendered text={expanded ? team.instructions : preview.text} id="team-instructions" className={expanded ? 'max-h-[50dvh] overflow-y-auto overscroll-contain pr-2' : preview.cut ? 'max-h-32 overflow-hidden [mask-image:linear-gradient(to_bottom,black_60%,transparent)]' : undefined} />
          {preview.cut ? <Button variant="link" size="sm" className="mt-1 h-auto px-0 text-muted-foreground hover:text-foreground" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>{expanded ? 'Show less' : 'Show all'}</Button> : null}
        </>
      ) : <p className="text-sm text-muted-foreground">This workspace has no team instructions.</p>}
      <p className="mt-3 text-xs text-muted-foreground">
        {[changedBy, team.can_edit ? null : 'Only owners and admins can change them.'].filter(Boolean).join(' · ')}
      </p>
      {editing ? <TeamEditor workspaceId={workspaceId} team={team} onClose={() => setEditing(false)} /> : null}
    </SettingsCard>
  )
}

/** The editor: a large dialog with a fixed-height box that scrolls, a Markdown preview and the character count. */
function TeamEditor({ workspaceId, team, onClose }: { workspaceId: string; team: TeamInstructions; onClose: () => void }) {
  const save = useSaveTeamInstructions(workspaceId)
  const [open, setOpen] = useState(true)
  const [text, setText] = useState(team.instructions)
  const [tab, setTab] = useState('write')
  const count = instructionsLength(text)
  const tooLong = count > team.max_chars
  const changed = text.replace(/\r\n/g, '\n').trim() !== team.instructions

  function submit(event: React.FormEvent) {
    event.preventDefault()
    if (!changed || tooLong || save.isPending) return
    save.mutate(text, { onSuccess: () => { toast('Team instructions saved'); setOpen(false) } })
  }

  return (
    <Dialog open={open} onOpenChange={(next, details) => { if (next) return; if (save.isPending) details.cancel(); else setOpen(false) }} onOpenChangeComplete={(next) => { if (!next) onClose() }}>
      <DialogContent className="sm:max-w-4xl">
        <form className="flex min-w-0 flex-col gap-4" onSubmit={submit}>
          <DialogHeader>
            <DialogTitle>{TITLE}</DialogTitle>
            <DialogDescription>Markdown. Every agent run in this workspace reads them.</DialogDescription>
          </DialogHeader>
          <Tabs value={tab} onValueChange={(value) => setTab(value as string)} className="gap-3">
            <TabsList variant="line" className="justify-start">
              <TabsTrigger value="write" className="flex-none px-2.5">Write</TabsTrigger>
              <TabsTrigger value="preview" className="flex-none px-2.5">Preview</TabsTrigger>
            </TabsList>
            <TabsContent value="write">
              <Textarea id="team-instructions" aria-label={TITLE} autoGrow={false} className="h-[min(60dvh,40rem)] resize-none max-sm:h-[50dvh]" aria-invalid={tooLong || undefined} placeholder="For example: Answer in German. Our sprints start on Mondays." value={text} onChange={(event) => { save.reset(); setText(event.target.value) }} />
            </TabsContent>
            <TabsContent value="preview">
              {text.trim()
                ? <Rendered text={text} id="team-instructions-draft" className="h-[min(60dvh,40rem)] overflow-y-auto overscroll-contain rounded-lg border px-3 py-2 max-sm:h-[50dvh]" />
                : <p className="flex h-[min(60dvh,40rem)] items-center justify-center rounded-lg border text-sm text-muted-foreground max-sm:h-[50dvh]">Nothing to preview.</p>}
            </TabsContent>
          </Tabs>
          {save.isError ? <p role="alert" className="text-sm text-destructive">{save.error instanceof ApiProblem ? save.error.detail : 'The team instructions could not be saved.'}</p> : null}
          <DialogFooter className="sm:items-center">
            <span className={cn('text-xs sm:mr-auto', tooLong ? 'text-destructive' : 'text-muted-foreground')}>{count.toLocaleString()} / {team.max_chars.toLocaleString()} characters</span>
            <Button type="button" variant="outline" disabled={save.isPending} onClick={() => setOpen(false)}>Cancel</Button>
            <Button type="submit" disabled={!changed || tooLong || save.isPending}>{save.isPending ? 'Saving…' : 'Save instructions'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** Markdown at the size of the settings text, headings only a little bolder. */
function Rendered({ text, id, className }: { text: string; id: string; className?: string }) {
  return (
    <div data-slot="team-instructions-markdown" className={cn('text-[0.8125rem] break-words text-foreground [&>div:empty]:h-2 [&_[role=heading]]:mt-1! [&_[role=heading]]:text-[0.8125rem]! [&_[role=heading]]:leading-5! [&_[role=heading]]:font-semibold! [&_li]:my-0.5 [&_p]:my-1.5 [&>:first-child]:mt-0!', className)}>
      {renderMarkdownBlocks(text, id)}
    </div>
  )
}
