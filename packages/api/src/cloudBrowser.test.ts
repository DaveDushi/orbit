import { describe, expect, test } from 'bun:test'
import { fieldKeyboard, keyInput, liveSocketUrl, pagePoint, parseLiveMessage } from './cloudBrowser'

describe('cloud browser live view', () => {
  test('a point of the shown picture maps to the page and stays inside it', () => {
    const viewport = { width: 1280, height: 800 }
    expect(pagePoint(320, 200, { width: 640, height: 400 }, viewport)).toEqual({ x: 640, y: 400 })
    expect(pagePoint(-5, 900, { width: 640, height: 400 }, viewport)).toEqual({ x: 0, y: 800 })
    expect(pagePoint(10, 10, { width: 0, height: 0 }, viewport)).toEqual({ x: 0, y: 0 })
  })

  test('keys: characters type, shortcuts and modifiers alone do not', () => {
    expect(keyInput('down', { key: 'a', code: 'KeyA' })).toEqual({ t: 'key', type: 'down', key: 'a', code: 'KeyA', keyCode: 65, text: 'a', modifiers: 0 })
    expect(keyInput('down', { key: 'Enter', code: 'Enter' })?.text).toBe('\r')
    expect(keyInput('down', { key: 'Backspace' })).toMatchObject({ keyCode: 8, text: '' })
    expect(keyInput('down', { key: 'c', ctrlKey: true })).toMatchObject({ text: '', modifiers: 2 })
    expect(keyInput('down', { key: 'A', shiftKey: true })).toMatchObject({ text: 'A', modifiers: 8 })
    expect(keyInput('down', { key: 'Shift' })).toBeNull()
  })

  test('only the known text messages are read', () => {
    expect(parseLiveMessage('{"type":"stopped","reason":"idle"}')).toEqual({ type: 'stopped', reason: 'idle' })
    expect(parseLiveMessage('{"type":"other"}')).toBeNull()
    expect(parseLiveMessage('not json')).toBeNull()
  })

  test('a password field gets a secure keyboard with AutoFill; other fields their own', () => {
    expect(fieldKeyboard('password')).toMatchObject({ secure: true, autoComplete: 'current-password', textContentType: 'password' })
    expect(fieldKeyboard('new-password')).toMatchObject({ secure: true, textContentType: 'newPassword' })
    expect(fieldKeyboard('username')).toMatchObject({ secure: false, textContentType: 'username' })
    expect(fieldKeyboard('code')).toMatchObject({ secure: false, keyboardType: 'number-pad', textContentType: 'oneTimeCode' })
    expect(fieldKeyboard(undefined)).toMatchObject({ secure: false, autoComplete: 'off', kind: '' })
  })

  test('the socket is wss on https', () => {
    expect(liveSocketUrl('https://orbit.example.com/chat')).toBe('wss://orbit.example.com/api/v1/cloud-browser/live')
    expect(liveSocketUrl('http://127.0.0.1:8888')).toBe('ws://127.0.0.1:8888/api/v1/cloud-browser/live')
    expect(liveSocketUrl('https://orbit.example.com', true)).toBe('wss://orbit.example.com/api/v1/cloud-browser/live?thumb=1')
  })
})
