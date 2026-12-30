import { vi } from 'vitest'
import type { CampaignAnswer, Channel, ChannelTotals, Message, RecentError, Totals } from '../api'
import { finished } from './data'
import { fakeApi, json } from './fakeApi'

/** Stands in for EventSource, which jsdom doesn't have. The test plays the server. */
export class FakeEvents extends EventTarget {
  static opened: FakeEvents[] = []
  static get last(): FakeEvents {
    const last = FakeEvents.opened.at(-1)
    if (!last) throw new Error('no event stream was opened')
    return last
  }

  closed = false
  constructor(readonly url: string) {
    super()
    FakeEvents.opened.push(this)
  }
  close() {
    this.closed = true
  }
  send(totals: Totals) {
    if (this.closed) throw new Error('the page has closed this stream')
    this.dispatchEvent(new MessageEvent('totals', { data: JSON.stringify(totals) }))
  }
  /** Everything that ends a stream looks the same to the page. */
  fail() {
    if (!this.closed) this.dispatchEvent(new Event('error'))
  }
}

/** An approved campaign, as the sample brief gives it. */
export function approved(channels: Channel[] = ['sms', 'email']): CampaignAnswer {
  return finished(
    { status: 'approved', approved_at: '2026-12-30T08:00:00Z', channels },
    {
      counts: { matching: 332, sms: channels.includes('sms') ? 233 : 0, email: channels.includes('email') ? 287 : 0 },
      samples: [],
      sms_parts: 0,
    },
  )
}

const nothing: ChannelTotals = {
  pending: 0, retrying: 0, sending: 0, sent: 0, failed: 0, skipped: 0, unknown: 0, per_second: 0, paused_reason: '',
}

/** Totals in the middle of the sending, which add up to 233 and 287. */
export function sending(sms: Partial<ChannelTotals> = {}, email: Partial<ChannelTotals> = {}, errors: RecentError[] = []): Totals {
  return {
    completed: false,
    channels: {
      sms: { ...nothing, pending: 27, retrying: 6, sending: 34, sent: 171, skipped: 1, per_second: 34.2, ...sms },
      email: { ...nothing, pending: 48, retrying: 2, sending: 120, sent: 119, per_second: 23.8, ...email },
    },
    errors,
  }
}

export function completed(sms: Partial<ChannelTotals> = {}, email: Partial<ChannelTotals> = {}, errors: RecentError[] = []): Totals {
  return {
    completed: true,
    channels: { sms: { ...nothing, sent: 233, ...sms }, email: { ...nothing, sent: 287, ...email } },
    errors,
  }
}

export function message(n: number, more: Partial<Message> = {}): Message {
  return {
    id: `message-${n}`, user_id: n, first_name: 'Hasan', last_name: `Aslan ${n}`, channel: 'sms',
    recipient: `+90000000${String(n).padStart(4, '0')}`, state: 'pending', attempts: 0, last_error: null, sent_at: null,
    consent: true, ...more,
  }
}

/** The fake server with a recipient list. It has small pages. */
export function trackingApi(start = approved(), messages: Message[] = []) {
  FakeEvents.opened = []
  vi.stubGlobal('EventSource', FakeEvents)
  const api = fakeApi(start)
  const others = globalThis.fetch
  const size = 3
  const lists: string[] = []
  const consents: { path: string; body: unknown }[] = []
  const order: ('list' | 'consent')[] = [] // both kinds of requests, as they came in
  const next: Record<'list' | 'consent', (() => Response | Promise<Response>)[]> = { list: [], consent: [] }

  function list(query: URLSearchParams): Response {
    const [state, channel, page] = [query.get('state'), query.get('channel'), Number(query.get('page') ?? 1)]
    const chosen = messages.filter((m) => (!state || m.state === state) && (!channel || m.channel === channel))
    return json({
      messages: chosen.slice((page - 1) * size, page * size),
      page,
      pages: Math.max(1, Math.ceil(chosen.length / size)),
      total: chosen.length,
    })
  }

  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => {
    const url = new URL(path, 'http://localhost')
    if (url.pathname.endsWith('/messages')) {
      lists.push(url.search)
      order.push('list')
      return (next.list.shift() ?? (() => list(url.searchParams)))()
    }
    const person = /^\/api\/users\/(\d+)\/consents\/(\w+)$/.exec(url.pathname)
    if (person) {
      const body = JSON.parse(String(init.body)) as { granted: boolean }
      consents.push({ path, body })
      order.push('consent')
      const instead = next.consent.shift()
      if (instead) return instead()
      for (const m of messages) if (String(m.user_id) === person[1] && m.channel === person[2]) m.consent = body.granted
      return json(body)
    }
    return others(path, init)
  })
  return { ...api, messages, lists, consents, order, next }
}

/** Lets the time pass, and everything that waits for it. */
export const pass = (ms: number) => vi.advanceTimersByTimeAsync(ms)

export function showTab(state: 'visible' | 'hidden') {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state)
  document.dispatchEvent(new Event('visibilitychange'))
}
