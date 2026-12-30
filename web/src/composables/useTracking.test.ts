import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { finished, id } from '../testing/data'
import { apiError, later, noConnection } from '../testing/fakeApi'
import { approved, completed, FakeEvents, pass, sending, showTab, trackingApi } from '../testing/fakeTracking'
import { useTracking } from './useTracking'

const running: { stop: () => void }[] = []

beforeEach(() => void vi.useFakeTimers())
afterEach(() => running.splice(0).forEach((tracking) => tracking.stop()))

async function follow() {
  const tracking = useTracking(id)
  running.push(tracking)
  tracking.start()
  await pass(0)
  return tracking
}

describe('useTracking', () => {
  it('replaces everything with each event', async () => {
    trackingApi()
    const { connection, campaign, totals } = await follow()
    expect(FakeEvents.last.url).toBe(`/api/campaigns/${id}/events`)
    expect(connection.value).toBe('connecting')
    expect(campaign.value?.brief).toBe(approved().campaign.brief)
    FakeEvents.last.send(sending({}, {}, [{ channel: 'sms', reason: 'http_503', count: 4 }]))
    expect(connection.value).toBe('live')
    FakeEvents.last.send(sending({ sent: 180, pending: 18 }))
    expect(totals.value).toEqual(sending({ sent: 180, pending: 18 }))
  })

  it('keeps the last totals when the connection is lost, and replaces them after reconnecting', async () => {
    trackingApi()
    const { connection, totals, at } = await follow()
    const first = FakeEvents.last
    first.send(sending())
    const then = at.value
    first.fail()
    expect(first.closed).toBe(true) // the browser must not go on by itself
    expect(connection.value).toBe('reconnecting')
    await pass(900)
    expect(totals.value).toEqual(sending())
    expect(at.value).toBe(then)
    await pass(100)
    expect(FakeEvents.opened).toHaveLength(2)
    expect(connection.value).toBe('reconnecting') // nothing new has arrived yet
    FakeEvents.last.send(sending({ sent: 200 }))
    expect(connection.value).toBe('live')
    expect(totals.value).toEqual(sending({ sent: 200 }))
    expect(at.value).toBeGreaterThan(then)
  })

  it('waits longer after each failure, up to 10 seconds, until totals arrive', async () => {
    trackingApi()
    await follow()
    const waits: number[] = []
    for (let i = 0; i < 6; i++) {
      const before = FakeEvents.opened.length
      FakeEvents.last.dispatchEvent(new Event('open')) // that alone proves nothing
      FakeEvents.last.fail()
      let waited = 0
      while (FakeEvents.opened.length === before) {
        await pass(500)
        waited += 500
      }
      waits.push(waited)
    }
    expect(waits).toEqual([1000, 2000, 4000, 8000, 10_000, 10_000])
    FakeEvents.last.send(sending())
    FakeEvents.last.fail()
    await pass(1000)
    expect(FakeEvents.opened).toHaveLength(8)
  })

  it('goes on trying while the server is away, and says why', async () => {
    const api = trackingApi()
    const { connection, problem } = await follow()
    FakeEvents.last.send(sending())
    api.once('GET', noConnection)
    api.once('GET', () => apiError(500, 'internal', 'Bir hata oluştu.'))
    FakeEvents.last.fail()
    await pass(1000)
    expect(problem.value).toBe('Sunucuya ulaşılamıyor.')
    await pass(2000)
    expect(problem.value).toBe('Bir hata oluştu.')
    expect(connection.value).toBe('reconnecting')
    expect(FakeEvents.opened).toHaveLength(1)
    await pass(4000)
    FakeEvents.last.send(sending())
    expect(connection.value).toBe('live')
    expect(problem.value).toBe('')
  })

  it.each([
    ['the tab becomes visible', () => showTab('visible')],
    ['the network comes back', () => window.dispatchEvent(new Event('online'))],
  ])('tries again at once when %s', async (_, event) => {
    const api = trackingApi()
    const { connection } = await follow()
    FakeEvents.last.send(sending())
    for (let i = 0; i < 4; i++) api.once('GET', noConnection)
    FakeEvents.last.fail()
    await pass(1000 + 2000 + 4000 + 8000) // the next attempt is 10 seconds away
    expect(FakeEvents.opened).toHaveLength(1)
    event()
    await pass(0)
    expect(FakeEvents.opened).toHaveLength(2)
    FakeEvents.last.send(sending())
    expect(connection.value).toBe('live')
    event()
    await pass(20)
    expect(FakeEvents.opened).toHaveLength(2) // a good connection is left alone
  })

  it.each([
    ['the tab becomes visible', () => showTab('visible')],
    ['the network comes back', () => window.dispatchEvent(new Event('online'))],
  ])('does not wait for the silence to end when %s and the totals are old', async (_, event) => {
    trackingApi()
    const { connection } = await follow()
    const first = FakeEvents.last
    first.send(sending())
    await pass(2000) // one or two can be late
    event()
    await pass(0)
    expect(connection.value).toBe('live')
    expect(FakeEvents.opened).toHaveLength(1)
    await pass(2000)
    event()
    expect(connection.value).toBe('reconnecting')
    expect(first.closed).toBe(true)
    await pass(0)
    expect(FakeEvents.opened).toHaveLength(2)
  })

  it('does nothing when the tab is hidden', async () => {
    trackingApi()
    await follow()
    FakeEvents.last.fail()
    showTab('hidden')
    await pass(0)
    expect(FakeEvents.opened).toHaveLength(1)
  })

  it('takes a connection without totals for a lost one', async () => {
    trackingApi()
    const { connection } = await follow()
    const first = FakeEvents.last
    first.send(sending())
    await pass(9000)
    first.send(sending())
    await pass(9000)
    expect(connection.value).toBe('live')
    await pass(1000)
    expect(connection.value).toBe('reconnecting')
    expect(first.closed).toBe(true)
  })

  it('closes the connection after the completed totals and never opens another', async () => {
    trackingApi()
    const { connection, totals } = await follow()
    const source = FakeEvents.last
    source.send(completed())
    expect(source.closed).toBe(true)
    expect(connection.value).toBe('finished')
    source.dispatchEvent(new Event('error')) // the end of the stream looks like a failure
    showTab('visible')
    window.dispatchEvent(new Event('online'))
    await pass(120_000)
    expect(FakeEvents.opened).toHaveLength(1)
    expect(connection.value).toBe('finished')
    expect(totals.value).toEqual(completed())
  })

  it('opens no stream for a draft', async () => {
    trackingApi(finished())
    const { connection } = await follow()
    await pass(60_000)
    expect(connection.value).toBe('draft')
    expect(FakeEvents.opened).toHaveLength(0)
  })

  it('stops for an unknown campaign, also when it is gone later', async () => {
    const api = trackingApi()
    api.once('GET', () => apiError(404, 'not_found', 'Kampanya bulunamadı.'))
    const missing = await follow()
    await pass(60_000)
    expect(missing.connection.value).toBe('unknown')
    expect(FakeEvents.opened).toHaveLength(0)

    const { connection } = await follow()
    FakeEvents.last.send(sending())
    api.once('GET', () => apiError(404, 'not_found', 'Kampanya bulunamadı.'))
    FakeEvents.last.fail()
    await pass(60_000)
    expect(connection.value).toBe('unknown')
    expect(FakeEvents.opened).toHaveLength(1)
  })

  it('opens nothing any more after it was stopped', async () => {
    const api = trackingApi()
    const { stop } = await follow()
    stop()
    expect(FakeEvents.last.closed).toBe(true)
    window.dispatchEvent(new Event('online'))
    await pass(60_000)
    expect(FakeEvents.opened).toHaveLength(1)

    const slow = later()
    api.once('GET', slow.reply)
    const second = await follow()
    second.stop()
    slow.answer(new Response(JSON.stringify(approved())))
    await pass(60_000)
    expect(FakeEvents.opened).toHaveLength(1)
  })
})
