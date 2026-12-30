// The HTTP API, with the names that the server uses. Nothing here checks what the
// marketer writes: only the server does, and it says what is wrong in Turkish.

/** The channels, in the order in which the pages show them. */
export const channelOrder = ['sms', 'email'] as const
export type Channel = (typeof channelOrder)[number]

export const textFields = ['sms_body', 'email_subject', 'email_body'] as const
export type TextField = (typeof textFields)[number]
export type DraftText<T = string> = Record<TextField, T>
export const noText: DraftText = { sms_body: '', email_subject: '', email_body: '' }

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
  /** How long the longest text gets. Missing for a channel that is off or reaches nobody. */
  lengths: Partial<DraftText<number>>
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

/** Gives up when `work` takes too long. Whatever isn't an answer means Unreachable. */
async function patiently<T>(work: (signal: AbortSignal) => Promise<T>, signal?: AbortSignal): Promise<T> {
  const tooLate = new AbortController()
  const timer = setTimeout(() => tooLate.abort(), patience)
  try {
    return await work(signal ? AbortSignal.any([signal, tooLate.signal]) : tooLate.signal)
  } catch (error) {
    if (error instanceof ApiError || signal?.aborted) throw error
    throw new Unreachable()
  } finally {
    clearTimeout(timer)
  }
}

async function send(path: string, init: RequestInit): Promise<Response> {
  const response = await fetch(path, init)
  if (response.ok) return response
  const { error } = await response.json().catch(() => ({ error: null }))
  throw new ApiError(response.status, error?.message ?? 'Sunucu beklenmeyen bir yanıt verdi. Tekrar deneyin.', error?.problems)
}

const post = (body: object, method = 'POST'): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

const call = <T>(path: string, init: RequestInit = {}): Promise<T> =>
  patiently(async (signal) => (await send(path, { ...init, signal })).json())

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
export type Scope = 'all' | 'messages'

/** Starts a generation. The answer is an event stream of any length; see readEvents. */
export const openGeneration = (id: string, revision: number, part: Scope, stop: AbortSignal) =>
  patiently((signal) => send(`${one(id)}/generate`, { ...post({ revision, part }), signal }), stop)

/** The words for the marketer, whatever went wrong. */
export function messageOf(error: unknown): string {
  if (error instanceof ApiError || error instanceof Unreachable) return error.message
  return 'Beklenmeyen bir sorun oluştu. Tekrar deneyin.'
}

/* Following an approved campaign --------------------------------------------- */

export type MessageState = 'pending' | 'sending' | 'sent' | 'failed' | 'skipped' | 'unknown'

/** How many messages of a channel are in each state. `retrying` is a part of `pending`. */
export interface ChannelTotals extends Record<MessageState, number> {
  retrying: number
  per_second: number
  paused_reason: string
}

export interface RecentError {
  channel: Channel
  reason: string
  count: number
}

/** The whole progress. Each one replaces the last one. */
export interface Totals {
  completed: boolean
  channels: Record<Channel, ChannelTotals>
  errors: RecentError[]
}

export interface Message {
  id: string
  user_id: number
  first_name: string
  last_name: string
  channel: Channel
  recipient: string
  state: MessageState
  attempts: number
  last_error: string | null
  sent_at: string | null
  /** Whether the person accepts this channel now, not at the approval. */
  consent: boolean
}

export interface MessagePage {
  messages: Message[]
  page: number
  pages: number
  total: number
}

/** Which messages to list. Empty means all of them. */
export interface MessageFilter {
  state: MessageState | ''
  channel: Channel | ''
  page: number
}

/** The filter as an address has it, without what isn't chosen. */
export const filterQuery = ({ state, channel, page }: MessageFilter): Record<string, string> => ({
  ...(state && { state }),
  ...(channel && { channel }),
  ...(page > 1 && { page: String(page) }),
})

/** The address of the live totals, for an EventSource. */
export const eventsOf = (id: string) => `${one(id)}/events`

export function listMessages(id: string, filter: MessageFilter): Promise<MessagePage> {
  const query = new URLSearchParams(filterQuery(filter)).toString()
  return call(`${one(id)}/messages${query && `?${query}`}`)
}

export const saveConsent = (user: number, channel: Channel, granted: boolean) =>
  call<{ granted: boolean }>(`/api/users/${user}/consents/${channel}`, post({ granted }, 'PUT'))
