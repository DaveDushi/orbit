import { useState } from 'react'
import { Paperclip2, Search4 } from 'reicon-react'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Toggle } from '@/components/ui/toggle'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useChatContext } from '@/features/chat/api/chatContext'
import type { SearchSort } from '@/features/chat/api/client'
import { isSearchable, useConversations, useSearchMessages } from '@/features/chat/api/queries'
import type { Conversation, SearchHit } from '@/features/chat/api/types'
import { decodeMentions } from '@/features/chat/lib/mentionTokens'
import { conversationTitle } from '@/features/chat/lib/sidebar'
import { useMembers } from '@/features/workspaces/api'
import type { User } from '@/features/workspaces/models'
import { leadToFirstMatch, splitByRanges } from './highlight'
import { MessageByline } from './MessageByline'
import { RightPane, RightPaneBody, RightPaneEmpty, RightPaneError, RightPaneLoading } from './RightPane'
import { useJumpToMessage } from './useJumpToMessage'

const ANYONE = 'anyone'
type Order = SearchSort | 'relevant'
const ORDERS: { value: Order; label: string }[] = [
  { value: 'newest', label: 'Newest' },
  { value: 'oldest', label: 'Oldest' },
  { value: 'relevant', label: 'Relevant' },
]
/** A segment of the pane's switches: muted until chosen, as Mail's Newest / Relevant. */
const SEGMENT = 'h-7 px-2.5 text-xs font-normal text-muted-foreground aria-pressed:text-foreground'

