/**
 * The huddle call engine (design: `.ai/huddles.md`), shared by the web app (also in the desktop web views) and the
 * iPhone app. One `HuddleCall` is one person in one huddle: it holds the single `RTCPeerConnection` to Cloudflare's
 * SFU, publishes the microphone (and camera, screen), pulls the other participants' tracks as the huddle's state
 * says, finds who speaks, and joins again when the connection is lost.
 *
 * The platform gives it WebRTC (`HuddlePlatform`) and the Orbit API (`HuddleApi`). It never sees a Cloudflare
 * session id or track name: the server maps participant and track ids.
 *
 * Every change of the connection (publish, subscribe, close) runs through one queue, one after the other, and ends
 * only after its SDP exchange: the SFU refuses exchanges that overlap.
 */
import type { Huddle, HuddleIceServer, HuddleJoined, HuddleParticipant, HuddlePublished, HuddleSubscribed, HuddleTrackKind } from './generated/types.gen'

export type { Huddle, HuddleParticipant, HuddleTrackKind }

/** The huddle routes of one workspace. A failed call throws; `gone` tells a "not found" from other failures. */
export interface HuddleApi {
  /** Joins the conversation's huddle or starts one; with `huddleId`, joins that live huddle only (an invitation). */
  join(conversationId: string, huddleId?: string): Promise<HuddleJoined>
  publish(huddleId: string, body: { participant_id: string; offer: string; tracks: { mid: string; kind: HuddleTrackKind }[] }): Promise<HuddlePublished>
  unpublish(huddleId: string, body: { participant_id: string; kinds: HuddleTrackKind[] }): Promise<void>
  subscribe(huddleId: string, body: { participant_id: string; tracks: { participant_id: string; kind: HuddleTrackKind }[] }): Promise<HuddleSubscribed>
  renegotiate(huddleId: string, body: { participant_id: string; answer: string }): Promise<void>
  unsubscribe(huddleId: string, body: { participant_id: string; mids: string[] }): Promise<void>
  setState(huddleId: string, body: { participant_id: string; muted: boolean }): Promise<void>
  heartbeat(huddleId: string, body: { participant_id: string }): Promise<Huddle>
  leave(huddleId: string, body: { participant_id: string }): Promise<void>
  /** The huddle or the caller's participant is not there (any more). */
  gone(error: unknown): boolean
  /** A text for the person. */
  message(error: unknown): string
}

/** WebRTC of the platform: the browser's, or `react-native-webrtc`'s. */
export interface HuddlePlatform {
  createPeerConnection(config: { iceServers: HuddleIceServer[]; bundlePolicy: 'max-bundle' }): RTCPeerConnection
  getUserMedia(constraints: MediaStreamConstraints): Promise<MediaStream>
  /** Absent where the platform cannot share a screen. */
  getDisplayMedia?: () => Promise<MediaStream>
}

export type HuddleStatus = 'joining' | 'connected' | 'reconnecting' | 'ended'

/** Why a call ended. `replaced`: the person joined on another device. `removed`: the server took them out. */
export type HuddleEnd = 'left' | 'replaced' | 'removed' | 'failed'

export type RemoteTracks = Partial<Record<HuddleTrackKind, MediaStreamTrack>>

export interface HuddleCallState {
  status: HuddleStatus
  conversationId: string
  huddle: Huddle | null
  /** The person's own participant; changes with a reconnect. */
  participantId: string | null
  muted: boolean
  camera: boolean
  screen: boolean
  /** Why no microphone is sent (no permission, no device): the person only listens. */
  microphoneError: string | null
  /** The person's own camera and screen, to show them their own picture. */
  local: { video?: MediaStreamTrack; screen?: MediaStreamTrack }
  /** The tracks pulled from the others, by participant id. */
  remote: Record<string, RemoteTracks>
  /** The participant ids of who speaks now, the person's own too. */
  speaking: readonly string[]
  end: HuddleEnd | null
  /** A message for the person: why the call ended, or what did not work (camera refused, limit reached). */
  notice: string | null
}

