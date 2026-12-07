import { useContext, useEffect } from 'react'
import { maySignIn, signedIn, signInPagePath, type SignInCard as Card } from '@orbit/api/agentSignIn'
import { Button } from '@/components/ui/button'
import { SIGN_IN_CHANNEL, SIGN_IN_RETURN_KEY } from '@/features/agentIntegrations/AgentSignInPage'
import { WorkspaceContext } from '@/features/workspaces/workspaceContext'
import { useChatContext } from '../../api/chatContext'
import { useSentActions } from '../../api/queries'
import type { Message } from '../../api/types'

/**
 * The button under the agent's sign-in card, for its driver only: it opens the service's sign-in in a popup
 * (`/agent-sign-in`), and shows "Signed in" once the server queued the driver's run again. Someone else sees no button.
 */
export function SignInCard({ message, card }: { message: Message; card: Card }) {
  const workspaceId = useContext(WorkspaceContext)?.workspace.id ?? ''
  const { currentUserId } = useChatContext()
  const mine = maySignIn(card, currentUserId)
  const sent = useSentActions(message.id, mine)
  const { refetch } = sent

  // The popup's page tells every tab when it is done (the popup may lose its opener on the service's site).
  useEffect(() => {
    if (!mine) return
    const channel = new BroadcastChannel(SIGN_IN_CHANNEL)
    channel.onmessage = () => void refetch()
    return () => channel.close()
  }, [mine, refetch])

  if (!workspaceId || !mine) return null
  const done = signedIn(sent.data)
  const open = () => {
    const path = signInPagePath(workspaceId, card, message.id)
    if (window.open(path, 'orbit-agent-sign-in', 'popup,width=520,height=720')) return
    // No popup (blocked): this tab signs in, and the page links back here.
    sessionStorage.setItem(SIGN_IN_RETURN_KEY, `${window.location.pathname}${window.location.search}`)
    window.location.assign(path)
  }

  return (
    <div data-slot="sign-in-card" className="mt-1.5 flex max-w-[640px] min-w-0 flex-wrap items-center gap-2 rounded-lg border bg-card p-3">
      {done ? (
        <span className="text-xs text-muted-foreground">Signed in to {card.integration}.</span>
      ) : (
        <Button size="sm" onClick={open}>
          Sign in to {card.integration}
        </Button>
      )}
    </div>
  )
}
