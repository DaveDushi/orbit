// Agents in doc comments: the thread card's agent label, the "Working…" row, an agent reply's Markdown and its
// suggested edits with Accept / Reject. Accept asks the server first (edit rights, and the anchored text still the
// one the agent saw), then makes the edit in this editor as one undoable change of the collaborative document.
import { use, useState } from 'react'
import { CommentsExtension, type ThreadData } from '@blocknote/core/comments'
import { useBlockNoteEditor, useEditorChange, useExtension } from '@blocknote/react'
import type { PageThreadSuggestion } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { applySuggestion, suggestionApplies } from '@orbit/editor/suggestions'
import { MagicStar } from 'reicon-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { UserAvatar } from '@/components/common/UserAvatar'
import { StopRunButton } from '@/features/agent/StopRunButton'
import { useMayStopRun } from '@/features/agent/stopRun'
import { renderMarkdownBlocks } from '@/lib/markdown'
import { CommentMembersContext } from './mentionContext'
import { OrbitThreadStore } from './threadStore'

export const STALE_TEXT = 'The text changed since the suggestion. Ask the agent again.'

function useName(userId: string | null | undefined, fallback: string) {
  const members = use(CommentMembersContext)
  return (userId && members.get(userId)?.name) || fallback
}

/** "Agent · Donna" over the quote of a thread that works with an agent. */
export function AgentLabel({ agentUserId }: { agentUserId: string }) {
  const name = useName(agentUserId, 'Agent')
  return (
    <span className="mb-1 inline-flex h-[18px] items-center rounded bg-primary/12 px-1.5 text-[0.6875rem] font-medium text-primary" data-agent-thread="">
      Agent · {name}
    </span>
  )
}

/** The small "AGENT" tag after an agent's name. */
export function AgentTag() {
  return <span className="rounded-sm bg-primary/12 px-1 text-[0.625rem] font-semibold tracking-wide text-primary uppercase">Agent</span>
}

/** Stop for the thread's running agent run: every member sees it, Orbit lets its driver, owners and admins stop it. */
export function AgentStop({ threadId }: { threadId: string }) {
  const mayStop = useMayStopRun(undefined)
  return mayStop ? (
    <div className="pl-8">
      <StopRunButton target={{ page_thread_id: threadId }} />
    </div>
  ) : null
}

/** The agent's row while its run is queued and before its reply appears, with Stop. */
export function AgentWorking({ agentUserId, threadId }: { agentUserId: string; threadId: string }) {
  const mayStop = useMayStopRun(undefined)
  const members = use(CommentMembersContext)
  const member = members.get(agentUserId)
  const name = member?.name ?? 'Agent'
  return (
    <div className="flex gap-2" data-agent-working="">
      <UserAvatar user={{ name, color: member?.color ?? 'var(--primary)', avatarUrl: member?.avatarUrl }} size={24} />
      <div className="min-w-0 flex-1">
        <div className="flex h-6 items-center gap-1.5">
          <span className="text-[0.8125rem] font-medium text-foreground">{name}</span>
          <AgentTag />
        </div>
        <p className="flex items-center gap-2 text-[0.8125rem] text-muted-foreground">
          <Spinner className="size-3.5" /> Working…
          {mayStop ? <StopRunButton target={{ page_thread_id: threadId }} /> : null}
        </p>
      </div>
    </div>
  )
}

/** An agent reply as the agent wrote it (Markdown: tables, lists, links). */
export function AgentMarkdown({ markdown, id }: { markdown: string; id: string }) {
  return (
    <div
      className="text-[0.8125rem] leading-5 wrap-anywhere text-foreground [&_table]:my-1 [&_table]:w-full [&_table]:text-xs [&_td]:py-0.5 [&_th]:py-0.5 [&_th]:text-left [&_th]:font-medium [&_th]:text-muted-foreground"
      data-agent-markdown=""
    >
      {renderMarkdownBlocks(markdown, id)}
    </div>
  )
}

