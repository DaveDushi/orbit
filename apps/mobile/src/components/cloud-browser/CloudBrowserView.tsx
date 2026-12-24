import { useCallback, useEffect, useRef, useState } from 'react'
import { AppState, Image, type LayoutChangeEvent, PanResponder, Pressable, ScrollView, TextInput, View } from 'react-native'
import { useSafeAreaInsets } from 'react-native-safe-area-context'
import { router } from 'expo-router'
import {
  agentHoldsFront,
  type CloudControl,
  type CloudState,
  type FieldKind,
  fieldKeyboard,
  keyInput,
  liveInput,
  liveSocketUrl,
  needsYouText,
  pagePoint,
  parseLiveMessage,
  stoppedText,
  takeOverInputs,
} from '@orbit/api/cloudBrowser'

import { sessionHeaders } from '../../data/accounts'
import { dragToWheel, jpegDataUrl } from '../../data/cloud-browser'
import { useOrbit } from '../../orbit-context'
import { useTheme } from '../../theme'
import { Button, IconButton, PickerSheet, Spinner, Text } from '../../ui'

/** React Native's `WebSocket` takes the upgrade headers as a third argument (see live.ts). */
const NativeWebSocket = WebSocket as unknown as new (url: string, protocols: null, options: { headers: Record<string, string> }) => WebSocket

type Status = 'connecting' | 'live' | 'stopped' | 'error'

/**
 * The web's `/cloud-browser` on the phone: the page fitted to the screen (pinch to zoom), a tap clicks, a drag scrolls
 * the page (when not zoomed in), the keyboard button types, the address bar, back, forward, reload and tabs. An agent
 * works in its own tab (the person's other tabs stay theirs); a bar says so with Watch, Take over and Stop. "Needs you"
 * shows here too (its questions are approval cards in the chat).
 */
export function CloudBrowserView() {
  const { session } = useOrbit()
  const { colors } = useTheme()
  const insets = useSafeAreaInsets()
  const [status, setStatus] = useState<Status>('connecting')
  const [message, setMessage] = useState('')
  const [frame, setFrame] = useState<string | null>(null)
  const [state, setState] = useState<CloudState | null>(null)
  const [control, setControl] = useState<CloudControl | null>(null)
  const [attempt, setAttempt] = useState(0)
  // a step's error while live (a page that did not load), shown for a few seconds
  const [notice, setNotice] = useState('')
  const socket = useRef<WebSocket | null>(null)

  useEffect(() => {
    const ws = new NativeWebSocket(liveSocketUrl(session.server), null, { headers: sessionHeaders(session) })
    ws.binaryType = 'arraybuffer'
    socket.current = ws
    let ended = false
    let opened = false
    let clearNotice: ReturnType<typeof setTimeout> | undefined
    ws.onopen = () => {
      opened = true
      setStatus('live')
      setMessage('')
    }
    ws.onmessage = (event) => {
      if (event.data instanceof ArrayBuffer) {
        setFrame(jpegDataUrl(event.data))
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
      } else if (parsed.type === 'error' && opened) {
        setNotice(parsed.text)
        clearTimeout(clearNotice)
        clearNotice = setTimeout(() => setNotice(''), 5000)
      } else if (parsed.type === 'error') setMessage(parsed.text)
    }
    ws.onclose = () => {
      socket.current = null
      if (ended) return
      setStatus((current) => (current === 'live' ? 'stopped' : 'error'))
      setMessage((current) => current || 'The connection to the cloud browser ended.')
    }
    // in the background the socket closes; back in the foreground it opens again
    const app = AppState.addEventListener('change', (next) => {
      if (next !== 'active') ws.close()
      else if (socket.current !== ws) setAttempt((n) => n + 1)
    })
    return () => {
      ended = true
      clearTimeout(clearNotice)
      app.remove()
      ws.close()
      socket.current = null
    }
  }, [session, attempt])

  const send = useCallback((input: object) => {
    const ws = socket.current
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(input))
  }, [])
  const reconnect = () => {
    setStatus('connecting')
    setMessage('')
    setAttempt((n) => n + 1)
  }
  // the agent's tab in front while it works: input there waits for Take over; the person's other tabs stay theirs
  const agentWorks = agentHoldsFront(control, state)

  return (
    <View className="flex-1 bg-background" style={{ paddingTop: insets.top }}>
      <Toolbar state={state} control={control} disabled={agentWorks || status !== 'live'} tabsDisabled={status !== 'live'} send={send} />
      {notice ? <Text accessibilityRole="alert" className="border-b border-border bg-secondary px-3 py-1.5 text-[13px] text-destructive">{notice}</Text> : null}
      <ControlBars control={control} state={state} send={send} />
      {state?.dialog && !agentWorks ? <DialogBar dialog={state.dialog} send={send} /> : null}
      <View className="flex-1 bg-muted">
        {status === 'live' && frame && state ? (
          <Page frame={frame} state={state} blocked={agentWorks} send={send} />
        ) : (
          <View className="flex-1 items-center justify-center gap-3 p-6">
            {status === 'connecting' || (status === 'live' && !frame) ? (
              <>
                <Spinner />
                <Text className="text-[13px] text-muted-foreground">Starting your cloud browser…</Text>
              </>
            ) : (
              <>
                <Text className="text-center text-[14px] text-muted-foreground">{message || 'The cloud browser is not running.'}</Text>
                <Button label="Start cloud browser" onPress={reconnect} />
              </>
            )}
          </View>
        )}
      </View>
      <KeyboardBar disabled={agentWorks || status !== 'live'} focus={state?.focus} send={send} bottom={insets.bottom} color={colors.mutedForeground} />
    </View>
  )
}