export interface HuddleCallOptions {
  api: HuddleApi
  platform: HuddlePlatform
  conversationId: string
  /** The huddle the person was asked into: the call joins this one only, also from outside its conversation. */
  huddleId?: string
  /** The person's user id: a participant of theirs with another id means "joined on another device". */
  userId: string
  /** Start with the microphone off. */
  muted?: boolean
  /** The microphone to use; absent is the default one. */
  microphoneId?: string
  cameraId?: string
  /** Pull camera and screen tracks too. The small bar pulls audio only. */
  video?: boolean
  /** Timers, for tests. */
  heartbeatMs?: number
  statsMs?: number
  retryMs?: number
}

/** What the clients limit, so the egress estimate of the server holds (`.ai/huddles.md`). */
export const CAMERA = { width: 640, height: 360, frameRate: 15, maxBitrate: 400_000 }
/**
 * A shared screen is text: it is sent at the screen's own size (no width or height asked), with up to 3 Mbit/s, and
 * when the network or the processor is short the sender drops frames, never pixels (`maintain-resolution`). VP9 first:
 * it keeps text sharper than VP8 at the same bit rate, Cloudflare's SFU forwards it, and Chrome, Edge, Firefox and
 * Safari decode it. A platform without it keeps its own order.
 */
export const SCREEN = { frameRate: 15, maxBitrate: 3_000_000, codecs: ['video/VP9', 'video/AV1'] as readonly string[] }

const HEARTBEAT_MS = 15_000
const STATS_MS = 250
/** The audio level (0 to 1) that counts as speech, and how long somebody stays "speaking" after it. */
const SPEAKING_LEVEL = 0.02
const SPEAKING_HOLD_MS = 700
/** A connection that stays `disconnected` for this long is given up. */
const DISCONNECTED_MS = 5_000
const MAX_RECONNECTS = 5
/** A removal after this long without an answer of the server is a lost network (or a sleeping laptop): join again. */
const GAP_MS = 40_000
/** A pull can fail while the publisher's media has not reached the SFU yet: try again, this many times. */
const PULL_RETRIES = 5

interface Subscription {
  participantId: string
  kind: HuddleTrackKind
  mid: string
  track?: MediaStreamTrack
}

interface Published {
  track: MediaStreamTrack
  transceiver?: RTCRtpTransceiver
}

const audioConstraints = (deviceId?: string): MediaTrackConstraints => ({
  echoCancellation: true,
  noiseSuppression: true,
  autoGainControl: true,
  ...(deviceId ? { deviceId: { exact: deviceId } } : {}),
})

const videoConstraints = (deviceId?: string): MediaTrackConstraints => ({
  width: { ideal: CAMERA.width },
  height: { ideal: CAMERA.height },
  frameRate: { ideal: CAMERA.frameRate, max: CAMERA.frameRate },
  ...(deviceId ? { deviceId: { exact: deviceId } } : { facingMode: 'user' }),
})

/** What a refused or missing device says to the person. */
export function mediaErrorText(error: unknown, device: 'microphone' | 'camera' | 'screen'): string {
  const name = (error as { name?: string } | null)?.name
  if (name === 'NotAllowedError' || name === 'SecurityError') {
    return device === 'screen' ? 'The screen was not shared.' : `Orbit has no permission to use the ${device}. Allow it in the browser or system settings.`
  }
  if (name === 'NotFoundError' || name === 'OverconstrainedError') return `No ${device} was found.`
  if (name === 'NotReadableError') return `The ${device} is in use by another program.`
  return `The ${device} could not be started.`
}

/** The tracks a person in the huddle wants from the others: every microphone, and pictures only when `video`. */
export function wantedTracks(huddle: Huddle, participantId: string, video: boolean): Map<string, { participantId: string; kind: HuddleTrackKind }> {
  const wanted = new Map<string, { participantId: string; kind: HuddleTrackKind }>()
  for (const participant of huddle.participants) {
    if (participant.id === participantId) continue
    for (const track of participant.tracks) {
      if (track.kind === 'audio' || video) wanted.set(track.id, { participantId: participant.id, kind: track.kind })
    }
  }
  return wanted
}

export class HuddleCall {
  private readonly api: HuddleApi
  private readonly platform: HuddlePlatform
  private readonly options: HuddleCallOptions
  private state: HuddleCallState
  private readonly listeners = new Set<() => void>()

