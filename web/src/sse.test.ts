import { describe, expect, it, vi } from 'vitest'
import { readEvents } from './sse'

function stream(...chunks: Uint8Array[]): Response {
  return new Response(
    new ReadableStream({
      start(control) {
        for (const chunk of chunks) control.enqueue(chunk)
        control.close()
      },
    }),
  )
}

async function read(response: Response) {
  const events: [string, unknown][] = []
  await readEvents(response, (name, data) => events.push([name, data]))
  return events
}

describe('readEvents', () => {
  it('reads events that are split anywhere, also in the middle of "ş"', async () => {
    const bytes = new TextEncoder().encode(
      ':\n\nevent: content_delta\ndata: {"field":"sms_body","text":"alışveriş\\nİğne"}\n\n:\n\nevent: content_final\ndata: {"revision":3}\n\n',
    )
    const expected = [
      ['content_delta', { field: 'sms_body', text: 'alışveriş\nİğne' }],
      ['content_final', { revision: 3 }],
    ]
    for (let cut = 1; cut < bytes.length; cut++) {
      expect(await read(stream(bytes.slice(0, cut), bytes.slice(cut)))).toEqual(expected)
    }
    expect(await read(stream(...[...bytes].map((byte) => Uint8Array.of(byte))))).toEqual(expected)
  })

  it('drops an event that has no end', async () => {
    const bytes = new TextEncoder().encode('event: segment\ndata: {"revision":2}\n\nevent: content_final\ndata: {"revi')
    expect(await read(stream(bytes))).toEqual([['segment', { revision: 2 }]])
  })

  it('gives up on a stream that has gone silent', async () => {
    vi.useFakeTimers()
    const cancelled = vi.fn()
    const reading = readEvents(new Response(new ReadableStream({ cancel: cancelled })), () => {})
    const result = expect(reading).rejects.toThrow('silent')
    await vi.advanceTimersByTimeAsync(60_000)
    await result
    expect(cancelled).toHaveBeenCalled()
  })
})
