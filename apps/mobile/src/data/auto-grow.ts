/**
 * The tallest a growing text box gets before it scrolls inside: `lines` lines of text, but never more than 40% of the
 * window. `padding` is the box's top and bottom padding and border together.
 */
export function autoGrowMaxHeight(windowHeight: number, lineHeight: number, padding: number, lines = 10): number {
  return Math.round(Math.min(windowHeight * 0.4, lines * lineHeight + padding))
}