/** Search results for the query in the conversation header, with filters. A click on a result goes to the message. */
export function SearchPane({ conversationId, query }: { conversationId: string; query: string }) {
  const { workspaceId, currentUserId } = useChatContext()
  const members = useMembers(workspaceId).data ?? []
  const conversations = useConversations().data ?? []
  const jump = useJumpToMessage()
  const [thisConversation, setThisConversation] = useState(true)
  const [authorId, setAuthorId] = useState(ANYONE)
  const [hasFile, setHasFile] = useState(false)
  const [mentionsMe, setMentionsMe] = useState(false)
  const [hasLink, setHasLink] = useState(false)
  const [threadsOnly, setThreadsOnly] = useState(false)
  const [order, setOrder] = useState<Order>('newest')

  const text = query.trim()
  const input = {
    query: text,
    conversationId: thisConversation ? conversationId : undefined,
    authorId: authorId === ANYONE ? undefined : authorId,
    hasFile: hasFile || undefined,
    mentionsMe: mentionsMe || undefined,
    hasLink: hasLink || undefined,
    threadsOnly: threadsOnly || undefined,
    sort: order === 'oldest' ? ('oldest' as const) : undefined,
    // relevance needs words to weigh
    relevant: order === 'relevant' && text !== '' ? true : undefined,
  }
  // relevance needs words to weigh: without them the results are newest first
  const shownOrder: Order = order === 'relevant' && text === '' ? 'newest' : order
  const search = useSearchMessages(input)
  const searching = isSearchable(input)
  const hits = search.data?.pages.flatMap((page) => page.items) ?? []
  const authorOptions = [{ value: ANYONE, label: 'Anyone' }, ...[...members].sort((a, b) => a.name.localeCompare(b.name)).map((member) => ({ value: member.id, label: member.name }))]

  return (
    <RightPane title="Search">
      {/* Where to search on its own row, then who and what, with the order at the end. */}
      <div className="flex shrink-0 flex-col gap-1.5 border-b p-2">
        <ToggleGroup
          aria-label="Search in"
          variant="outline"
          size="sm"
          spacing={0}
          className="w-full"
          value={[thisConversation ? 'here' : 'all']}
          // a press on the chosen one keeps it
          onValueChange={(value: string[]) => { if (value[0]) setThisConversation(value[0] === 'here') }}
        >
          <ToggleGroupItem value="here" className={`${SEGMENT} flex-1`}>This conversation</ToggleGroupItem>
          <ToggleGroupItem value="all" className={`${SEGMENT} flex-1`}>All conversations</ToggleGroupItem>
        </ToggleGroup>
        <div role="group" aria-label="Filters" className="flex min-w-0 flex-wrap items-center gap-1.5">
          <Select items={authorOptions} value={authorId} onValueChange={(value) => setAuthorId(value as string)}>
            <SelectTrigger size="sm" aria-label="From a member" className="h-7 w-auto max-w-40 min-w-0 text-xs">
              <SelectValue>{(value: string) => (value === ANYONE ? 'From anyone' : `From ${members.find((member) => member.id === value)?.name ?? 'a member'}`)}</SelectValue>
            </SelectTrigger>
            <SelectContent align="start" alignItemWithTrigger={false} className="w-auto min-w-44">
              {authorOptions.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Toggle variant="outline" size="sm" pressed={mentionsMe} onPressedChange={setMentionsMe} className={`${SEGMENT} shrink-0`}>
            Mentions me
          </Toggle>
          <Toggle variant="outline" size="sm" pressed={hasLink} onPressedChange={setHasLink} className={`${SEGMENT} shrink-0`}>
            Has link
          </Toggle>
          <Toggle variant="outline" size="sm" pressed={hasFile} onPressedChange={setHasFile} className={`${SEGMENT} shrink-0 gap-1`}>
            <Paperclip2 aria-hidden className="size-3.5" />
            Has file
          </Toggle>
          <Toggle variant="outline" size="sm" pressed={threadsOnly} onPressedChange={setThreadsOnly} className={`${SEGMENT} shrink-0`}>
            Threads only
          </Toggle>
          <ToggleGroup
            aria-label="Order"
            variant="outline"
            size="sm"
            spacing={0}
            className="ml-auto shrink-0"
            value={[shownOrder]}
            onValueChange={(value: string[]) => { if (value[0]) setOrder(value[0] as Order) }}
          >
            {ORDERS.map((option) => (
              // relevance needs words to weigh
              <ToggleGroupItem key={option.value} value={option.value} disabled={option.value === 'relevant' && text === ''} className={SEGMENT}>
                {option.label}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </div>
      </div>
      <RightPaneBody>
        {!searching ? (
          <RightPaneEmpty icon={Search4} title="Search messages" description="Type in the search field of the conversation, or choose a filter." />
        ) : search.isPending ? (
          <RightPaneLoading />
        ) : search.isError ? (
          <RightPaneError title="The search results could not be loaded." onRetry={() => void search.refetch()} />
        ) : hits.length === 0 ? (
          <RightPaneEmpty
            icon={Search4}
            title={text ? `No results for "${text}"` : 'No results'}
            description={thisConversation ? 'Nothing matches in this conversation.' : 'Try other words or remove a filter.'}
            action={
              thisConversation ? (
                <Button variant="outline" size="sm" onClick={() => setThisConversation(false)}>
                  Search all conversations
                </Button>
              ) : null
            }
          />
        ) : (
          <>
            <ul aria-label="Search results" className="flex flex-col gap-1">
              {hits.map((hit) => (
                <li key={hit.message.id}>
                  <SearchResult
                    hit={hit}
                    members={members}
                    conversations={conversations}
                    // a result names its conversation only when the search covers all of them
                    conversation={thisConversation ? undefined : conversations.find((conversation) => conversation.id === hit.conversationId)}
                    currentUserId={currentUserId ?? ''}
                    onOpen={() => jump(hit.message)}
                  />
                </li>
              ))}
            </ul>
            {search.hasNextPage ? (
              <Button variant="outline" size="sm" className="mx-auto mt-2" disabled={search.isFetchingNextPage} onClick={() => void search.fetchNextPage()}>
                {search.isFetchingNextPage ? 'Loading…' : 'Load more'}
              </Button>
            ) : null}
          </>
        )}
      </RightPaneBody>
    </RightPane>
  )
}

interface SearchResultProps {
  hit: SearchHit
  members: readonly User[]
  conversations: readonly Conversation[]
  conversation: Conversation | undefined
  currentUserId: string
  onOpen: () => void
}

/**
 * One result: the whole row is the button that goes to the message. The text is the message source with the matches
 * marked (`ranges` are offsets in the stored body), mentions shown as names.
 */
function SearchResult({ hit, members, conversations, conversation, currentUserId, onOpen }: SearchResultProps) {
  const { message } = hit
  const segments = leadToFirstMatch(splitByRanges(message.body, hit.ranges))
  // `#name` can point to a channel only; a DM has no name
  const channels = conversations.filter((item) => item.kind !== 'dm')
  const files = message.attachments.length
  return (
    <Button variant="ghost" className="h-auto w-full flex-col items-stretch justify-start gap-1 p-2 text-left font-normal whitespace-normal active:not-aria-[haspopup]:translate-y-0" onClick={onOpen}>
      <MessageByline message={message} members={members}>
        {conversation ? (
          <span className="truncate text-xs text-muted-foreground">
            in {conversation.kind === 'dm' ? '' : '#'}
            {conversationTitle(conversation, members, currentUserId)}
          </span>
        ) : null}
      </MessageByline>
      {message.body ? (
        <span className="line-clamp-4 text-sm break-words whitespace-pre-wrap text-foreground">
          {segments.map((segment, index) =>
            segment.match ? (
              <mark key={index} className="rounded-xs bg-primary/20 text-foreground">
                {decodeMentions(segment.text, members, channels)}
              </mark>
            ) : (
              decodeMentions(segment.text, members, channels)
            ),
          )}
        </span>
      ) : null}
      {files > 0 ? (
        <span className="flex items-center gap-1 text-xs text-muted-foreground">
          <Paperclip2 aria-hidden className="size-3.5" />
          {files === 1 ? message.attachments[0].fileName : `${files} files`}
        </span>
      ) : null}
    </Button>
  )
}
