import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { Message } from '../api'
import { button, hasButton, openApp } from '../testing/app'
import { finished, id } from '../testing/data'
import { apiError, json, later, noConnection } from '../testing/fakeApi'
import { approved, completed, FakeEvents, message, pass, sending, trackingApi } from '../testing/fakeTracking'

const path = `/campaigns/${id}/tracking`
const status = (page: VueWrapper) => page.get('[data-testid="status"]').text()
const cell = (page: VueWrapper, name: string) => page.get(`[data-testid="${name}"]`).text()
const news = (page: VueWrapper) => page.get('[data-testid="news"]').text()
const said = (page: VueWrapper) => page.get('[data-testid="said"]').text()
const rows = (page: VueWrapper) => page.findAll('[data-testid="recipient"]')

async function send(totals: Parameters<FakeEvents['send']>[0]) {
  FakeEvents.last.send(totals)
  await flushPromises()
}

async function openTracking(messages: Message[] = [], start = approved(), query = '') {
  const api = trackingApi(start, messages)
  const { page, router } = await openApp(path + query)
  return { api, page, router }
}

describe('TrackingPage: totals', () => {
  it('shows numbers that add up to the messages that were created', async () => {
    const { page } = await openTracking()
    await send(sending())
    const states = ['pending', 'sending', 'sent', 'failed', 'skipped', 'unknown']
    for (const [channel, created] of [['sms', 233], ['email', 287]] as const) {
      const sum = states.reduce((all, state) => all + Number(cell(page, `${channel}-${state}`)), 0)
      expect(sum).toBe(created)
      expect(cell(page, `total-${channel}`)).toBe(String(created))
    }
    expect(page.text()).toContain('332 kişi için 233 SMS ve 287 e-posta oluşturuldu')
    expect(cell(page, 'retrying')).toMatch(/yeniden denenecek\s*6\s*2/)
  })

  it('names every state and never claims a delivery', async () => {
    const { page } = await openTracking([message(1, { state: 'sent', sent_at: '2026-12-30T08:00:01Z' })])
    await send(sending({ failed: 1 }))
    for (const name of ['Bekliyor', 'Gönderiliyor', 'Kabul edildi', 'Başarısız', 'Atlandı', 'Belirsiz']) {
      await button(page, name).trigger('click')
    }
    const whileSending = page.html()
    await send(completed({ failed: 1, unknown: 2 }))
    for (const html of [whileSending, page.html()]) {
      expect(html.toLocaleLowerCase('tr')).not.toContain('teslim')
      for (const name of ['Bekliyor', 'Gönderiliyor', 'Kabul edildi', 'Başarısız', 'Atlandı', 'Belirsiz']) {
        expect(html).toContain(name)
      }
    }
  })

  it('explains a state on request, and "Belirsiz" always when there is one', async () => {
    const { page } = await openTracking()
    const [skipped, unknown] = ['Kişi onaydan sonra iznini geri çektiği için', 'Sağlayıcının kabul edip etmediğini bilmiyoruz']
    await send(sending())
    expect(page.text()).not.toContain(skipped)
    expect(page.text()).not.toContain(unknown)
    await button(page, 'Atlandı').trigger('click')
    expect(page.text()).toContain(skipped)
    await button(page, 'Atlandı').trigger('click')
    expect(page.text()).not.toContain(skipped)
    await send(sending({}, { unknown: 1 }))
    expect(page.text()).toContain(unknown)
    expect(hasButton(page, 'Belirsiz')).toBe(false) // it can't be closed
  })

  it('leaves out a channel that the campaign does not use', async () => {
    const { page } = await openTracking([], approved(['email']))
    await send(sending({ pending: 0, retrying: 0, sending: 0, sent: 0, skipped: 0, per_second: 0 }))
    expect(page.find('[data-testid="total-sms"]').exists()).toBe(false)
    expect(page.get('main').text()).not.toContain('SMS')
    expect(cell(page, 'total-email')).toBe('287')
  })

  it.each([
    ['throttled', 'Sağlayıcı yavaşlamamızı istedi'],
    ['unreachable', 'Sağlayıcıya ulaşılamıyor'],
  ])('says why it is waiting: %s', async (reason, words) => {
    const { page } = await openTracking()
    await send(sending())
    expect(page.text()).not.toContain(words)
    await send(sending({ paused_reason: reason, per_second: 0 }))
    expect(page.text()).toContain(words)
    expect(page.text()).toContain('kaybolmaz')
    expect(page.text()).toContain('kendiliğinden')
  })

  it('shows the speed only while a channel is sending', async () => {
    const { page } = await openTracking()
    await send(sending({}, { pending: 0, retrying: 0, sending: 0, sent: 287, per_second: 9.1 }))
    expect(page.text()).toContain('Saniyede 34,2 SMS')
    expect(page.text()).not.toContain('9,1')
    await send(sending({ per_second: 0 }))
    expect(page.text()).toContain('Son 5 saniyede kabul edilen SMS yok')
    FakeEvents.last.fail()
    await flushPromises()
    expect(page.text()).not.toContain('Saniyede')
    expect(page.text()).not.toContain('Son 5 saniyede')
  })

  it('does not show an old pause as if it were now', async () => {
    const { page } = await openTracking()
    vi.useFakeTimers()
    const paused = sending({ paused_reason: 'unreachable', per_second: 0 })
    await send(paused)
    expect(page.text()).toContain('Sağlayıcıya ulaşılamıyor')
    FakeEvents.last.fail()
    await flushPromises()
    expect(page.text()).not.toContain('Sağlayıcıya ulaşılamıyor')
    await pass(1000)
    await send(paused)
    expect(page.text()).toContain('Sağlayıcıya ulaşılamıyor')
  })

  it('takes over lower numbers too', async () => {
    const { page } = await openTracking()
    await send(sending({ sent: 171, pending: 27 }))
    await send(sending({ sent: 150, pending: 48 }))
    expect(cell(page, 'sms-sent')).toBe('150')
    expect(page.text()).toContain('150 SMS')
  })

  it('draws every part of a bar as long as its number', async () => {
    const { page } = await openTracking()
    await send(sending())
    const lengths = page.findAll('.bar').map((bar) => [...bar.element.children].map((part) => Number((part as HTMLElement).style.flexGrow)))
    expect(lengths).toEqual([[171, 1, 34, 27], [119, 120, 48]])
  })

  it('has a sign of its own for every state', async () => {
    const { page } = await openTracking()
    await send(sending())
    const signs = page.findAll('.states .mark path').map((path) => path.attributes('d'))
    expect(signs.every((sign) => sign)).toBe(true)
    expect(new Set(signs).size).toBe(6)
  })

  it('says so when the numbers do not add up to the messages that were created', async () => {
    const { page } = await openTracking()
    await send(sending())
    const words = 'Toplam, oluşturulan mesaj sayısıyla aynı değil.'
    expect(page.text()).not.toContain('aynı değil')
    await send(sending({ sent: 170 }))
    expect(page.text()).toContain(words)
    expect(page.text()).not.toContain('denetleniyor') // nobody does
    await send(sending())
    expect(page.text()).not.toContain('aynı değil')
    await send(completed({ sent: 232 }))
    expect(page.text()).toContain(words)
  })

  it('shows the reasons in words, and a new code as it is', async () => {
    const { page } = await openTracking()
    await send(sending())
    expect(page.text()).toContain('Sorunlu mesaj yok')
    await send(sending({}, {}, [
      { channel: 'sms', reason: 'http_503', count: 4 },
      { channel: 'email', reason: 'solar_flare', count: 2 },
    ]))
    const problems = page.get('[data-testid="problems"]').text()
    expect(problems).toMatch(/Sağlayıcıda hata oluştu.*4 SMS.*http_503/)
    expect(problems).toMatch(/solar_flare.*2 e-posta/)
    expect(problems).not.toContain('listelenir')
    await send(sending({}, {}, Array.from({ length: 10 }, (_, n) => ({ channel: 'sms' as const, reason: `http_${500 + n}`, count: 1 }))))
    expect(page.get('[data-testid="problems"]').text()).toContain('En sık görülen 10 sorun listelenir.')
  })

  it('keeps the problems below the recipients, which would jump otherwise', async () => {
    const { page } = await openTracking([message(1)])
    await send(sending())
    const problems = page.get('[data-testid="problems"]').element
    expect(rows(page)[0]!.element.compareDocumentPosition(problems)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
  })

  it('shows what was approved', async () => {
    const { page } = await openTracking()
    const { campaign, review } = approved()
    expect(page.text()).toContain(campaign.brief)
    for (const line of review.description) expect(page.text()).toContain(line)
    expect(page.get('details').text()).toContain(campaign.draft.sms_body)
    expect(page.get('details').text()).toContain(campaign.draft.email_subject)
    expect(page.get('details').element.open).toBe(false)
  })
})

describe('TrackingPage: connection', () => {
  it('says that it reconnects, keeps the last totals and replaces them afterwards', async () => {
    const { page } = await openTracking()
    vi.useFakeTimers()
    await send(sending())
    FakeEvents.last.fail()
    await flushPromises()
    expect(page.text()).toContain('Yeniden bağlanıyor')
    expect(page.text()).toContain('eski olabilir')
    expect(status(page)).toContain('Son bilinen durum')
    expect(cell(page, 'sms-sent')).toBe('171')
    await pass(1000)
    await send(sending({ sent: 190, pending: 8 }))
    expect(page.text()).not.toContain('Yeniden bağlanıyor')
    expect(status(page)).toBe('Gönderiliyor')
    expect(cell(page, 'sms-sent')).toBe('190')
  })

  it('leads a draft back to the composer', async () => {
    const { router } = await openTracking([], finished())
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`/campaigns/${id}`)
    expect(FakeEvents.opened).toHaveLength(0)
  })

  it('says that a campaign is unknown', async () => {
    const api = trackingApi()
    api.once('GET', () => apiError(404, 'not_found', 'Kampanya bulunamadı.'))
    const { page } = await openApp(path)
    expect(page.text()).toContain('Kampanya bulunamadı')
    expect(page.get('main a').attributes('href')).toBe('/')
    expect(api.lists).toHaveLength(0)
  })

  it('tries again by itself and on request when the server is away at first', async () => {
    const api = trackingApi()
    api.once('GET', noConnection)
    const { page } = await openApp(path)
    expect(page.text()).toContain('Sunucuya ulaşılamıyor')
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    await send(sending())
    expect(status(page)).toBe('Gönderiliyor')
  })

  it('keeps the focus on the page when a button that was pressed disappears', async () => {
    const { page } = await openTracking()
    await send(sending())
    FakeEvents.last.fail()
    await flushPromises()
    const again = button(page, 'Şimdi dene')
    ;(again.element as HTMLElement).focus()
    await again.trigger('click')
    await flushPromises()
    await send(sending())
    expect(hasButton(page, 'Şimdi dene')).toBe(false)
    expect(document.activeElement).toBe(page.get('main').element)

    const refresh = button(page, 'Listeyi yenile').element as HTMLElement
    refresh.focus()
    await send(sending({ sent: 180 }))
    expect(document.activeElement).toBe(refresh)
    await send(completed())
    expect(document.activeElement).toBe(page.get('main').element)
  })

  it('keeps the focus near what has changed', async () => {
    const { api, page } = await openTracking([message(1), message(2, { state: 'sent' })], approved(), '?state=pending')
    await send(sending())
    const focus = (words: string) => (button(page, words).element as HTMLElement).focus()
    const pressed = () => (document.activeElement?.tagName === 'BUTTON' ? document.activeElement.textContent : 'no button')

    focus('Belirsiz')
    await send(sending({ unknown: 1 }))
    expect(document.activeElement?.id).toBe('meaning-unknown')

    focus('Listeyi yenile')
    api.next.list.push(noConnection)
    await button(page, 'Listeyi yenile').trigger('click')
    await flushPromises()
    expect(pressed()).toContain('Tekrar dene')
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(pressed()).toContain('Listeyi yenile')

    ;(rows(page)[0]!.get('[data-testid="opt-out"]').element as HTMLElement).focus()
    api.messages[0]!.state = 'sent' // the list is empty now
    api.next.list.push(noConnection)
    await send(completed())
    expect(pressed()).toContain('Bu kanaldan çıkar')
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(rows(page)).toHaveLength(0)
    expect(document.activeElement?.id).toBe('recipients-title')
  })

  it('closes the connection when the page is left', async () => {
    const { router } = await openTracking()
    await send(sending())
    await router.push('/')
    await flushPromises()
    expect(FakeEvents.last.closed).toBe(true)
  })

  it('ends with one sentence, what is unclear and a way back', async () => {
    const { page } = await openTracking()
    await send(completed({ sent: 229, skipped: 1, failed: 2, unknown: 1 }))
    expect(status(page)).toBe('Tamamlandı')
    expect(page.text()).toContain(
      '520 mesajdan 516 tanesini sağlayıcı kabul etti, 1 tanesi atlandı, 2 tanesi başarısız oldu, 1 tanesi belirsiz kaldı.',
    )
    expect(page.text()).toContain('Sağlayıcının kabul edip etmediğini bilmiyoruz')
    expect(page.text()).toContain('Sağlayıcı mesajı reddetti ya da deneme hakkı bitti')
    expect(page.findAll('main a').map((a) => a.attributes('href'))).toContain('/')
    expect(FakeEvents.last.closed).toBe(true)
  })

  it('reads out only real changes', async () => {
    const { page } = await openTracking()
    const heard: string[] = []
    const seen = new MutationObserver(() => heard.push(news(page)))
    await send(sending())
    seen.observe(page.get('[data-testid="news"]').element, { childList: true, characterData: true, subtree: true })
    for (let sent = 100; sent < 130; sent++) await send(sending({ sent, per_second: sent / 10 }))
    expect(news(page)).toBe('Gönderim sürüyor.')
    expect(heard).toEqual([])
    await send(completed())
    expect(news(page)).toContain('Tamamlandı')
    // Nothing else on the page may be read out by itself while it changes.
    const live = page.findAll('main [role="status"], main [aria-live], main [role="alert"]')
    expect(live.map((element) => element.attributes('data-testid')).toSorted()).toEqual(['news', 'said'])
    expect(live.every((element) => element.classes('sr-only'))).toBe(true)
  })
})