  private pc: RTCPeerConnection | null = null
  /** Grows with each connection: work of an older connection sees that it is old and stops. */
  private attempt = 0
  private queue: Promise<void> = Promise.resolve()
  private syncQueued = false
  /** The local tracks, kept over a reconnect. */
  private readonly published = new Map<HuddleTrackKind, Published>()
  /** Pulled tracks by the publication's track id. */
  private readonly subscriptions = new Map<string, Subscription>()
  private readonly pullFailures = new Map<string, number>()
  private video: boolean
  private microphoneId: string | undefined
  private cameraId: string | undefined
  private reconnects = 0
  private lastAnswerAt = Date.now()
  private heartbeat: ReturnType<typeof setInterval> | undefined
  private stats: ReturnType<typeof setInterval> | undefined
  private disconnected: ReturnType<typeof setTimeout> | undefined
  private retry: ReturnType<typeof setTimeout> | undefined
  private readonly spokeAt = new Map<string, number>()

  constructor(options: HuddleCallOptions) {
    this.options = options
    this.api = options.api
    this.platform = options.platform
    this.video = options.video ?? false
    this.microphoneId = options.microphoneId
    this.cameraId = options.cameraId
    this.state = {
      status: 'joining',
      conversationId: options.conversationId,
      huddle: null,
      participantId: null,
      muted: options.muted ?? false,
      camera: false,
      screen: false,
      microphoneError: null,
      local: {},
      remote: {},
      speaking: [],
      end: null,
      notice: null,
    }
  }

  getState = (): HuddleCallState => this.state

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  private set(patch: Partial<HuddleCallState>) {
    this.state = { ...this.state, ...patch }
    for (const listener of this.listeners) listener()
  }

  private get live(): boolean {
    return this.state.status !== 'ended'
  }

  /** Joins the huddle (or starts it), opens the microphone and publishes it. Resolves when the call runs or ended. */
  async start(): Promise<void> {
    await this.connect()
  }

  /** One connection: join, a new peer connection, the local tracks, then the others' tracks. */
  private async connect(): Promise<void> {
    const attempt = ++this.attempt
    let joined: HuddleJoined
    try {
      joined = await this.api.join(this.options.conversationId, this.options.huddleId)
    } catch (error) {
      if (attempt !== this.attempt || !this.live) return
      // The first join says why it failed (huddles off, full, no access); a reconnect tries again.
      if (this.state.status === 'reconnecting' && !this.api.gone(error)) this.scheduleReconnect()
      else this.finish('failed', this.api.message(error))
      return
    }
    if (attempt !== this.attempt || !this.live) {
      // The person left while the join ran: take the new participant out again.
      void this.api.leave(joined.huddle.id, { participant_id: joined.participant_id }).catch(() => {})
      return
    }
    this.lastAnswerAt = Date.now()
    const pc = this.platform.createPeerConnection({ iceServers: joined.ice_servers, bundlePolicy: 'max-bundle' })
    this.pc = pc
    pc.addEventListener('track', (event) => this.received(attempt, event as RTCTrackEvent))
    pc.addEventListener('connectionstatechange', () => this.connectionChanged(attempt))
    this.set({ huddle: joined.huddle, participantId: joined.participant_id })

    // The microphone: once for the call. A reconnect publishes the same tracks again.
    if (!this.published.has('audio') && !this.state.microphoneError) await this.openMicrophone()
    if (attempt !== this.attempt || !this.live) return
    await this.enqueue(attempt, () => this.publishAll(pc))
    if (attempt !== this.attempt || !this.live) return
    this.reconnects = 0
    this.set({ status: 'connected' })
    // A new participant is not muted for the others until the server knows.
    if (this.state.muted) void this.api.setState(joined.huddle.id, { participant_id: joined.participant_id, muted: true }).catch(() => {})
    this.startTimers(attempt)
    this.sync()
  }

  private async openMicrophone() {
    try {
      const stream = await this.platform.getUserMedia({ audio: audioConstraints(this.microphoneId) })
      const track = stream.getAudioTracks()[0]
      if (!track) throw new Error('no audio track')
      this.adopt('audio', track)
    } catch (error) {
      this.set({ microphoneError: mediaErrorText(error, 'microphone') })
    }
  }

