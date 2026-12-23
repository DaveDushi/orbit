import { useEffect, useRef, useState } from 'react'
import { Pressable, type TextInputSelectionChangeEvent, View } from 'react-native'

import type { Person } from '../data/chat'
import { findMentionQuery, insertMention, type MentionQuery, type MentionSuggestion, mentionSuggestions } from '../data/mentions'
import { useTheme } from '../theme'
import { Avatar, Icon, Text } from '../ui'

/**
 * `@` (and `#` with `channels`) suggestions for a plain text field, as the web's `useMentionAutocomplete`: spread
 * `inputProps` on the field and show `MentionSuggestions` above it. `focused` is the field's focus, a moment late on
 * blur, so a tap on a suggestion still lands.
 */
export function useMentionField({
  text,
  setText,
  people,
  channels = [],
  everyone = false,
}: {
  text: string
  setText: (next: string) => void
  people: readonly Person[]
  channels?: readonly Person[]
  /** `@channel` and `@here` are offered. */
  everyone?: boolean
}) {
  const [focused, setFocused] = useState(false)
  const [cursor, setCursor] = useState<number | null>(null)
  const blurTimer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(blurTimer.current), [])
  // the trigger picked from: text typed after the picked name does not reopen the list (`findMentionQuery`)
  const [dismissed, setDismissed] = useState<number | null>(null)
  // a mention being typed at the cursor (the end while the field has not said where the cursor is)
  const found = focused
    ? findMentionQuery(text, cursor ?? text.length, { '@': [...people.map((person) => person.name), ...(everyone ? ['channel', 'here'] : [])], '#': channels.map((channel) => channel.name) }, dismissed)
    : null
  if (found && found.dismissed !== dismissed) setDismissed(found.dismissed)
  const query: MentionQuery | null = found?.query ?? null
  const suggestions = query ? mentionSuggestions(query, query.trigger === '#' ? [] : people, channels, { everyone }) : []
  return {
    focused,
    query,
    suggestions,
    pick: (name: string) => {
      if (!query) return
      const next = insertMention(text, query, name)
      setText(next.text)
      setCursor(next.cursor)
      setDismissed(query.start)
    },
    inputProps: {
      onChangeText: (next: string) => {
        setText(next)
        // typing at the end: the selection event can come after the change
        if (cursor === null || cursor >= text.length) setCursor(next.length)
      },
      onSelectionChange: (event: TextInputSelectionChangeEvent) => setCursor(event.nativeEvent.selection.end),
      onFocus: () => {
        clearTimeout(blurTimer.current)
        setFocused(true)
      },
      // a tap on a suggestion can blur the field before the press lands (the web does): the list stays a moment
      onBlur: () => {
        blurTimer.current = setTimeout(() => setFocused(false), 250)
      },
    },
  }
}

/** The web's mention popup as a list above the field: an avatar (or `#`) and the name of each suggestion. */
export function MentionSuggestions({ query, suggestions, onPick, className = '' }: { query: MentionQuery | null; suggestions: readonly MentionSuggestion[]; onPick: (name: string) => void; className?: string }) {
  const { colors } = useTheme()
  if (!query || suggestions.length === 0) return null
  return (
    <View accessibilityRole="menu" accessibilityLabel={query.trigger === '#' ? 'Channels' : 'People'} className={`p-1 ${className}`}>
      {suggestions.map((item) => (
        <Pressable
          key={item.id}
          accessibilityRole="menuitem"
          accessibilityLabel={`${query.trigger}${item.name}`}
          onPress={() => onPick(item.name)}
          className="h-9 flex-row items-center gap-2 px-2 rounded-md active:bg-muted"
        >
          {query.trigger === '#' ? <Icon name="hashtag" size={16} color={colors.mutedForeground} /> : item.note && !item.agent ? <Icon name="people" size={16} color={colors.mutedForeground} /> : <Avatar id={item.id} name={item.name} size={20} />}
          <Text numberOfLines={1} className="font-noto-medium text-[14px] shrink">
            {item.name}
          </Text>
          {item.note ? <Text className="text-[12px] text-muted-foreground">{item.note}</Text> : null}
        </Pressable>
      ))}
    </View>
  )
}
