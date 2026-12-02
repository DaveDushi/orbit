import { useState } from 'react'
import { View } from 'react-native'

import { AdminShell, Note, SettingsCard } from '../../../../components/settings/Shell'
import { CHAT_CHARS_MAX, CHAT_CHARS_MIN, IMAGE_FETCHES_MAX, limitsBody, limitsDraft, type LimitsView } from '../../../../data/admin-api'
import { useInstanceSettings, useSaveLimits } from '../../../../hooks/admin'
import { errorMessage } from '../../../../session-context'
import { Button, Input } from '../../../../ui'

/** The web's Admin → Limits: what one account and one workspace may use. */
export default function AdminLimitsScreen() {
  const settings = useInstanceSettings()
  return (
    <AdminShell refreshing={settings.isRefetching} onRefresh={() => void settings.refetch()}>
      {settings.isPending ? <SettingsCard title="Limits"><Note loading>Loading settings…</Note></SettingsCard> : null}
      {settings.isError ? (
        <SettingsCard title="Limits">
          <View className="flex-row items-center gap-2">
            <Note error>Settings could not be loaded.</Note>
            <Button label="Retry" variant="ghost" onPress={() => void settings.refetch()} />
          </View>
        </SettingsCard>
      ) : null}
      {settings.data ? <LimitsCard limits={settings.data.limits} /> : null}
    </AdminShell>
  )
}

function LimitsCard({ limits }: { limits: LimitsView }) {
  const save = useSaveLimits()
  const [draft, setDraft] = useState(() => limitsDraft(limits))
  const [invalid, setInvalid] = useState(false)
  const edit = (change: Partial<typeof draft>) => {
    save.reset()
    setDraft((current) => ({ ...current, ...change }))
  }

  const submit = () => {
    const body = limitsBody(draft)
    setInvalid(body === null)
    if (body) save.mutate(body, { onSuccess: (settings) => setDraft(limitsDraft(settings.limits)) })
  }

  return (
    <SettingsCard title="Limits" description="What one account and one workspace may use. Empty or 0 means no limit, except for chat messages and images. A lower limit removes or cuts nothing that exists.">
      <View className="gap-4">
        <Input
          label="Workspaces per account"
          keyboardType="number-pad"
          placeholder="No limit"
          value={draft.workspaces}
          onChangeText={(workspaces) => edit({ workspaces })}
          description="Workspaces one account may own, not counting the trash. Admins have no limit."
        />
        <Input
          label="Storage per workspace (GB)"
          keyboardType="decimal-pad"
          placeholder="No limit"
          value={draft.storageGb}
          onChangeText={(storageGb) => edit({ storageGb })}
          description="Files, emoji and stickers of one workspace, each file counted once."
        />
        <Input
          label="Chat message length (characters)"
          keyboardType="number-pad"
          value={draft.chatChars}
          onChangeText={(chatChars) => edit({ chatChars })}
          description={`The most characters a new or edited chat message can have: ${CHAT_CHARS_MIN}–${CHAT_CHARS_MAX}. Existing messages keep their text; a longer one must be shortened to be edited.`}
        />
        <Input
          label="Outside images loaded at once per server"
          keyboardType="number-pad"
          value={draft.imageFetches}
          onChangeText={(imageFetches) => edit({ imageFetches })}
          description="Images from other servers load through Orbit, so those servers do not learn who reads them. More wait, up to 10 seconds; one user has at most 6 at once. Every server applies a change within a minute."
        />
        {invalid ? (
          <Note error>{`Enter a number, or leave the field empty for no limit. The chat message length is ${CHAT_CHARS_MIN}–${CHAT_CHARS_MAX}, the images 1–${IMAGE_FETCHES_MAX}.`}</Note>
        ) : null}
        {save.isError ? <Note error>{errorMessage(save.error)}</Note> : null}
        {save.isSuccess ? <Note>Limits saved.</Note> : null}
        <View className="flex-row justify-end">
          <Button label={save.isPending ? 'Saving…' : 'Save limits'} disabled={save.isPending} onPress={submit} />
        </View>
      </View>
    </SettingsCard>
  )
}