  /** Takes a local track into the call: muted state, and what happens when the device goes away. */
  private adopt(kind: HuddleTrackKind, track: MediaStreamTrack) {
    if (kind === 'audio') track.enabled = !this.state.muted
    if (kind === 'screen' && 'contentHint' in track) track.contentHint = 'detail'
    track.addEventListener?.('ended', () => {
      if (this.published.get(kind)?.track !== track || !this.live) return
      // The browser's "Stop sharing", an unplugged camera or microphone.
      if (kind === 'screen') void this.setScreen(false)
      else if (kind === 'video') void this.setCamera(false)
      else void this.setMicrophone(undefined)
    })
    this.published.set(kind, { track })
    if (kind !== 'audio') this.set({ local: { ...this.state.local, [kind]: track }, [kind === 'video' ? 'camera' : 'screen']: true })
  }

  /** Runs work on the connection after the work before it; skipped when the connection is no longer the current one. */
  private enqueue(attempt: number, work: () => Promise<void>): Promise<void> {
    const run = this.queue.then(async () => {
      if (attempt !== this.attempt || !this.live) return
      try {
        await work()
      } catch (error) {
        if (attempt !== this.attempt || !this.live) return
        // The state of the SDP exchange is unknown now: only a new connection is safe.
        this.lost(attempt, error)
      }
    })
    this.queue = run
    return run
  }

  private encodings(kind: HuddleTrackKind): RTCRtpEncodingParameters[] | undefined {
    if (kind === 'video') return [{ maxBitrate: CAMERA.maxBitrate, maxFramerate: CAMERA.frameRate }]
    if (kind === 'screen') return [{ maxBitrate: SCREEN.maxBitrate, maxFramerate: SCREEN.frameRate }]
    return undefined
  }

  /** Publishes every local track that this connection does not send yet, in one offer. */
  private async publishAll(pc: RTCPeerConnection) {
    const { huddle, participantId } = this.state
    if (!huddle || !participantId) return
    const fresh: { kind: HuddleTrackKind; entry: Published; transceiver: RTCRtpTransceiver }[] = []
    for (const [kind, entry] of this.published) {
      if (entry.transceiver) continue
      const sendEncodings = this.encodings(kind)
      const transceiver = pc.addTransceiver(entry.track, { direction: 'sendonly', ...(sendEncodings ? { sendEncodings } : {}) })
      if (kind === 'screen') preferCodecs(transceiver, SCREEN.codecs)
      fresh.push({ kind, entry, transceiver })
    }
    if (fresh.length === 0) return
    const first = pc.remoteDescription === null
    await pc.setLocalDescription(await pc.createOffer())
    // The first offer carries the network candidates; later ones use the connection that exists.
    if (first) await gathered(pc)
    const tracks = fresh.map(({ kind, transceiver }) => ({ kind, mid: transceiver.mid ?? '' }))
    let answer: HuddlePublished
    try {
      answer = await this.api.publish(huddle.id, { participant_id: participantId, offer: pc.localDescription?.sdp ?? '', tracks })
    } catch (error) {
      // Refused before any exchange (the limit for video, a bad request): take the offer back and go on without.
      if (this.api.gone(error)) throw error
      await pc.setLocalDescription({ type: 'rollback' })
      for (const { kind, transceiver } of fresh) {
        this.forget(kind)
        stopTransceiver(transceiver)
      }
      this.set({ notice: this.api.message(error) })
      return
    }
    await pc.setRemoteDescription({ type: 'answer', sdp: answer.answer })
    for (const { kind, entry, transceiver } of fresh) {
      const result = answer.tracks.find((track) => track.kind === kind)
      if (result && !result.error && kind === 'screen') await keepResolution(transceiver.sender)
      if (result && !result.error) entry.transceiver = transceiver
      else {
        this.forget(kind)
        stopTransceiver(transceiver)
        this.set({ notice: kind === 'audio' ? 'Your microphone could not be sent.' : `Your ${kind === 'video' ? 'camera' : 'screen'} could not be sent.` })
      }
    }
  }

