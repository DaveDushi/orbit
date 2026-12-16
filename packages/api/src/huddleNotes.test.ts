import { describe, expect, test } from 'bun:test'
import { actionItemsOf, huddleNotesIdOf, outcomeOf, PieceQueue, pieceShouldEnd, QUEUE_MAX, SpeechMeter, type Piece, type SendOutcome } from './huddleNotes'

describe('pieces', () => {
  test('a piece ends in a pause after 10 s, and after 20 s in any case', () => {
    expect(pieceShouldEnd(5_000, 2_000)).toBe(false)
    expect(pieceShouldEnd(12_000, 300)).toBe(false)
    expect(pieceShouldEnd(12_000, 700)).toBe(true)
    expect(pieceShouldEnd(20_000, 0)).toBe(true)
  })

  test('a piece without enough speech is not sent', () => {
    const meter = new SpeechMeter()
    for (let i = 0; i < 30; i++) meter.add(0.01, 100)
    meter.add(0.5, 100)
    expect(meter.spoke).toBe(false)
    expect(meter.quietMs).toBe(0)
    for (let i = 0; i < 4; i++) meter.add(0.2, 100)
    expect(meter.spoke).toBe(true)
    meter.add(0.0, 100)
    expect(meter.quietMs).toBe(100)
  })
})

describe('the queue', () => {
  const piece = (n: number): Piece<number> => ({ audio: n, type: 'audio/webm', startedAt: n, endedAt: n + 1 })
  const flush = () => new Promise((resolve) => setTimeout(resolve, 0))

  test('sends in order, tries a busy server again and gives up a refused piece', async () => {
    const sent: number[] = []
    const dropped: number[] = []
    const answers: Record<number, SendOutcome[]> = { 1: ['retry', 'sent'], 2: ['drop'], 3: ['sent'] }
    const queue = new PieceQueue<number>(
      async (p) => {
        const outcome = answers[p.audio].shift()!
        if (outcome === 'sent') sent.push(p.audio)
        return outcome
      },
      async () => {},
      (p) => dropped.push(p.audio),
    )
    queue.push(piece(1))
    queue.push(piece(2))
    queue.push(piece(3))
    for (let i = 0; i < 10; i++) await flush()
    expect(sent).toEqual([1, 3])
    expect(dropped).toEqual([2])
  })

  test('a full queue pushes out the oldest piece, and stop empties it', async () => {
    let release: (() => void) | undefined
    const sent: number[] = []
    const dropped: number[] = []
    const queue = new PieceQueue<number>(
      async (p) => {
        await new Promise<void>((resolve) => (release = resolve))
        sent.push(p.audio)
        return p.audio === 3 ? 'stop' : 'sent'
      },
      async () => {},
      (p) => dropped.push(p.audio),
    )
    for (let n = 1; n <= QUEUE_MAX + 2; n++) queue.push(piece(n))
    expect(dropped).toEqual([2])
    release!()
    await flush()
    release!()
    await flush()
    expect(sent).toEqual([1, 3])
  })

  test('the answer status decides', () => {
    expect(outcomeOf(200)).toBe('sent')
    expect(outcomeOf(503)).toBe('retry')
    expect(outcomeOf(409)).toBe('stop')
    expect(outcomeOf(404)).toBe('stop')
    expect(outcomeOf(422)).toBe('drop')
  })
})

describe('notes messages', () => {
  const id = '01a27fc8-3879-756b-bb63-8a6a14eb462b'
  test('the notes id comes from the message link only', () => {
    expect(huddleNotesIdOf(`📝 **Huddle notes** · [Transcript](https://orbit.test/chat/huddle-notes/${id})\n\nok`)).toBe(id)
    expect(huddleNotesIdOf(`look at https://orbit.test/chat/huddle-notes/${id}`)).toBeNull()
  })

  test('action items are the lines of their section', () => {
    const summary = [
      '**Summary**: we ship.',
      '**Decisions**',
      '- Ship on Friday',
      '**Action items**',
      '- [ ] Write the release notes — Anna — due 2026-12-18',
      '- [ ] Check the invoices — unassigned',
      '**Open questions**',
      '- Do we migrate?',
    ].join('\n')
    expect(actionItemsOf(summary)).toEqual(['Write the release notes — Anna — due 2026-12-18', 'Check the invoices — unassigned'])
    expect(actionItemsOf('## Action items\n* one\n## Open questions\n* no')).toEqual(['one'])
  })
})
