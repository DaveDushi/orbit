import type { ChatEvent } from '@orbit/api/generated/types.gen'
import { useQueryClient } from '@tanstack/react-query'
import * as Network from 'expo-network'
import { useEffect, useState } from 'react'
import { AppState, Platform } from 'react-native'

import { currentPresence, presenceFromHello, resetPresence, setPresenceMap, withPresenceSignal } from './data/chat-presence'
import { chatKeys, keys, mailKeys, workspaceDataKeys } from './data/keys'
import { mailEventKeys } from './data/mail'
import {
  chatResyncKeys,
  createRefreshQueue,
  githubPullKeys,
  LiveCursor,
  type NetworkSnapshot,
  networkReconnects,
  parseLiveFrame,
  parseWorkspaceEvent,
  socketUrl,
  workspaceEventChangesProfile,
  workspaceEventKeys,
} from './data/live'
import { currentUser } from './data/orbit'
import { reconnectingSocket, type SocketLike } from './data/socket'
import { applyReceiptSignal, isReceiptSignal, markDelivered, type Receipts } from '@orbit/api/readReceipts'
import { isHuddleEvent, withHuddleEvent } from '@orbit/api/huddleStore'
import { applyChatEvents } from './chat-cache'
import { type HuddleList, huddlesKey } from './data/huddles'
import { currentHuddles, noteDeclined } from './huddle'
import { deliveredScheduler } from './data/delivered'
import { applyBrowserEvent } from './data/agent-browser'
import { useOrbit } from './orbit-context'
import { sessionHeaders } from './data/accounts'

/** React Native's `WebSocket` takes the upgrade headers as a third argument. The DOM typings in scope do not know it. */
const NativeWebSocket = WebSocket as unknown as new (url: string, protocols: null, options: { headers: Record<string, string> }) => SocketLike

const isChatEvent = (value: unknown): value is ChatEvent => typeof value === 'object' && value !== null && typeof (value as { type?: unknown }).type === 'string'

const snapshot = (state: Network.NetworkState): NetworkSnapshot => ({ connected: state.isConnected !== false, type: state.type })

/** `live`: both sockets are open. `connecting`: one is down and retries. Only the native app has sockets. */
export type LiveStatus = 'live' | 'connecting'

/**
 * Keeps the workspace's queries fresh while the app is open: the workspace events socket marks task, project, inbox,
 * docs and Drive queries stale, and the live socket patches chat in place and keeps who is online (`data/chat-presence.ts`). Both send the session as a bearer token in
 * the upgrade. In the background both close; back in the foreground, online again or on another network they connect
 * at once. After any gap the app fetches again what it shows, so nothing needs a pull to refresh.
 */