  /** Takes a local track out of the call and stops it. Its transceiver is the caller's to stop. */
  private forget(kind: HuddleTrackKind): Published | undefined {
    const entry = this.published.get(kind)
    if (!entry) return undefined
    this.published.delete(kind)
    entry.track.stop()
    if (kind === 'audio') {
      if (!this.state.microphoneError) this.set({ microphoneError: 'The microphone is off.' })
      return entry
    }
    const local = { ...this.state.local }
    delete local[kind]
    this.set({ local, [kind === 'video' ? 'camera' : 'screen']: false })
    return entry
  }

  /** The huddle changed (a live event, a heartbeat's answer). */
  update(huddle: Huddle) {
    if (!this.live || huddle.id !== this.state.huddle?.id) return
    const { participantId } = this.state
    if (participantId && !huddle.participants.some((participant) => participant.id === participantId)) {
      this.removed(huddle.participants.some((participant) => participant.user_id === this.options.userId))
      return
    }
    this.lastAnswerAt = Date.now()
    this.set({ huddle })
    this.sync()
  }

  /** The huddle ended on the server while this call was in it. */
  ended(huddleId: string) {
    if (this.live && huddleId === this.state.huddle?.id && this.state.status === 'connected') this.removed(false)
  }

  /** The server has no participant of this call any more. */
  private removed(elsewhere: boolean) {
    if (elsewhere) this.finish('replaced', 'You joined this huddle on another device.')
    // No answer for a while: the network was away and the server gave the place up. Take it again.
    else if (Date.now() - this.lastAnswerAt > GAP_MS) this.lost(this.attempt, new Error('removed after a gap'))
    else this.finish('removed', 'You are no longer in this huddle.')
  }

  /** Brings the pulled tracks in line with the huddle: queued once, however many changes arrive. */
  private sync() {
    if (this.syncQueued || this.state.status !== 'connected') return
    this.syncQueued = true
    const attempt = this.attempt
    void this.enqueue(attempt, async () => {
      this.syncQueued = false
      await this.syncNow()
    })
  }

  private async syncNow() {
    const { huddle, participantId } = this.state
    const pc = this.pc
    if (!huddle || !participantId || !pc) return
    const wanted = wantedTracks(huddle, participantId, this.video)
    const closing = [...this.subscriptions].filter(([trackId]) => !wanted.has(trackId))
    if (closing.length > 0) {
      for (const [trackId] of closing) this.subscriptions.delete(trackId)
      this.publishRemote()
      // The publisher's track is gone, or the picture is not shown any more: stop the SFU from sending it.
      await this.api.unsubscribe(huddle.id, { participant_id: participantId, mids: closing.map(([, subscription]) => subscription.mid) }).catch((error) => {
        if (this.api.gone(error)) throw error
      })
    }
    const pull = [...wanted].filter(([trackId]) => !this.subscriptions.has(trackId) && (this.pullFailures.get(trackId) ?? 0) < PULL_RETRIES)
    if (pull.length === 0) return
    const answer = await this.api.subscribe(huddle.id, {
      participant_id: participantId,
      tracks: pull.map(([, track]) => ({ participant_id: track.participantId, kind: track.kind })),
    })
    let failed = false
    for (const [trackId, track] of pull) {
      const result = answer.tracks.find((item) => item.participant_id === track.participantId && item.kind === track.kind)
      if (result?.mid && !result.error) {
        // The server says which publication it pulled: it can be newer than the one this client knew.
        this.subscriptions.set(result.track_id ?? trackId, { participantId: track.participantId, kind: track.kind, mid: result.mid })
        this.pullFailures.delete(trackId)
      } else {
        this.pullFailures.set(trackId, (this.pullFailures.get(trackId) ?? 0) + 1)
        failed = true
      }
    }
    if (answer.offer) {
      // A listener's first exchange starts here: its answer carries the network candidates, as a first offer does.
      const first = pc.remoteDescription === null
      await pc.setRemoteDescription({ type: 'offer', sdp: answer.offer })
      await pc.setLocalDescription(await pc.createAnswer())
      if (first) await gathered(pc)
      await this.api.renegotiate(huddle.id, { participant_id: participantId, answer: pc.localDescription?.sdp ?? '' })
    }
    if (failed) {
      const attempt = this.attempt
      clearTimeout(this.retry)
      this.retry = setTimeout(() => attempt === this.attempt && this.sync(), this.options.retryMs ?? 1_000)
    }
  }

