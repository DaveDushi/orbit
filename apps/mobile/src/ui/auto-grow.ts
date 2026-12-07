import { useWindowDimensions } from 'react-native'
import { autoGrowMaxHeight } from '../data/auto-grow'

/**
 * `maxHeight` for a `multiline` TextInput: iOS grows the box with its text (and shrinks it again), and from this height
 * on the text scrolls inside. `padding` is the top and bottom padding and border together.
 */
export function useAutoGrowMaxHeight(lineHeight: number, padding: number, lines?: number): number {
  return autoGrowMaxHeight(useWindowDimensions().height, lineHeight, padding, lines)
}