describe('TrackingPage: recipients', () => {
  const people = [
    message(1), message(2, { state: 'sent', sent_at: '2026-12-30T08:00:01Z', attempts: 2 }), message(3), message(4),
    message(5, { state: 'skipped', last_error: 'consent_withdrawn', consent: false }),
    message(6, { channel: 'email', recipient: 'hasan@example.com' }), message(7),
  ]
  const fresh = () => structuredClone(people)

  it('shows pages, and puts filters and pages into the address', async () => {
    const { api, page, router } = await openTracking(fresh())
    expect(rows(page)).toHaveLength(3)
    expect(page.text()).toContain('Sayfa 1 / 3')
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}?page=2`)
    expect(rows(page)[0]!.text()).toContain('Aslan 4')

    await page.get('#filter-state').setValue('pending')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}?state=pending`) // back to the first page
    await page.get('#filter-channel').setValue('email')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}?state=pending&channel=email`)
    expect(rows(page).map((row) => row.text()).join()).toContain('hasan@example.com')
    expect(api.lists).toEqual(['', '?page=2', '?state=pending', '?state=pending&channel=email'])

    await page.get('#filter-channel').setValue('')
    await page.get('#filter-state').setValue('failed')
    await flushPromises()
    expect(page.text()).toContain('Bu filtreye uyan mesaj yok')
  })

  it('starts with the filters of the address and ignores wrong ones', async () => {
    const { api, page } = await openTracking(fresh(), approved(), '?state=skipped&channel=sms')
    expect(page.get<HTMLSelectElement>('#filter-state').element.value).toBe('skipped')
    expect(rows(page)).toHaveLength(1)
    expect(api.lists).toEqual(['?state=skipped&channel=sms'])

    const wrong = await openTracking(fresh(), approved(), '?state=gone&channel=fax&page=-1&x=1')
    expect(wrong.api.lists).toEqual([''])

    const unused = await openTracking(fresh(), approved(['email']), '?channel=sms')
    expect(unused.api.lists).toEqual([''])
  })

  it('goes back to the last page when the asked one does not exist any more', async () => {
    const { page, router } = await openTracking(fresh(), approved(), '?page=9')
    await flushPromises()
    expect(router.currentRoute.value.query.page).toBe('3')
    expect(rows(page)).toHaveLength(1)
  })

  it('asks for a page again that could not be loaded', async () => {
    const { api, page } = await openTracking(fresh())
    api.next.list.push(noConnection)
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Liste yüklenemedi')
    expect(page.text()).toContain('önceki listedir')
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    expect(page.text()).not.toContain('Liste yüklenemedi')
    expect(page.text()).toContain('Sayfa 2 / 3')
  })

  it('asks once for a page, however often the button is pressed until it is there', async () => {
    const { api, page } = await openTracking(fresh())
    const slow = later()
    api.next.list.push(() => slow.reply({} as never))
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    slow.fail()
    await flushPromises()
    expect(api.lists).toEqual(['', '?page=2'])
    expect(page.text()).toContain('Liste yüklenemedi')

    // The next attempt after a failure is one too.
    const again = later()
    api.next.list.push(() => again.reply({} as never))
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    await button(page, 'Sonraki').trigger('click')
    await flushPromises()
    again.answer(json({ messages: [message(4)], page: 2, pages: 3, total: 7 }))
    await flushPromises()
    expect(api.lists).toEqual(['', '?page=2', '?page=2'])
    expect(page.text()).toContain('Sayfa 2 / 3')
  })

  it('reads out what a filter has found', async () => {
    const { api, page } = await openTracking(fresh())
    expect(said(page)).toBe('')
    await page.get('#filter-state').setValue('pending')
    await flushPromises()
    expect(said(page)).toBe('Bekliyor: 5 mesaj, sayfa 1 / 2.')
    await page.get('#filter-state').setValue('failed')
    await flushPromises()
    expect(said(page)).toBe('Başarısız: mesaj yok.')
    await page.get('#filter-channel').setValue('email')
    await flushPromises()
    expect(said(page)).toBe('Başarısız, e-posta: mesaj yok.')
    api.next.list.push(noConnection)
    await page.get('#filter-state').setValue('')
    await flushPromises()
    expect(said(page)).toContain('Liste yüklenemedi')
  })

  it('leaves focus and scroll position alone when a filter changes', async () => {
    const { page } = await openTracking(fresh())
    const scroll = vi.spyOn(window, 'scrollTo')
    const select = page.get<HTMLSelectElement>('#filter-state')
    select.element.focus()
    await select.setValue('pending')
    await flushPromises()
    expect(document.activeElement).toBe(select.element)
    expect(scroll).not.toHaveBeenCalled()
  })

  it('shows only the newest answer', async () => {
    const { api, page } = await openTracking(fresh())
    const slow = later()
    api.next.list.push(() => slow.reply({} as never))
    await page.get('#filter-state').setValue('skipped')
    await flushPromises()
    const slower = later()
    api.next.list.push(() => slower.reply({} as never))
    await page.get('#filter-state').setValue('sent')
    await flushPromises()
    slow.answer(json({ messages: [message(5, { state: 'skipped' })], page: 1, pages: 1, total: 1 }))
    await flushPromises()
    expect(rows(page)).toHaveLength(3) // still the first list
    expect(said(page)).toBe('')
    slower.answer(json({ messages: [message(2, { state: 'sent' })], page: 1, pages: 1, total: 1 }))
    await flushPromises()
    expect(said(page)).toBe('Kabul edildi: 1 mesaj.')
    expect(rows(page)).toHaveLength(1)
    expect(rows(page)[0]!.text()).toContain('Kabul edildi')
  })

  it('does not change by itself while the campaign is being sent, and loads again at the end', async () => {
    const { api, page } = await openTracking(fresh())
    await send(sending())
    expect(page.text()).toContain('eskiyebilir')
    api.messages[0]!.state = 'sent'
    await send(sending({ sent: 180 }))
    expect(rows(page)[0]!.text()).toContain('Bekliyor')
    expect(api.lists).toHaveLength(1)
    await button(page, 'Listeyi yenile').trigger('click')
    await flushPromises()
    expect(rows(page)[0]!.text()).toContain('Kabul edildi')
    api.messages[2]!.state = 'sent'
    await send(completed())
    expect(rows(page)[2]!.text()).toContain('Kabul edildi')
    expect(api.lists).toHaveLength(3)
    expect(hasButton(page, 'Listeyi yenile')).toBe(false)
  })

  it('keeps the list when it cannot be loaded again, and says so', async () => {
    const { api, page } = await openTracking(fresh())
    await send(sending())
    api.next.list.push(noConnection)
    await button(page, 'Listeyi yenile').trigger('click')
    await flushPromises()
    expect(rows(page)).toHaveLength(3)
    expect(page.text()).toContain('Liste yüklenemedi')
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(page.text()).not.toContain('Liste yüklenemedi')
  })
})

describe('TrackingPage: opting out', () => {
  const optOut = (page: VueWrapper, row = 0) => rows(page)[row]!.get('[data-testid="opt-out"]')

  it('withdraws the consent for the channel of the row and loads the row again', async () => {
    const { api, page } = await openTracking([message(1), message(2, { channel: 'email' }), message(3)])
    await send(sending())
    expect(page.text()).toContain('daha büyük bir hedef kitle')
    expect(optOut(page).text()).toBe('Bu kanaldan çıkar (simülasyon): Hasan Aslan 1, SMS')
    api.messages[2]!.state = 'sent' // somebody else's row stays as it is
    await optOut(page, 1).trigger('click')
    await flushPromises()
    expect(api.consents).toEqual([{ path: '/api/users/2/consents/email', body: { granted: false } }])
    expect(rows(page)[1]!.text()).toContain('gönderilmeden atlanacak')
    expect(rows(page)[2]!.text()).toContain('Bekliyor')
  })

  it('follows the message until it is skipped, also outside the filter', async () => {
    const many = Array.from({ length: 20 }, (_, n) => message(n + 1, { state: n < 14 ? 'sent' : 'pending' }))
    const { api, page } = await openTracking(many, approved(), '?state=pending')
    await send(sending())
    await optOut(page, 1).trigger('click')
    await flushPromises()
    expect(rows(page)[1]!.text()).toContain('gönderilmeden atlanacak')
    Object.assign(api.messages[15]!, { state: 'skipped', last_error: 'consent_withdrawn' })
    await send(sending({ skipped: 2 }))
    expect(rows(page)).toHaveLength(3) // nothing jumps
    expect(rows(page)[1]!.text()).toContain('Atlandı')
    expect(page.get('[data-testid="said"]').text()).toBe('Hasan Aslan 16, SMS: Atlandı.')
    const asked = api.lists.length
    await send(sending({ skipped: 3 }))
    expect(api.lists).toHaveLength(asked) // it is settled
  })

  it('says what becomes of a message that has been tried before', async () => {
    const tried = { attempts: 1, last_error: 'connection_lost' }
    const { api, page } = await openTracking([message(1, tried), message(2, tried)])
    await send(sending())
    expect(rows(page)[0]!.text()).toContain('Yeniden denenecek: Yanıt gelmeden bağlantı koptu')
    await optOut(page).trigger('click')
    await flushPromises()
    expect(rows(page)[0]!.text()).toContain('Yeniden denenmeyecek')
    expect(rows(page)[0]!.text()).not.toContain('Yeniden denenecek')
    Object.assign(api.messages[0]!, { state: 'unknown', last_error: 'consent_withdrawn' })
    await send(sending({ unknown: 1 }))
    expect(rows(page)[0]!.text()).toContain('Belirsiz')
    expect(rows(page)[0]!.text()).toContain('kabul edilmiş olabilir')
  })

  it('says that an accepted message cannot be taken back, also if the list did not know it yet', async () => {
    const { api, page } = await openTracking([message(1)])
    await send(sending())
    expect(rows(page)[0]!.text()).toContain('Bekliyor')
    api.messages[0]!.state = 'sent'
    await optOut(page).trigger('click')
    await flushPromises()
    expect(rows(page)[0]!.text()).toContain('geri alınamaz')
    expect(rows(page)[0]!.text()).toContain('artık kampanya gönderilmeyecek')
  })

  it('does not lose the withdrawal to a list that was read before it', async () => {
    const { api, page } = await openTracking([message(1)])
    await send(sending())
    const slow = later()
    api.next.list.push(() => slow.reply({} as never))
    await button(page, 'Listeyi yenile').trigger('click')
    await optOut(page).trigger('click')
    await flushPromises()
    slow.answer(json({ messages: [message(1)], page: 1, pages: 1, total: 1 }))
    await flushPromises()
    await flushPromises()
    expect(api.consents).toHaveLength(1)
    expect(optOut(page).text()).toContain('Yeniden ekle (simülasyon)')
  })

  it('does not bring back an older state of the row', async () => {
    const { api, page } = await openTracking([message(1)])
    await send(sending())
    const slow = later()
    api.next.list.push(() => slow.reply({} as never), noConnection)
    await button(page, 'Listeyi yenile').trigger('click')
    await optOut(page).trigger('click')
    slow.answer(json({ messages: [message(1, { state: 'sent' })], page: 1, pages: 1, total: 1 }))
    await flushPromises()
    await flushPromises()
    expect(rows(page)[0]!.text()).toContain('son durumu alınamadı')
    expect(rows(page)[0]!.text()).toContain('Kabul edildi')
    expect(optOut(page).text()).toContain('Yeniden ekle (simülasyon)')
  })

  it('lets a click go before the people that it follows', async () => {
    const { api, page } = await openTracking([message(1, { consent: false }), message(2, { consent: false }), message(3)])
    await send(sending())
    api.order.length = 0
    const slow = later()
    api.next.list.push(() => slow.reply({} as never))
    await send(sending({ sent: 180 }))
    await optOut(page, 2).trigger('click')
    slow.answer(json({ messages: [message(1, { consent: false })], page: 1, pages: 1, total: 3 }))
    await flushPromises()
    await flushPromises()
    expect(api.order.slice(0, 2)).toEqual(['list', 'consent'])
    expect(api.order.length).toBeGreaterThan(3) // the others had their turn as well
  })

  it('takes the withdrawal back', async () => {
    const { api, page } = await openTracking([message(1, { consent: false })])
    await send(sending())
    expect(optOut(page).text()).toContain('Yeniden ekle (simülasyon)')
    await optOut(page).trigger('click')
    await flushPromises()
    expect(api.consents[0]?.body).toEqual({ granted: true })
    expect(optOut(page).text()).toContain('Bu kanaldan çıkar')
  })

  it('does not claim anything when the server does not answer, and sends one request for two clicks', async () => {
    const { api, page } = await openTracking([message(1)])
    await send(sending())
    const slow = later()
    api.next.consent.push(() => slow.reply({} as never))
    const pressed = optOut(page).element as HTMLButtonElement
    pressed.focus()
    pressed.click()
    pressed.click()
    await flushPromises()
    expect(api.consents).toHaveLength(1)
    expect(document.activeElement).toBe(pressed)
    expect(pressed.disabled).toBe(false) // that would take the focus away in a browser
    expect(pressed.getAttribute('aria-disabled')).toBe('true')
    expect(rows(page)[0]!.text()).toContain('Kaydediliyor')
    expect(said(page)).toBe('')
    slow.fail()
    await flushPromises()
    expect(said(page)).toContain('belli değil')
    expect(rows(page)[0]!.text()).not.toContain('Kaydediliyor')
    expect(rows(page)[0]!.text()).toContain('İznin değişip değişmediği belli değil')
    expect(optOut(page).text()).toContain('Bu kanaldan çıkar')
  })

  it('keeps names and contacts out of the address and of what the browser stores', async () => {
    const { api, page, router } = await openTracking([message(1)])
    await send(sending())
    await optOut(page).trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).not.toMatch(/Hasan|Aslan|9000/)
    expect([...api.lists, ...api.consents.map((c) => c.path)].join()).not.toMatch(/Hasan|Aslan|9000/)
    expect(document.title).not.toMatch(/Hasan|Aslan|9000/)
    expect(localStorage).toHaveLength(0)
  })
})
