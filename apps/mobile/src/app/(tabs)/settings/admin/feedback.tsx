import type { ImprovementRequest } from '@orbit/api/improvements'
import { useEffect, useState } from 'react'
import { View } from 'react-native'

import { RequestRow } from '../../../../components/improvements/RequestRow'
import { ConfirmDialog, type ConfirmRequest, Dialog } from '../../../../components/settings/Dialog'
import { AdminShell, Note, SettingsCard } from '../../../../components/settings/Shell'
import { adminOrder } from '../../../../data/improvements'
import { useApproveImprovement, useDeclineImprovement, useImprovements, useImprovementSettings, useWithdrawImprovement } from '../../../../hooks/improvements'
import { errorMessage } from '../../../../session-context'
import { Button, Input } from '../../../../ui'

/** Admin → Feedback & fixes: the requests sent with Suggest a change, members' requests to approve, and what the agent reported. */
export default function FeedbackScreen() {
  const settings = useImprovementSettings()
  const on = settings.data?.enabled === true
  const requests = useImprovements(on)
  return (
    <AdminShell refreshing={requests.isRefetching} onRefresh={() => void requests.refetch()}>
      {settings.isPending ? <Note loading>Loading…</Note> : null}
      {settings.isError ? <Note error>Settings could not be loaded.</Note> : null}
      {settings.data && !on ? (
        <SettingsCard title="Feedback & fixes">
          <Note>Suggest a change is off. Turn it on in Admin → General.</Note>
        </SettingsCard>
      ) : null}
      {on ? (
        <SettingsCard title="Feedback & fixes" description="Changes asked for with Suggest a change. A member's request waits here until you approve it; then an agent on this server builds it and reports the status here." flush>
          {requests.isPending ? <View className="p-4"><Note loading>Loading requests…</Note></View> : null}
          {requests.isError ? <View className="p-4"><Note error>Requests could not be loaded.</Note></View> : null}
          {requests.data?.length === 0 ? <View className="p-4"><Note>No requests yet. Open your account menu and choose Suggest a change.</Note></View> : null}
          {requests.data
            ? adminOrder(requests.data).map((request, index) => (
                <RequestRow key={request.id} request={request} first={index === 0} showAuthor>
                  <AdminActions request={request} />
                </RequestRow>
              ))
            : null}
        </SettingsCard>
      ) : null}
    </AdminShell>
  )
}

function AdminActions({ request }: { request: ImprovementRequest }) {
  const approve = useApproveImprovement()
  const withdraw = useWithdrawImprovement()
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  const [declining, setDeclining] = useState(false)
  if (request.status === 'pending_approval') {
    return (
      <>
        <View className="flex-row gap-2">
          <Button label="Decline" variant="outline" size="sm" onPress={() => setDeclining(true)} />
          <Button label={approve.isPending ? 'Approving…' : 'Approve'} size="sm" disabled={approve.isPending} onPress={() => approve.mutate(request.id)} />
        </View>
        {approve.isError ? <Note error>The request could not be approved. {errorMessage(approve.error)}</Note> : null}
        <DeclineDialog request={request} visible={declining} onClose={() => setDeclining(false)} />
      </>
    )
  }
  if (request.status !== 'new') return null
  return (
    <>
      <View className="flex-row">
        <Button
          label={withdraw.isPending ? 'Withdrawing…' : 'Withdraw'}
          variant="ghost"
          size="sm"
          disabled={withdraw.isPending}
          onPress={() => setConfirm({ title: 'Withdraw this request?', description: 'The agent will not build it. You cannot undo this.', confirmLabel: 'Withdraw', danger: true, onConfirm: () => withdraw.mutate(request.id) })}
        />
      </View>
      {withdraw.isError ? <Note error>The request could not be withdrawn. {errorMessage(withdraw.error)}</Note> : null}
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
    </>
  )
}

function DeclineDialog({ request, visible, onClose }: { request: ImprovementRequest; visible: boolean; onClose: () => void }) {
  const decline = useDeclineImprovement()
  const [note, setNote] = useState('')
  useEffect(() => {
    if (!visible) return
    setNote('')
    decline.reset()
    // only when the dialog opens
  }, [visible])
  return (
    <Dialog
      visible={visible}
      title="Decline this suggestion?"
      onClose={() => !decline.isPending && onClose()}
      footer={
        <>
          <Button label="Cancel" variant="outline" disabled={decline.isPending} onPress={onClose} />
          <Button label={decline.isPending ? 'Declining…' : 'Decline'} variant="destructive" loading={decline.isPending} onPress={() => decline.mutate({ id: request.id, note }, { onSuccess: onClose })} />
        </>
      }
    >
      <View className="gap-2">
        <Input label={`Note for ${request.author.name} (optional)`} multiline maxLength={2000} value={note} onChangeText={setNote} />
        {decline.isError ? <Note error>{errorMessage(decline.error)}</Note> : null}
      </View>
    </Dialog>
  )
}
