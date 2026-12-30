import { describe, expect, test } from 'bun:test'
import { HuddleCall, type HuddleApi, type HuddlePlatform, mosOf, qualityOf, wantedTracks, weakNotice, withOpusOptions } from './huddle'
import { createHuddleStore, ringsNow, withHuddleEvent } from './huddleStore'
import type { Huddle, HuddleTrackKind } from './generated/types.gen'

const ME = 'user-me'

class FakeTrack {
  enabled = true
  stopped = false
  id: string
  constructor(public kind: 'audio' | 'video') {
    this.id = `${kind}-${Math.random()}`
  }
  stop() {
    this.stopped = true
  }
  addEventListener() {}
}

class FakeTransceiver {
  stopped = false
  preferred: string[] = []
  sender = {
    replaced: [] as unknown[],
    parameters: { encodings: [{}] } as Record<string, unknown>,
    replaceTrack: async (track: unknown) => void this.sender.replaced.push(track),
    getParameters: () => this.sender.parameters,
    setParameters: async (parameters: Record<string, unknown>) => void (this.sender.parameters = parameters),
  }
  setCodecPreferences(codecs: { mimeType: string }[]) {
    this.preferred = codecs.map((codec) => codec.mimeType)
  }
  constructor(
    public mid: string,
    public track: FakeTrack,
  ) {}
  stop() {
    this.stopped = true
  }
}

/** A peer connection that records what the engine does with it. */
class FakePeer {
  static made: FakePeer[] = []
  log: string[] = []
  transceivers: FakeTransceiver[] = []
  remoteDescription: { type: string; sdp: string } | null = null
  localDescription: { type: string; sdp: string } | null = null
  iceGatheringState = 'complete'
  connectionState = 'new'
  signalingState = 'stable'
  closed = false
  /** What `getStats` returns: a test gives the reports of each quality window. */
  stats: () => Record<string, unknown>[] = () => []
  private listeners = new Map<string, ((event: unknown) => void)[]>()
  constructor(public config: unknown) {
    FakePeer.made.push(this)
  }
  addEventListener(type: string, listener: (event: unknown) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener])
  }
  removeEventListener() {}
  emit(type: string, event: unknown = {}) {
    for (const listener of this.listeners.get(type) ?? []) listener(event)
  }
  addTransceiver(track: FakeTrack) {
    const transceiver = new FakeTransceiver(`m${this.transceivers.length}`, track)
    this.transceivers.push(transceiver)
    this.log.push(`add ${track.kind}`)
    return transceiver
  }
  async createOffer(options?: { iceRestart?: boolean }) {
    return { type: 'offer', sdp: options?.iceRestart ? 'restart offer' : `offer ${this.transceivers.length}` }
  }
  async createAnswer() {
    return { type: 'answer', sdp: 'client answer' }
  }
  async setLocalDescription(description: { type: string; sdp?: string }) {
    this.log.push(`local ${description.type}`)
    this.signalingState = description.type === 'offer' ? 'have-local-offer' : 'stable'
    this.localDescription = description.type === 'rollback' ? null : { type: description.type, sdp: description.sdp ?? '' }
  }
  async setRemoteDescription(description: { type: string; sdp: string }) {
    this.log.push(`remote ${description.type}`)
    this.signalingState = description.type === 'offer' ? 'have-remote-offer' : 'stable'
    this.remoteDescription = description
  }
  async getStats() {
    return new Map(this.stats().map((report) => [report.id as string, report]))
  }
  close() {
    this.closed = true
  }
}

class Gone extends Error {}

function huddleOf(participants: { id: string; user: string; tracks?: [string, HuddleTrackKind][] }[]): Huddle {
  return {
    id: 'huddle-1',
    conversation_id: 'conversation-1',
    started_by: ME,
    started_at: '2026-12-16T12:00:00.000Z',
    notes: null,
    voice: null,
    invites: [],
    participants: participants.map((participant) => ({
      id: participant.id,
      user_id: participant.user,
      joined_at: '2026-12-16T12:00:00.000Z',
      muted: false,
      agent: false,
      tracks: (participant.tracks ?? []).map(([id, kind]) => ({ id, kind })),
    })),
  }
}