const DECIDED: Record<string, string> = {
  accepted: 'Accepted by',
  rejected: 'Rejected by',
}

/** One suggested edit: the old text struck, the new text, and Accept / Reject while it waits. */
export function SuggestionCard({ thread, suggestion }: { thread: ThreadData; suggestion: PageThreadSuggestion }) {
  const editor = useBlockNoteEditor()
  const store = useExtension(CommentsExtension).threadStore
  const decidedBy = useName(suggestion.decided_by, 'Former member')
  const [busy, setBusy] = useState(false)
  const read = () => {
    const doc = editor.prosemirrorView?.state.doc
    return doc ? suggestionApplies(doc, thread.id, suggestion.old_text) : false
  }
  const [applies, setApplies] = useState(read)
  useEditorChange(() => setApplies(read()), editor)
  const pending = suggestion.status === 'pending' && !thread.resolved
  const canDecide = pending && editor.isEditable && store instanceof OrbitThreadStore

  const decide = async (accept: boolean) => {
    if (!(store instanceof OrbitThreadStore)) return
    if (accept && !read()) {
      toast.error(STALE_TEXT)
      return
    }
    setBusy(true)
    try {
      await store.decideSuggestion(thread.id, suggestion.id, accept)
      const view = editor.prosemirrorView
      if (accept && !(view && applySuggestion(view, thread.id, suggestion.old_text, suggestion.new_text))) toast.error(STALE_TEXT)
    } catch (error) {
      toast.error(
        error instanceof ApiProblem && error.code === 'page_suggestion_stale'
          ? STALE_TEXT
          : error instanceof ApiProblem && error.code === 'page_suggestion_decided'
            ? 'Someone already decided on this suggestion.'
            : error instanceof ApiProblem && error.code === 'page_locked'
              ? 'The page is locked. Unlock it to accept the edit.'
              : 'Could not update the suggestion.',
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="ml-8 flex flex-col gap-2" data-suggestion={suggestion.status} data-suggestion-id={suggestion.id}>
      <div className="rounded-md border bg-muted/40 p-2 text-[0.8125rem] leading-5">
        <div className="mb-1 flex items-center gap-1 text-[0.6875rem] font-medium text-muted-foreground uppercase">
          <MagicStar className="size-3.5" aria-hidden="true" /> Suggested edit
        </div>
        <span className="text-red-600 line-through decoration-red-500 dark:text-red-400" data-suggestion-old="">
          {suggestion.old_text}
        </span>{' '}
        <span className="text-green-700 dark:text-green-400" data-suggestion-new="">
          {suggestion.new_text}
        </span>
        {suggestion.rationale ? <p className="mt-1 text-xs text-muted-foreground">{suggestion.rationale}</p> : null}
      </div>
      {canDecide ? (
        applies ? (
          <div className="flex gap-2">
            <Button type="button" size="sm" disabled={busy} onClick={() => void decide(true)}>
              Accept
            </Button>
            <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => void decide(false)}>
              Reject
            </Button>
          </div>
        ) : (
          <div className="flex items-center gap-2">
            <p className="flex-1 text-xs text-muted-foreground" data-suggestion-changed="">
              {STALE_TEXT}
            </p>
            <Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => void decide(false)}>
              Reject
            </Button>
          </div>
        )
      ) : suggestion.status in DECIDED ? (
        <p className="text-xs text-muted-foreground">
          {DECIDED[suggestion.status]} <span className="font-medium text-foreground">{decidedBy}</span>
          {suggestion.status === 'accepted' ? ': the page is updated.' : ': the page did not change.'}
        </p>
      ) : suggestion.status === 'stale' ? (
        <p className="text-xs text-muted-foreground">{STALE_TEXT}</p>
      ) : suggestion.status === 'replaced' ? (
        <p className="text-xs text-muted-foreground">Replaced by a newer suggestion.</p>
      ) : null}
    </div>
  )
}
