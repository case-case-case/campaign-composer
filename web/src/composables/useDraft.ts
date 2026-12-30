import { computed, reactive, ref, shallowReactive, shallowRef } from 'vue'
import {
  ApiError,
  getCampaign,
  messageOf,
  saveCampaign,
  type Campaign,
  type CampaignAnswer,
  type Channel,
  type DraftText,
  type Edit,
  type Review,
  type Rule,
  type TextField,
} from '../api'
import { normal } from '../format'

/** How long typing has to stop before a save. */
const pause = 600

const textFields = ['sms_body', 'email_subject', 'email_body'] as const

/** Where the server reports a problem with each part of an edit. */
const reportedAs: Record<keyof Edit, string> = {
  rule: 'audience',
  channels: 'channels',
  sms_body: 'sms_body',
  email_subject: 'email_subject',
  email_body: 'email_body',
}

/** What is on the screen. It can be ahead of the server. */
interface Form extends DraftText {
  rule: Rule | null
  channels: Channel[]
}

/** Somebody else has changed the campaign. The texts are what we couldn't save. */
export interface Conflict {
  message: string
  texts: { field: TextField; text: string }[]
}

type Outcome = 'saved' | 'refused' | 'failed' | 'conflict'

export type Draft = ReturnType<typeof useDraft>

/**
 * Holds one campaign and saves what the marketer changes, one request at a time
 * and always with the newest revision. The server decides what is valid; this
 * only keeps track of what it has answered and what it hasn't seen yet.
 */
