import { flushPromises } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import { button, hasButton, openApp } from '../testing/app'
import { finished, id, onlyBrief, withoutText } from '../testing/data'
import { apiError, fakeApi, json, later, noConnection, openStream } from '../testing/fakeApi'

const path = `/campaigns/${id}`
const brief = '[data-testid="brief"]'
const generate = '[data-testid="generate"]'
const sms = '[data-testid="sms-body"]'

describe('ComposerPage', () => {
  it('offers "Mesajları yeniden oluştur" for an audience without text, and no spinner', async () => {
    const api = fakeApi(withoutText())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    expect(page.find('[aria-busy="true"]').exists()).toBe(false)
    expect(page.text()).toContain('Şehir: İstanbul')
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')[0]?.body).toEqual({ revision: 2, part: 'messages' })
  })

  it('asks before it replaces text that was changed by hand', async () => {
    const api = fakeApi(finished())
    api.once('GENERATE', openStream().reply)
    const { page } = await openApp(path)
    await page.get(sms).setValue('elle yazılmış')
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(0)
    await button(page, 'Vazgeç').trigger('click')
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('elle yazılmış')

    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    await button(page, 'Metinleri değiştir').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
  })

  it('does not ask about text that it has just generated', async () => {
    const api = fakeApi(withoutText())
    const [first, second] = [openStream(), openStream()]
    api.once('GENERATE', first.reply)
    api.once('GENERATE', second.reply)
    const { page } = await openApp(path)
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    Object.assign(api.state, finished())
    first.send('content_final', { revision: 3 })
    first.end()
    await flushPromises()
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(2)
  })

  it('never sends a brief that has not changed', async () => {
    const api = fakeApi(onlyBrief())
    api.once('GENERATE', openStream().reply)
    const { page } = await openApp(path)
    await page.get(brief).setValue(onlyBrief().campaign.brief + ' ')
    await page.get(generate).trigger('click')
    await flushPromises()
    expect(api.sent('PATCH')).toHaveLength(0)
    expect(api.sent('GENERATE').map((c) => c.body)).toEqual([{ revision: 1, part: 'all' }])
  })

  it('warns before a new brief clears the audience and the text, and then applies it', async () => {
    const api = fakeApi(finished())
    api.once('GENERATE', openStream().reply)
    const { page } = await openApp(path)
    await page.get(brief).setValue('Yeni istek')
    await flushPromises()
    expect(api.sent('PATCH')).toHaveLength(0)
    await page.get(generate).trigger('click')
    await flushPromises()
    expect(api.sent('PATCH')).toHaveLength(0)
    await button(page, 'Uygula ve oluştur').trigger('click')
    await flushPromises()
    expect(api.sent('PATCH').map((c) => c.body)).toEqual([{ revision: 3, brief: 'Yeni istek' }])
    expect(api.sent('GENERATE').map((c) => c.body)).toEqual([{ revision: 4, part: 'all' }])
  })

  it('locks editing and shows the steps while it generates', async () => {
    const api = fakeApi(onlyBrief())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    await page.get(generate).trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Hedef kitle belirleniyor')
    stream.send('segment', { revision: 2, description: ['Şehir: Ankara'], unsupported: ['kadınlar'], channels: ['sms', 'email'] })
    stream.send('audience', { matching: 30, sms: 20, email: 10 })
    stream.send('content_delta', { field: 'sms_body', text: 'Merhaba' })
    await flushPromises()
    expect(page.text()).toContain('Şehir: Ankara')
    expect(page.text()).toContain('kadınlar')
    expect(page.text()).toContain('20 kişiye SMS')
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('Merhaba')
    expect(page.get<HTMLTextAreaElement>(sms).element.disabled).toBe(true)
    expect(page.get<HTMLButtonElement>('[data-testid="approve"]').element.disabled).toBe(true)
  })

  it('shows why a generation failed, until the marketer goes on by hand', async () => {
    const api = fakeApi(withoutText())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    stream.send('error', { code: 'unavailable', message: 'Yapay zekâya şu anda ulaşılamıyor.' })
    stream.end()
    await flushPromises()
    expect(page.text()).toContain('Yapay zekâya şu anda ulaşılamıyor.')
    expect(page.get<HTMLTextAreaElement>(sms).element.disabled).toBe(false)
    await page.get(sms).setValue('elle yazılmış')
    expect(page.text()).not.toContain('Yapay zekâya şu anda ulaşılamıyor.')
  })

  it('cancels the generation when the marketer leaves', async () => {
    const api = fakeApi(withoutText())
    api.once('GENERATE', openStream().reply)
    const { page, router } = await openApp(path)
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    await router.push('/')
    expect(api.sent('GENERATE')[0]?.signal?.aborted).toBe(true)
  })

  it('saves what is waiting before the page is left', async () => {
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    await page.get(sms).setValue('son anda')
    await router.push('/')
    expect(api.state.campaign.draft.sms_body).toBe('son anda')
  })

  it('asks before it leaves text behind that could not be saved', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', noConnection)
    const { page, router } = await openApp(path)
    await page.get(sms).setValue('kaydedilemeyen')
    const leaving = router.push('/')
    await flushPromises()
    await button(page, 'Sayfada kal').trigger('click')
    await leaving
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('kaydedilemeyen')
  })

  it('shows what was typed after a conflict, so that it can be copied', async () => {
    const api = fakeApi(finished())
    const { page } = await openApp(path)
    api.state.campaign.revision = 9
    await page.get(sms).setValue('benim metnim')
    await page.get('[data-testid="approve"]').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Kampanya başka bir yerde değiştirildi')
    expect(document.activeElement?.id).toBe('conflict') // it is far above the text
    expect(page.findAll('textarea').some((t) => t.element.value === 'benim metnim' && t.element.readOnly)).toBe(true)
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('Merhaba {{first_name}}!')
  })

  it('says that the text is not saved when the server cannot be reached', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', noConnection)
    const { page } = await openApp(path)
    await page.get(sms).setValue('yeni')
    await page.get('[data-testid="approve"]').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Kaydedilmedi')
    expect(page.text()).toContain('Bu metin kaydedilmedi.')
    expect(page.text()).toContain('son kaydedilen metin')
    expect(page.text()).not.toContain('güncelleniyor')
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
    expect(page.text()).not.toContain('Kaydedilmedi')
  })

  it('shows that it is loading, that nobody answers, and that there is no such campaign', async () => {
    const api = fakeApi(finished())
    const slow = later()
    api.once('GET', slow.reply)
    const { page } = await openApp(path)
    expect(page.text()).toContain('Kampanya yükleniyor')
    slow.fail()
    await flushPromises()
    expect(page.text()).toContain('Sunucuya ulaşılamıyor')

    api.once('GET', () => apiError(404, 'not_found', 'Kampanya bulunamadı.'))
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Kampanya bulunamadı.')
    expect(hasButton(page, 'Tekrar dene')).toBe(false)
  })

  it('locks everything if the result of a generation cannot be loaded', async () => {
    const api = fakeApi(withoutText())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    await button(page, 'Mesajları yeniden oluştur').trigger('click')
    await flushPromises()
    api.once('GET', noConnection)
    stream.send('content_final', { revision: 3 })
    stream.end()
    await flushPromises()
    expect(page.text()).toContain('son hali yüklenemedi')
    expect(page.get<HTMLTextAreaElement>(sms).element.disabled).toBe(true)
    Object.assign(api.state, finished())
    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('Merhaba {{first_name}}!')
  })
})

describe('an approved campaign', () => {
  it('opens on its own page, which says how many messages were created', async () => {
    fakeApi(finished({ status: 'approved', approved_at: '2026-12-30T08:00:00Z' }))
    const { page, router } = await openApp(path)
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}/tracking`)
    expect(page.text()).toContain('Kampanya onaylandı')
    expect(page.text()).toContain('233 SMS')
    expect(page.text()).toContain('287 e-posta')
  })

  it('goes there after the approval', async () => {
    fakeApi(finished())
    const { page, router } = await openApp(path)
    await page.get('[data-testid="approve"]').trigger('click')
    await flushPromises()
    await page.get('[data-testid="confirm-approve"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}/tracking`)
  })

  it('sends a draft back to the composer', async () => {
    const api = fakeApi(finished())
    api.once('GET', () => json(finished()))
    const { router } = await openApp(`${path}/tracking`)
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(path)
  })
})