function Toolbar({ state, control, disabled, tabsDisabled, send }: { state: CloudState | null; control: CloudControl | null; disabled: boolean; tabsDisabled: boolean; send: (input: object) => void }) {
  const [address, setAddress] = useState('')
  const [editing, setEditing] = useState(false)
  const [tabs, setTabs] = useState(false)
  const { colors } = useTheme()
  const shown = editing ? address : state?.url && state.url !== 'about:blank' ? state.url : ''
  return (
    <View className="flex-row items-center gap-1 border-b border-border px-2 py-1.5">
      <IconButton icon="x" label="Close" onPress={() => router.back()} />
      <IconButton icon="back" label="Back" disabled={disabled} onPress={() => send(liveInput.back())} />
      <IconButton icon="forward" label="Forward" disabled={disabled} onPress={() => send(liveInput.forward())} />
      <IconButton icon="refresh" label="Reload" disabled={disabled} onPress={() => send(liveInput.reload())} />
      <TextInput
        accessibilityLabel="Address"
        placeholder="Search or enter an address"
        placeholderTextColor={colors.mutedForeground}
        value={shown}
        editable={!disabled}
        autoCapitalize="none"
        autoCorrect={false}
        keyboardType="url"
        returnKeyType="go"
        selectTextOnFocus
        onFocus={() => {
          setAddress(shown)
          setEditing(true)
        }}
        onBlur={() => setEditing(false)}
        onChangeText={setAddress}
        onSubmitEditing={() => {
          setEditing(false)
          if (address.trim()) send(liveInput.navigate(address.trim()))
        }}
        className="h-8 flex-1 rounded-md border border-border bg-card px-2 text-[14px] text-foreground"
      />
      <Pressable accessibilityRole="button" accessibilityLabel="Tabs" disabled={tabsDisabled || !state} onPress={() => setTabs(true)} className="h-7 min-w-7 items-center justify-center rounded-md border border-border px-1.5">
        <Text className="text-[12px] font-medium text-foreground">{state?.tabs.length ?? 0}</Text>
      </Pressable>
      <PickerSheet
        visible={tabs}
        title="Tabs"
        options={[
          // the agent's tab says whose it is: the person switches to it to watch, or uses their own tabs meanwhile
          ...(state?.tabs ?? []).map((tab) => ({ key: tab.id, label: tab.title || tab.url || 'New tab', subtitle: tab.agent ? `${control?.agent?.agent ?? 'Agent'}'s tab · ${tab.url}` : tab.url, selected: tab.active })),
          { key: 'new', label: 'New tab' },
        ]}
        onSelect={(key) => {
          setTabs(false)
          send(key === 'new' ? liveInput.tab('new') : liveInput.tab('switch', key))
        }}
        onClose={() => setTabs(false)}
      />
    </View>
  )
}

