import { ref, shallowRef } from 'vue'
import { ApiError, eventsOf, getCampaign, messageOf, type Campaign, type Review, type Totals } from '../api'

/**
 * Where the numbers on the screen come from. `reconnecting` means that they can be
 * old. After `finished`, `draft` and `unknown` nothing more will come.
 */
export type Connection = 'connecting' | 'live' | 'reconnecting' | 'finished' | 'draft' | 'unknown'

const waits = [1_000, 2_000, 4_000, 8_000, 10_000]

/**
 * The server sends totals every second. If none arrive for this long, it has a
 * problem or the connection is dead, which the browser may not notice for minutes.
 */
const silence = 10_000

/** Older totals than this aren't current any more for somebody who has just come back. */
const old = 3_000

/** Follows an approved campaign until it is completed. */
export function useTracking(id: string) {
  const campaign = shallowRef<Campaign | null>(null)
  const review = shallowRef<Review | null>(null)
  const totals = shallowRef<Totals | null>(null)
  const at = ref(0) // when the totals arrived
  const connection = ref<Connection>('connecting')
  const problem = ref('') // what the last attempt ran into

  let source: EventSource | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let failures = 0
  let attempt = 0 // an answer that belongs to an older one is ignored

  /** Ends whatever is open, planned or on its way. */
  function end() {
    attempt++
    clearTimeout(timer)
    source?.close()
    source = null
  }

  /**
   * An EventSource only says that it has failed, never why. So every attempt asks
   * for the campaign first: that answer tells an unknown campaign and a draft from
   * a server that is away.
   */
  async function connect() {
    end()
    const mine = attempt
    try {
      const answer = await getCampaign(id)
      if (mine !== attempt) return
      campaign.value = answer.campaign
      review.value = answer.review
    } catch (error) {
      if (mine !== attempt) return
      if (error instanceof ApiError && error.status === 404) return leave('unknown')
      return lost(messageOf(error))
    }
    if (campaign.value.status === 'draft') return leave('draft')
    source = new EventSource(eventsOf(id))
    source.addEventListener('totals', (event) => {
      if (mine === attempt) take(JSON.parse(event.data))
    })
    // The browser would go on by itself, but without looking at why it failed.
    source.addEventListener('error', () => {
      if (mine === attempt) lost()
    })
    listen()
  }

  function take(now: Totals) {
    totals.value = now
    at.value = Date.now()
    failures = 0
    problem.value = ''
    if (now.completed) return leave('finished')
    connection.value = 'live'
    listen()
  }

  function listen() {
    clearTimeout(timer)
    timer = setTimeout(lost, silence)
  }

  function lost(why = '') {
    end()
    problem.value = why
    connection.value = 'reconnecting'
    timer = setTimeout(connect, waits[Math.min(failures, waits.length - 1)])
    failures++
  }

  function leave(last: 'finished' | 'draft' | 'unknown') {
    stop()
    connection.value = last
  }

  /** Tries at once instead of waiting. */
  function retry() {
    if (connection.value !== 'reconnecting') return
    failures = 0
    void connect()
  }

  /** The connection may have died while nobody looked or without a network. */
  function wake() {
    if (connection.value === 'live' && Date.now() - at.value > old) lost()
    retry()
  }

  function whenVisible() {
    if (document.visibilityState === 'visible') wake()
  }

  function start() {
    document.addEventListener('visibilitychange', whenVisible)
    window.addEventListener('online', wake)
    void connect()
  }

  function stop() {
    end()
    document.removeEventListener('visibilitychange', whenVisible)
    window.removeEventListener('online', wake)
  }

  return { campaign, review, totals, at, connection, problem, start, retry, stop }
}
