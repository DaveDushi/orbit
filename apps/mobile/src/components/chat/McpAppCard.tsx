import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { Linking, Platform, ScrollView, View } from 'react-native'
import WebView from 'react-native-webview'
import { BridgeError, createBridge, type Bridge, type Frame } from '@orbit/api/mcpAppBridge'
import { callMcpAppTool, readMcpApp, type McpAppView } from '@orbit/api/mcpApps'

import { absoluteFrameUrl, deliverScript, mayLoad, PAGE_SCRIPT, pageMessage } from '../../data/mcp-app-webview'
import { useOrbit } from '../../orbit-context'
import { useTheme } from '../../theme'
import { Button, Text } from '../../ui'
import { Dialog } from '../settings/Dialog'
import { sessionHeaders } from '../../data/accounts'

/** How long "Allow once" stays off after the question opens: a tap the app timed cannot land on it (web: the same). */
const ALLOW_DELAY_MS = 600

/**
 * The web `McpAppCard`: an MCP App that an integration's tool showed in the team agent's run (`mcp_app` block). The
 * WebView loads the app's document from Orbit with the session token in the request's header (never in the page),
 * in a private data store; the document's CSP gives it an opaque origin. It talks to Orbit only through
 * `@orbit/api/mcpAppBridge` (rules: `data/mcp-app-webview.ts`); its tool calls go through Orbit's server, and a write
 * asks the reader here, outside the WebView. `link` opens the message in Orbit on the web when the app cannot run.
 */
export function McpAppCard({ viewId, title, link }: { viewId: string; title: string; link: string }) {
  const { client, workspaceId } = useOrbit()
  const view = useQuery({
    queryKey: ['mcp-app', workspaceId, viewId],
    queryFn: () => readMcpApp(client, workspaceId, viewId),
    staleTime: Infinity,
    retry: false,
  })
  if (view.isPending) return <View aria-busy className="mt-1 h-40 rounded-md border border-border bg-muted/30" />
  if (view.isError) return <Text className="mt-1 text-[12px] leading-[16px] italic text-muted-foreground">The app “{title}” is no longer available.</Text>
  // Android's WebView does not tell which frame sent a message, so a frame inside the app could pass for it there.
  if (Platform.OS !== 'ios') return <OpenOnWeb link={link} />
  return <McpAppFrame view={view.data} title={title} link={link} />
}

function OpenOnWeb({ link, onRetry }: { link: string; onRetry?: () => void }) {
  return (
    <View className="mt-1 gap-1.5">
      <Text className="text-[12px] leading-[16px] italic text-muted-foreground">This app opens in Orbit on the web or the desktop app.</Text>
      <View className="flex-row gap-2">
        <Button label="Open in browser" size="xs" variant="outline" icon="arrowUpRightSquare" onPress={() => void Linking.openURL(link).catch(() => undefined)} />
        {onRetry ? <Button label="Try again" size="xs" variant="outline" onPress={onRetry} /> : null}
      </View>
    </View>
  )
}

interface Question {
  action: string
  answer: (allowed: boolean) => void
}

