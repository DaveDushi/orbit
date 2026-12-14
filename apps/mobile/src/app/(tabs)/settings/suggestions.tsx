import { useState } from 'react'
import { View } from 'react-native'

import { RequestRow } from '../../../components/improvements/RequestRow'
import { ConfirmDialog, type ConfirmRequest } from '../../../components/settings/Dialog'
import { SuggestChangeDialog } from '../../../components/settings/Improvements'
import { ACCOUNT_NAV, Note, SettingsCard, SettingsShell } from '../../../components/settings/Shell'
import { mayWithdraw } from '../../../data/improvements'
import { useCanSuggest, useMyImprovements, useWithdrawImprovement } from '../../../hooks/improvements'
import { errorMessage } from '../../../session-context'
import { Button } from '../../../ui'

/** Account → My suggestions: the person's own requests and their status (also after the switch went off). */
export default function MySuggestionsScreen() {
  const requests = useMyImprovements()
  const canSuggest = useCanSuggest()
  const withdraw = useWithdrawImprovement()
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null)
  const [suggesting, setSuggesting] = useState(false)
  return (
    <SettingsShell title="Account settings" nav={ACCOUNT_NAV} refreshing={requests.isRefetching} onRefresh={() => void requests.refetch()}>
      <SettingsCard
        title="My suggestions"
        description="What you asked for with Suggest a change. An admin approves a suggestion first; then an agent builds it and reports the status here. You get a notification at each change."
        actions={canSuggest ? <Button label="Suggest a change" size="sm" onPress={() => setSuggesting(true)} /> : undefined}
        flush
      >
        {requests.isPending ? <View className="p-4"><Note loading>Loading suggestions…</Note></View> : null}
        {requests.isError ? <View className="p-4"><Note error>Suggestions could not be loaded.</Note></View> : null}
        {requests.data?.length === 0 ? <View className="p-4"><Note>You have not suggested a change yet.</Note></View> : null}
        {requests.data?.map((request, index) => (
          <RequestRow key={request.id} request={request} first={index === 0}>
            {mayWithdraw(request) ? (
              <View className="flex-row">
                <Button
                  label="Withdraw"
                  variant="ghost"
                  size="sm"
                  onPress={() => setConfirm({ title: 'Withdraw this suggestion?', description: 'Nobody will build it. You cannot undo this.', confirmLabel: 'Withdraw', danger: true, onConfirm: () => withdraw.mutate(request.id) })}
                />
              </View>
            ) : null}
          </RequestRow>
        ))}
        {withdraw.isError ? <View className="p-4"><Note error>The suggestion could not be withdrawn. {errorMessage(withdraw.error)}</Note></View> : null}
      </SettingsCard>
      <ConfirmDialog request={confirm} onClose={() => setConfirm(null)} />
      <SuggestChangeDialog visible={suggesting} onClose={() => setSuggesting(false)} />
    </SettingsShell>
  )
}