function ControlBars({ control, state, send }: { control: CloudControl | null; state: CloudState | null; send: (input: object) => void }) {
  if (!control) return null
  const takeOver = () => takeOverInputs(state).forEach(send)
  // the person is in another tab: the agent works on in its own
  const agentTab = state?.tabs.find((tab) => tab.agent)
  const elsewhere = Boolean(agentTab && !agentTab.active)
  return (
    <>
      {control.agent || control.taken_over ? (
        <View className="flex-row flex-wrap items-center gap-2 border-b border-border bg-secondary px-3 py-2">
          <Text numberOfLines={2} className="flex-1 text-[13px] text-foreground">
            {control.taken_over ? 'You have control. The agent waits until you give it back.' : `${control.agent?.agent} is working${elsewhere ? ' in its own tab' : ''}${control.agent?.step ? ` · ${control.agent.step}` : ''}`}
          </Text>
          {!control.taken_over && elsewhere && agentTab ? <Button size="sm" variant="ghost" label="Watch" onPress={() => send(liveInput.tab('switch', agentTab.id))} /> : null}
          {control.taken_over ? (
            <Button size="sm" variant="outline" label="Give back" onPress={() => send(liveInput.control('give'))} />
          ) : (
            <Button size="sm" variant="outline" label="Take over" onPress={takeOver} />
          )}
          {control.agent ? <Button size="sm" variant="ghost" label="Stop" onPress={() => send(liveInput.control('stop'))} /> : null}
        </View>
      ) : null}
      {control.needs_you ? (
        <View accessibilityRole="alert" className="flex-row flex-wrap items-center gap-2 border-b border-border bg-secondary px-3 py-2">
          <Text className="flex-1 text-[13px] text-foreground">{needsYouText(control.needs_you)}</Text>
          {!control.taken_over ? <Button size="sm" variant="outline" label="Take over" onPress={takeOver} /> : null}
          <Button size="sm" label="Done" onPress={() => send(liveInput.control('done'))} />
        </View>
      ) : null}
    </>
  )
}

function DialogBar({ dialog, send }: { dialog: NonNullable<CloudState['dialog']>; send: (input: object) => void }) {
  const [text, setText] = useState(dialog.default)
  const { colors } = useTheme()
  return (
    <View accessibilityRole="alert" className="gap-2 border-b border-border bg-secondary px-3 py-2">
      <Text className="text-[13px] text-foreground">{dialog.message}</Text>
      {dialog.type === 'prompt' ? (
        <TextInput accessibilityLabel="Answer" value={text} onChangeText={setText} placeholderTextColor={colors.mutedForeground} className="h-8 rounded-md border border-border bg-card px-2 text-[14px] text-foreground" />
      ) : null}
      <View className="flex-row gap-2">
        {dialog.type !== 'alert' ? <Button size="sm" variant="outline" label="Cancel" onPress={() => send(liveInput.dialog(false))} /> : null}
        <Button size="sm" label="OK" onPress={() => send(liveInput.dialog(true, text))} />
      </View>
    </View>
  )
}

/** The page fitted to the screen. Two pictures: the new one shows only after it loaded, so frames never flash. */
function Page({ frame, state, blocked, send }: { frame: string; state: CloudState; blocked: boolean; send: (input: object) => void }) {
  const [room, setRoom] = useState({ width: 0, height: 0 })
  const [shown, setShown] = useState(frame)
  const { viewport } = state
  const scale = room.width > 0 ? Math.min(room.width / viewport.width, room.height / viewport.height) : 0
  const size = { width: Math.floor(viewport.width * scale), height: Math.floor(viewport.height * scale) }
  // the drag handler reads these when it runs, never during render
  // one mutable holder for the handlers (made once), updated after each render
  const [{ drag, pan }] = useState(() => {
    const holder = { current: { zoom: 1, box: size, last: { dx: 0, dy: 0 }, send, blocked, viewport } as Drag }
    return { drag: holder, pan: dragScroller(holder) }
  })
  const [zoom, setZoom] = useState(1)
  useEffect(() => {
    Object.assign(drag.current, { box: size, send, blocked, viewport, zoom })
  })
  return (
    <View className="flex-1" onLayout={(event: LayoutChangeEvent) => setRoom({ width: event.nativeEvent.layout.width, height: event.nativeEvent.layout.height })}>
      <ScrollView
        maximumZoomScale={4}
        minimumZoomScale={1}
        bouncesZoom
        centerContent
        scrollEventThrottle={64}
        onScroll={(event) => {
          const next = Math.round((event.nativeEvent.zoomScale ?? 1) * 100) / 100
          if (next !== zoom) setZoom(next)
        }}
        contentContainerStyle={{ flexGrow: 1, alignItems: 'center', justifyContent: 'center' }}
      >
        <View {...pan.panHandlers} style={size}>
          <Pressable
            accessibilityRole="image"
            accessibilityLabel={state.title || 'The cloud browser page'}
            disabled={blocked}
            onPress={(event) => {
              // iOS: locationX/Y in the picture; the web preview's press event has offsetX/Y instead
              const native = event.nativeEvent as { locationX?: number; locationY?: number; offsetX?: number; offsetY?: number }
              const at = pagePoint(native.locationX ?? native.offsetX ?? 0, native.locationY ?? native.offsetY ?? 0, size, viewport)
              send(liveInput.mouse('down', at))
              send(liveInput.mouse('up', at))
            }}
            style={size}
          >
            <Image source={{ uri: shown }} style={[size, { position: 'absolute' }]} resizeMode="stretch" />
            {frame !== shown ? <Image source={{ uri: frame }} style={[size, { position: 'absolute', opacity: 0 }]} onLoad={() => setShown(frame)} /> : null}
          </Pressable>
        </View>
      </ScrollView>
    </View>
  )
}