export function useLiveUpdates(): LiveStatus {
  const { client, session, workspaceId, setUser } = useOrbit()
  const userId = useOrbit().user.id
  const queryClient = useQueryClient()
  const [status, setStatus] = useState<LiveStatus>('live')

  useEffect(() => {
    // A browser WebSocket cannot send the bearer header, so the web preview runs without live updates.
    if (Platform.OS === 'web') return
    const { server } = session
    const headers = sessionHeaders(session)
    const create = (url: string) => new NativeWebSocket(url, null, { headers })
    const queue = createRefreshQueue({
      invalidate: (queryKey) => void queryClient.invalidateQueries({ queryKey }),
      busy: () => queryClient.isMutating() > 0,
    })
    // A closed session: the next request gets the 401 that signs out.
    const ended = () => void queryClient.invalidateQueries({ queryKey: keys.workspaces })

    const open = new Set<string>()
    const opened = (name: string) => {
      open.add(name)
      if (open.size === 2) setStatus('live')
    }
    const dropped = (name: string) => {
      open.delete(name)
      setStatus('connecting')
    }

    let after: string | undefined
    const events = reconnectingSocket({
      url: () => socketUrl(server, `/api/v1/workspaces/${workspaceId}/events`, { after }),
      create,
      onEnded: ended,
      onOpen: (resumed) => {
        opened('events')
        // the badge and the workspace list can change in a gap too (another device, another workspace)
        if (resumed) queue.add([...workspaceDataKeys(workspaceId), keys.workspaces, keys.appBadge])
      },
      onDrop: () => dropped('events'),
      onMessage: (raw) => {
        const event = parseWorkspaceEvent(raw)
        if (!event) return
        after = event.sequence
        queue.add(workspaceEventKeys(event, workspaceId))
        if (workspaceEventChangesProfile(event)) currentUser(client).then(setUser, () => undefined)
        // best effort: GitHub may refuse (no connection, an outage); the workspace refresh never waits for it
        for (const queryKey of githubPullKeys(event, workspaceId)) void queryClient.invalidateQueries({ queryKey, exact: true }).catch(() => {})
      },
    })

    // read receipts: this phone has the messages of the user's DMs
    const delivered = deliveredScheduler(() => markDelivered(client, workspaceId))
    const cursor = new LiveCursor()
    const live = reconnectingSocket({
      url: () => socketUrl(server, `/api/v1/workspaces/${workspaceId}/live`, cursor.query()),
      create,
      onEnded: ended,
      silenceMs: 45_000,
      onOpen: (resumed) => {
        opened('live')
        // inbox signals are not replayed: after a gap the inbox is read again too
        if (resumed) queue.add([...chatKeys(workspaceId), mailKeys.all(workspaceId), keys.notifications(workspaceId), huddlesKey(workspaceId)])
      },
      onDrop: () => dropped('live'),
      onMessage: (raw) => {
        const frame = parseLiveFrame(raw)
        if (!frame) return
        cursor.read(frame)
        // who is online: the whole list with each `hello`, then one member per signal
        if (frame.type === 'hello') {
          setPresenceMap(presenceFromHello(frame.presence))
          delivered.schedule()
        }
        if (frame.type === 'event' && frame.topic === 'receipts' && isReceiptSignal(frame.event)) {
          const signal = frame.event
          queryClient.setQueryData<Receipts>(keys.chatReceipts(workspaceId, signal.conversation_id), (receipts) => applyReceiptSignal(receipts, signal))
        }
        if (frame.type === 'event' && frame.topic === 'presence') setPresenceMap(withPresenceSignal(currentPresence(), frame.event))
        // mail has its own topic, as on the web: after a gap everything of mail is read again (not the message frames)
        if (frame.type === 'resync') queue.add([...chatResyncKeys(workspaceId), mailKeys.all(workspaceId), keys.notifications(workspaceId)])
        if (frame.type === 'event' && frame.topic === 'mail') queue.add(mailEventKeys(frame.event, workspaceId))
        // an inbox item came or was read (here, in another app or on the web): Activity, Home's cards and the badge
        if (frame.type === 'event' && frame.topic === 'inbox') queue.add([keys.notifications(workspaceId)])
        // huddles: the list of live huddles and of the person's rings (the incoming-huddle card), and the app's own call
        if (frame.type === 'resync') queue.add([huddlesKey(workspaceId)])
        if (frame.type === 'event' && frame.topic === 'huddle' && isHuddleEvent(frame.event)) {
          const event = frame.event
          const known = queryClient.getQueryData<HuddleList>(huddlesKey(workspaceId))
          if (known) queryClient.setQueryData<HuddleList>(huddlesKey(workspaceId), withHuddleEvent(known, event))
          // the list is still loading: its answer can be older than this event, so it is read again
          else queue.add([huddlesKey(workspaceId)])
          currentHuddles()?.sawEvent(workspaceId, event)
          // somebody the person asked in said no: a quiet note in the huddle bar
          if (event.type === 'huddle.declined') {
            const name = queryClient.getQueryData<{ user_id: string; display_name: string }[]>(keys.members(workspaceId))?.find((member) => member.user_id === event.user_id)?.display_name
            noteDeclined(event.huddle_id, name ?? 'Somebody')
          }
        }
        // the agent's use of the driver's Orbit desktop browser: the preview under its message
        if (frame.type === 'event' && frame.topic === 'agent_browser') applyBrowserEvent(frame.event)
        if (frame.type === 'event' && frame.topic === 'chat' && isChatEvent(frame.event)) {
          if (frame.event.type === 'message.created' && frame.event.message.author_id !== userId) delivered.schedule()
          applyChatEvents(queryClient, workspaceId, [frame.event])
        }
      },
    })

    const reconnect = () => {
      events.reconnect()
      live.reconnect()
    }
    // Only the background closes the sockets, so only a return from it opens them again. `inactive` (the CallKit
    // screen, a permission prompt, Control Center) keeps them open: a reconnect there refetched every screen's data
    // each time, hundreds of requests that the gateway refused with 429, a huddle's own requests among them.
    let asleep = false
    const appState = AppState.addEventListener('change', (next) => {
      if (next === 'active' && asleep) {
        asleep = false
        reconnect()
      } else if (next === 'background') {
        asleep = true
        events.close()
        live.close()
      }
    })
    let network: NetworkSnapshot | null = null
    void Network.getNetworkStateAsync().then(
      (state) => (network ??= snapshot(state)),
      () => undefined,
    )
    const networkChange = Network.addNetworkStateListener((state) => {
      const now = snapshot(state)
      if (networkReconnects(network, now) && AppState.currentState === 'active') reconnect()
      network = now
    })
    return () => {
      appState.remove()
      networkChange.remove()
      queue.dispose()
      events.close()
      live.close()
      delivered.cancel()
      resetPresence()
    }
  }, [client, queryClient, session, userId, workspaceId])

  return status
}