/** The server: it records the calls and answers like the huddle routes. */
function fakeServer() {
  const calls: string[] = []
  let joins = 0
  let pulled = 0
  const server = {
    calls,
    huddle: huddleOf([]),
    failJoin: null as Error | null,
    failPublish: null as Error | null,
    failRestart: null as Error | null,
    /** Track ids that the next pull cannot get yet. */
    unready: new Set<string>(),
  }
  const api: HuddleApi = {
    async join(_conversation, huddleId) {
      calls.push(huddleId ? `join ${huddleId}` : 'join')
      if (server.failJoin) throw server.failJoin
      joins += 1
      const participant = `me-${joins}`
      server.huddle = { ...server.huddle, participants: [...server.huddle.participants.filter((p) => p.user_id !== ME), { id: participant, user_id: ME, joined_at: '', muted: false, agent: false, tracks: [] }] }
      return { huddle: server.huddle, participant_id: participant, ice_servers: [{ urls: ['stun:stun.cloudflare.com:3478'] }] }
    },
    async publish(_huddle, body) {
      calls.push(`publish ${body.participant_id} ${body.tracks.map((track) => `${track.kind}@${track.mid}`).join(',')}`)
      if (server.failPublish) throw server.failPublish
      return { answer: 'sfu answer', tracks: body.tracks.map((track) => ({ kind: track.kind, mid: track.mid, error: null })) }
    },
    async unpublish(_huddle, body) {
      calls.push(`unpublish ${body.kinds.join(',')}`)
    },
    async subscribe(_huddle, body) {
      calls.push(`subscribe ${body.tracks.map((track) => `${track.participant_id}:${track.kind}`).join(',')}`)
      const tracks = body.tracks.map((wanted) => {
        const published = server.huddle.participants.find((p) => p.id === wanted.participant_id)?.tracks.find((track) => track.kind === wanted.kind)
        if (!published || server.unready.has(published.id)) return { participant_id: wanted.participant_id, kind: wanted.kind, mid: null, error: 'not ready' }
        pulled += 1
        return { participant_id: wanted.participant_id, track_id: published.id, kind: wanted.kind, mid: `r${pulled}`, error: null }
      })
      // Not ready once: the next pull finds the track.
      server.unready.clear()
      return { offer: tracks.some((track) => track.mid) ? 'sfu offer' : null, tracks }
    },
    async renegotiate(_huddle, body) {
      calls.push(`renegotiate ${body.answer}`)
    },
    async unsubscribe(_huddle, body) {
      calls.push(`unsubscribe ${body.mids.join(',')}`)
    },
    async setState(_huddle, body) {
      calls.push(`state ${body.participant_id} ${body.muted}`)
    },
    async heartbeat() {
      calls.push('heartbeat')
      return server.huddle
    },
    async leave(_huddle, body) {
      calls.push(`leave ${body.participant_id}`)
    },
    async restart(_huddle, body) {
      calls.push(`restart ${body.participant_id} ${body.offer}`)
      if (server.failRestart) throw server.failRestart
      return { answer: 'sfu restart answer' }
    },
    gone: (error) => error instanceof Gone,
    message: (error) => (error as Error).message,
  }
  return { server, api }
}

function fakePlatform(options: { microphone?: boolean; screen?: boolean; microphoneMs?: number } = {}) {
  const tracks: FakeTrack[] = []
  const stream = (kind: 'audio' | 'video') => {
    const track = new FakeTrack(kind)
    tracks.push(track)
    return { getAudioTracks: () => (kind === 'audio' ? [track] : []), getVideoTracks: () => (kind === 'video' ? [track] : []) } as unknown as MediaStream
  }
  const platform: HuddlePlatform = {
    createPeerConnection: (config) => new FakePeer(config) as unknown as RTCPeerConnection,
    async getUserMedia(constraints) {
      if (constraints.audio && options.microphone === false) throw Object.assign(new Error('denied'), { name: 'NotAllowedError' })
      if (constraints.audio && options.microphoneMs) await new Promise((resolve) => setTimeout(resolve, options.microphoneMs))
      return stream(constraints.audio ? 'audio' : 'video')
    },
    ...(options.screen === false ? {} : { getDisplayMedia: async () => stream('video') }),
  }
  return { platform, tracks }
}

/** Lets the queued work of the engine run. */
const settle = async () => {
  for (let i = 0; i < 30; i += 1) await new Promise((resolve) => setTimeout(resolve, 0))
}

function start(overrides: { microphone?: boolean; microphoneMs?: number; screen?: boolean; muted?: boolean; video?: boolean; restart?: boolean; qualityMs?: number } = {}) {
  FakePeer.made = []
  const { server, api } = fakeServer()
  if (overrides.restart === false) delete api.restart
  const { platform, tracks } = fakePlatform(overrides)
  const call = new HuddleCall({ api, platform, conversationId: 'conversation-1', userId: ME, muted: overrides.muted, video: overrides.video, heartbeatMs: 1_000_000, statsMs: 1_000_000, qualityMs: overrides.qualityMs ?? 1_000_000, retryMs: 1, restartMs: 5, restartWindowMs: 60 })
  return { call, server, tracks, peer: () => FakePeer.made[FakePeer.made.length - 1] }
}