interface Drag {
  zoom: number
  box: { width: number; height: number }
  last: { dx: number; dy: number }
  send: (input: object) => void
  blocked: boolean
  viewport: { width: number; height: number }
}

/** One finger, not zoomed in: a drag scrolls the page with wheel events (zoomed in, it moves the zoomed picture). */
function dragScroller(drag: { current: Drag }) {
  return PanResponder.create({
    onMoveShouldSetPanResponder: (_, gesture) => drag.current.zoom <= 1.01 && gesture.numberActiveTouches === 1 && Math.abs(gesture.dy) + Math.abs(gesture.dx) > 8,
    onPanResponderGrant: () => {
      drag.current.last = { dx: 0, dy: 0 }
    },
    onPanResponderMove: (event, gesture) => {
      const { send, blocked, viewport, box, last } = drag.current
      const step = dragToWheel(gesture.dy - last.dy, gesture.dx - last.dx, box.width / viewport.width)
      drag.current.last = { dx: gesture.dx, dy: gesture.dy }
      if (blocked || (!step.deltaX && !step.deltaY)) return
      send(liveInput.wheel(pagePoint(event.nativeEvent.locationX, event.nativeEvent.locationY, box, viewport), step.deltaX, step.deltaY))
    },
  })
}

/**
 * The phone keyboard: what it types (or pastes, or Password AutoFill fills) goes to the page's focused field; ⌫ and
 * Return are keys. It follows the page's field: a tap on a password field opens a secure keyboard (hidden, no
 * autocorrect or predictions) with AutoFill, a tap on a code field the number pad; a tap elsewhere closes it. The
 * text goes only over the live socket, never into a log.
 */
function KeyboardBar({ disabled, focus, send, bottom, color }: { disabled: boolean; focus: FieldKind | undefined; send: (input: object) => void; bottom: number; color: string }) {
  const [value, setValue] = useState('')
  const field = fieldKeyboard(focus)
  const key = (name: string) => {
    const down = keyInput('down', { key: name })
    const up = keyInput('up', { key: name })
    if (down) send(down)
    if (up) send(up)
  }
  return (
    <View className="flex-row items-center gap-2 border-t border-border px-3 pt-1.5" style={{ paddingBottom: Math.max(bottom, 6) }}>
      <TextInput
        // a new field kind: a new input, focused when the page has a field (the keyboard opens), else closed
        key={field.kind}
        autoFocus={field.kind !== '' && !disabled}
        accessibilityLabel={field.secure ? 'Type the password on the page' : 'Type on the page'}
        placeholder={field.placeholder}
        placeholderTextColor={color}
        editable={!disabled}
        secureTextEntry={field.secure}
        textContentType={field.textContentType}
        autoComplete={field.autoComplete}
        keyboardType={field.keyboardType}
        autoCapitalize="none"
        autoCorrect={false}
        spellCheck={false}
        blurOnSubmit={false}
        value={value}
        onChangeText={(text) => {
          if (text) send(liveInput.text(text))
          setValue('')
        }}
        onKeyPress={(event) => {
          if (event.nativeEvent.key === 'Backspace') key('Backspace')
        }}
        onSubmitEditing={() => key('Enter')}
        className="h-9 flex-1 rounded-md border border-border bg-card px-2 text-[14px] text-foreground"
      />
      <IconButton icon="keyboard" label="Tab" disabled={disabled} onPress={() => key('Tab')} />
    </View>
  )
}
