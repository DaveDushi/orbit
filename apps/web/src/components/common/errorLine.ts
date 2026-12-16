/** The error and the components it was in, on one line: no page content, only the error and code names. */
export function errorLine(error: unknown, componentStack?: string | null): string {
  const text = error instanceof Error ? `${error.name}: ${error.message}` : String(error)
  const components = (componentStack ?? '')
    .split('\n')
    .map((line) => line.trim().replace(/^at /, '').split(' ')[0])
    .filter(Boolean)
    .slice(0, 8)
    .join(' < ')
  return `page error: ${text.slice(0, 300)}${components ? ` in ${components}` : ''}`
}
