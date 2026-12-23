import { useEffect, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { SIGN_IN_OUTCOMES, startCardSignIn } from '@orbit/api/agentSignIn'
import { ApiProblem } from '@orbit/api/problem'
import { apiClient } from '@/api/client'
import { LoadingText } from '@/components/ui/spinner'
import { AuthBrand, AuthCard } from '@/features/auth/components/AuthForm'

/** The channel the page tells the chat tab on: the card shows "Signed in" without waiting for a reload. */
export const SIGN_IN_CHANNEL = 'orbit-agent-sign-in'
/** Where a sign-in that could not open a popup goes back to (this tab's chat thread). */
export const SIGN_IN_RETURN_KEY = 'orbit-agent-sign-in-return'

/**
 * The sign-in of the agent's card (`/agent-sign-in`), in a popup on the web and in the in-app browser on the iPhone: with
 * `workspace`, `integration` and `message` it starts the service's sign-in from the card and opens the service; the
 * server sends the browser back here with `outcome`, and the page closes itself after a sign-in.
 */
export function AgentSignInPage() {
  const [params] = useSearchParams()
  const outcome = params.get('outcome')
  const [failure, setFailure] = useState<string | null>(null)
  const started = useRef(false)
  const back = sessionStorage.getItem(SIGN_IN_RETURN_KEY)

  useEffect(() => {
    if (outcome !== null) {
      const channel = new BroadcastChannel(SIGN_IN_CHANNEL)
      channel.postMessage({ outcome })
      channel.close()
      sessionStorage.removeItem(SIGN_IN_RETURN_KEY)
      if (outcome === 'connected' && !back) {
        const timer = setTimeout(() => window.close(), 1_200)
        return () => clearTimeout(timer)
      }
      return
    }
    if (started.current) return
    started.current = true
    const workspace = params.get('workspace') ?? ''
    const integration = params.get('integration') ?? ''
    const message = params.get('message') ?? ''
    startCardSignIn(apiClient, workspace, integration, message, params.get('catalog'))
      .then((result) => (result.ok ? window.location.assign(result.authorize_url) : setFailure(result.detail)))
      .catch((error: unknown) =>
        setFailure(
          error instanceof ApiProblem && error.status === 403
            ? 'Only workspace owners and admins can connect the team’s account or add a connector.'
            : 'This sign-in is not available. Start it again from the card in the thread.',
        ),
      )
  }, [outcome, params, back])

  const text = outcome !== null ? (SIGN_IN_OUTCOMES[outcome] ?? SIGN_IN_OUTCOMES.failed) : failure
  return (
    <AuthCard>
      <div className="grid gap-4">
        <AuthBrand />
        <h1 className="text-xl font-semibold">Connect a service</h1>
        {text ? (
          <p role={outcome === 'connected' ? 'status' : 'alert'} className="text-sm text-muted-foreground">
            {text}
          </p>
        ) : (
          <LoadingText>Opening the service…</LoadingText>
        )}
        {back && text ? (
          <Link to={back} className="text-sm text-primary underline-offset-4 hover:underline">
            Back to the thread
          </Link>
        ) : null}
      </div>
    </AuthCard>
  )
}
