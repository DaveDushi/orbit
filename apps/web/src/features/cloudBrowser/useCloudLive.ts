import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { type CloudControl, type CloudState, liveSocketUrl, parseLiveMessage, stoppedText } from '@orbit/api/cloudBrowser'

export type LiveStatus = 'connecting' | 'live' | 'stopped' | 'error'

/**
 * The live socket of the person's cloud browser: the newest frame (an object URL), the browser's state, Orbit's
 * control state, and `send` for input. The socket opens with `on` (Orbit starts the browser) and closes with it.
 */
export function useCloudLive(on: boolean) {
  const [status, setStatus] = useState<LiveStatus>('connecting')
  const [message, setMessage] = useState('')
  const [frame, setFrame] = useState<string | null>(null)
  const [state, setState] = useState<CloudState | null>(null)
  const [control, setControl] = useState<CloudControl | null>(null)
  const socket = useRef<WebSocket | null>(null)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    if (!on) return
    const ws = new WebSocket(liveSocketUrl(window.location.href))
    ws.binaryType = 'blob'
    socket.current = ws
    let ended = false
    let opened = false
    ws.onopen = () => {
      opened = true
      setStatus('live')
      setMessage('')
    }
    ws.onmessage = (event) => {
      if (event.data instanceof Blob) {
        const url = URL.createObjectURL(event.data)
        setFrame((previous) => {
          if (previous) setTimeout(() => URL.revokeObjectURL(previous), 1000)
          return url
        })
        return
      }
      const parsed = parseLiveMessage(String(event.data))
      if (!parsed) return
      if (parsed.type === 'state') setState(parsed)
      else if (parsed.type === 'control') setControl(parsed)
      else if (parsed.type === 'stopped') {
        ended = true
        setStatus('stopped')
        setMessage(stoppedText(parsed.reason))
      } else if (parsed.type === 'error') {
        // a refusal before the browser started ends the socket; a step's error (a page that did not load) shows
        if (ws.readyState === WebSocket.OPEN && opened) toast.error(parsed.text)
        else setMessage(parsed.text)
      }
    }
    ws.onclose = () => {
      socket.current = null
      if (ended) return
      setStatus((current) => (current === 'live' ? 'stopped' : 'error'))
      setMessage((current) => current || 'The connection to the cloud browser ended.')
    }
    return () => {
      ended = true
      ws.close()
      socket.current = null
    }
  }, [on, attempt])

  useEffect(() => () => {
    setFrame((previous) => {
      if (previous) URL.revokeObjectURL(previous)
      return null
    })
  }, [])

  const send = useCallback((input: object) => {
    const ws = socket.current
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(input))
  }, [])
  const reconnect = useCallback(() => {
    setStatus('connecting')
    setMessage('')
    setAttempt((n) => n + 1)
  }, [])
  return { status, message, frame, state, control, send, reconnect }
}
