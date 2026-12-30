import { ref, shallowRef, watch, type Ref } from 'vue'
import type { Channel, Totals } from '../api'
import { channelNames, channelOrder, pauseWords, summary } from '../trackingWords'
import type { Connection } from './useTracking'

export type Phase = 'sending' | 'paused' | 'completed'

/**
 * The provider asks for a second or two every now and then, which is normal while
 * sending. Only a longer pause changes the title and is read out.
 */
const lasting = 4_000

/**
 * While the provider is away, the workers try again every 5 seconds, and between
 * two tries the server reports no pause for a moment. So a pause is over when
 * messages go out again, or when none was reported for this long.
 */
const between = 3_000

/** What we know about the pause of a channel. The times are those of the totals. */
interface Pause {
  reason: string
  since: number
  clear: number // since when no totals had it, or 0
  told: string // the reason that was read out
}

const noPause = (): Pause => ({ reason: '', since: 0, clear: 0, told: '' })

/** Turns the totals of every second into the few changes that matter to a person. */
export function useProgress(totals: Ref<Totals | null>, connection: Ref<Connection>) {
  const pauses = shallowRef<Record<Channel, string>>({ sms: '', email: '' }) // what to show now
  const phase = ref<Phase | null>(null)
  const news = ref('') // for a screen reader

  const states: Record<Channel, Pause> = { sms: noPause(), email: noPause() }
  let lost = false // and read out
  let away = false // since the last totals, so nobody knows what happened meanwhile

  watch([totals, connection], ([now, link], [last, before]) => {
    const words: string[] = []
    if (link === 'reconnecting') away = true
    // Before the first totals there is no connection to lose, and no old number.
    if (link === 'reconnecting' && before !== link && last) {
      lost = true
      words.push('Canlı bağlantı koptu, yeniden bağlanılıyor. Sayılar eski olabilir.')
    }
    if (link === 'live' && lost) {
      lost = false
      words.push('Canlı bağlantı yeniden kuruldu.')
    }
    if (now && now !== last) words.push(...take(now, Date.now()))
    if (words.length > 0) news.value = words.join(' ')
  })

  function take(now: Totals, time: number): string[] {
    if (now.completed) {
      pauses.value = { sms: '', email: '' }
      phase.value = 'completed'
      return [`Tamamlandı. ${summary(now)}`]
    }
    const words = phase.value === null ? ['Gönderim sürüyor.'] : []
    const stopped = new Map<string, Channel[]>()
    const resumed: Channel[] = []
    const open = channelOrder.filter((channel) => now.channels[channel].pending + now.channels[channel].sending > 0)

    for (const channel of channelOrder) {
      const { paused_reason, per_second } = now.channels[channel]
      const state = states[channel]
      const isOpen = open.includes(channel)
      if (paused_reason) {
        if (!state.reason || (away && !state.told)) state.since = time
        state.reason = paused_reason
        state.clear = 0
      } else {
        if (away || !state.clear) state.clear = time
        const over = time - state.clear >= between || (away && !state.told)
        if (!isOpen || per_second > 0 || over) state.reason = ''
      }
      const tell = state.reason && time - state.since >= lasting ? state.reason : ''
      if (tell && tell !== state.told) stopped.set(tell, [...(stopped.get(tell) ?? []), channel])
      if (!tell && state.told && isOpen) resumed.push(channel)
      state.told = tell
    }
    away = false

    pauses.value = { sms: states.sms.reason, email: states.email.reason }
    phase.value = open.length > 0 && open.every((channel) => states[channel].told) ? 'paused' : 'sending'
    for (const [reason, channels] of stopped) {
      words.push(`${list(channels)} gönderimine ara verildi: ${pauseWords(reason)}.`)
    }
    if (resumed.length > 0) words.push(`${list(resumed)} gönderimi yeniden sürüyor.`)
    return words
  }

  return { pauses, phase, news }
}

/** The channels at the start of a sentence. */
function list(channels: Channel[]): string {
  const words = channels.map((channel) => channelNames[channel]).join(' ve ')
  return words.charAt(0).toLocaleUpperCase('tr') + words.slice(1)
}
