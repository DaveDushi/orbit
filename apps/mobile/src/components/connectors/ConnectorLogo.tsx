import { BRAND_LOGOS } from '@orbit/api/brandLogos'
import Svg, { Path } from 'react-native-svg'
import { View } from 'react-native'

import { Text } from '../../ui'

/** Marks that are black in Simple Icons: white on the dark tile. */
const DARK_MARKS = new Set(['#000000', '#181717'])

/** The web's `ConnectorLogo`: a brand mark on a white rounded tile, or the first letter (`letter:X`). */
export function ConnectorLogo({ logo, size = 36 }: { logo: string; size?: number }) {
  const mark = BRAND_LOGOS[logo]
  const dark = mark ? DARK_MARKS.has(mark.color) : false
  return (
    <View
      style={{ width: size, height: size, borderRadius: size * 0.22 }}
      className={`items-center justify-center border ${dark ? 'border-white/10 bg-zinc-900' : 'border-black/5 bg-white'}`}
    >
      {mark ? (
        <Svg width={size * 0.58} height={size * 0.58} viewBox="0 0 24 24">
          <Path d={mark.path} fill={dark ? '#ffffff' : mark.color} />
        </Svg>
      ) : (
        <Text style={{ fontSize: size * 0.45 }} className="font-semibold text-zinc-900">
          {logo.startsWith('letter:') ? logo.slice(7) : '?'}
        </Text>
      )}
    </View>
  )
}