export function useDraft(id: string) {
  /** The last answer of the server. Both always belong together. */
  const campaign = shallowRef<Campaign | null>(null)
  const review = shallowRef<Review | null>(null)
  const form = shallowReactive<Form>({ rule: null, channels: [], sms_body: '', email_subject: '', email_body: '' })

  const waiting = shallowRef<Edit>({}) // changed, and not sent yet
  const onItsWay = shallowRef<Edit>({})
  const refused = shallowRef<Partial<Record<keyof Edit, string>>>({})
  const failure = ref('') // why the last save got no usable answer
  const loadError = shallowRef<{ message: string; missing: boolean } | null>(null)
  const conflict = shallowRef<Conflict | null>(null)
  /** Whether the marketer may have changed this since it was generated. */
  const edited = reactive({ audience: true, text: true })

  let timer: ReturnType<typeof setTimeout> | undefined
  let request: Promise<Outcome> | null = null

  /** Whether the review is about what is on the screen, or can be soon. */
  function stateOf(part: keyof Edit): 'saved' | 'saving' | 'unsaved' {
    if (part in refused.value) return 'unsaved'
    if (!(part in waiting.value) && !(part in onItsWay.value)) return 'saved'
    return failure.value ? 'unsaved' : 'saving'
  }
  const saveState = computed(() => {
    if (failure.value) return 'failed'
    if (Object.keys({ ...waiting.value, ...onItsWay.value }).length > 0) return 'saving'
    return Object.keys(refused.value).length > 0 ? 'refused' : 'saved'
  })

  /** Takes a new state of the campaign, but leaves the form alone. */
  function accept(answer: CampaignAnswer) {
    campaign.value = answer.campaign
    review.value = answer.review
  }

  /** Shows the state of the server, and forgets what wasn't saved. */
  function reset(answer: CampaignAnswer) {
    clearTimeout(timer)
    accept(answer)
    const { rule, channels, draft } = answer.campaign
    Object.assign(form, { rule, channels, ...draft })
    waiting.value = {}
    onItsWay.value = {}
    refused.value = {}
    failure.value = ''
    loadError.value = null
  }

  /** Loads the campaign. If that fails, what is on the screen may be out of date. */
  async function load(): Promise<boolean> {
    try {
      reset(await getCampaign(id))
      return true
    } catch (error) {
      loadError.value = { message: messageOf(error), missing: error instanceof ApiError && error.status === 404 }
      return false
    }
  }

  /** Shows an edit at once and saves it when typing has stopped. */
  function save(edit: Edit) {
    Object.assign(form, edit)
    waiting.value = { ...waiting.value, ...edit }
    refused.value = without(refused.value, edit)
    if (edit.rule || edit.channels) edited.audience = true
    if (textFields.some((field) => field in edit)) edited.text = true
    clearTimeout(timer)
    timer = setTimeout(() => {
      timer = undefined
      void next()
    }, pause)
  }

  /** Sends what is waiting, unless a request is on its way: that one goes on with it. */
  function next(): Promise<Outcome> {
    if (request) return request
    clearTimeout(timer)
    timer = undefined
    request = send().finally(() => {
      request = null
      if (!failure.value && !timer && Object.keys(waiting.value).length > 0) void next()
    })
    return request
  }

  async function send(): Promise<Outcome> {
    const edit = waiting.value
    if (Object.keys(edit).length === 0) return 'saved'
    onItsWay.value = edit
    waiting.value = {}
    failure.value = ''
    try {
      accept(await saveCampaign(id, campaign.value!.revision, edit))
      onItsWay.value = {}
      return 'saved'
    } catch (error) {
      const problems = error instanceof ApiError && error.status === 400 ? error.problems : []
      const wrong = Object.fromEntries(
        (Object.keys(edit) as (keyof Edit)[]).flatMap((part) => {
          const problem = problems.find((p) => p.field === reportedAs[part])
          return problem ? [[part, problem.message]] : []
        }),
      )
      if (error instanceof ApiError && error.status === 409) return await takeOver()

      // What was typed meanwhile wins over what we have just tried to save.
      const rest = without(edit, wrong)
      waiting.value = { ...rest, ...waiting.value }
      onItsWay.value = {}
      refused.value = { ...refused.value, ...without(wrong, waiting.value) }
      if (Object.keys(wrong).length > 0) return 'refused'
      failure.value = messageOf(error)
      return 'failed'
    }
  }

  /**
   * After a conflict: shows the campaign as it is now and keeps our text aside.
   * `brief` is the one that we tried to save, if it was that.
   */
  async function takeOver(brief?: string): Promise<Outcome> {
    const known = campaign.value!.revision
    let answer: CampaignAnswer
    try {
      answer = await getCampaign(id)
    } catch (error) {
      waiting.value = { ...onItsWay.value, ...waiting.value }
      onItsWay.value = {}
      if (Object.keys(waiting.value).length > 0) failure.value = messageOf(error)
      else loadError.value = { message: messageOf(error), missing: false }
      return 'failed'
    }
    const ours = Object.keys({ ...refused.value, ...onItsWay.value, ...waiting.value }) as (keyof Edit)[]
    const theirs: Form = { ...answer.campaign, ...answer.campaign.draft }
    const lost = ours.filter((part) => !same(form[part], theirs[part]))
    const texts = textFields.filter((field) => lost.includes(field)).map((field) => ({ field, text: form[field] }))
    reset(answer)
    // The one change since then can be our own save, whose answer got lost.
    const arrived = brief === undefined ? ours.length > 0 && lost.length === 0 : same(brief, answer.campaign.brief)
    if (arrived && answer.campaign.revision === known + 1) return 'saved'

    edited.audience = edited.text = true
    const message =
      answer.campaign.status === 'approved' ? 'Kampanya başka bir yerde onaylandı' : 'Kampanya başka bir yerde değiştirildi'
    conflict.value = { message, texts: [...(conflict.value?.texts ?? []), ...texts] }
    return 'conflict'
  }

  /** Sends everything that isn't saved yet and waits for it. False: something still isn't. */
  async function flush(): Promise<boolean> {
    while (request || Object.keys(waiting.value).length > 0) {
      const outcome = await next()
      if (outcome === 'failed' || outcome === 'conflict') return false
    }
    return saveState.value === 'saved'
  }

  /** Saves a new brief. The server clears the audience and all text for it. */
  async function saveBrief(brief: string): Promise<boolean> {
    if (!(await flush())) return false
    try {
      reset(await saveCampaign(id, campaign.value!.revision, { brief }))
      return true
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) return (await takeOver(brief)) === 'saved'
      throw error
    }
  }

  return {
    id, campaign, review, form, edited,
    saveState, stateOf, refused, failure, loadError, conflict,
    accept, load, save, flush, saveBrief, takeOver,
  }
}

function without<T extends object>(from: T, parts: object): T {
  return Object.fromEntries(Object.entries(from).filter(([name]) => !(name in parts))) as T
}

/** What the server does to a text isn't a change by somebody else. */
function same(ours: unknown, theirs: unknown): boolean {
  if (typeof ours === 'string') return normal(ours) === theirs
  return JSON.stringify(ours) === JSON.stringify(theirs)
}
