import { expect, test } from 'bun:test'

test('the app shell fills the webview and pads the dock above the home indicator', async () => {
  const shell = await Bun.file(new URL('./AppShell.tsx', import.meta.url)).text()
  expect(shell).toContain('h-[var(--app-height,100svh)]')
  expect(shell).toContain('pt-[env(safe-area-inset-top,0px)]')
  expect(shell).not.toMatch(/100dvh/)
  const css = await Bun.file(new URL('../../index.css', import.meta.url)).text()
  expect(css).toContain('@media (display-mode: standalone)')
  expect(css).toContain('height: var(--app-height, 100vh)')
  const dock = await Bun.file(new URL('./MobileDock.tsx', import.meta.url)).text()
  expect(dock).toContain('min-h-14') // --dock-height (56px)
  expect(dock).toContain('pt-3') // padding-top 12px
  // browser tabs also draw under the gesture bar (viewport-fit=cover), so the inset applies in every mode (#43)
  expect(dock).toContain(' pb-[env(safe-area-inset-bottom,0px)]')
  expect(dock).not.toContain('[@media(display-mode:standalone)]:pb-')
  expect(dock).toContain('min-h-11') // 44px touch targets after the inset
})