describe('wantedTracks', () => {
  const huddle = huddleOf([
    { id: 'me-1', user: ME, tracks: [['t-mine', 'audio']] },
    { id: 'anna', user: 'user-anna', tracks: [['t-a', 'audio'], ['t-v', 'video']] },
    { id: 'ben', user: 'user-ben', tracks: [['t-s', 'screen']] },
  ])

  test('audio of the others only, until pictures are shown', () => {
    expect([...wantedTracks(huddle, 'me-1', false).keys()]).toEqual(['t-a'])
    expect([...wantedTracks(huddle, 'me-1', true).keys()]).toEqual(['t-a', 't-v', 't-s'])
  })
})

describe('HuddleCall', () => {
  test('a join publishes the microphone in one offer and connects', async () => {
    const { call, server, peer } = start()
    await call.start()
    expect(server.calls).toEqual(['join', 'publish me-1 audio@m0'])
    expect(peer().log).toEqual(['add audio', 'local offer', 'remote answer'])
    expect(call.getState()).toMatchObject({ status: 'connected', participantId: 'me-1', muted: false, microphoneError: null })
  })

  test('the microphone opens while the join runs, not after it', async () => {
    const { call, server, tracks } = start()
    const join = server.calls.length
    const started = call.start()
    // the join request is out and has not answered yet
    expect(server.calls.length).toBe(join + 1)
    await Promise.resolve()
    expect(tracks).toHaveLength(1)
    await started
    expect(call.getState().status).toBe('connected')
  })

  test('a microphone that starts after a failed join is stopped', async () => {
    const { call, server, tracks } = start({ microphoneMs: 5 })
    server.failJoin = new Error('Huddles are off.')
    await call.start()
    expect(tracks).toHaveLength(0)
    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(call.getState()).toMatchObject({ status: 'ended', end: 'failed' })
    expect(tracks).toHaveLength(1)
    expect(tracks[0].stopped).toBe(true)
  })

  test('a refused microphone joins as a listener and pulls the others', async () => {
    const { call, server, peer } = start({ microphone: false })
    await call.start()
    expect(call.getState().microphoneError).toContain('permission')
    expect(server.calls).toEqual(['join'])
    server.huddle = huddleOf([{ id: 'me-1', user: ME }, { id: 'anna', user: 'user-anna', tracks: [['t-a', 'audio']] }])
    call.update(server.huddle)
    await settle()
    expect(server.calls.slice(1)).toEqual(['subscribe anna:audio', 'renegotiate client answer'])
    expect(peer().log).toEqual(['remote offer', 'local answer'])
  })

  test('pulls follow the huddle: a new track is pulled, a gone one is closed, a published-again one is pulled again', async () => {
    const { call, server, peer } = start()
    await call.start()
    server.calls.length = 0
    const withAnna = (tracks: [string, HuddleTrackKind][]) => huddleOf([{ id: 'me-1', user: ME }, { id: 'anna', user: 'user-anna', tracks }])
    server.huddle = withAnna([['t-a', 'audio'], ['t-v1', 'video']])
    call.update(server.huddle)
    await settle()
    // The bar pulls audio only.
    expect(server.calls).toEqual(['subscribe anna:audio', 'renegotiate client answer'])
    const track = new FakeTrack('audio')
    peer().emit('track', { transceiver: { mid: 'r1' }, track })
    expect(call.getState().remote).toEqual({ anna: { audio: track as unknown as MediaStreamTrack } })

    // The expanded view pulls the camera too.
    server.calls.length = 0
    call.setVideo(true)
    await settle()
    expect(server.calls).toEqual(['subscribe anna:video', 'renegotiate client answer'])

    // Camera off and on again between two looks at the huddle: the old pull closes, the new publication is pulled.
    server.calls.length = 0
    server.huddle = withAnna([['t-a', 'audio'], ['t-v2', 'video']])
    call.update(server.huddle)
    await settle()
    expect(server.calls).toEqual(['unsubscribe r2', 'subscribe anna:video', 'renegotiate client answer'])

    // She leaves: her tracks close, and nothing of her stays in the state.
    server.calls.length = 0
    server.huddle = huddleOf([{ id: 'me-1', user: ME }])
    call.update(server.huddle)
    await settle()
    expect(server.calls).toEqual(['unsubscribe r1,r3'])
    expect(call.getState().remote).toEqual({})
  })

  test('a track that is not ready at the SFU is pulled again', async () => {
    const { call, server } = start()
    await call.start()
    server.calls.length = 0
    server.unready.add('t-a')
    server.huddle = huddleOf([{ id: 'me-1', user: ME }, { id: 'anna', user: 'user-anna', tracks: [['t-a', 'audio']] }])
    call.update(server.huddle)
    await new Promise((resolve) => setTimeout(resolve, 20))
    await settle()
    expect(server.calls).toEqual(['subscribe anna:audio', 'subscribe anna:audio', 'renegotiate client answer'])
  })

  test('mute keeps the track and tells the server', async () => {
    const { call, server, tracks } = start()
    await call.start()
    await call.setMuted(true)
    expect(tracks[0].enabled).toBe(false)
    expect(tracks[0].stopped).toBe(false)
    expect(server.calls.at(-1)).toBe('state me-1 true')
  })

  test('the camera is a second offer; off closes it at the server and stops the track', async () => {
    const { call, server, tracks, peer } = start()
    await call.start()
    server.calls.length = 0
    await call.setCamera(true)
    expect(server.calls).toEqual(['publish me-1 video@m1'])
    expect(call.getState()).toMatchObject({ camera: true })
    expect(call.getState().local.video).toBeDefined()
    await call.setCamera(false)
    expect(server.calls.at(-1)).toBe('unpublish video')
    expect(tracks[1].stopped).toBe(true)
    expect(peer().transceivers[1].stopped).toBe(true)
    expect(call.getState()).toMatchObject({ camera: false, local: {} })
  })

  test('a refused camera publish takes the offer back and the call goes on', async () => {
    const { call, server, peer } = start()
    await call.start()
    server.failPublish = new Error('The installation reached this month’s limit for huddles.')
    await call.setCamera(true)
    expect(peer().log.at(-1)).toBe('local rollback')
    expect(call.getState()).toMatchObject({ status: 'connected', camera: false, notice: 'The installation reached this month’s limit for huddles.' })
  })

  test('a shared screen keeps its resolution and prefers VP9; the camera keeps the defaults', async () => {
    const globals = globalThis as { RTCRtpSender?: unknown }
    const before = globals.RTCRtpSender
    globals.RTCRtpSender = { getCapabilities: () => ({ codecs: [{ mimeType: 'video/VP8' }, { mimeType: 'video/rtx' }, { mimeType: 'video/H264' }, { mimeType: 'video/VP9' }] }) }
    try {
      const { call, server, peer } = start()
      await call.start()
      await call.setCamera(true)
      await call.setScreen(true)
      expect(server.calls.at(-1)).toBe('publish me-1 screen@m2')
      const [, camera, screen] = peer().transceivers
      expect(screen.sender.parameters.degradationPreference).toBe('maintain-resolution')
      expect(screen.preferred).toEqual(['video/VP9', 'video/VP8', 'video/rtx', 'video/H264'])
      expect(camera.sender.parameters.degradationPreference).toBeUndefined()
      expect(camera.preferred).toEqual([])
    } finally {
      globals.RTCRtpSender = before
    }
  })

  test('no screen share where the platform has none', async () => {
    const { call } = start({ screen: false })
    await call.start()
    await call.setScreen(true)
    expect(call.getState().screen).toBe(false)
    expect(call.getState().notice).toContain('not available')
  })

  test('a failed connection joins again and publishes the same tracks', async () => {
    const { call, server, tracks, peer } = start({ muted: true, restart: false })
    await call.start()
    await call.setCamera(true)
    const first = peer()
    server.calls.length = 0
    first.connectionState = 'failed'
    first.emit('connectionstatechange')
    expect(call.getState().status).toBe('reconnecting')
    await new Promise((resolve) => setTimeout(resolve, 20))
    await settle()
    expect(first.closed).toBe(true)
    expect(peer()).not.toBe(first)
    expect(server.calls).toEqual(['join', 'publish me-2 audio@m0,video@m1', 'state me-2 true'])
    expect(call.getState()).toMatchObject({ status: 'connected', participantId: 'me-2', camera: true, muted: true })
    // The microphone and the camera were not opened again.
    expect(tracks.length).toBe(2)
    expect(tracks.every((track) => !track.stopped)).toBe(true)
  })

  test('a lost connection is restarted in place: same session, same tracks, no new join', async () => {
    const { call, server, peer } = start()
    await call.start()
    const pc = peer()
    server.calls.length = 0
    pc.connectionState = 'disconnected'
    pc.emit('connectionstatechange')
    expect(call.getState().status).toBe('reconnecting')
    await new Promise((resolve) => setTimeout(resolve, 15))
    await settle()
    // Restarted (again every few milliseconds here while the connection stays down), never joined again.
    expect(new Set(server.calls)).toEqual(new Set(['restart me-1 restart offer']))
    expect(pc.log.slice(-2)).toEqual(['local offer', 'remote answer'])
    pc.connectionState = 'connected'
    pc.emit('connectionstatechange')
    expect(call.getState()).toMatchObject({ status: 'connected', participantId: 'me-1' })
    expect(peer()).toBe(pc)
  })

  test('a connection that receives nothing is a lost link before the browser says so: restarted, back when data flows', async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const call = new HuddleCall({ api, platform, conversationId: 'conversation-1', userId: ME, heartbeatMs: 1_000_000, statsMs: 5, qualityMs: 1_000_000, retryMs: 1, restartMs: 1_000, restartWindowMs: 1_000, stallMs: 30 })
    await call.start()
    const pc = FakePeer.made[0]
    pc.connectionState = 'connected'
    // The browser still says "connected"; its restart answer does not bring data back either.
    let bytes = 100
    pc.stats = () => [{ id: 't', type: 'transport', bytesReceived: bytes }]
    pc.setRemoteDescription = async (description) => {
      pc.log.push(`remote ${description.type}`)
      pc.signalingState = 'stable'
      pc.connectionState = 'disconnected'
    }
    await new Promise((resolve) => setTimeout(resolve, 80))
    await settle()
    expect(server.calls).toContain('restart me-1 restart offer')
    expect(call.getState().status).toBe('reconnecting')
    // Data again on a connected link: the call is back, on the same participant.
    pc.connectionState = 'connected'
    bytes = 5_000
    await new Promise((resolve) => setTimeout(resolve, 20))
    expect(call.getState()).toMatchObject({ status: 'connected', participantId: 'me-1' })
    await call.leave()
  })

  test('another person whose sound stops is reconnecting: back when it flows, also as a new participant; gone when they leave', async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const call = new HuddleCall({ api, platform, conversationId: 'conversation-1', userId: ME, heartbeatMs: 1_000_000, statsMs: 5, qualityMs: 1_000_000, retryMs: 1, restartMs: 1_000, restartWindowMs: 1_000, stallMs: 1_000_000, peerStallMs: 30 })
    const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
    await call.start()
    server.huddle = huddleOf([{ id: 'me-1', user: ME }, { id: 'anna', user: 'user-anna', tracks: [['t-a', 'audio']] }])
    call.update(server.huddle)
    await settle()
    const pc = FakePeer.made[0]
    pc.connectionState = 'connected'
    let packets = 10
    let mid = 'r1'
    pc.stats = () => [{ id: `in-${mid}`, type: 'inbound-rtp', kind: 'audio', mid, packetsReceived: packets }]
    const flowing = setInterval(() => (packets += 1), 3)
    await wait(60)
    expect(call.getState().peersReconnecting).toEqual([])
    // Her sound stops: she is reconnecting.
    clearInterval(flowing)
    await wait(80)
    expect(call.getState().peersReconnecting).toEqual(['user-anna'])
    // She joins again: a new participant, silent at first, then her sound arrives.
    server.huddle = huddleOf([{ id: 'me-1', user: ME }, { id: 'anna-2', user: 'user-anna', tracks: [['t-a2', 'audio']] }])
    call.update(server.huddle)
    await settle()
    mid = 'r2'
    packets = 0
    await wait(20)
    expect(call.getState().peersReconnecting).toEqual(['user-anna'])
    packets = 4
    await wait(20)
    expect(call.getState().peersReconnecting).toEqual([])
    // Silent again, then she leaves: nobody is reconnecting.
    await wait(80)
    expect(call.getState().peersReconnecting).toEqual(['user-anna'])
    server.huddle = huddleOf([{ id: 'me-1', user: ME }])
    call.update(server.huddle)
    await wait(20)
    expect(call.getState().peersReconnecting).toEqual([])
    await call.leave()
  })

  test("the person's own lost link is not the others reconnecting", async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const call = new HuddleCall({ api, platform, conversationId: 'conversation-1', userId: ME, heartbeatMs: 1_000_000, statsMs: 5, qualityMs: 1_000_000, retryMs: 1, restartMs: 1_000, restartWindowMs: 1_000, stallMs: 1_000_000, peerStallMs: 30 })
    await call.start()
    server.huddle = huddleOf([{ id: 'me-1', user: ME }, { id: 'anna', user: 'user-anna', tracks: [['t-a', 'audio']] }])
    call.update(server.huddle)
    await settle()
    const pc = FakePeer.made[0]
    pc.stats = () => [{ id: 'in', type: 'inbound-rtp', kind: 'audio', mid: 'r1', packetsReceived: 10 }]
    pc.connectionState = 'disconnected'
    pc.emit('connectionstatechange')
    await new Promise((resolve) => setTimeout(resolve, 80))
    expect(call.getState()).toMatchObject({ status: 'reconnecting', peersReconnecting: [] })
    await call.leave()
  })

  test('a restart that does not get through is tried again, then the call joins again', async () => {
    const { call, server, peer } = start()
    await call.start()
    const first = peer()
    server.failRestart = new Error('offline')
    server.calls.length = 0
    first.connectionState = 'failed'
    first.emit('connectionstatechange')
    await new Promise((resolve) => setTimeout(resolve, 100))
    await settle()
    expect(server.calls.filter((entry) => entry.startsWith('restart')).length).toBeGreaterThanOrEqual(2)
    expect(first.log).toContain('local rollback')
    expect(first.closed).toBe(true)
    expect(server.calls).toContain('join')
    expect(call.getState()).toMatchObject({ status: 'connected', participantId: 'me-2' })
  })

  test('a weak link pauses the others\' video and brings it back when stable', async () => {
    const { call, server, peer } = start({ video: true, qualityMs: 5 })
    await call.start()
    server.huddle = huddleOf([{ id: 'me-1', user: ME }, { id: 'anna', user: 'user-anna', tracks: [['t-a', 'audio'], ['t-v', 'video']] }])
    call.update(server.huddle)
    await settle()
    expect(server.calls.slice(-2)).toEqual(['subscribe anna:audio,anna:video', 'renegotiate client answer'])
    const pc = peer()
    // Each window: Anna's audio arrives, but a fifth of the video is lost.
    let n = 0
    let videoLost = 20
    pc.stats = () => {
      n += 1
      return [
        { id: 'pair', type: 'candidate-pair', nominated: true, state: 'succeeded', currentRoundTripTime: 0.05 },
        { id: 'a', type: 'inbound-rtp', kind: 'audio', mid: 'r1', packetsReceived: 50 * n, packetsLost: 0, totalSamplesReceived: 96_000 * n, concealedSamples: 0, jitterBufferDelay: 0.04 * 50 * n, jitterBufferEmittedCount: 50 * n, jitter: 0.004 },
        { id: 'v', type: 'inbound-rtp', kind: 'video', mid: 'r2', packetsReceived: 80 * n, packetsLost: videoLost * n },
      ]
    }
    await new Promise((resolve) => setTimeout(resolve, 40))
    await settle()
    expect(call.getState()).toMatchObject({ weak: true, videoPaused: true })
    expect(call.getState().quality.anna.level).toBe('good')
    expect(server.calls).toContain('unsubscribe r2')
    expect(weakNotice(call.getState(), true)).toBe('Your connection is weak. Video is paused to keep the audio clear.')
    // Stable again: no longer weak; the video waits, and the person can ask for it at once.
    videoLost = 0
    await new Promise((resolve) => setTimeout(resolve, 40))
    expect(call.getState()).toMatchObject({ weak: false, videoPaused: true })
    call.setVideo(false)
    call.setVideo(true)
    await settle()
    expect(call.getState().videoPaused).toBe(false)
    expect(server.calls.at(-2)).toBe('subscribe anna:video')
    await call.leave()
  })

  test('a join on another device ends this one; a removal by the server ends it too', async () => {
    const first = start()
    await first.call.start()
    first.call.update(huddleOf([{ id: 'me-other-device', user: ME }]))
    expect(first.call.getState()).toMatchObject({ status: 'ended', end: 'replaced' })
    expect(first.tracks[0].stopped).toBe(true)
    expect(first.peer().closed).toBe(true)

    const second = start()
    await second.call.start()
    second.call.update(huddleOf([{ id: 'anna', user: 'user-anna' }]))
    expect(second.call.getState()).toMatchObject({ status: 'ended', end: 'removed' })
  })

  test('leave stops everything and tells the server once', async () => {
    const { call, server, tracks, peer } = start()
    await call.start()
    await call.leave()
    await call.leave()
    expect(server.calls.filter((entry) => entry.startsWith('leave'))).toEqual(['leave me-1'])
    expect(tracks[0].stopped).toBe(true)
    expect(peer().closed).toBe(true)
    expect(call.getState()).toMatchObject({ status: 'ended', end: 'left', notice: null })
  })

  test('a join that fails says why', async () => {
    const { call, server } = start()
    server.failJoin = new Error('This huddle has the most people a huddle can hold.')
    await call.start()
    expect(call.getState()).toMatchObject({ status: 'ended', end: 'failed', notice: 'This huddle has the most people a huddle can hold.' })
  })
})

