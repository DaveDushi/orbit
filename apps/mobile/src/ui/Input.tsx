import { type TextInputProps, View } from 'react-native'
import { TextInput } from './scaled'

import { useTheme } from '../theme'
import { useAutoGrowMaxHeight } from './auto-grow'
import { LabelTip } from './LabelTip'
import { Text } from './Text'

export interface InputProps extends Omit<TextInputProps, 'style'> {
  label?: string
  /** The pink `*` after the label. */
  required?: boolean
  /** Quiet help under the field; `error` replaces it. */
  description?: string
  /** Help text behind an info icon next to the label (the web `InfoTip`). */
  help?: string
  error?: string
  /** A multi-line page editor (instructions, code): it grows with the whole text instead of scrolling inside from about 10 lines. */
  fullHeight?: boolean
}

/**
 * The web `Input` at phone size: a 32px field (16px text, so iOS does not zoom) under a 14px label. A `multiline` field
 * grows with its text up to about 10 lines (40% of the window at most), then scrolls inside.
 */
export function Input({ label, required = false, description, help, error, multiline, fullHeight = false, ...props }: InputProps) {
  const { colors, scheme } = useTheme()
  // 24px lines, 6px padding and a 1px border above and below
  const maxHeight = useAutoGrowMaxHeight(24, 14)
  return (
    <View className="gap-2">
      {label && help ? (
        <LabelTip label={label} text={help} required={required} />
      ) : label ? (
        <Text className="font-noto-medium text-[14px] leading-[19.25px]">
          {label}
          {required ? <Text className="font-noto-semibold text-[14px] leading-[19.25px] text-primary">{'  *'}</Text> : null}
        </Text>
      ) : null}
      <TextInput
        placeholderTextColor={colors.mutedForeground}
        selectionColor={colors.primary}
        keyboardAppearance={scheme}
        accessibilityLabel={label}
        multiline={multiline}
        {...props}
        // `dark:bg-input/30`: the web's faint fill, so the field reads on the dark canvas
        className={`rounded-lg border px-2.5 font-noto text-[16px] leading-[24px] text-foreground dark:bg-input/30 ${multiline ? 'min-h-[76px] py-1.5' : 'min-h-8 py-[3px]'} ${error ? 'border-destructive' : 'border-input focus:border-ring'}`}
        style={{ textAlignVertical: multiline ? 'top' : 'center', maxHeight: multiline && !fullHeight ? maxHeight : undefined }}
      />
      {error || description ? <Text className={`text-[14px] leading-[21px] ${error ? 'text-destructive' : 'text-muted-foreground'}`}>{error ?? description}</Text> : null}
    </View>
  )
}
