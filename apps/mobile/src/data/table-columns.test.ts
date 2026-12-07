import { expect, test } from 'bun:test'

import { columnWidths, isToken, sideScroll, textWidth } from './table-columns'

const sizes = { header: 12, cell: 14, padding: 20 }

test('codes and numbers set a column to their one-line width, not the 96px floor', () => {
  const [product, units, revenue] = columnWidths(
    ['Product', 'Units', 'Revenue'],
    [
      ['WTD-BNGLTRP-RSE', 9, '$269.73'],
      ['Total', 29, '$851.23'],
    ],
    sizes,
  )
  expect(product).toBe(Math.ceil(textWidth('WTD-BNGLTRP-RSE', 14) + 26))
  // a short number column is as wide as its header, far below 96
  expect(units).toBe(Math.ceil(textWidth('Units', 12) + 26))
  expect(units).toBeLessThan(60)
  expect(revenue).toBe(Math.ceil(textWidth('$269.73', 14) + 26))
})

test('a column of longer text is 96–220px wide and wraps inside', () => {
  const short = 'a b'
  const long = 'Web shop with a long name that wraps at words and needs more than one line'
  expect(columnWidths(['Store'], [[short]], sizes)).toEqual([96])
  expect(columnWidths(['Store'], [[long]], sizes)).toEqual([220])
  // a long one-word cell in a text column still fits on its line
  expect(columnWidths(['Note'], [[short], ['WTD-BNGLTRP-RSE-LARGE-PACK-2026']], sizes)[0]).toBeGreaterThan(220)
})

test('widths grow with the text scale, and a missing cell counts as empty', () => {
  const [plain] = columnWidths(['Product'], [['WTD-BNGL-GRY']], sizes)
  const [large] = columnWidths(['Product'], [['WTD-BNGL-GRY']], sizes, 1.25)
  expect(plain).toBe(Math.ceil(textWidth('WTD-BNGL-GRY', 14) + 26))
  expect(large).toBe(Math.ceil((textWidth('WTD-BNGL-GRY', 14) + 26) * 1.25))
  expect(columnWidths(['A', 'B'], [['x']], sizes)[1]).toBe(Math.ceil(textWidth('B', 12) + 26))
})

test('with the available width, columns share free room, and text columns wrap down to 96px before the table scrolls', () => {
  const headers = ['Store', 'Orders']
  const rows = [['Web shop with a long name that wraps at words and needs more than one line', '1,250,000']]
  expect(columnWidths(headers, rows, sizes)[0]).toBe(220)
  // wider room: both grow, in proportion
  const wide = columnWidths(headers, rows, sizes, 1, 600)
  expect(wide[0]! + wide[1]!).toBeLessThanOrEqual(600)
  expect(wide[0]! + wide[1]!).toBeGreaterThan(597)
  // a phone: the text column gives way, the number column keeps its one-line width
  const phone = columnWidths(headers, rows, sizes, 1, 285)
  expect(phone[1]).toBe(Math.floor(textWidth('1,250,000', 14) + 26))
  expect(phone[0]! + phone[1]!).toBeLessThanOrEqual(285)
  expect(phone[0]).toBeLessThan(220)
  // too narrow even then: the text column stops at 96 and the table scrolls
  expect(columnWidths(headers, rows, sizes, 1, 150)).toEqual([96, Math.floor(textWidth('1,250,000', 14) + 26)])
  // only one-line columns: nothing to give, the widths stay
  expect(columnWidths(['Units'], [[9]], sizes, 1, 20)).toEqual([Math.floor(textWidth('Units', 12) + 26)])
})

test('capitals measure wider than lower case, and only one-word cells are tokens', () => {
  expect(textWidth('WWWW', 14)).toBeGreaterThan(textWidth('iiii', 14) * 2)
  expect(isToken('WTD-BNGLTRP-RSE')).toBe(true)
  expect(isToken(12.5)).toBe(true)
  expect(isToken('two words')).toBe(false)
  expect(isToken('x'.repeat(33))).toBe(false)
})

test('a table is wide and shows the fade only while columns are off screen', () => {
  expect(sideScroll(600, 300, 0)).toEqual({ wide: true, more: true })
  // scrolled to the end (iOS can report a fraction short of it)
  expect(sideScroll(600, 300, 299.5)).toEqual({ wide: true, more: false })
  // a table that fits, also after rounding, or before the view is measured
  expect(sideScroll(300.5, 300, 0)).toEqual({ wide: false, more: false })
  expect(sideScroll(600, 0, 0)).toEqual({ wide: false, more: false })
})