describe('link quality', () => {
  test('MOS: a clean link is good, lost audio and delay make it fair, then poor', () => {
    expect(qualityOf(20, 40, 0, 2).level).toBe('good')
    expect(mosOf(20, 40, 0)).toBeGreaterThan(4.3)
    expect(qualityOf(100, 100, 5, 30).level).toBe('fair')
    expect(qualityOf(200, 150, 15, 60).level).toBe('poor')
    expect(qualityOf(900, 400, 0, 10).level).toBe('poor')
  })

  test('the SFU answer gets Opus DTX and in-band FEC; other codecs and present options stay', () => {
    const answer = 'm=audio 9 UDP/TLS/RTP/SAVPF 111 0\r\na=rtpmap:111 opus/48000/2\r\na=fmtp:111 minptime=10;useinbandfec=1\r\na=rtpmap:0 PCMU/8000\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\na=fmtp:96 profile-id=0\r\n'
    const munged = withOpusOptions(answer)
    expect(munged).toContain('a=fmtp:111 minptime=10;useinbandfec=1;usedtx=1\r\n')
    expect(munged).toContain('a=fmtp:96 profile-id=0\r\n')
    expect(withOpusOptions(munged)).toBe(munged)
    expect(withOpusOptions('v=0\r\n')).toBe('v=0\r\n')
  })
})

