import { useState } from 'react'
import { ScrollView, useWindowDimensions, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'

import { instructionsLength, instructionsPreview, instructionsSummary, type TeamInstructions } from '@orbit/api/agent'
import { MarkdownBlocks } from '../chat/Markdown'
import { Note, SettingsCard } from '../settings/Shell'
import { useAgentStatus, useSaveTeamInstructions, useTeamInstructions } from '../../hooks/agent'
import { useOrbit } from '../../orbit-context'
import { errorMessage } from '../../session-context'
import { BottomSheet, Button, Input, Text } from '../../ui'

const TITLE = 'Team instructions'
const COLLAPSE = { id: 'agentic.team-instructions', defaultOpen: true }

/** The web's Agentic → Workspace → Team instructions: a short preview, the whole text on Show all, and an edit sheet. */
export function TeamInstructions() {
  const { workspaceId } = useOrbit()
  const team = useTeamInstructions()
  const status = useAgentStatus().data
  const name = status?.enabled ? status.name : 'the agent'
  return (
    <>
      {team.isPending ? <SettingsCard title={TITLE} collapse={COLLAPSE}><Note>Loading the team instructions…</Note></SettingsCard> : null}
      {team.isError ? (
        <SettingsCard title={TITLE} collapse={COLLAPSE}>
          <View className="flex-row items-center gap-2">
            <Note error>The team instructions could not be loaded.</Note>
            <Button label="Retry" variant="ghost" onPress={() => void team.refetch()} />
          </View>
        </SettingsCard>
      ) : null}
      {/* a new card for another workspace */}
      {team.data ? <TeamCard key={workspaceId} team={team.data} agentName={name} /> : null}
    </>
  )
}

function TeamCard({ team, agentName }: { team: TeamInstructions; agentName: string }) {
  const [expanded, setExpanded] = useState(false)
  const [editing, setEditing] = useState(false)
  const preview = instructionsPreview(team.instructions)
  const description = `@${agentName} follows these in every run in this workspace. Every member can read them. They cannot override the agent's built-in safety rules.`
  const changedBy = team.updated_at ? `Last changed by ${team.updated_by_name ?? 'a former member'} on ${new Date(team.updated_at).toLocaleDateString()}` : null
  const footer = [changedBy, team.can_edit ? null : 'Only owners and admins can change them.'].filter(Boolean).join(' · ')

  return (
    <SettingsCard
      title={TITLE}
      description={description}
      collapse={{ ...COLLAPSE, summary: instructionsSummary(team) }}
      actions={team.can_edit ? <Button label="Edit" variant="outline" size="sm" onPress={() => setEditing(true)} /> : null}
    >
      <View className="gap-2">
        {team.instructions ? (
          <>
            <View className={expanded || !preview.cut ? '' : 'max-h-40 overflow-hidden'}>
              <MarkdownBlocks text={expanded ? team.instructions : preview.text} className="text-[14px] leading-[21px] text-foreground" />
            </View>
            {preview.cut ? (
              <View className="flex-row">
                <Button label={expanded ? 'Show less' : 'Show all'} variant="ghost" size="sm" onPress={() => setExpanded(!expanded)} />
              </View>
            ) : null}
          </>
        ) : <Note>This workspace has no team instructions.</Note>}
        {footer ? <Note>{footer}</Note> : null}
      </View>
      {team.can_edit ? <TeamEditor visible={editing} team={team} onClose={() => setEditing(false)} /> : null}
    </SettingsCard>
  )
}

/** The edit sheet: the text box grows to a fixed height and then scrolls, a Markdown preview, the count, Cancel and Save. */
function TeamEditor({ visible, team, onClose }: { visible: boolean; team: TeamInstructions; onClose: () => void }) {
  const insets = useSafeAreaInsets()
  const { height } = useWindowDimensions()
  const save = useSaveTeamInstructions()
  const [text, setText] = useState(team.instructions)
  const [preview, setPreview] = useState(false)
  const count = instructionsLength(text)
  const tooLong = count > team.max_chars
  const changed = text.replace(/\r\n/g, '\n').trim() !== team.instructions
  const close = () => {
    if (save.isPending) return
    save.reset()
    setText(team.instructions)
    setPreview(false)
    onClose()
  }

  return (
    <BottomSheet visible={visible} onClose={close} avoidKeyboard maxHeight={0.92} className="rounded-t-xl border border-border bg-popover" style={{ paddingBottom: insets.bottom + 8 }}>
      <View className="gap-3 p-4">
        <Text className="font-noto-semibold text-[17px] leading-[22px]">{TITLE}</Text>
        <View className="flex-row gap-2">
          <Button label="Write" size="sm" variant={preview ? 'ghost' : 'secondary'} onPress={() => setPreview(false)} />
          <Button label="Preview" size="sm" variant={preview ? 'secondary' : 'ghost'} onPress={() => setPreview(true)} />
        </View>
        {preview ? (
          <ScrollView style={{ maxHeight: height * 0.45 }} className="rounded-lg border border-border px-3 py-2">
            {text.trim() ? <MarkdownBlocks text={text} className="text-[14px] leading-[21px] text-foreground" /> : <Note>Nothing to preview.</Note>}
          </ScrollView>
        ) : (
          <Input
            accessibilityLabel={TITLE}
            multiline
            placeholder="For example: Answer in German. Our sprints start on Mondays."
            value={text}
            onChangeText={(value) => {
              save.reset()
              setText(value)
            }}
          />
        )}
        <Text className={`text-[13px] leading-[18px] ${tooLong ? 'text-destructive' : 'text-muted-foreground'}`}>
          {count.toLocaleString()} / {team.max_chars.toLocaleString()} characters{tooLong ? ': shorten the text.' : ''}
        </Text>
        {save.isError ? <Note error>{errorMessage(save.error)}</Note> : null}
        <View className="flex-row justify-end gap-2">
          <Button label="Cancel" variant="outline" disabled={save.isPending} onPress={close} />
          <Button label={save.isPending ? 'Saving…' : 'Save instructions'} disabled={!changed || tooLong || save.isPending} onPress={() => save.mutate(text, { onSuccess: (saved) => { setText(saved.instructions); setPreview(false); onClose() } })} />
        </View>
      </View>
    </BottomSheet>
  )
}
