import { vi } from 'vitest'
import type { CampaignAnswer, Edit, Meta, Review } from '../api'

/** One request that the page has sent. */
export interface Call {
  method: string
  path: string
  body: Record<string, unknown>
  signal: AbortSignal | null | undefined
}

type Reply = (call: Call) => Response | Promise<Response>

export function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

export function apiError(status: number, code: string, message: string, more: object = {}): Response {
  return json({ error: { code, message, problems: [], missing_confirmations: [], ...more } }, status)
}

/** What fetch does when nobody answers. */
export function noConnection(): Promise<Response> {
  return Promise.reject(new TypeError('Failed to fetch'))
}

/** A server that has taken the request and never answers. */
export function noAnswer({ signal }: Call): Promise<Response> {
  return new Promise((_, reject) => signal?.addEventListener('abort', () => reject(signal.reason)))
}

/** An answer that the test gives later. */
export function later(): { reply: Reply; answer: (r: Response) => void; fail: () => void } {
  let answer!: (r: Response) => void
  let fail!: () => void
  const waiting = new Promise<Response>((resolve, reject) => {
    answer = resolve
    fail = () => reject(new TypeError('Failed to fetch'))
  })
  return { reply: () => waiting, answer, fail }
}

/** An open event stream that the test writes to. */
export function openStream() {
  const encoder = new TextEncoder()
  let control!: ReadableStreamDefaultController<Uint8Array>
  const body = new ReadableStream<Uint8Array>({ start: (c) => void (control = c) })
  const response = new Response(body, { headers: { 'Content-Type': 'text/event-stream' } })
  return {
    reply: (call: Call) => {
      call.signal?.addEventListener('abort', () => control.error(new DOMException('Aborted', 'AbortError')))
      return response
    },
    send: (name: string, data: unknown) => control.enqueue(encoder.encode(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`)),
    end: () => control.close(),
  }
}

/**
 * Stands in for the server at the level of fetch. It holds one campaign and
 * follows the same rules for the revision. `once` replaces the next answer of a
 * route, for example `PATCH`.
 */
export function fakeApi(start: CampaignAnswer) {
  const state = structuredClone(start)
  const calls: Call[] = []
  const next = new Map<string, Reply[]>()
  const meta: Meta = {
    llm: 'mock',
    cities: ['İstanbul', 'Ankara', 'İzmir'],
    limits: { brief: 2000, sms: 160, subject: 80, email_body: 5000 },
  }
  const api = {
    state,
    calls,
    meta,
    /** Changes the review after an edit, as the server would. */
    review: (_: CampaignAnswer): Partial<Review> => ({}),
    once: (route: string, reply: Reply) => void next.set(route, [...(next.get(route) ?? []), reply]),
    sent: (route: string) => calls.filter((c) => nameOf(c) === route),
    /** Does what was asked, but the answer gets lost on the way. */
    answerLost: (call: Call): Promise<Response> => {
      normal(call)
      return noConnection()
    },
  }

  const conflict = () => apiError(409, 'conflict', 'Kampanya bu arada değişti ya da onaylandı.')
  const answer = (more: object = {}) => json({ ...more, ...structuredClone(state) })

  function normal(call: Call): Response {
    const { campaign } = state
    switch (nameOf(call)) {
      case 'META':
        return json(meta)
      case 'LIST':
        return json({ campaigns: [campaign] })
      case 'CREATE':
        campaign.brief = String(call.body.brief)
        return answer()
      case 'GET':
        return answer()
      case 'MESSAGES': // trackingApi has some
        return json({ messages: [], page: 1, pages: 1, total: 0 })
      case 'PATCH': {
        const { revision, ...edit } = call.body as { revision: number; brief?: string } & Edit
        if (revision !== campaign.revision || campaign.status !== 'draft') return conflict()
        if (edit.brief !== undefined) {
          Object.assign(campaign, { brief: edit.brief, rule: null, unsupported: [] })
          campaign.draft = { sms_body: '', email_subject: '', email_body: '' }
        }
        if (edit.rule) campaign.rule = edit.rule
        if (edit.channels) campaign.channels = edit.channels
        for (const field of ['sms_body', 'email_subject', 'email_body'] as const) {
          const text = edit[field]
          if (text !== undefined) campaign.draft[field] = text.trim()
        }
        campaign.revision++
        Object.assign(state.review, api.review(state))
        return answer()
      }
      case 'APPROVE':
        if (call.body.revision !== campaign.revision) return conflict()
        campaign.status = 'approved'
        campaign.approved_at = '2026-12-30T08:00:00Z'
        return answer({ approval: { sms: state.review.counts.sms, email: state.review.counts.email } })
    }
    throw new Error(`the fake has no ${call.method} ${call.path}`)
  }

  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => {
    const call: Call = {
      method: init.method ?? 'GET',
      path,
      body: init.body ? JSON.parse(String(init.body)) : {},
      signal: init.signal,
    }
    calls.push(call)
    const reply = next.get(nameOf(call))?.shift()
    return reply ? reply(call) : normal(call)
  })
  return api
}

function nameOf({ method, path }: Call): string {
  if (path === '/api/meta') return 'META'
  if (path === '/api/campaigns') return method === 'POST' ? 'CREATE' : 'LIST'
  if (path.endsWith('/generate')) return 'GENERATE'
  if (path.endsWith('/approve')) return 'APPROVE'
  if (/\/messages(\?|$)/.test(path)) return 'MESSAGES'
  return method
}
