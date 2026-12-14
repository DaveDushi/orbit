import type { ImprovementCategory } from '@orbit/api/improvements'
import Constants from 'expo-constants'
import { router, usePathname } from 'expo-router'
import { useEffect, useState } from 'react'
import { Image, useWindowDimensions, View } from 'react-native'

import { improvementContext } from '../../data/improvements'
import { pickImage } from '../../hooks/account'
import { useImprovementSenderSettings, useImprovementSettings, useSaveImprovementSettings, useSendImprovement } from '../../hooks/improvements'
import { useOrbit } from '../../orbit-context'
import { errorMessage } from '../../session-context'
import { Button, Input, Text } from '../../ui'
import { Dialog } from './Dialog'
import { Note, OptionHint, OptionText, SettingsCard, SettingsRow, Toggle } from './Shell'

const MAX_TEXT_CHARS = 4000
const MAX_SCREENSHOT_BYTES = 5 * 1024 * 1024

/** Admin → General: the "Suggest a change" switch. Off by default. */
export function ImprovementsCard() {
  const settings = useImprovementSettings()
  const save = useSaveImprovementSettings()
  return (
    <SettingsCard title="Suggest a change" description="Bug reports and ideas from the people of this Orbit, for an agent on this server." flush>
      <SettingsRow first>
        <OptionText
          title="Suggest a change"
          help="On: everyone who is a member of a workspace finds Suggest a change and My suggestions in their account menu. A member's suggestion waits under Feedback & fixes until an instance admin approves it; only then does the agent on this server read it with orbit improvements. Authors get a notification at each status change."
        >
          {save.isError ? <OptionHint error>{errorMessage(save.error)}</OptionHint> : null}
        </OptionText>
        <Toggle label="Suggest a change" value={settings.data?.enabled ?? false} disabled={!settings.data || save.isPending} onChange={(checked) => save.mutate(checked)} />
      </SettingsRow>
    </SettingsCard>
  )
}

/** Someone asks for a change (a bug or an idea, with an optional screenshot); a member's request waits for an
 *  installation admin first. The context names the app's screen. */
export function SuggestChangeDialog({ visible, onClose }: { visible: boolean; onClose: () => void }) {
  const send = useSendImprovement()
  const settings = useImprovementSenderSettings().data
  const { workspaceId } = useOrbit()
  const pathname = usePathname()
  const { width, height } = useWindowDimensions()
  const [text, setText] = useState('')
  const [category, setCategory] = useState<ImprovementCategory>('idea')
  const [screenshot, setScreenshot] = useState<{ file: Blob; uri: string } | null>(null)
  const [pickError, setPickError] = useState<string | null>(null)
  const [sent, setSent] = useState<'waits' | 'sent' | null>(null)
  const needsApproval = settings?.needs_approval ?? true
  useEffect(() => {
    if (!visible) return
    setText('')
    setCategory('idea')
    setScreenshot(null)
    setPickError(null)
    setSent(null)
    send.reset()
    // only when the dialog opens
  }, [visible])
  const pick = async () => {
    setPickError(null)
    try {
      // the picker gives a JPEG (quality below 1), within the server's limit
      const file = await pickImage({ square: false, maxBytes: settings?.max_screenshot_bytes ?? MAX_SCREENSHOT_BYTES })
      if (file) setScreenshot({ file, uri: (file as unknown as { uri: string }).uri })
    } catch (error) {
      setPickError(errorMessage(error))
    }
  }
  const submit = () => {
    if (!text.trim() || send.isPending) return
    // the page and the window as the web sends them; the revision names the iPhone app's version
    send.mutate(
      { text, category, workspaceId, screenshot: screenshot?.file, context: improvementContext(pathname, width, height, Constants.expoConfig?.version) },
      { onSuccess: (request) => setSent(request.status === 'pending_approval' ? 'waits' : 'sent') },
    )
  }
  return (
    <Dialog
      visible={visible}
      title="Suggest a change"
      onClose={() => !send.isPending && onClose()}
      footer={
        sent ? (
          <>
            <Button label="Close" variant="outline" onPress={onClose} />
            <Button
              label={sent === 'waits' ? 'My suggestions' : 'Feedback & fixes'}
              onPress={() => {
                onClose()
                router.navigate(sent === 'waits' ? '/settings/suggestions' : '/settings/admin/feedback')
              }}
            />
          </>
        ) : (
          <>
            <Button label="Cancel" variant="outline" disabled={send.isPending} onPress={onClose} />
            <Button label={send.isPending ? 'Sending…' : 'Send'} loading={send.isPending} disabled={!text.trim()} onPress={submit} />
          </>
        )
      }
    >
      {sent ? (
        <Note>{sent === 'waits' ? 'Suggestion sent. An admin looks at it first; you get a notification at each change.' : 'Request sent.'}</Note>
      ) : (
        <View className="gap-2">
          <View className="flex-row gap-2" accessibilityRole="radiogroup" accessibilityLabel="Kind of change">
            {(['bug', 'idea'] as const).map((value) => (
              <View key={value} aria-checked={category === value} accessibilityRole="radio">
                <Button label={value === 'bug' ? 'Bug' : 'Idea'} size="sm" variant={category === value ? 'primary' : 'outline'} onPress={() => setCategory(value)} />
              </View>
            ))}
          </View>
          <Input
            label="What should change?"
            multiline
            autoFocus
            maxLength={MAX_TEXT_CHARS}
            placeholder="For example: “Show the due date on the cards of the board view.”"
            value={text}
            onChangeText={setText}
            description={`${needsApproval ? 'An admin looks at it first. ' : ''}An agent builds it on this server and reports back under ${needsApproval ? 'My suggestions' : 'Feedback & fixes'}.`}
          />
          <Text className="self-end text-[12px] text-muted-foreground">{text.length} / {MAX_TEXT_CHARS}</Text>
          {screenshot ? (
            <View className="flex-row items-start gap-3">
              <Image source={{ uri: screenshot.uri }} accessibilityLabel="Screenshot to send" resizeMode="contain" className="h-24 w-24 rounded-md border border-border" />
              <Button label="Remove screenshot" variant="ghost" size="sm" onPress={() => setScreenshot(null)} />
            </View>
          ) : (
            <View className="flex-row">
              <Button label="Attach screenshot" variant="outline" size="sm" icon="gallery" onPress={() => void pick()} />
            </View>
          )}
          {pickError ? <Note error>{pickError}</Note> : null}
          {send.isError ? <Note error>{errorMessage(send.error)}</Note> : null}
        </View>
      )}
    </Dialog>
  )
}
