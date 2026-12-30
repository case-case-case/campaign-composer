import { ref, shallowRef } from 'vue'
import { messageOf, openGeneration, type Channel, type Counts, type DraftText, type Part } from '../api'
import { readEvents } from '../sse'
import type { Draft } from './useDraft'

/** The audience as it was just saved, before the campaign is loaded again. */
export interface Segment {
  description: string[]
  unsupported: string[]
  channels: Channel[]
}

export type Step = 'audience' | 'counts' | 'text'

export type Generator = ReturnType<typeof useGenerate>

const lost = 'Bağlantı kesildi. Gelen metin kaydedilmedi, tekrar deneyin.'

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

  /** Generates and loads the result. It returns whether there is a new text. */
  async function start(what: Part): Promise<boolean> {
    if (running.value) return false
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
    // The page shows by itself what couldn't be saved.
    if (!(await draft.flush()) || signal.aborted) return false
    let opened = false
    let final = false
    try {
      const response = await openGeneration(draft.id, draft.campaign.value!.revision, what, signal)
      opened = true
      await readEvents(response, (name, data) => {
        final ||= name === 'content_final'
        take(name, data)
      })
      // A stream that just ends means that the server was stopped.
      if (!final && !error.value) error.value = lost
    } catch (reason) {
      if (signal.aborted) return false
      if (!final) error.value = opened ? lost : messageOf(reason)
    }
    if (!final) text.value = noText()
    // Both after a success and after a failure the server knows more than we do.
    await draft.load()
    if (final) {
      draft.edited.text = false
      if (what === 'all') draft.edited.audience = false
    }
    return final
  }

  function take(name: string, data: unknown) {
    switch (name) {
      case 'segment':
        segment.value = data as Segment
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
      case 'error':
        error.value = (data as { message: string }).message
        break
    }
  }

  /** Cancels the request, which also stops the model. */
  function stop() {
    controller?.abort()
  }

  return { running, part, step, segment, counts, text, again, error, start, stop }
}
