import { computed, onScopeDispose, reactive, ref, shallowReactive, shallowRef } from 'vue'
import {
  ApiError,
  approveCampaign,
  getCampaign,
  messageOf,
  noText,
  saveCampaign,
  textFields,
  type Campaign,
  type CampaignAnswer,
  type Edit,
  type Review,
  type TextField,
} from '../api'
import { cleared, compare, fields, formOf, type Field, type Form, type Sent } from '../compare'
import { canonical, same } from '../same'

/** How long typing has to stop before a save. */
const pause = 600

type Part = keyof Edit

/** What is saved by itself, and where the server reports a problem with it. */
const reportedAs: Record<Part, string> = {
  rule: 'audience',
  channels: 'channels',
  sms_body: 'sms_body',
  email_subject: 'email_subject',
  email_body: 'email_body',
}
const parts = Object.keys(reportedAs) as Part[]

/** Something on the page was changed by a campaign that we have loaded, and has to be seen. */
export interface Conflict {
  message: string
  details: string
  /** What somebody else has changed. */
  changed: Field[]
  /** What was typed and isn't on the page any more. */
  texts: { field: TextField | 'brief'; text: string }[]
  parts: ('rule' | 'channels')[]
}

const latest = 'Aşağıda kampanyanın son hali var.'
const frozen = 'Mesajlar sunucuda kayıtlı olan metinle oluşturuldu ve artık değiştirilemez.'
const notices = {
  changed: { message: 'Kampanya başka bir yerde değiştirildi', details: latest },
  /** Our own brief, after we had given up on it. */
  lateBrief: { message: 'Önceki isteğiniz geç de olsa uygulandı', details: 'Eski hedef kitle ve metinler onunla birlikte silindi.' },
  approved: { message: 'Kampanya başka bir yerde onaylandı', details: frozen },
  /** Only after an answer to our own approval. */
  ownApproval: { message: 'Kampanyayı onayladınız', details: frozen },
  /** An approval of ours got no answer, so this can be ours or somebody else's. */
  anApproval: { message: 'Kampanya onaylandı', details: frozen },
  /** The same, and something was typed since. */
  lateApproval: { message: 'Kampanya siz yazarken onaylandı', details: frozen },
}

/** What a generation of ours replaces, and the last revision that it has told us about. */
interface Generation {
  parts: Part[]
  revision: number
  made: ('audience' | 'text')[]
}

/** How a change ended. After `lost` the campaign doesn't have it, after `unknown` it may. */
export type Result = 'done' | 'lost' | 'unknown' | 'conflict'

/** How saving ended. After `refused`, everything else is saved. After `conflict` the page isn't what it was. */
export type Outcome = 'saved' | 'refused' | 'failed' | 'conflict'

export type Draft = ReturnType<typeof useDraft>

/**
 * Holds one campaign and saves what the marketer changes, one request at a time.
 *
 * Three things are kept apart: `form` is what is on the screen, `saved` is what
 * the server has confirmed of it, and `sent` are requests that got no answer.
 * `compare` puts them next to every campaign that is loaded. The server decides
 * what is valid, and nothing that was typed is thrown away without being shown.
 */