function McpAppFrame({ view, title, link }: { view: McpAppView; title: string; link: string }) {
  const { client, workspaceId, session } = useOrbit()
  const { scheme } = useTheme()
  const webView = useRef<WebView<object>>(null)
  const bridge = useRef<Bridge | null>(null)
  const target = useRef<Frame['contentWindow']>(null)
  const schemeNow = useRef(scheme)
  const loaded = useRef(false)
  const [generation, setGeneration] = useState(0)
  const [height, setHeight] = useState(160)
  const [failed, setFailed] = useState(false)
  const [question, setQuestion] = useState<Question | null>(null)
  const [allowReady, setAllowReady] = useState(false)
  const frameUrl = absoluteFrameUrl(session.server, view.frame_url)

  useEffect(() => {
    schemeNow.current = scheme
    bridge.current?.contextChanged()
  }, [scheme])

  useEffect(() => {
    if (!question) return
    const timer = setTimeout(() => setAllowReady(true), ALLOW_DELAY_MS)
    return () => clearTimeout(timer)
  }, [question])

  useEffect(() => {
    loaded.current = false
    let asking = false
    const ask = (action: string) =>
      new Promise<boolean>((resolve) => {
        setAllowReady(false)
        setQuestion({ action, answer: (allowed) => (setQuestion(null), resolve(allowed)) })
      })
    // The page's window, as the bridge sees it: a message counts only when `onMessage` gives this as its source.
    const page = { postMessage: (message: unknown) => webView.current?.injectJavaScript(deliverScript(message)) }
    target.current = page
    const options = Intl.DateTimeFormat().resolvedOptions()
    const current = createBridge({ contentWindow: page }, {
      view,
      context: () => ({ theme: schemeNow.current, locale: options.locale, timeZone: options.timeZone, touch: true, hover: false, platform: 'mobile' }),
      async callTool(name, args) {
        let answer = await callMcpAppTool(client, workspaceId, view.id, { name, arguments: args })
        if (answer.status === 'approval_required') {
          // One question at a time: an app cannot stack them up.
          if (asking) throw new BridgeError(-32000, 'Another action is waiting for an answer.')
          asking = true
          const allowed = await ask(answer.action).finally(() => (asking = false))
          if (!allowed) throw new BridgeError(-32000, 'The person declined this action.')
          answer = await callMcpAppTool(client, workspaceId, view.id, { name, arguments: args, approval_id: answer.approval_id })
        }
        if (answer.status === 'ok') return answer.result
        if (answer.status === 'approval_required') throw new BridgeError(-32000, 'The approval ran out. Try again.')
        throw new BridgeError(-32000, answer.detail)
      },
      openLink: (url) => void Linking.openURL(url).catch(() => undefined),
      resize: setHeight,
    })
    bridge.current = current
    return () => {
      current.teardown('The app was closed.')
      if (bridge.current === current) bridge.current = null
      if (target.current === page) target.current = null
    }
  }, [view, client, workspaceId, generation])

  const fail = () => {
    bridge.current?.detach()
    setFailed(true)
  }
  const retry = () => {
    setFailed(false)
    setHeight(160)
    setGeneration((value) => value + 1)
  }

  return (
    <View className="mt-1 overflow-hidden rounded-md border border-border">
      <View className="border-b border-border bg-muted/30 px-2.5 py-1">
        <Text numberOfLines={1} className="text-[12px] leading-[16px] text-muted-foreground">
          App from {view.integration.name} · {title}
        </Text>
      </View>
      {failed || !frameUrl ? (
        <View className="px-2.5 pb-2">
          <OpenOnWeb link={link} onRetry={frameUrl ? retry : undefined} />
        </View>
      ) : (
        // `object`: the library's default `undefined` makes its props `WebViewProps & undefined`, which is `never`
        <WebView<object>
          key={generation}
          ref={webView}
          // The token goes in the request's header only: the page's scripts never see it.
          source={{ uri: frameUrl, headers: sessionHeaders(session) }}
          // Every URL goes to `mayLoad`: the library's default opens other schemes with the system (`Linking`).
          originWhitelist={['*']}
          onShouldStartLoadWithRequest={(request) => {
            const allowed = mayLoad(request, frameUrl, loaded.current)
            if (allowed && request.isTopFrame !== false) loaded.current = true
            return allowed
          }}
          injectedJavaScriptBeforeContentLoaded={PAGE_SCRIPT}
          onMessage={(event) => {
            const data = pageMessage(event.nativeEvent, frameUrl)
            if (data !== null) bridge.current?.handle({ source: target.current, data })
          }}
          // No cookies, storage or cache shared with anything else, and nothing kept.
          incognito
          cacheEnabled={false}
          dataDetectorTypes="none"
          allowsLinkPreview={false}
          mediaCapturePermissionGrantType="deny"
          bounces={false}
          onError={fail}
          onHttpError={fail}
          onContentProcessDidTerminate={fail}
          webviewDebuggingEnabled={__DEV__}
          style={{ height, backgroundColor: 'transparent' }}
        />
      )}
      <Dialog
        visible={question !== null}
        title="Allow this action?"
        description={`The app “${title}” from ${view.integration.name} asks to run this once, as you:`}
        onClose={() => question?.answer(false)}
        footer={
          <>
            <Button label="Deny" variant="outline" onPress={() => question?.answer(false)} />
            <Button label="Allow once" disabled={!allowReady} onPress={() => question?.answer(true)} />
          </>
        }
      >
        <ScrollView className="max-h-64 rounded-md bg-muted p-2">
          <Text selectable className="font-mono text-[12px] leading-[17px]">
            {question?.action}
          </Text>
        </ScrollView>
      </Dialog>
    </View>
  )
}
