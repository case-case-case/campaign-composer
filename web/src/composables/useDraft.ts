import { computed, onScopeDispose, reactive, ref, shallowReactive, shallowRef } from 'vue'
import {
  ApiError,
  approveCampaign,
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
import { canonical, same } from '../same'

/** How long typing has to stop before a save. */
const pause = 600

type Part = keyof Edit

const textFields = ['sms_body', 'email_subject', 'email_body'] as const

/** What is saved by itself, and where the server reports a problem with it. */
const reportedAs: Record<Part, string> = {
  rule: 'audience',
  channels: 'channels',
  sms_body: 'sms_body',
  email_subject: 'email_subject',
  email_body: 'email_body',
}
const parts = Object.keys(reportedAs) as Part[]

/** What can be changed on the page. The brief is only saved by a button. */
interface Form extends DraftText {
  brief: string
  rule: Rule | null
  channels: Channel[]
}

const formOf = (c: Campaign): Form => ({ brief: c.brief, rule: c.rule, channels: c.channels, ...c.draft })

/** Somebody else has changed or approved the campaign, and this is what we had on the page. */
export interface Conflict {
  message: string
  texts: { field: TextField | 'brief'; text: string }[]
  parts: ('rule' | 'channels')[]
}

/** A request that was sent, and how to see in the campaign that it has arrived. */
interface Doubt {
  arrived: (now: Campaign) => boolean
  /** Runs once it is known that the server has done it. */
  done: (now: Campaign) => void
}

/** How a change ended: `lost` is known not to have arrived, `unknown` may have. */
export type Result = 'done' | 'lost' | 'unknown' | 'conflict'

/** How saving ended. After `refused`, everything else is saved. */
export type Outcome = 'saved' | 'refused' | 'failed' | 'conflict'

export type Draft = ReturnType<typeof useDraft>

/**
 * Holds one campaign and saves what the marketer changes, one request at a time.
 *
 * Three things are kept apart: `form` is what is on the screen, `saved` is the
 * part of it that the server has confirmed, and `campaign` with `review` is the
 * last answer of the server. What isn't saved follows from the first two. The
 * server decides what is valid, and nothing that was typed is ever thrown away
 * without being shown.
 */
export function useDraft(id: string) {
  const campaign = shallowRef<Campaign | null>(null)
  const review = shallowRef<Review | null>(null)
  const form = shallowReactive<Form>({ brief: '', rule: null, channels: [], sms_body: '', email_subject: '', email_body: '' })
  const saved = shallowReactive<Form>({ ...form })

  /** What the server has refused. It counts only until that part is changed again. */
  const refusals = shallowRef<Partial<Record<Part, { value: unknown; message: string }>>>({})
  const failure = ref('') // why the last save got no usable answer
  /** The server may have done something that we don't know of. */
  const unsure = ref(false)
  let doubts: Doubt[] = []

  const loadError = shallowRef<{ message: string; missing: boolean } | null>(null)
  const conflict = shallowRef<Conflict | null>(null)
  /** Whether somebody may have changed this by hand since it was generated here. */
  const edited = reactive({ audience: true, text: true })

  let timer: ReturnType<typeof setTimeout> | undefined
  let request: Promise<Outcome> | null = null

  // What the marketer has chosen to leave behind must not be saved later.
  let gone = false
  onScopeDispose(() => {
    gone = true
    clearTimeout(timer)
  })

  /* What follows from the states -------------------------------------------- */

  const isOpen = (part: Part) => canonical(form[part]) !== canonical(saved[part])

  const refused = computed(() => {
    const now: Partial<Record<Part, string>> = {}
    for (const part of parts) {
      const refusal = refusals.value[part]
      if (refusal && isOpen(part) && canonical(refusal.value) === canonical(form[part])) now[part] = refusal.message
    }
    return now
  })

  /** What has to be sent. */
  const changes = computed(
    () => Object.fromEntries(parts.filter((p) => isOpen(p) && !(p in refused.value)).map((p) => [p, form[p]])) as Edit,
  )
  const hasChanges = () => Object.keys(changes.value).length > 0
  const briefChanged = computed(() => campaign.value !== null && !same(form.brief, campaign.value.brief))

  const saveState = computed(() => {
    if (failure.value) return 'failed'
    if (unsure.value || hasChanges()) return 'saving'
    return Object.keys(refused.value).length > 0 ? 'refused' : 'saved'
  })

  /** Whether the review is about what is on the screen, or will be soon. */
  function stateOf(part: Part): 'saved' | 'saving' | 'unsaved' {
    if (!isOpen(part)) return 'saved'
    return part in refused.value || failure.value ? 'unsaved' : 'saving'
  }

  /* What the server says ---------------------------------------------------- */

  function accept(answer: CampaignAnswer) {
    campaign.value = answer.campaign
    review.value = answer.review
  }

  /** Puts the campaign on the screen. A brief that is being typed stays there. */
  function show(answer: CampaignAnswer) {
    const typing = briefChanged.value && answer.campaign.status === 'draft'
    const { brief } = form
    clearTimeout(timer)
    timer = undefined
    accept(answer)
    Object.assign(form, formOf(answer.campaign))
    Object.assign(saved, form)
    if (typing) form.brief = brief
    refusals.value = {}
    edited.audience = edited.text = true
  }

  /** What is on the screen and neither saved nor in the campaign as it is now. */
  function lostTo(now: Campaign): Omit<Conflict, 'message'> {
    const theirs = formOf(now)
    const lost = parts.filter((part) => isOpen(part) && !same(form[part], theirs[part]))
    const texts: Conflict['texts'] = textFields.filter((f) => lost.includes(f)).map((field) => ({ field, text: form[field] }))
    if (now.status === 'approved' && briefChanged.value) texts.unshift({ field: 'brief', text: form.brief })
    return { texts, parts: (['rule', 'channels'] as const).filter((part) => lost.includes(part)) }
  }

  /**
   * Compares the campaign with what we know. It is the same, or has what we have
   * sent, or was changed by somebody else. Then it is shown as it is now, and
   * what we had is set aside.
   */
  function compare(answer: CampaignAnswer, quiet = false): 'same' | 'changed' | Doubt {
    const [now, before] = [answer.campaign, campaign.value]
    unsure.value = false
    failure.value = ''
    loadError.value = null
    if (before && now.revision === before.revision && now.status === before.status) {
      accept(answer)
      return 'same'
    }
    const ours = doubts.findLast((doubt) => doubt.arrived(now))
    doubts = []
    if (ours) {
      accept(answer)
      ours.done(now)
      return ours
    }
    if (before) {
      const lost = lostTo(now)
      if (!quiet || lost.texts.length + lost.parts.length > 0) {
        conflict.value = {
          message: now.status === 'approved' ? 'Kampanya başka bir yerde onaylandı' : 'Kampanya başka bir yerde değiştirildi',
          texts: [...(conflict.value?.texts ?? []), ...lost.texts],
          parts: [...new Set([...(conflict.value?.parts ?? []), ...lost.parts])],
        }
      }
    }
    show(answer)
    return 'changed'
  }

  /**
   * Loads the campaign. If that fails, the screen may be out of date. `quiet` is
   * for the end of a generation, where a change isn't news.
   */
  async function load({ quiet = false } = {}): Promise<boolean> {
    try {
      compare(await getCampaign(id), quiet)
    } catch (error) {
      loadError.value = { message: messageOf(error), missing: error instanceof ApiError && error.status === 404 }
      return false
    }
    if (hasChanges()) plan()
    return true
  }

  /* Sending ----------------------------------------------------------------- */

  /**
   * Sends a change. Without an answer only the campaign can tell whether it has
   * arrived, so that is what we ask next. A refusal of the server is thrown.
   */
  async function change(send: () => Promise<CampaignAnswer>, doubt: Doubt): Promise<Result> {
    try {
      const answer = await send()
      doubts = []
      accept(answer)
      doubt.done(answer.campaign)
      return 'done'
    } catch (error) {
      // A server that breaks can have saved it before.
      if (error instanceof ApiError && error.status < 500 && error.status !== 409) throw error
      doubts.push(doubt)
      const found = await find()
      if (found === 'unknown') return 'unknown'
      if (found === 'changed') return 'conflict'
      return found === doubt ? 'done' : 'lost'
    }
  }

  async function find(): Promise<ReturnType<typeof compare> | 'unknown'> {
    unsure.value = true
    try {
      return compare(await getCampaign(id))
    } catch (error) {
      failure.value = messageOf(error)
      return 'unknown'
    }
  }

  /** Shows an edit at once and saves it when typing has stopped. */
  function save(edit: Edit) {
    Object.assign(form, edit)
    if (edit.rule || edit.channels) edited.audience = true
    if (textFields.some((field) => field in edit)) edited.text = true
    plan()
  }

  function plan() {
    clearTimeout(timer)
    timer = setTimeout(() => void next(), pause)
  }

  /** Sends what is open, unless a request is on its way: that one goes on with it. */
  function next(): Promise<Outcome> {
    if (gone) return Promise.resolve('failed')
    clearTimeout(timer)
    timer = undefined
    request ??= send().finally(() => {
      request = null
      if (!failure.value && !timer && hasChanges()) void next()
    })
    return request
  }

  async function send(): Promise<Outcome> {
    failure.value = ''
    if (unsure.value) {
      const found = await find()
      if (found === 'unknown') return 'failed'
      if (found === 'changed') return 'conflict'
    }
    const edit = { ...changes.value }
    const sent = Object.keys(edit) as Part[]
    if (sent.length === 0) return 'saved'
    const { revision } = campaign.value!
    try {
      const result = await change(() => saveCampaign(id, revision, edit), {
        arrived: (now) =>
          now.status === 'draft' && now.revision === revision + 1 && sent.every((part) => same(edit[part], formOf(now)[part])),
        // Compared with what was sent: the server may store it a little differently.
        done: () => void Object.assign(saved, edit),
      })
      if (result === 'conflict') return 'conflict'
      // With a new revision an earlier save of ours came late, and this one goes on.
      const stuck = result === 'lost' && campaign.value!.revision === revision && sent.some((part) => isOpen(part))
      if (stuck) failure.value = 'Sunucudan yanıt alınamadı.'
      return failure.value ? 'failed' : 'saved'
    } catch (error) {
      const problems = error instanceof ApiError ? error.problems : []
      const wrong = sent.flatMap((part) => {
        const problem = problems.find((p) => p.field === reportedAs[part])
        return problem ? [[part, { value: edit[part], message: problem.message }] as const] : []
      })
      refusals.value = { ...refusals.value, ...Object.fromEntries(wrong) }
      if (wrong.length > 0) return 'refused'
      failure.value = messageOf(error)
      return 'failed'
    }
  }

  /** Sends everything that isn't saved yet and waits for it. */
  async function flush(): Promise<Outcome> {
    while (request || unsure.value || failure.value || hasChanges()) {
      const outcome = await next()
      if (outcome === 'failed' || outcome === 'conflict') return outcome
    }
    return saveState.value === 'saved' ? 'saved' : 'refused'
  }

  /**
   * Saves the brief. The server clears the audience and all text for it, so what
   * it has refused before doesn't matter. `unsaved`: something else has to be
   * saved first, and the brief wasn't sent.
   */
  async function saveBrief(): Promise<Result | 'unsaved'> {
    const outcome = await flush()
    if (outcome === 'conflict') return 'conflict'
    if (outcome === 'failed') return 'unsaved'
    const { brief } = form
    const { revision } = campaign.value!
    return finish(
      await change(() => saveCampaign(id, revision, { brief }), {
        arrived: (now) => now.status === 'draft' && now.revision === revision + 1 && now.rule === null && same(brief, now.brief),
        done: (now) => {
          form.brief = now.brief
          show({ campaign: now, review: review.value! })
        },
      }),
    )
  }

  /** Approves this revision. The page has to have saved everything before. */
  async function approve(confirmed: string[]): Promise<Result> {
    const { revision } = campaign.value!
    return finish(
      await change(() => approveCampaign(id, revision, confirmed), {
        arrived: (now) => now.status === 'approved' && now.revision === revision,
        done: () => {},
      }),
    )
  }

  /** After a brief or an approval, nothing on the screen is certain any more. */
  function finish(result: Result): Result {
    if (result === 'unknown') loadError.value = { message: failure.value, missing: false }
    return result
  }

  return {
    id, campaign, review, form, edited,
    saveState, stateOf, refused, failure, unsure, briefChanged, loadError, conflict,
    load, save, flush, saveBrief, approve,
  }
}
