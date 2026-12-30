import { computed, nextTick, ref, shallowRef, watch, type Ref } from 'vue'
import { ApiError, messageOf, type Problem } from '../api'
import type { Draft, Result } from './useDraft'

/** Why the campaign can't be approved now. `target` is the ID of what to correct. */
interface Reason {
  message: string
  target?: string
}

/** The element for each field of a problem. */
const targets: Record<string, string> = {
  brief: 'brief',
  audience: 'audience',
  channels: 'channel-sms',
  sms_body: 'sms_body',
  email_subject: 'email_subject',
  email_body: 'email_body',
}

/** Away from its field, a problem has to say which text it is about. */
const names: Record<string, string> = {
  sms_body: 'SMS metni',
  email_subject: 'E-posta konusu',
  email_body: 'E-posta metni',
}

/**
 * Asks for the approval. What blocks it and what has to be confirmed comes from
 * the review; this only adds that something isn't saved or isn't finished yet.
 */
export function useApproval(draft: Draft, running: Ref<boolean>) {
  const ticked = ref<string[]>([])
  const asking = ref(false)
  const busy = ref(false)
  const refusal = shallowRef<{ message: string; reasons: Reason[] } | null>(null)
  let pressed = false // set at once, while the page only changes with the next render

  // An agreement is about one version of the campaign, and so is the question.
  watch(() => draft.campaign.value?.revision, () => {
    ticked.value = []
    asking.value = false
    refusal.value = null
  })

  // Once the campaign is loaded again, the page shows whether it is approved.
  watch(draft.loadError, (now) => {
    if (!now) refusal.value = null
  })

  const confirmations = computed(() => draft.review.value?.confirmations ?? [])
  const missing = computed(() => confirmations.value.filter((c) => !ticked.value.includes(c.key)))

  const reasons = computed<Reason[]>(() => {
    if (running.value) return [{ message: 'Mesajlar oluşturulurken onaylanamaz' }]
    if (draft.loadError.value) return [{ message: 'Kampanyanın son hali yüklenemedi.', target: 'load-error' }]
    const list: Reason[] = []
    if (draft.saveState.value === 'failed') {
      list.push({ message: draft.unsure.value ? 'Son değişikliklerin kaydedildiği doğrulanamadı.' : 'Son değişiklikler kaydedilmedi.' })
    }
    if (draft.saveState.value === 'refused') {
      for (const [part, message] of Object.entries(draft.refused.value)) {
        list.push(reason({ field: part === 'rule' ? 'audience' : part, message }))
      }
    }
    if (draft.briefChanged.value) {
      list.push({ message: 'Kampanya isteğindeki değişiklik uygulanmadı. Uygulayın ya da geri alın.', target: 'brief' })
    }
    return [...list, ...visible(draft.review.value?.problems ?? []).map(reason)]
  })

  /** Leaves out the problems of a channel that was just turned off. */
  const visible = (problems: Problem[]) =>
    problems.filter((p) => {
      const channel = p.field === 'sms_body' ? 'sms' : p.field.startsWith('email_') ? 'email' : null
      return !channel || draft.form.channels.includes(channel)
    })

  const ready = computed(() => reasons.value.length === 0 && missing.value.length === 0)

  /** Saves what is open, and then asks with the numbers of exactly that version. */
  async function ask() {
    if (pressed || !ready.value) return
    pressed = true
    refusal.value = null
    const outcome = await draft.flush()
    await nextTick() // the watcher above has to see a new revision first
    pressed = false
    asking.value = outcome === 'saved' && ready.value
  }

  function cancel() {
    if (!busy.value) asking.value = false
  }

  async function confirm() {
    if (pressed || !asking.value) return
    pressed = busy.value = true
    try {
      const result = await draft.approve(ticked.value)
      await nextTick()
      const message = afterwards[result]
      refusal.value = message ? { message, reasons: [] } : null
    } catch (error) {
      await draft.load() // for a review that is as new as the refusal
      await nextTick()
      refusal.value = { message: messageOf(error), reasons: error instanceof ApiError ? error.problems.map(reason) : [] }
    } finally {
      asking.value = false
      pressed = busy.value = false
    }
  }

  return { ticked, confirmations, missing, reasons, ready, busy, asking, refusal, ask, cancel, confirm }
}

/** What is known when no answer came. The page shows an approval and a conflict itself. */
const afterwards: Partial<Record<Result, string>> = {
  lost: 'Yanıt alınamadı. Kampanya onaylanmadı, tekrar deneyin.',
  unknown: 'Yanıt alınamadı. Kampanyanın onaylanıp onaylanmadığı bilinmiyor; son halini yükleyin.',
}

function reason({ field, code, message }: { field: string; code?: string; message: string }): Reason {
  // An audience is made from the brief, so that is the place to go.
  const target = targets[code === 'no_audience' ? 'brief' : field]
  const name = names[field]
  const words = name && !message.startsWith(name) ? `${name}: ${message}` : message
  return target ? { message: words, target } : { message: words }
}
