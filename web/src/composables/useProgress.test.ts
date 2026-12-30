import { beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, ref, shallowRef, watch } from 'vue'
import type { Totals } from '../api'
import { completed, pass, sending } from '../testing/fakeTracking'
import { useProgress } from './useProgress'
import type { Connection } from './useTracking'

beforeEach(() => void vi.useFakeTimers())

function setUp() {
  const totals = shallowRef<Totals | null>(null)
  const connection = ref<Connection>('connecting')
  const { pauses, phase, news } = useProgress(totals, connection)
  const heard: string[] = []
  watch(news, (words) => heard.push(words), { flush: 'sync' })
  /** One event of the server, a second after the last. */
  async function next(now: Totals) {
    await pass(1000)
    totals.value = structuredClone(now)
    connection.value = now.completed ? 'finished' : 'live'
    await nextTick()
  }
  return { next, connection, pauses, phase, heard }
}

const down = sending({ paused_reason: 'unreachable', per_second: 0 }, { paused_reason: 'unreachable', per_second: 0 })
const gap = sending({ per_second: 0 }, { per_second: 0 })

describe('useProgress', () => {
  it('says that it has started, and nothing more while only the numbers change', async () => {
    const { next, heard, phase } = setUp()
    for (let sent = 0; sent < 30; sent++) await next(sending({ sent }))
    expect(phase.value).toBe('sending')
    expect(heard).toEqual(['Gönderim sürüyor.'])
  })

  it('shows a pause at once, and tells about it only when it lasts', async () => {
    const { next, heard, phase, pauses } = setUp()
    await next(sending())
    for (let i = 0; i < 5; i++) {
      await next(sending({ paused_reason: 'throttled' }))
      expect(pauses.value).toEqual({ sms: 'throttled', email: '' })
      await next(sending())
      expect(pauses.value).toEqual({ sms: '', email: '' })
    }
    expect(heard).toEqual(['Gönderim sürüyor.'])
    for (let i = 0; i < 20; i++) await next(down)
    expect(phase.value).toBe('paused')
    expect(heard).toEqual([
      'Gönderim sürüyor.',
      'SMS ve e-posta gönderimine ara verildi: Sağlayıcıya ulaşılamıyor.',
    ])
    await next(sending())
    expect(phase.value).toBe('sending')
    expect(heard.at(-1)).toBe('SMS ve e-posta gönderimi yeniden sürüyor.')
  })

  it('takes the moment between two pauses of an outage for a part of it', async () => {
    const { next, heard, phase, pauses } = setUp()
    await next(sending())
    for (let i = 0; i < 6; i++) {
      for (let j = 0; j < 5; j++) await next(down)
      await next(gap)
      expect(pauses.value).toEqual({ sms: 'unreachable', email: 'unreachable' })
      expect(phase.value).toBe('paused')
    }
    expect(heard).toHaveLength(2)
  })

  it('does not claim a pause for long that the server does not report any more', async () => {
    const { next, pauses, phase } = setUp()
    for (let i = 0; i < 6; i++) await next(down)
    for (let i = 0; i < 4; i++) await next(gap)
    expect(pauses.value).toEqual({ sms: '', email: '' })
    expect(phase.value).toBe('sending')
  })

  it('is still sending while one of two channels goes on', async () => {
    const { next, phase, heard } = setUp()
    for (let i = 0; i < 8; i++) await next(sending({ paused_reason: 'unreachable', per_second: 0 }))
    expect(phase.value).toBe('sending')
    expect(heard.at(-1)).toBe('SMS gönderimine ara verildi: Sağlayıcıya ulaşılamıyor.')
    // Nothing is left on the other channel now.
    await next(sending({ paused_reason: 'unreachable', per_second: 0 }, { pending: 0, retrying: 0, sending: 0, sent: 287 }))
    expect(phase.value).toBe('paused')
    for (let i = 0; i < 6; i++) await next(sending({}, { paused_reason: 'throttled' }))
    expect(heard.at(-1)).toBe('E-posta gönderimine ara verildi: Sağlayıcı yavaşlamamızı istedi.')
  })

  it('tells about a lost connection, about the next one and about the end', async () => {
    const { next, connection, heard } = setUp()
    await next(sending())
    connection.value = 'reconnecting'
    await nextTick()
    await next(sending())
    await next(completed({ sent: 230, skipped: 2, unknown: 1 }))
    expect(heard).toEqual([
      'Gönderim sürüyor.',
      'Canlı bağlantı koptu, yeniden bağlanılıyor. Sayılar eski olabilir.',
      'Canlı bağlantı yeniden kuruldu.',
      'Tamamlandı. 520 mesajdan 517 tanesini sağlayıcı kabul etti, 2 tanesi atlandı, 1 tanesi belirsiz kaldı.',
    ])
  })

  it('takes two short pauses with a lost connection between them for two', async () => {
    const { next, connection, heard, phase } = setUp()
    await next(sending())
    const paused = sending({ paused_reason: 'throttled' }, { paused_reason: 'throttled' })
    await next(paused)
    connection.value = 'reconnecting'
    await pass(20_000)
    await next(paused)
    expect(phase.value).toBe('sending')
    expect(heard.join()).not.toContain('ara verildi')
    for (let i = 0; i < 4; i++) await next(paused) // this one lasts
    expect(phase.value).toBe('paused')
    expect(heard.at(-1)).toContain('ara verildi')
  })

  it('does not end an outage that it has told about because the connection was lost meanwhile', async () => {
    const { next, connection, heard, phase } = setUp()
    for (let i = 0; i < 6; i++) await next(down)
    connection.value = 'reconnecting'
    await pass(20_000)
    await next(gap) // between two tries of the workers
    connection.value = 'reconnecting'
    await pass(20_000)
    await next(gap) // and once more
    await next(down)
    expect(phase.value).toBe('paused')
    const [lost, back] = ['Canlı bağlantı koptu, yeniden bağlanılıyor. Sayılar eski olabilir.', 'Canlı bağlantı yeniden kuruldu.']
    expect(heard).toEqual([
      'Gönderim sürüyor.',
      'SMS ve e-posta gönderimine ara verildi: Sağlayıcıya ulaşılamıyor.',
      lost, back, lost, back,
    ])
  })

  it('takes an outage that it has told about for the same one after a lost connection', async () => {
    const { next, connection, heard, phase } = setUp()
    for (let i = 0; i < 6; i++) await next(down)
    connection.value = 'reconnecting'
    await pass(20_000)
    await next(down)
    expect(phase.value).toBe('paused')
    expect(heard.join()).not.toContain('yeniden sürüyor')
    expect(heard.filter((words) => words.includes('ara verildi'))).toHaveLength(1)
  })

  it('does not keep a short pause that was over when the connection came back', async () => {
    const { next, connection, pauses } = setUp()
    await next(sending({ paused_reason: 'throttled', per_second: 0 }))
    connection.value = 'reconnecting'
    await pass(20_000)
    await next(gap)
    expect(pauses.value).toEqual({ sms: '', email: '' })
  })

  it('does not tell about a lost connection or old numbers before there were any', async () => {
    const { next, connection, heard } = setUp()
    connection.value = 'reconnecting'
    await nextTick()
    expect(heard).toEqual([])
    await next(sending())
    expect(heard).toEqual(['Gönderim sürüyor.'])
  })

  it('does not say that a finished campaign has just started', async () => {
    const { next, heard, phase } = setUp()
    await next(completed())
    expect(phase.value).toBe('completed')
    expect(heard).toEqual(['Tamamlandı. 520 mesajın tamamını sağlayıcı kabul etti.'])
  })
})
