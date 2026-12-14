import { afterEach, expect, test } from 'bun:test'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'

// The desktop app's bridge (assets/bridge.js) before the web app loads.
const opened: string[][] = []
let state = { apps: true }
Object.defineProperty(window, '__orbitDesktop', {
  configurable: true,
  value: { getState: () => state, openApp: (key: string, name: string, url: string) => opened.push([key, name, url]) },
})
const { useOpenItem } = await import('./openItem')

afterEach(cleanup)

function Link({ item }: { item: Parameters<typeof useOpenItem>[0] }) {
  const { plan, onClick } = useOpenItem(item)
  return <a href="/apps/x" data-plan={plan} onClick={onClick}>{item.name}</a>
}

test('the desktop app opens an app in its browser panel, also one that refuses frames', () => {
  render(<Link item={{ key: 'app:w:bank', name: 'Bank', url: 'https://bank.example/', open_mode: 'new_tab', frame: 'blocked' }} />)
  const event = new MouseEvent('click', { bubbles: true, cancelable: true })
  fireEvent(screen.getByText('Bank'), event)
  expect(event.defaultPrevented).toBe(true)
  expect(opened).toEqual([['app:w:bank', 'Bank', 'https://bank.example/']])
})

test('a desktop app before 0.1.14 keeps the browser behaviour', () => {
  state = { apps: undefined } as never
  act(() => window.dispatchEvent(new CustomEvent('orbit-desktop')))
  render(<Link item={{ key: 'app:w:shop', name: 'Shop', url: 'https://shop.example/', open_mode: 'embed', frame: 'allowed' }} />)
  expect(screen.getByText('Shop').dataset.plan).toBe('frame')
})
