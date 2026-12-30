import { computed, onScopeDispose, ref, shallowRef } from 'vue'
import { ApiError, openGeneration, type Channel, type Counts, type DraftText, type Part } from '../api'
import { readEvents } from '../sse'
import type { Draft } from './useDraft'

/** The audience as it was just saved, before the campaign is loaded again. */
export interface Segment {
  description: string[]
  unsupported: string[]
  channels: Channel[]
}

export type Step = 'audience' | 'counts' | 'text'

export const stepNames: Record<Step, string> = {
  audience: 'Hedef kitle belirleniyor',
  counts: 'Kişiler sayılıyor',
  text: 'Mesajlar yazılıyor',
}

export type Generator = ReturnType<typeof useGenerate>

const texts = ['sms_body', 'email_subject', 'email_body'] as const

const noText = (): DraftText => ({ sms_body: '', email_subject: '', email_body: '' })

/** Runs a generation and holds what has arrived. Nothing in here is saved text. */
export function useGenerate(draft: Draft) {
  const running = ref(false)
  const part = ref<Part>('all')
  const step = ref<Step>('audience')
  const segment = shallowRef<Segment | null>(null)
  const counts = shallowRef<Counts | null>(null)
  const text = ref(noText())
  const again = ref(false) // the first text didn't pass the checks
  const error = ref('')
  let controller: AbortController | null = null
  let reached = 0 // the last revision that the server has told us about

  // A page that is gone starts nothing, however long it has waited before.
  let gone = false
  onScopeDispose(() => {
    gone = true
    controller?.abort()
  })

  /** Generates and loads the result. It returns whether there is a new text. */
  async function start(what: Part): Promise<boolean> {
    if (running.value || gone) return false
    running.value = true
    part.value = what
    step.value = what === 'all' ? 'audience' : 'text'
    segment.value = counts.value = null
    text.value = noText()
    again.value = false
    error.value = ''
    controller = new AbortController()
    try {
      return await run(what, controller.signal)
    } finally {
      running.value = false
    }
  }

  async function run(what: Part, signal: AbortSignal): Promise<boolean> {
    const outcome = await draft.flush()
    if (signal.aborted) return false
    if (outcome === 'conflict') {
      error.value = 'Kampanya değiştiği için başlatılmadı.'
      return false
    }
    // What the server has refused is replaced too, but messages need an audience.
    const { rule, channels } = draft.refused.value
    if (outcome === 'failed' || (what === 'messages' && (rule || channels))) {
      error.value = 'Son değişiklikler kaydedilemediği için başlatılmadı.'
      return false
    }

    draft.giveUp(what === 'all' ? ['rule', 'channels', ...texts] : [...texts])
    reached = draft.campaign.value!.revision
    let opened = false
    let final = false
    let broken = false
    try {
      const response = await openGeneration(draft.id, reached, what, signal)
      opened = true
      await readEvents(response, (name, data) => {
        final ||= name === 'content_final'
        take(name, data)
      })
      // A stream that just ends means that the server was stopped.
      broken = !final && !error.value
    } catch (reason) {
      if (signal.aborted) return false
      // The server answers with an error only if it hasn't started.
      if (reason instanceof ApiError) error.value = reason.message
      else broken = !final
    }
    if (!final) text.value = noText()

    // The server knows more than we do, whatever has happened.
    const loaded = await draft.load()
    const ours = loaded && draft.campaign.value!.revision === reached
    if (broken) error.value = `${opened ? 'Bağlantı kesildi.' : 'Sunucudan yanıt alınamadı.'} ${whatIsKnown(loaded, ours)}`
    return final
  }

  function whatIsKnown(loaded: boolean, ours: boolean): string {
    if (!loaded) return 'Yeni metnin kaydedilip kaydedilmediği bilinmiyor.'
    // Another revision can be the end of this generation, or somebody else's change.
    return ours ? 'Yeni metin kaydedilmedi, tekrar deneyin.' : 'Aşağıda kampanyanın son hali var.'
  }

  function take(name: string, data: unknown) {
    switch (name) {
      case 'segment':
        segment.value = data as Segment
        reached = (data as { revision: number }).revision
        draft.generated('audience', reached)
        step.value = 'counts'
        break
      case 'audience':
        counts.value = data as Counts
        step.value = 'text'
        break
      case 'content_delta': {
        const { field, text: more } = data as { field: keyof DraftText; text: string }
        text.value[field] += more
        break
      }
      case 'content_reset':
        text.value = noText()
        again.value = true
        break
      case 'content_final':
        reached = (data as { revision: number }).revision
        draft.generated('text', reached)
        break
      case 'error':
        error.value = (data as { message: string }).message
        break
    }
  }

  /** For a screen reader: the step that is running, or why the last one failed. */
  const news = computed(() => {
    if (!running.value) return error.value
    return again.value ? 'Metin yeniden yazılıyor' : stepNames[step.value]
  })

  return { running, part, step, segment, counts, text, again, error, news, start }
}
