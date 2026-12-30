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
 * messages go out again, or when it wasn't reported for this long.
 */
const between = 3_000

/** Turns the totals of every second into the few changes that matter to a person. */
export function useProgress(totals: Ref<Totals | null>, connection: Ref<Connection>) {
  const pauses = shallowRef<Record<Channel, string>>({ sms: '', email: '' }) // what to show now
  const phase = ref<Phase | null>(null)
  const news = ref('') // for a screen reader

  const states = {
    sms: { reason: '', since: 0, seen: 0, told: '' },
    email: { reason: '', since: 0, seen: 0, told: '' },
  }

  watch([totals, connection], ([now, link], [last, before]) => {
    const words: string[] = []
    if (link === 'reconnecting' && before !== link) {
      words.push('Canlı bağlantı koptu, yeniden bağlanılıyor. Sayılar eski olabilir.')
    }
    if (link === 'live' && before === 'reconnecting') words.push('Canlı bağlantı yeniden kuruldu.')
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
        if (!state.reason) state.since = time
        state.reason = paused_reason
        state.seen = time
      } else if (!isOpen || per_second > 0 || time - state.seen >= between) {
        state.reason = ''
      }
      const tell = state.reason && time - state.since >= lasting ? state.reason : ''
      if (tell && tell !== state.told) stopped.set(tell, [...(stopped.get(tell) ?? []), channel])
      if (!tell && state.told && isOpen) resumed.push(channel)
      state.told = tell
    }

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
