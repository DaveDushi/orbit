/**
 * Column widths of a table at phone size, as the web's tables lay out: the header, numbers and one-word cells (codes
 * such as `WTD-BNGLTRP-RSE`) stay on one line, and a column of longer text is 96–220px wide and wraps at words inside.
 * React Native has no table layout, so the widths come from an estimate of each text's width.
 */

/** Noto Sans advance widths in em, by kind of character: capitals are wide, punctuation narrow. A little generous. */
function charWidth(char: string): number {
  if (/[A-Z]/.test(char)) return char === 'I' ? 0.32 : char === 'M' || char === 'W' ? 0.92 : 0.68
  if (/[0-9$€£%#]/.test(char)) return 0.6
  if (/[a-z]/.test(char)) return /[ijlft]/.test(char) ? 0.32 : char === 'm' || char === 'w' ? 0.86 : 0.58
  if (/[\s.,:;'|!()[\]]/.test(char)) return 0.3
  if (char === '-') return 0.36
  return 0.64
}

/** About how wide `text` draws at `size` px. */
export function textWidth(text: string, size: number): number {
  let em = 0
  for (const char of text) em += charWidth(char)
  return em * size
}

/** Room for an estimate that comes out short (a medium weight, another font): a cut header shows "Uni…". */
const SLACK = 6

/** A cell that the web keeps on one line: a number, or one word of at most 32 characters. */
export const isToken = (cell: string | number) => typeof cell === 'number' || (cell.length <= 32 && !/\s/.test(cell))

export interface ColumnSizes {
  /** Header text size, px. */
  header: number
  /** Cell text size, px. */
  cell: number
  /** Left plus right padding of a cell, px. */
  padding: number
}

/**
 * The width of each column: wide enough for its header and one-line cells, and 96–220px for a column of longer text.
 * `scale` is the text scale (Appearance text size and the system's): every width grows with it. With the table's
 * `available` width, as a web table: the columns share the free room, or text columns wrap down to 96px before the
 * table scrolls sideways.
 */
export function columnWidths(headers: readonly string[], rows: readonly (readonly (string | number)[])[], sizes: ColumnSizes, scale = 1, available = 0): number[] {
  const columns = headers.map((header, index) => {
    const cells = rows.map((row) => row[index] ?? '')
    const oneLine = (Math.max(textWidth(header, sizes.header), ...cells.filter(isToken).map((cell) => textWidth(String(cell), sizes.cell))) + sizes.padding + SLACK) * scale
    const wrapping = cells.filter((cell) => !isToken(cell)).map((cell) => textWidth(String(cell), sizes.cell))
    const text = wrapping.length > 0 ? Math.min(220, Math.max(96, Math.max(...wrapping) + sizes.padding)) * scale : 0
    return { width: Math.max(oneLine, text), least: Math.max(oneLine, Math.min(text, 96 * scale)) }
  })
  const total = columns.reduce((sum, column) => sum + column.width, 0)
  const room = columns.reduce((sum, column) => sum + column.width - column.least, 0)
  if (available > 0 && total < available) return columns.map((column) => Math.floor((column.width * available) / total))
  const cut = available > 0 && room > 0 ? Math.min(1, (total - available) / room) : 0
  // whole pixels: never wider than the room (a scroll of 1px), never narrower than the estimate without it
  const round = available > 0 ? Math.floor : Math.ceil
  return columns.map((column) => round(column.width - (column.width - column.least) * cut))
}

/**
 * A sideways-scrolling table: `wide` when its content (`content` px) does not fit the `view`, `more` while columns
 * are still off screen to the right at scroll `offset`. A 1px rounding difference is not "wide".
 */
export function sideScroll(content: number, view: number, offset: number): { wide: boolean; more: boolean } {
  return { wide: view > 0 && content - view > 1, more: view > 0 && content - view - offset > 1 }
}
