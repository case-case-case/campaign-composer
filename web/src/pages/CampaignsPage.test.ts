import { flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { button, openApp } from '../testing/app'
import { finished, id, onlyBrief } from '../testing/data'
import { apiError, fakeApi, json, later, noConnection, openStream } from '../testing/fakeApi'

describe('CampaignsPage', () => {
  it('lists drafts and approved campaigns, each with its page', async () => {
    const api = fakeApi(finished())
    const { campaign } = finished()
    api.once('LIST', () =>
      json({ campaigns: [campaign, { ...campaign, id: 'b', brief: 'Eski', status: 'approved', approved_at: '2026-12-29T08:00:00Z' }] }),
    )
    const { page } = await openApp('/')
    expect(page.text()).toContain('Taslak')
    expect(page.text()).toContain('Onaylandı')
    expect(page.findAll('main li a').map((a) => a.attributes('href'))).toEqual([`/campaigns/${id}`, '/campaigns/b/tracking'])
  })

  it('shows that it is loading', async () => {
    const api = fakeApi(finished())
    api.once('LIST', later().reply)
    const { page } = await openApp('/')
    expect(page.text()).toContain('Kampanyalar yükleniyor')
  })

  it('opens the form at once if there is no campaign yet', async () => {
    const api = fakeApi(finished())
    api.once('LIST', () => json({ campaigns: [] }))
    const { page } = await openApp('/')
    expect(page.text()).toContain('Henüz kampanya yok')
    expect(page.find('[data-testid="brief"]').exists()).toBe(true)
  })

  it('says that the server cannot be reached, and tries again', async () => {
    const api = fakeApi(finished())
    api.once('LIST', noConnection)
    api.once('META', noConnection)
    const { page } = await openApp('/')
    expect(page.text()).toContain('Sunucuya ulaşılamıyor')
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(page.text()).toContain(finished().campaign.brief)
    expect(page.text()).toContain('Mock LLM')
  })

  it('creates a campaign, opens it and starts to generate', async () => {
    const api = fakeApi(onlyBrief())
    api.once('GENERATE', openStream().reply)
    const { page, router } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="brief"]').setValue('Yeni istek')
    await page.get('[data-testid="generate"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(api.sent('CREATE').map((c) => c.body)).toEqual([{ brief: 'Yeni istek' }])
    expect(router.currentRoute.value.fullPath).toBe(`/campaigns/${id}`)
    expect(api.sent('GENERATE').map((c) => c.body)).toEqual([{ revision: 1, part: 'all' }])
  })

  it('asks before a brief is lost, with a link, a reload and "Vazgeç"', async () => {
    const api = fakeApi(finished())
    const { page, router } = await openApp('/')
    const reload = () => {
      const event = new Event('beforeunload', { cancelable: true })
      window.dispatchEvent(event)
      return event.defaultPrevented
    }
    await button(page, 'Yeni kampanya').trigger('click')
    expect(reload()).toBe(false)
    await button(page, 'Vazgeç').trigger('click')

    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="brief"]').setValue('Uzun uzun yazılmış bir istek')
    expect(reload()).toBe(true)
    await button(page, 'Vazgeç').trigger('click')
    await button(page, 'Yazmaya devam et').trigger('click')
    await flushPromises()
    expect(page.get<HTMLTextAreaElement>('[data-testid="brief"]').element.value).toBe('Uzun uzun yazılmış bir istek')

    const leaving = router.push(`/campaigns/${id}`)
    await flushPromises()
    await button(page, 'Sayfada kal').trigger('click')
    await leaving
    expect(router.currentRoute.value.fullPath).toBe('/')

    await button(page, 'Vazgeç').trigger('click')
    await button(page, 'Sil').trigger('click')
    await flushPromises()
    expect(page.find('[data-testid="brief"]').exists()).toBe(false)
    expect(reload()).toBe(false)
    expect(api.sent('CREATE')).toHaveLength(0)
  })

  // H
  it('does not pull the marketer back who has left while the campaign was being created', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const slow = later()
    const { page, router } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="brief"]').setValue('Yeni istek')
    api.once('CREATE', slow.reply)
    await page.get('[data-testid="generate"]').trigger('click')
    const leaving = router.push('/baska')
    await vi.advanceTimersByTimeAsync(3000)
    await button(page, 'Kaydetmeden çık').trigger('click')
    await leaving
    slow.answer(json(onlyBrief()))
    await vi.advanceTimersByTimeAsync(1000)
    expect(router.currentRoute.value.fullPath).toBe('/baska')
    expect(api.sent('GENERATE')).toHaveLength(0)
  })

  it('opens the new campaign if the marketer has stayed', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const slow = later()
    const { page, router } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="brief"]').setValue('Yeni istek')
    api.once('CREATE', slow.reply)
    await page.get('[data-testid="generate"]').trigger('click')
    const leaving = router.push('/baska')
    await vi.advanceTimersByTimeAsync(3000)
    await button(page, 'Sayfada kal').trigger('click')
    await leaving
    slow.answer(json(finished()))
    await vi.advanceTimersByTimeAsync(1000)
    expect(router.currentRoute.value.fullPath).toBe(`/campaigns/${id}`)
  })

  it('goes where the marketer wanted if the campaign is created in time', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const slow = later()
    const { page, router } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="brief"]').setValue('Yeni istek')
    api.once('CREATE', slow.reply)
    await page.get('[data-testid="generate"]').trigger('click')
    const leaving = router.push('/baska')
    await vi.advanceTimersByTimeAsync(1000)
    slow.answer(json(onlyBrief()))
    await leaving
    await vi.advanceTimersByTimeAsync(1000)
    expect(router.currentRoute.value.fullPath).toBe('/baska')
  })

  it('leaves the judgement about a brief to the server', async () => {
    const api = fakeApi(finished())
    api.once('CREATE', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'brief', code: 'empty', message: 'Kampanya isteği boş.' }] }))
    const { page } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="generate"]').trigger('click')
    await flushPromises()
    expect(api.sent('CREATE')).toHaveLength(1)
    expect(page.text()).toContain('Kampanya isteği boş.')
  })

  it('creates one campaign for two clicks', async () => {
    const api = fakeApi(onlyBrief())
    api.once('CREATE', later().reply)
    const { page } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get('[data-testid="brief"]').setValue('Yeni istek')
    const send = page.get<HTMLButtonElement>('[data-testid="generate"]').element
    send.click()
    send.click()
    await flushPromises()
    expect(api.sent('CREATE')).toHaveLength(1)
  })
})
