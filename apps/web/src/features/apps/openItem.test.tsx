import { afterEach, expect, mock, test } from 'bun:test'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'

const toasts: string[] = []
mock.module('sonner', () => ({ toast: (text: string) => toasts.push(text) }))
const { useOpenItem } = await import('./openItem')

afterEach(() => {
  cleanup()
  toasts.length = 0
})

function Link({ item }: { item: Parameters<typeof useOpenItem>[0] }) {
  const { plan, onClick } = useOpenItem(item)
  return <a href="/apps/x" data-plan={plan} onClick={onClick}>{item.name}</a>
}

test('a site that refuses frames opens in a new tab, with a note that says why', () => {
  const opened: string[] = []
  window.open = ((url: string) => {
    opened.push(url)
    return null
  }) as typeof window.open
  render(<Link item={{ key: 'bookmark:1', name: 'Bank', url: 'https://bank.example/', frame: 'blocked' }} />)
  const link = screen.getByText('Bank')
  expect(link.dataset.plan).toBe('blocked')
  const event = new MouseEvent('click', { bubbles: true, cancelable: true })
  fireEvent(link, event)
  expect(event.defaultPrevented).toBe(true)
  expect(opened).toEqual(['https://bank.example/'])
  expect(toasts[0]).toContain('Bank opens in a new tab')
})

test('a site that allows frames (or is not checked yet) opens in the frame page', () => {
  render(
    <>
      <Link item={{ key: 'app:w:shop', name: 'Shop', url: 'https://shop.example/', open_mode: 'embed', frame: 'allowed' }} />
      <Link item={{ key: 'app:w:new', name: 'New', url: 'https://new.example/', open_mode: 'embed', frame: 'unknown' }} />
    </>,
  )
  for (const name of ['Shop', 'New']) {
    const event = new MouseEvent('click', { bubbles: true, cancelable: true })
    fireEvent(screen.getByText(name), event)
    expect(screen.getByText(name).dataset.plan).toBe('frame')
    expect(event.defaultPrevented).toBe(false)
  }
})
