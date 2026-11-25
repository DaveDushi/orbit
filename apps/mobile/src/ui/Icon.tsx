import type { ColorValue } from 'react-native'
import { SvgXml } from 'react-native-svg'

import { type IconName, icons } from './icons.gen'
import { useTheme, useUiScale } from '../theme'

export type { IconName }

export interface IconProps {
  name: IconName
  size?: number
  /** Fills `currentColor` in the icon markup. Defaults to the theme foreground. */
  color?: ColorValue
}

export function Icon({ name, size = 20, color }: IconProps) {
  const { colors } = useTheme()
  const scaled = size * useUiScale()
  return <SvgXml xml={icons[name]} width={scaled} height={scaled} color={color ?? colors.foreground} />
}
