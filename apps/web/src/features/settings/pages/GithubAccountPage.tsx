import { useEffect, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { githubReturnPath } from '@orbit/api/github'
import { type FinishResult, GITHUB_RETURN_KEY, useFinishGithub } from '@/features/github/api'
import { GithubAccountCard } from '@/features/github/components/GithubAccountCard'
import { useWorkspace } from '@/features/workspaces/workspaceContext'

const RESULTS: Record<FinishResult, { ok: boolean; text: string }> = {
  connected: { ok: true, text: 'GitHub connected' },
  failed: { ok: false, text: 'Could not connect GitHub. Try again.' },
  taken: { ok: false, text: 'This GitHub account is already connected to another Orbit user.' },
  mismatch: { ok: false, text: 'Another member started this GitHub connection. Connect from your own Account settings.' },
}

function showResult(result: FinishResult) {
  const shown = RESULTS[result]
  // The id keeps it to one toast when an effect runs again (StrictMode).
  ;(shown.ok ? toast.success : toast.error)(shown.text, { id: 'github-connect' })
}

/** Account settings → GitHub: the member's own GitHub account, used to review pull requests as themselves. */
export function GithubAccountPage() {
  const { workspace } = useWorkspace()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  // the flow finishes in the workspace it started in (the member may have switched workspace on the way)
  const [finishIn] = useState(() => params.get('workspace') ?? workspace.id)
  const finish = useFinishGithub(finishIn)
  const finishOnce = finish.mutate
  const result = params.get('github')
  const token = params.get('token')
  const finished = useRef<string | null>(null)

  useEffect(() => {
    if (!result) return
    // where the connection started (the agent's card in a chat), to go back there once it is connected
    const back = githubReturnPath(sessionStorage.getItem(GITHUB_RETURN_KEY))
    sessionStorage.removeItem(GITHUB_RETURN_KEY)
    // GitHub sent the browser back: connect as the signed-in member, once for each token.
    if (result === 'finish' && token && finished.current !== token) {
      finished.current = token
      finishOnce(token, { onSuccess: (outcome) => {
        showResult(outcome)
        if (outcome === 'connected' && back) navigate(back, { replace: true })
      } })
    } else if (result === 'failed') showResult('failed')
    setParams({}, { replace: true })
  }, [result, token, setParams, finishOnce, navigate])

  return <GithubAccountCard title="GitHub" />
}