  /** A pulled track arrived on the connection. */
  private received(attempt: number, event: RTCTrackEvent) {
    if (attempt !== this.attempt) return
    const mid = event.transceiver?.mid
    for (const subscription of this.subscriptions.values()) {
      if (subscription.mid === mid) {
        subscription.track = event.track
        this.publishRemote()
        return
      }
    }
  }

  /** The pulled tracks as the state shows them. */
  private publishRemote() {
    const remote: Record<string, RemoteTracks> = {}
    for (const subscription of this.subscriptions.values()) {
      if (subscription.track) (remote[subscription.participantId] ??= {})[subscription.kind] = subscription.track
    }
    this.set({ remote })
  }

  private connectionChanged(attempt: number) {
    if (attempt !== this.attempt || !this.pc) return
    const state = this.pc.connectionState
    clearTimeout(this.disconnected)
    if (state === 'failed') this.lost(attempt, new Error('connection failed'))
    else if (state === 'disconnected') {
      this.disconnected = setTimeout(() => this.lost(attempt, new Error('connection lost')), DISCONNECTED_MS)
    }
  }

  /** The connection is of no use any more: drop it and join again, with the same local tracks. */
  private lost(attempt: number, _error: unknown) {
    if (attempt !== this.attempt || !this.live) return
    this.closeConnection()
    this.set({ status: 'reconnecting', remote: {}, speaking: [] })
    this.scheduleReconnect()
  }

  private scheduleReconnect() {
    if (this.reconnects >= MAX_RECONNECTS) {
      this.finish('failed', 'The connection to the huddle was lost.')
      return
    }
    const delay = Math.min((this.options.retryMs ?? 1_000) * 2 ** this.reconnects, 15_000)
    this.reconnects += 1
    const attempt = ++this.attempt
    this.retry = setTimeout(() => {
      if (attempt === this.attempt && this.live) void this.connect()
    }, delay)
  }

  /** Closes the peer connection and forgets what belonged to it. The local tracks stay. */
  private closeConnection() {
    clearInterval(this.heartbeat)
    clearInterval(this.stats)
    clearTimeout(this.disconnected)
    clearTimeout(this.retry)
    this.attempt += 1
    this.syncQueued = false
    this.subscriptions.clear()
    this.pullFailures.clear()
    this.spokeAt.clear()
    for (const entry of this.published.values()) entry.transceiver = undefined
    try {
      this.pc?.close()
    } catch {
      // closed already
    }
    this.pc = null
  }

  private startTimers(attempt: number) {
    clearInterval(this.heartbeat)
    clearInterval(this.stats)
    this.heartbeat = setInterval(() => void this.beat(attempt), this.options.heartbeatMs ?? HEARTBEAT_MS)
    this.stats = setInterval(() => void this.measure(attempt), this.options.statsMs ?? STATS_MS)
  }

  private async beat(attempt: number) {
    const { huddle, participantId } = this.state
    if (!huddle || !participantId) return
    try {
      const current = await this.api.heartbeat(huddle.id, { participant_id: participantId })
      if (attempt === this.attempt) this.update(current)
    } catch (error) {
      if (attempt === this.attempt && this.live && this.api.gone(error)) this.removed(false)
      // Any other failure (the network, a deploy): the next beat tries again; the media does not pass Orbit.
    }
  }

