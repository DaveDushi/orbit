import { callMcpAppTool, readMcpApp, type McpAppView } from '@orbit/api/mcpApps'
import { BridgeError, createBridge, type Bridge } from '@orbit/api/mcpAppBridge'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { apiClient } from '@/api/client'
import { AlertDialog, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { useTheme } from '@/lib/themeContext'
import { useChatContext } from '../../api/chatContext'

/** How long "Allow once" stays off after the question opens: a click the app timed cannot land on it. */
const ALLOW_DELAY_MS = 600

/**
 * An MCP App that an integration's tool showed in the team agent's run (`mcp_app` block). The app's document comes from
 * Orbit with its own CSP and runs in a frame sandboxed without `allow-same-origin`: an opaque origin, so it never reads
 * Orbit's cookies, storage or page. It talks to Orbit only through `mcpAppBridge`; its tool calls go through Orbit's
 * server, and a write asks the reader here, outside the frame.
 */
export function McpAppCard({ viewId, title }: { viewId: string; title: string }) {
  const { workspaceId } = useChatContext()
  const view = useQuery({
    queryKey: ['mcp-app', workspaceId, viewId],
    queryFn: () => readMcpApp(apiClient, workspaceId, viewId),
    staleTime: Infinity,
    retry: false,
  })
  if (view.isPending) return <div data-slot="mcp-app" aria-busy="true" className="mt-1 h-40 max-w-3xl rounded-md border bg-muted/30" />
  if (view.isError) {
    return (
      <p data-slot="mcp-app-missing" className="mt-1 text-xs text-muted-foreground italic">
        The app “{title}” is no longer available.
      </p>
    )
  }
  return <McpAppFrame view={view.data} title={title} workspaceId={workspaceId} />
}

interface Question {
  action: string
  answer: (allowed: boolean) => void
}

function McpAppFrame({ view, title, workspaceId }: { view: McpAppView; title: string; workspaceId: string }) {
  const { theme } = useTheme()
  const frame = useRef<HTMLIFrameElement>(null)
  const bridge = useRef<Bridge | null>(null)
  const themeNow = useRef(theme)
  const loads = useRef(0)
  const [generation, setGeneration] = useState(0)
  const [height, setHeight] = useState(160)
  const [left, setLeft] = useState(false)
  const [question, setQuestion] = useState<Question | null>(null)
  const [allowReady, setAllowReady] = useState(false)

  useEffect(() => {
    themeNow.current = theme
    bridge.current?.contextChanged()
  }, [theme])

  useEffect(() => {
    if (!question) return
    const timer = setTimeout(() => setAllowReady(true), ALLOW_DELAY_MS)
    return () => clearTimeout(timer)
  }, [question])

  useEffect(() => {
    const element = frame.current
    if (!element) return
    let asking = false
    const ask = (action: string) =>
      new Promise<boolean>((resolve) => {
        setAllowReady(false)
        setQuestion({ action, answer: (allowed) => (setQuestion(null), resolve(allowed)) })
      })
    const current = createBridge(element, {
      view,
      context: () => ({
        theme: themeNow.current,
        locale: navigator.language,
        timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
        touch: window.matchMedia('(pointer: coarse)').matches,
        hover: window.matchMedia('(hover: hover)').matches,
      }),
      async callTool(name, args) {
        let answer = await callMcpAppTool(apiClient, workspaceId, view.id, { name, arguments: args })
        if (answer.status === 'approval_required') {
          // One question at a time: an app cannot stack them up.
          if (asking) throw new BridgeError(-32000, 'Another action is waiting for an answer.')
          asking = true
          const allowed = await ask(answer.action).finally(() => (asking = false))
          if (!allowed) throw new BridgeError(-32000, 'The person declined this action.')
          answer = await callMcpAppTool(apiClient, workspaceId, view.id, { name, arguments: args, approval_id: answer.approval_id })
        }
        if (answer.status === 'ok') return answer.result
        if (answer.status === 'approval_required') throw new BridgeError(-32000, 'The approval ran out. Try again.')
        throw new BridgeError(-32000, answer.detail)
      },
      openLink: (url) => void window.open(url, '_blank', 'noopener,noreferrer'),
      resize: setHeight,
    })
    bridge.current = current
    const listener = (event: MessageEvent) => current.handle(event)
    window.addEventListener('message', listener)
    return () => {
      window.removeEventListener('message', listener)
      current.teardown('The app was closed.')
      if (bridge.current === current) bridge.current = null
    }
  }, [view, workspaceId, generation])

  function reload() {
    loads.current = 0
    setLeft(false)
    setHeight(160)
    setGeneration((value) => value + 1)
  }

  return (
    <div data-slot="mcp-app" className="mt-1 max-w-3xl overflow-hidden rounded-md border">
      <div className="flex items-center gap-1.5 border-b bg-muted/30 px-2.5 py-1 text-xs text-muted-foreground">
        <span className="truncate">
          App from {view.integration.name} · {title}
        </span>
      </div>
      {left ? (
        <div data-slot="mcp-app-left" className="flex items-center gap-2 px-2.5 py-2 text-xs text-muted-foreground">
          The app left its page, so Orbit stopped talking to it.
          <Button variant="outline" size="xs" onClick={reload}>
            Reload
          </Button>
        </div>
      ) : null}
      <iframe
        key={generation}
        ref={frame}
        src={view.frame_url}
        title={title}
        // No allow-same-origin: the app's origin is opaque. Its own CSP says the same (`sandbox allow-scripts`).
        sandbox="allow-scripts"
        allow={view.permissions.clipboardWrite ? 'clipboard-write' : undefined}
        referrerPolicy="no-referrer"
        loading="lazy"
        onLoad={() => {
          // A second document in the frame is not the app Orbit loaded: stop the bridge.
          loads.current += 1
          if (loads.current > 1) {
            bridge.current?.detach()
            setLeft(true)
          }
        }}
        style={{ height }}
        className="block w-full border-0 bg-transparent data-[left]:hidden"
        data-left={left ? '' : undefined}
      />
      <AlertDialog open={question !== null} onOpenChange={(open) => (open ? undefined : question?.answer(false))}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Allow this action?</AlertDialogTitle>
            <AlertDialogDescription>
              The app “{title}” from {view.integration.name} asks to run this once, as you:
            </AlertDialogDescription>
          </AlertDialogHeader>
          <pre data-slot="mcp-app-action" className="max-h-64 overflow-auto rounded-md bg-muted p-2 text-xs whitespace-pre-wrap">
            {question?.action}
          </pre>
          <AlertDialogFooter>
            <Button type="button" variant="outline" onClick={() => question?.answer(false)}>
              Deny
            </Button>
            <Button type="button" disabled={!allowReady} onClick={() => question?.answer(true)}>
              Allow once
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}