describe('the huddle store', () => {
  const started = (by: string, participants = [{ id: 'anna', user: by }]) => ({ type: 'huddle.updated' as const, huddle: { ...huddleOf(participants), started_by: by } })

  const ring = (ringing: boolean, member: boolean) => ({ huddle_id: 'huddle-1', conversation_id: 'conversation-1', from_user_id: 'user-anna', ringing, ring_until: new Date(Date.now() + 30_000).toISOString(), member })

  test('events keep the list of live huddles and of the rings', () => {
    const list = { enabled: true, items: [huddleOf([])], rings: [] }
    const updated = withHuddleEvent(list, started('user-anna'))
    expect(updated.items).toHaveLength(1)
    expect(updated.items[0].participants).toHaveLength(1)
    const rung = withHuddleEvent(updated, { type: 'huddle.ring', ring: ring(true, true) })
    expect(rung.rings).toHaveLength(1)
    expect(ringsNow(rung.rings[0])).toBe(true)
    expect(ringsNow(rung.rings[0], Date.now() + 31_000)).toBe(false)
    // a second ring of the same huddle replaces the first; an answer on another device, a decline or a timeout ends it
    expect(withHuddleEvent(rung, { type: 'huddle.ring', ring: ring(true, true) }).rings).toHaveLength(1)
    for (const reason of ['answered', 'declined', 'timeout', 'ended']) expect(withHuddleEvent(rung, { type: 'huddle.ring_ended', huddle_id: 'huddle-1', reason }).rings).toEqual([])
    // the end of the huddle ends its ring too
    expect(withHuddleEvent(rung, { type: 'huddle.ended', huddle_id: 'huddle-1', conversation_id: 'conversation-1' })).toEqual({ enabled: true, items: [], rings: [] })
    expect(withHuddleEvent(rung, { type: 'huddle.declined', huddle_id: 'huddle-1', user_id: 'user-ben' })).toBe(rung)
  })

  test('a person from outside the conversation keeps a quiet card after the ring: it is their way in', () => {
    const list = { enabled: true, items: [], rings: [ring(true, false)] }
    const after = withHuddleEvent(list, { type: 'huddle.ring_ended', huddle_id: 'huddle-1', reason: 'timeout' })
    expect(after.rings).toHaveLength(1)
    expect(after.rings[0].ringing).toBe(false)
    expect(withHuddleEvent(list, { type: 'huddle.ring_ended', huddle_id: 'huddle-1', reason: 'declined' }).rings).toEqual([])
  })

  test('a call by invitation joins that huddle by its id, also after a reconnect', async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const store = createHuddleStore({ platform, api: () => api })
    await store.join('w', 'conversation-1', ME, 'huddle-1')
    expect(server.calls[0]).toBe('join huddle-1')
    await store.leave()
  })

  test('one call at a time: a join of another conversation leaves the first', async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const store = createHuddleStore({ platform, api: () => api })
    store.invite({ workspaceId: 'w', conversationId: 'conversation-1' })
    await store.join('w', 'conversation-1', ME)
    expect(store.getSnapshot().invite).toBeNull()
    expect(store.isIn('w', 'conversation-1')).toBe(true)
    await store.join('w', 'conversation-1', ME)
    expect(server.calls.filter((entry) => entry === 'join')).toHaveLength(1)
    await store.join('w', 'conversation-2', ME)
    expect(server.calls.filter((entry) => entry.startsWith('leave'))).toEqual(['leave me-1'])
    expect(store.isIn('w', 'conversation-1')).toBe(false)
    expect(store.isIn('w', 'conversation-2')).toBe(true)
    // the call of this app follows the socket's events, and an ended huddle voids its invitation
    store.invite({ workspaceId: 'w', conversationId: 'conversation-9' })
    store.sawEvent('w', { type: 'huddle.ended', huddle_id: 'other', conversation_id: 'conversation-9' })
    expect(store.getSnapshot().invite).toBeNull()
    await store.leave()
    expect(store.getSnapshot().active).toBeNull()
  })

  test('the caller hears the ringback until the called person answers, and a chirp when they do', async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const played: string[] = []
    const store = createHuddleStore({ platform, api: () => api, locale: () => 'de-DE', ringback: { play: (cue, pattern) => played.push(`${cue} ${pattern.frequencies.join('+')}`), stop: () => played.push('stop') } })
    const until = new Date(Date.now() + 30_000).toISOString()
    server.huddle = { ...huddleOf([]), invites: [{ user_id: 'user-rachel', invited_by: ME, state: 'ringing', ring_until: until, rung: false, busy: false }] }
    await store.join('w', 'conversation-1', ME)
    expect(played).toEqual(['ringback 425'])
    expect(store.getSnapshot().outgoing?.phase).toBe('calling')
    // her device took the ring: "Ringing", the tone goes on
    const huddle = store.getSnapshot().active!.state.huddle!
    store.sawEvent('w', { type: 'huddle.updated', huddle: { ...huddle, invites: [{ ...huddle.invites[0], rung: true }] } })
    expect(store.getSnapshot().outgoing?.phase).toBe('ringing')
    expect(played).toEqual(['ringback 425'])
    // she answers: the tone stops, a chirp, "Connecting…" until her sound is there
    const answered = { ...huddle, invites: [{ ...huddle.invites[0], state: 'joined' as const }], participants: [...huddle.participants, { id: 'p-rachel', user_id: 'user-rachel', joined_at: new Date().toISOString(), muted: false, agent: false, tracks: [] }] }
    store.sawEvent('w', { type: 'huddle.updated', huddle: answered })
    expect(played).toEqual(['ringback 425', 'stop', 'connected 425'])
    expect(store.getSnapshot().outgoing?.phase).toBe('connecting')
    store.sawEvent('w', { type: 'huddle.updated', huddle: { ...answered, participants: answered.participants.map((p) => (p.id === 'p-rachel' ? { ...p, tracks: [{ id: 't1', kind: 'audio' as const }] } : p)) } })
    expect(store.getSnapshot().outgoing).toBeNull()
    expect(played).toHaveLength(3)
    await store.leave()
  })

  test('a decline ends the ringback with the busy beeps; a cancel stops it at the click', async () => {
    FakePeer.made = []
    const { server, api } = fakeServer()
    const { platform } = fakePlatform()
    const played: string[] = []
    const store = createHuddleStore({ platform, api: () => api, ringback: { play: (cue) => played.push(cue), stop: () => played.push('stop') } })
    const invite = { user_id: 'user-rachel', invited_by: ME, state: 'ringing' as const, ring_until: new Date(Date.now() + 30_000).toISOString(), rung: true, busy: false }
    server.huddle = { ...huddleOf([]), invites: [invite] }
    await store.join('w', 'conversation-1', ME)
    const huddle = store.getSnapshot().active!.state.huddle!
    store.sawEvent('w', { type: 'huddle.updated', huddle: { ...huddle, invites: [{ ...invite, state: 'declined' }] } })
    expect(played).toEqual(['ringback', 'stop', 'ended'])
    expect(store.getSnapshot().outgoing?.phase).toBe('declined')
    await store.leave()
    expect(played).toHaveLength(3)

    played.length = 0
    server.huddle = { ...huddleOf([]), invites: [invite] }
    await store.join('w', 'conversation-1', ME)
    expect(played).toEqual(['ringback'])
    const leaving = store.leave()
    expect(played).toEqual(['ringback', 'stop'])
    expect(store.getSnapshot().outgoing).toBeNull()
    await leaving
    expect(server.calls.filter((entry) => entry.startsWith('leave'))).toHaveLength(2)
  })
})