  /** Who speaks, from the audio levels of the connection's statistics. */
  private async measure(attempt: number) {
    const pc = this.pc
    const { participantId } = this.state
    if (!pc || !participantId) return
    let reports: RTCStatsReport
    try {
      reports = await pc.getStats()
    } catch {
      return
    }
    if (attempt !== this.attempt) return
    const now = Date.now()
    const byMid = new Map<string, string>()
    const byTrack = new Map<string, string>()
    for (const subscription of this.subscriptions.values()) {
      if (subscription.kind !== 'audio') continue
      byMid.set(subscription.mid, subscription.participantId)
      if (subscription.track) byTrack.set(subscription.track.id, subscription.participantId)
    }
    reports.forEach((report: { type?: string; kind?: string; audioLevel?: number; mid?: string; trackIdentifier?: string }) => {
      if (report.kind !== 'audio' || typeof report.audioLevel !== 'number' || report.audioLevel < SPEAKING_LEVEL) return
      if (report.type === 'inbound-rtp') {
        const speaker = (report.mid && byMid.get(report.mid)) || (report.trackIdentifier && byTrack.get(report.trackIdentifier))
        if (speaker) this.spokeAt.set(speaker, now)
      } else if (report.type === 'media-source' && !this.state.muted && this.published.has('audio')) {
        this.spokeAt.set(participantId, now)
      }
    })
    const speaking = [...this.spokeAt].filter(([, at]) => now - at < SPEAKING_HOLD_MS).map(([id]) => id).sort()
    if (speaking.join() !== this.state.speaking.join()) this.set({ speaking })
  }

  /** Mutes or unmutes the microphone. A muted track still sends silence, so the SFU keeps it. */
  async setMuted(muted: boolean) {
    if (!this.live || muted === this.state.muted) return
    const audio = this.published.get('audio')
    if (audio) audio.track.enabled = !muted
    this.set({ muted })
    const { huddle, participantId } = this.state
    if (huddle && participantId) await this.api.setState(huddle.id, { participant_id: participantId, muted }).catch(() => {})
  }

  /** Turns the camera on or off. */
  setCamera(on: boolean): Promise<void> {
    return this.setPicture('video', on, () => this.platform.getUserMedia({ video: videoConstraints(this.cameraId) }), 'camera')
  }

  /** Starts or stops the screen share. */
  setScreen(on: boolean): Promise<void> {
    const share = this.platform.getDisplayMedia
    if (on && !share) {
      this.set({ notice: 'Screen sharing is not available in this app. Use Orbit in a browser to share your screen.' })
      return Promise.resolve()
    }
    return this.setPicture('screen', on, () => share!(), 'screen')
  }

  private async setPicture(kind: 'video' | 'screen', on: boolean, open: () => Promise<MediaStream>, device: 'camera' | 'screen') {
    if (!this.live || on === this.published.has(kind)) return
    const attempt = this.attempt
    if (!on) {
      // The picture stops at once; its place in the connection closes in the queue, between two exchanges.
      const entry = this.forget(kind)
      await this.enqueue(attempt, async () => {
        stopTransceiver(entry?.transceiver)
        const { huddle, participantId } = this.state
        if (huddle && participantId) await this.api.unpublish(huddle.id, { participant_id: participantId, kinds: [kind] }).catch(() => {})
      })
      return
    }
    let track: MediaStreamTrack | undefined
    try {
      track = (await open()).getVideoTracks()[0]
      if (!track) throw new Error('no video track')
    } catch (error) {
      this.set({ notice: mediaErrorText(error, device) })
      return
    }
    if (!this.live || this.published.has(kind)) {
      track.stop()
      return
    }
    this.adopt(kind, track)
    // After a reconnect in between, the new connection publishes the track with the others.
    if (attempt === this.attempt && this.pc && this.state.status === 'connected') {
      const pc = this.pc
      await this.enqueue(attempt, () => this.publishAll(pc))
    }
  }

  /** Uses another microphone (`undefined`: the default one). The same sender goes on: no new exchange. */
  async setMicrophone(deviceId: string | undefined) {
    this.microphoneId = deviceId
    if (!this.live) return
    await this.swap('audio', () => this.platform.getUserMedia({ audio: audioConstraints(deviceId) }), 'microphone')
  }

  /** Uses another camera, when the camera is on. */
  async setCameraDevice(deviceId: string | undefined) {
    this.cameraId = deviceId
    if (!this.live || !this.published.has('video')) return
    await this.swap('video', () => this.platform.getUserMedia({ video: videoConstraints(deviceId) }), 'camera')
  }