export function useDraft(id: string) {
  const campaign = shallowRef<Campaign | null>(null)
  const review = shallowRef<Review | null>(null)
  const form = shallowReactive<Form>({ brief: '', rule: null, channels: [], ...noText })
  const saved = shallowReactive<Form>({ ...form })

  /** What the server has refused. It counts only until that part is changed again. */
  const refusals = shallowRef<Partial<Record<Part, { value: unknown; message: string }>>>({})
  const failure = ref('') // why the last save got no usable answer
  /** The server may have done something that we don't know of. */
  const unsure = ref(false)
  /** Requests without an answer. Each can only arrive at the revision that it was sent for. */
  let sent: (Sent & { revision: number })[] = []
  let approvalSent = false
  let applyingBrief = false
  let generation: Generation | null = null

  const loadError = shallowRef<{ message: string; missing: boolean } | null>(null)
  const conflict = shallowRef<Conflict | null>(null)
  /** Whether somebody may have changed this by hand since it was generated here. */
  const edited = reactive({ audience: true, text: true })

  let timer: ReturnType<typeof setTimeout> | undefined
  let request: Promise<Outcome> | null = null

  // What the marketer has chosen to leave behind must not be saved later.
  // Every wait can be that long, so it is checked after each of them.
  let gone = false
  function stop() {
    gone = true
    clearTimeout(timer)
  }
  onScopeDispose(stop)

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
  const briefChanged = computed(() => !same(form.brief, saved.brief))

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

  /** Shows the campaign as it is, when there is nothing else to show. */
  function show(answer: CampaignAnswer) {
    accept(answer)
    Object.assign(form, formOf(answer.campaign))
    Object.assign(saved, form)
    refusals.value = {}
  }

  /** Takes a campaign that was just loaded, and says what that changes on the page. */
  function take(answer: CampaignAnswer) {
    const now = answer.campaign
    const before = campaign.value
    const replaced = generation
    unsure.value = false
    failure.value = ''
    loadError.value = null
    generation = null
    if (!before) return show(answer)
    accept(answer)
    if (now.revision === before.revision && now.status === before.status) return

    const approved = now.status === 'approved'
    const known = { saved: { ...saved }, typed: { ...form }, sent, generated: replaced?.parts ?? [] }
    const found = compare(known, formOf(now), approved)
    Object.assign(form, found.form)
    Object.assign(saved, found.saved)

    const made = replaced?.revision === now.revision ? replaced.made : []
    const isNew = (part: Part) => !same(formOf(now)[part], known.saved[part])
    if (made.includes('audience')) edited.audience = false
    else if (isNew('rule') || isNew('channels')) edited.audience = true
    if (made.includes('text')) edited.text = false
    else if (textFields.some(isNew)) edited.text = true

    // The page has said that a brief of ours wasn't applied, and now the audience is gone.
    const newBrief = !same(saved.brief, known.saved.brief)
    const lateBrief = newBrief && sent.some(({ values }) => same(values.brief, saved.brief))
    const unannounced = newBrief && !applyingBrief && (lateBrief || known.saved.rule !== null)
    const isLost = (field: Field) => found.lost.includes(field)
    const texts = [
      ...(conflict.value?.texts ?? []),
      ...(['brief', ...textFields] as const).filter(isLost).map((field) => ({ field, text: known.typed[field] })),
    ]
    if (approved) {
      const notice = !approvalSent ? 'approved' : found.lost.length > 0 ? 'lateApproval' : 'anApproval'
      freeze(notice, texts, (['rule', 'channels'] as const).filter(isLost))
    } else if (found.lost.length > 0 || found.theirs.length > 0 || unannounced) {
      const notice = found.theirs.length === 0 && lateBrief ? 'lateBrief' : 'changed'
      conflict.value = {
        ...notices[notice],
        changed: notice === 'changed' ? fields.filter((f) => found.theirs.includes(f) || conflict.value?.changed.includes(f)) : [],
        texts,
        parts: (['rule', 'channels'] as const).filter((part) => isLost(part) || conflict.value?.parts.includes(part)),
      }
    }
    sent = sent.filter((s) => s.revision >= now.revision)
    if (now.revision > before.revision) approvalSent = false
  }

  /**
   * The campaign is approved, so an older notice about the draft isn't true any
   * more. Only texts are left of it, and only those that weren't approved.
   */
  function freeze(notice: 'approved' | 'ownApproval' | 'anApproval' | 'lateApproval', typed: Conflict['texts'], parts: Conflict['parts']) {
    const approved = formOf(campaign.value!)
    const texts = typed.filter(({ field, text }) => !same(text, approved[field]))
    conflict.value = texts.length + parts.length > 0 ? { ...notices[notice], changed: [], texts, parts } : null
  }

  /** Whether there is another notice than before. One that was closed meanwhile is none. */
  const hasNewConflict = (seen: Conflict | null) => conflict.value !== null && conflict.value !== seen

  /** Loads the campaign. If that fails, the screen may be out of date. */
  async function load(): Promise<boolean> {
    try {
      take(await getCampaign(id))
    } catch (error) {
      loadError.value = { message: messageOf(error), missing: error instanceof ApiError && error.status === 404 }
      return false
    }
    goOn()
    return true
  }

  /** Saves what has turned out to be open, after something else than a save. */
  function goOn() {
    if (hasChanges()) plan()
  }

  /* Generating --------------------------------------------------------------- */

  /**
   * A generation of ours starts. The marketer has agreed to lose what is open in
   * these parts, and what is loaded next is what it has written.
   */
  function giveUp(what: Part[]) {
    for (const part of what) Object.assign(form, { [part]: saved[part] })
    generation = { parts: what, revision: campaign.value!.revision, made: [] }
  }

  /** The generation has saved something. */
  function generated(what: 'audience' | 'text', revision: number) {
    if (generation) generation = { ...generation, revision, made: [...generation.made, what] }
  }

  /* Sending ----------------------------------------------------------------- */

  /**
   * Sends a change. Without an answer only the campaign can tell whether it has
   * arrived, so that is what we ask next. A refusal of the server is thrown.
   */
  async function change(
    request: () => Promise<CampaignAnswer>,
    on: { answer: (answer: CampaignAnswer) => void; silence: () => void; arrived: () => boolean },
  ): Promise<Result> {
    const seen = conflict.value
    try {
      const answer = await request()
      sent = []
      approvalSent = false
      accept(answer)
      on.answer(answer)
      return 'done'
    } catch (error) {
      const isConflict = error instanceof ApiError && error.status === 409
      // A server that breaks can have saved it before.
      if (error instanceof ApiError && error.status < 500 && !isConflict) throw error
      if (!isConflict) on.silence()
      if (!(await find())) return 'unknown'
      if (hasNewConflict(seen)) return 'conflict'
      return on.arrived() ? 'done' : 'lost'
    }
  }

  /** Finds out what has happened, if the campaign can be loaded. */
  async function find(): Promise<boolean> {
    unsure.value = true
    try {
      take(await getCampaign(id))
      return true
    } catch (error) {
      failure.value = messageOf(error)
      return false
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
    const seen = conflict.value
    failure.value = ''
    // With nothing to send, a text was typed back, and an earlier save can still
    // have replaced it on the server.
    if ((unsure.value || (sent.length > 0 && !hasChanges())) && !(await find())) return 'failed'
    if (gone) return 'failed'
    if (hasNewConflict(seen) || isApproved()) return 'conflict'

    const edit = { ...changes.value }
    const names = Object.keys(edit) as Part[]
    if (names.length === 0) return 'saved'
    const { revision } = campaign.value!
    try {
      const result = await change(() => saveCampaign(id, revision, edit), {
        // As it was typed: the server may store it a little differently.
        answer: () => Object.assign(saved, edit),
        silence: () => sent.push({ revision, values: edit }),
        arrived: () => !names.some(isOpen),
      })
      if (result === 'conflict' || isApproved()) return 'conflict'
      // With another revision there was an answer, and the save can simply go on.
      if (result === 'lost' && campaign.value!.revision === revision) failure.value = 'Sunucudan yanıt alınamadı.'
      return failure.value ? 'failed' : 'saved'
    } catch (error) {
      const problems = error instanceof ApiError ? error.problems : []
      const wrong = names.flatMap((part) => {
        const problem = problems.find((p) => p.field === reportedAs[part])
        return problem ? [[part, { value: edit[part], message: problem.message }] as const] : []
      })
      refusals.value = { ...refusals.value, ...Object.fromEntries(wrong) }
      if (wrong.length > 0) return 'refused'
      failure.value = messageOf(error)
      return 'failed'
    }
  }

  const isApproved = () => campaign.value?.status === 'approved'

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
    if (outcome === 'failed' || gone) return 'unsaved'
    const { brief } = form
    const { revision } = campaign.value!
    applyingBrief = true
    try {
      return finish(
        await change(() => saveCampaign(id, revision, { brief }), {
          answer: show,
          silence: () => sent.push({ revision, values: { ...cleared, brief }, over: { ...form } }),
          arrived: () => same(saved.brief, brief),
        }),
      )
    } finally {
      applyingBrief = false
    }
  }

  /** Approves this revision. The page has to have saved everything before. */
  async function approve(confirmed: string[]): Promise<Result> {
    const { revision } = campaign.value!
    return finish(
      await change(() => approveCampaign(id, revision, confirmed), {
        answer: () => freeze('ownApproval', conflict.value?.texts ?? [], []),
        silence: () => (approvalSent = true),
        arrived: isApproved,
      }),
    )
  }

  /** After a brief or an approval, nothing on the screen is certain any more. */
  function finish(result: Result): Result {
    if (result === 'unknown') loadError.value = { message: failure.value, missing: false }
    goOn()
    return result
  }

  return {
    id, campaign, review, form, edited,
    saveState, stateOf, refused, failure, unsure, briefChanged, loadError, conflict,
    load, save, flush, saveBrief, approve, giveUp, generated, stop,
  }
}
