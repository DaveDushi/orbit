import { useState } from 'react'
import { toast } from 'sonner'
import { ApiProblem } from '@orbit/api/problem'
import { confirmAction } from '@/components/common/confirmAction'
import { SettingsCard } from '@/components/common/SettingsCard'
import { Button } from '@/components/ui/button'
import { SettingsRow } from '@/features/settings/components/SettingsParts'
import { useCanSuggest, useMyImprovements, useWithdrawImprovement } from './api'
import { RequestRow } from './FeedbackPage'
import { mayWithdraw } from './logic'
import { SuggestChangeDialog } from './SuggestChangeDialog'

/** Account → My suggestions: the person's own requests and their status (also after the switch went off). */
export function MySuggestionsPage() {
  const requests = useMyImprovements()
  const canSuggest = useCanSuggest()
  const [suggesting, setSuggesting] = useState(false)
  return (
    <SettingsCard
      title="My suggestions"
      description="What you asked for with Suggest a change. An admin approves a suggestion first; then an agent builds it and reports the status here. You get a notification at each change."
      flush
    >
      <div className="flex flex-col divide-y text-[0.8125rem]">
        {canSuggest ? (
          <SettingsRow>
            <Button size="sm" onClick={() => setSuggesting(true)}>Suggest a change</Button>
          </SettingsRow>
        ) : null}
        {requests.isPending ? <SettingsRow role="status">Loading suggestions…</SettingsRow> : null}
        {requests.isError ? <SettingsRow role="alert">Suggestions could not be loaded. <Button variant="ghost" onClick={() => void requests.refetch()}>Retry</Button></SettingsRow> : null}
        {requests.data?.length === 0 ? <SettingsRow className="text-muted-foreground">You have not suggested a change yet.</SettingsRow> : null}
        {requests.data?.map((request) => <RequestRow key={request.id} request={request} actions={mayWithdraw(request) ? <WithdrawButton id={request.id} /> : null} />)}
      </div>
      {suggesting ? <SuggestChangeDialog onClose={() => setSuggesting(false)} /> : null}
    </SettingsCard>
  )
}

function WithdrawButton({ id }: { id: string }) {
  const withdraw = useWithdrawImprovement()
  const onWithdraw = async () => {
    const confirmed = await confirmAction({
      title: 'Withdraw this suggestion?',
      description: 'Nobody will build it. You cannot undo this.',
      confirmLabel: 'Withdraw',
      danger: true,
    })
    if (!confirmed) return
    withdraw.mutate(id, { onError: (error) => toast.error(error instanceof ApiProblem ? error.detail : 'The suggestion could not be withdrawn.') })
  }
  return (
    <Button variant="ghost" size="sm" className="ml-auto" disabled={withdraw.isPending} onClick={() => void onWithdraw()}>
      {withdraw.isPending ? 'Withdrawing…' : 'Withdraw'}
    </Button>
  )
}
