// The HTTP API, with the names that the server uses. Nothing here checks what the
// marketer writes: only the server does, and it says what is wrong in Turkish.

export type Channel = 'sms' | 'email'
export type TextField = 'sms_body' | 'email_subject' | 'email_body'
export type DraftText = Record<TextField, string>

/** Text is what was typed and isn't a whole number. The server refuses it. */
export type Whole = number | string

export type Condition =
  | { kind: 'city'; op: 'in' | 'not_in'; values: string[] }
  | { kind: 'event'; event: 'cart_add' | 'purchase'; did: boolean; within_days: Whole }
  | { kind: 'abandoned_cart'; within_days: Whole }
  | { kind: 'purchase_count'; op: 'gte' | 'lte'; value: Whole; within_days: Whole }
  | { kind: 'total_spent'; op: 'gte' | 'lte'; amount_try: Whole; within_days: Whole }
  | { kind: 'signed_up'; op: 'within' | 'before'; days: Whole }

/** No conditions means everyone. No audience yet is `null` instead of a rule. */
export interface Rule {
  conditions: Condition[]
}

export interface Campaign {
  id: string
  brief: string
  rule: Rule | null
  unsupported: string[]
  channels: Channel[]
  draft: DraftText
  revision: number
  status: 'draft' | 'approved'
  created_at: string
  approved_at: string | null
}

export type ListedCampaign = Omit<Campaign, 'rule' | 'unsupported' | 'draft'>

export interface Counts {
  matching: number
  sms: number
  email: number
}

export interface Problem {
  field: string
  code: string
  message: string
  length?: number
  limit?: number
}

export interface Confirmation {
  key: string
  message: string
}

export interface Sample extends DraftText {
  first_name: string
  city: string
}

export interface Review {
  counts: Counts
  description: string[]
  problems: Problem[]
  confirmations: Confirmation[]
  samples: Sample[]
  sms_parts: number
}

export interface CampaignAnswer {
  campaign: Campaign
  review: Review
}

export interface Meta {
  llm: string
  cities: string[]
  limits: { brief: number; sms: number; subject: number; email_body: number }
}

/** What a save can change. A field that isn't there stays as it is. */
export type Edit = Partial<DraftText> & { rule?: Rule; channels?: Channel[] }

/** The server has answered that something is wrong. The message is for the marketer. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly problems: Problem[] = [],
  ) {
    super(message)
  }
}

/** There was no answer, so we can't know whether the server has done it. */
export class Unreachable extends Error {
  constructor() {
    super('Sunucuya ulaşılamıyor.')
  }
}

/** How long to wait for an answer. Creating all messages takes about a second. */
const patience = 30_000

async function send(path: string, init: RequestInit): Promise<Response> {
  let response: Response
  try {
    response = await fetch(path, init)
  } catch (error) {
    if (init.signal?.aborted && !timedOut(init.signal)) throw error
    throw new Unreachable()
  }
  if (response.ok) return response
  const { error } = await response.json().catch(() => ({ error: null }))
  throw new ApiError(response.status, error?.message ?? 'Sunucu beklenmeyen bir yanıt verdi. Tekrar deneyin.', error?.problems)
}

const timedOut = (signal: AbortSignal) => signal.reason instanceof DOMException && signal.reason.name === 'TimeoutError'

const post = (body: object, method = 'POST'): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

async function call<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await send(path, { ...init, signal: AbortSignal.timeout(patience) })
  try {
    return (await response.json()) as T
  } catch {
    throw new Unreachable() // the connection broke in the middle of the answer
  }
}

const one = (id: string) => `/api/campaigns/${encodeURIComponent(id)}`

export const getMeta = () => call<Meta>('/api/meta')
export const listCampaigns = () => call<{ campaigns: ListedCampaign[] }>('/api/campaigns')
export const createCampaign = (brief: string) => call<CampaignAnswer>('/api/campaigns', post({ brief }))
export const getCampaign = (id: string) => call<CampaignAnswer>(one(id))
export const saveCampaign = (id: string, revision: number, edit: Edit | { brief: string }) =>
  call<CampaignAnswer>(one(id), post({ revision, ...edit }, 'PATCH'))
export const approveCampaign = (id: string, revision: number, confirmed: string[]) =>
  call<CampaignAnswer>(`${one(id)}/approve`, post({ revision, confirmed }))

/** What to generate: everything, or only the messages for the saved audience. */
export type Part = 'all' | 'messages'

/** Starts a generation. The answer is an event stream; see readEvents. */
export const openGeneration = (id: string, revision: number, part: Part, signal: AbortSignal) =>
  send(`${one(id)}/generate`, { ...post({ revision, part }), signal })

/** The words for the marketer, whatever went wrong. */
export function messageOf(error: unknown): string {
  if (error instanceof ApiError || error instanceof Unreachable) return error.message
  return 'Beklenmeyen bir sorun oluştu. Tekrar deneyin.'
}