  private async swap(kind: 'audio' | 'video', open: () => Promise<MediaStream>, device: 'microphone' | 'camera') {
    let track: MediaStreamTrack | undefined
    try {
      const stream = await open()
      track = kind === 'audio' ? stream.getAudioTracks()[0] : stream.getVideoTracks()[0]
      if (!track) throw new Error('no track')
    } catch (error) {
      const text = mediaErrorText(error, device)
      if (kind === 'audio' && !this.published.get('audio')?.transceiver) this.set({ microphoneError: text })
      else this.set({ notice: text })
      return
    }
    if (!this.live) {
      track.stop()
      return
    }
    const old = this.published.get(kind)
    this.adopt(kind, track)
    const entry = this.published.get(kind)!
    if (old?.transceiver) {
      entry.transceiver = old.transceiver
      await old.transceiver.sender.replaceTrack(track).catch(() => {})
    } else if (this.pc && this.state.status === 'connected') {
      // The microphone works now (it was refused before): publish it.
      const pc = this.pc
      this.set({ microphoneError: null })
      await this.enqueue(this.attempt, () => this.publishAll(pc))
    }
    old?.track.stop()
    if (kind === 'audio') this.set({ microphoneError: null })
  }

  /** Whether camera and screen tracks of the others are pulled (the expanded view) or audio only (the bar). */
  setVideo(video: boolean) {
    if (this.video === video) return
    this.video = video
    this.pullFailures.clear()
    this.sync()
  }

  /** Removes the message after the person saw it. */
  clearNotice() {
    if (this.state.notice) this.set({ notice: null })
  }

  /** The microphone track the call sends, for huddle notes (`./huddleNotes`); `null` while there is none. */
  microphone(): MediaStreamTrack | null {
    return this.published.get('audio')?.track ?? null
  }

  /** Leaves the huddle. */
  async leave() {
    if (!this.live) return
    const { huddle, participantId } = this.state
    this.finish('left', null)
    if (huddle && participantId) await this.api.leave(huddle.id, { participant_id: participantId }).catch(() => {})
  }

  /** Ends the call on this device: closes the connection and stops the microphone, camera and screen. */
  private finish(end: HuddleEnd, notice: string | null) {
    if (!this.live) return
    this.closeConnection()
    for (const entry of this.published.values()) entry.track.stop()
    this.published.clear()
    this.set({ status: 'ended', end, notice, remote: {}, local: {}, speaking: [], camera: false, screen: false })
  }
}

/** Puts the codecs with these MIME types first, in this order, when the platform can send them; the others stay behind. */
function preferCodecs(transceiver: RTCRtpTransceiver, wanted: readonly string[]) {
  try {
    const all = (globalThis.RTCRtpSender as typeof RTCRtpSender | undefined)?.getCapabilities?.('video')?.codecs
    if (!all || typeof transceiver.setCodecPreferences !== 'function') return
    const rank = (codec: { mimeType: string }) => {
      const at = wanted.findIndex((type) => type.toLowerCase() === codec.mimeType.toLowerCase())
      return at === -1 ? wanted.length : at
    }
    if (!all.some((codec) => rank(codec) < wanted.length)) return
    transceiver.setCodecPreferences([...all].sort((a, b) => rank(a) - rank(b)))
  } catch {
    // the platform's own order
  }
}

/** A sender that is short of bandwidth or processor time drops frames, not pixels: text stays readable. */
async function keepResolution(sender: RTCRtpSender) {
  try {
    const parameters = sender.getParameters()
    await sender.setParameters({ ...parameters, degradationPreference: 'maintain-resolution' })
  } catch {
    // the platform's default (balanced)
  }
}

function stopTransceiver(transceiver: RTCRtpTransceiver | undefined) {
  try {
    transceiver?.stop()
  } catch {
    // a transceiver of a closed connection
  }
}

/** Resolves when the connection has gathered its network candidates, or after a short wait. */
function gathered(pc: RTCPeerConnection, waitMs = 800): Promise<void> {
  if (pc.iceGatheringState === 'complete') return Promise.resolve()
  return new Promise((resolve) => {
    const done = () => {
      clearTimeout(timer)
      pc.removeEventListener('icegatheringstatechange', check)
      resolve()
    }
    const check = () => pc.iceGatheringState === 'complete' && done()
    const timer = setTimeout(done, waitMs)
    pc.addEventListener('icegatheringstatechange', check)
  })
}
