import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { button, hasButton, openApp } from '../testing/app'
import { finished, id, onlyBrief, withoutText } from '../testing/data'
import { apiError, fakeApi, json, later, noConnection, openStream } from '../testing/fakeApi'

const path = `/campaigns/${id}`
const brief = '[data-testid="brief"]'
const generate = '[data-testid="generate"]'
const sms = '[data-testid="sms-body"]'
const approve = '[data-testid="approve"]'

const isOpen = (page: VueWrapper, words: string) =>
  page.findAll('dialog').some((d) => (d.element as HTMLDialogElement).open && d.text().includes(words))
const valueOf = (page: VueWrapper, field: string) => page.get<HTMLTextAreaElement>(field).element.value

/** Somebody else changes the SMS. */
function elsewhere(api: ReturnType<typeof fakeApi>) {
  api.state.campaign.revision = 9
  api.state.campaign.draft.sms_body = 'onların metni'
}

/** Whether the browser would ask before a reload. */
function asksBeforeReload(): boolean {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

describe('ComposerPage', () => {
  it('offers "Metinleri yeniden yaz" for an audience without text, and no spinner', async () => {
    const api = fakeApi(withoutText())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    expect(page.find('[aria-busy="true"]').exists()).toBe(false)
    expect(page.text()).toContain('Şehir: İstanbul')
    expect(button(page, 'Metinleri').text()).toBe('Metinleri yeniden yaz')
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')[0]?.body).toEqual({ revision: 2, part: 'messages' })
  })

  it('asks before it replaces text that was changed by hand', async () => {
    const api = fakeApi(finished())
    api.once('GENERATE', openStream().reply)
    const { page } = await openApp(path)
    await page.get(sms).setValue('elle yazılmış')
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(0)
    await button(page, 'Vazgeç').trigger('click')
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('elle yazılmış')

    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    await button(page, 'Metinleri değiştir').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
  })

  it('asks before it replaces text that was only just typed', async () => {
    const api = fakeApi(withoutText())
    const { page } = await openApp(path)
    await page.get('#email_body').setValue('elle yazılmış')
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    expect(isOpen(page, 'Metinler değiştirilsin mi?')).toBe(true)
    expect(api.sent('GENERATE')).toHaveLength(0)
  })

  it('asks before it makes the whole draft again', async () => {
    const api = fakeApi(finished())
    api.once('GENERATE', openStream().reply)
    const { page } = await openApp(path)
    await page.get(generate).trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(0)
    expect(isOpen(page, 'Hepsi yeniden oluşturulsun mu?')).toBe(true)
    await button(page, 'Vazgeç').trigger('click')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(0)
  })

  it('asks before it replaces text that somebody wrote in another tab', async () => {
    const api = fakeApi(withoutText())
    const [first, second] = [openStream(), openStream()]
    api.once('GENERATE', first.reply)
    api.once('GENERATE', second.reply)
    const { page } = await openApp(path)
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    Object.assign(api.state, finished())
    first.send('content_final', { revision: 3 })
    first.end()
    await flushPromises()

    api.state.campaign.revision = 4
    api.state.campaign.draft.sms_body = 'diğer sekmede elle yazıldı'
    await page.get(sms).setValue('bu sekmede')
    await page.get(approve).trigger('click') // saves, and finds the conflict
    await flushPromises()
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    expect(isOpen(page, 'Metinler değiştirilsin mi?')).toBe(true)
    expect(api.sent('GENERATE')).toHaveLength(1)
  })

  it('does not ask about text that it has just generated', async () => {
    const api = fakeApi(withoutText())
    const [first, second] = [openStream(), openStream()]
    api.once('GENERATE', first.reply)
    api.once('GENERATE', second.reply)
    const { page } = await openApp(path)
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    Object.assign(api.state, finished())
    first.send('content_final', { revision: 3 })
    first.end()
    await flushPromises()
    await button(page, 'Metinleri yeniden yaz').trigger('click')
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
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    stream.send('error', { code: 'unavailable', message: 'Yapay zekâya şu anda ulaşılamıyor.' })
    stream.end()
    await flushPromises()
    expect(page.text()).toContain('Yapay zekâya şu anda ulaşılamıyor.')
    expect(page.get<HTMLTextAreaElement>(sms).element.disabled).toBe(false)
    await page.get(sms).setValue('elle yazılmış')
    expect(page.text()).not.toContain('Yapay zekâya şu anda ulaşılamıyor.')
  })

  it('has a place for the news of a generation before one starts', async () => {
    const api = fakeApi(withoutText())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    const places = page.findAll('main [role=status].sr-only').map((p) => p.element)
    expect(places.length).toBeGreaterThan(0)
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    expect(places.some((p) => p.isConnected && p.textContent === 'Mesajlar yazılıyor')).toBe(true)
    stream.send('error', { code: 'refused', message: 'Yapay zekâ kabul etmedi.' })
    stream.end()
    await flushPromises()
    expect(places.some((p) => p.isConnected && p.textContent === 'Yapay zekâ kabul etmedi.')).toBe(true)
  })

  it('says that the preview is about the old audience after a failed change', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', noConnection)
    const { page } = await openApp(path)
    await button(page, 'Kaldır').trigger('click')
    expect(page.text()).toContain('Alıcılar güncelleniyor.')
    await page.get(approve).trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Alıcılar önceki hedef kitleden.')
    expect(page.findAll('figcaption').map((f) => f.text())).toEqual(['Telefonda (önceki hedef kitle)', 'Gelen kutusunda (önceki hedef kitle)'])
  })

  it('cancels the generation when the marketer leaves', async () => {
    const api = fakeApi(withoutText())
    api.once('GENERATE', openStream().reply)
    const { page, router } = await openApp(path)
    await button(page, 'Metinleri yeniden yaz').trigger('click')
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
    elsewhere(api)
    await page.get(sms).setValue('benim metnim')
    await page.get('[data-testid="approve"]').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Kampanya başka bir yerde değiştirildi')
    expect(document.activeElement?.id).toBe('conflict') // it is far above the text
    expect(page.findAll('textarea').some((t) => t.element.value === 'benim metnim' && t.element.readOnly)).toBe(true)
    expect(page.get<HTMLTextAreaElement>(sms).element.value).toBe('onların metni')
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
    await button(page, 'Metinleri yeniden yaz').trigger('click')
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

describe('when the writing starts', () => {
  const heading = (page: VueWrapper) => page.findAll('h2').find((h) => h.text() === 'Mesajlar')!.element

  /** Starts to generate everything, and does something before the text comes. */
  async function write(start = onlyBrief(), meanwhile: (page: VueWrapper) => void = () => {}) {
    const api = fakeApi(start)
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    page.get<HTMLElement>(generate).element.focus()
    await page.get(generate).trigger('pointerdown')
    await page.get(generate).trigger('click')
    await flushPromises()
    if (start.campaign.rule) {
      const confirm = page.findAll('dialog button').find((b) => b.text() === 'Yeniden oluştur')!
      await confirm.trigger('pointerdown')
      await confirm.trigger('click')
    }
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
    Object.assign(api.state, withoutText()) // the audience is saved
    stream.send('segment', { revision: 2, description: ['Şehir: Ankara'], unsupported: [], channels: ['sms', 'email'] })
    await flushPromises()
    expect(scroll).not.toHaveBeenCalled()
    meanwhile(page)
    stream.send('audience', { matching: 30, sms: 20, email: 10 })
    await flushPromises()
    return { api, page, stream, scroll }
  }

  it('brings the messages into view, once', async () => {
    const { page, stream, scroll } = await write()
    expect(scroll.mock.contexts).toEqual([heading(page)])
    expect(scroll).toHaveBeenCalledWith({ block: 'start', behavior: 'smooth' })
    stream.send('content_delta', { field: 'sms_body', text: 'Merhaba' })
    stream.send('content_reset', {})
    await flushPromises()
    expect(scroll).toHaveBeenCalledTimes(1)
  })

  it('does it for a campaign that was just created too', async () => {
    const api = fakeApi(onlyBrief())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp('/')
    await button(page, 'Yeni kampanya').trigger('click')
    await page.get(brief).setValue('Yeni istek')
    page.get<HTMLElement>(generate).element.focus()
    await page.get(generate).trigger('click')
    await flushPromises()
    await flushPromises()
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    stream.send('segment', { revision: 2, description: ['Şehir: Ankara'], unsupported: [], channels: ['sms', 'email'] })
    stream.send('audience', { matching: 30, sms: 20, email: 10 })
    await flushPromises()
    expect(scroll.mock.contexts).toEqual([heading(page)])
  })

  it('does it without an animation for those who want none', async () => {
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(prefers-reduced-motion: reduce)' }))
    const { scroll } = await write()
    expect(scroll).toHaveBeenCalledWith({ block: 'start', behavior: 'instant' })
  })

  it('leaves the page where it is if it was scrolled, with whatever', async () => {
    const { scroll } = await write(onlyBrief(), () => vi.stubGlobal('scrollY', 40))
    expect(scroll).not.toHaveBeenCalled()
  })

  it.each(['wheel', 'touchmove', 'keydown', 'pointerdown'])('leaves the page where it is after a %s of the marketer', async (type) => {
    const { scroll } = await write(onlyBrief(), (page) => page.get('main').element.dispatchEvent(new Event(type, { bubbles: true })))
    expect(scroll).not.toHaveBeenCalled()
  })

  /** Applies a new brief, which takes a while, and generates. */
  async function writeForNewBrief(meanwhile: (page: VueWrapper) => void) {
    const api = fakeApi(finished())
    const [slow, stream] = [later(), openStream()]
    api.once('PATCH', slow.reply)
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView')
    vi.stubGlobal('scrollY', 60)
    await page.get(brief).setValue('Yeni istek')
    await page.get(generate).trigger('click')
    await flushPromises()
    await button(page, 'Uygula ve oluştur').trigger('pointerdown')
    await button(page, 'Uygula ve oluştur').trigger('click')
    await flushPromises()
    meanwhile(page)
    Object.assign(api.state, onlyBrief())
    Object.assign(api.state.campaign, { brief: 'Yeni istek', revision: 4 })
    slow.answer(json(api.state))
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
    stream.send('segment', { revision: 5, description: ['Şehir: Ankara'], unsupported: [], channels: ['sms', 'email'] })
    stream.send('audience', { matching: 30, sms: 20, email: 10 })
    await flushPromises()
    return { page, scroll }
  }

  it('goes there for a new brief, also if the page got so short that the browser went to its top', async () => {
    const { page, scroll } = await writeForNewBrief(() => vi.stubGlobal('scrollY', 0))
    expect(scroll.mock.contexts).toEqual([heading(page)])
  })

  it('leaves the page where it is if it was scrolled while the brief was being saved', async () => {
    const moved = await writeForNewBrief(() => vi.stubGlobal('scrollY', 90))
    expect(moved.scroll).not.toHaveBeenCalled()
    moved.page.unmount()

    const undone = await writeForNewBrief((page) => {
      page.get('main').element.dispatchEvent(new Event('wheel', { bubbles: true }))
      vi.stubGlobal('scrollY', 0) // the browser, because the page got short
    })
    expect(undone.scroll).not.toHaveBeenCalled()
  })

  it('leaves the page where it is if the marketer has gone to something else', async () => {
    const { scroll } = await write(onlyBrief(), (page) => page.get<HTMLElement>('nav a').element.focus())
    expect(scroll).not.toHaveBeenCalled()
  })

  it('takes no focus at all for nothing else', async () => {
    const { page, scroll } = await write(onlyBrief(), (page) => page.get<HTMLElement>(generate).element.blur())
    expect(document.activeElement).toBe(document.body)
    expect(scroll.mock.contexts).toEqual([heading(page)])
  })

  it('does it also after a question, which gives the focus back when it closes', async () => {
    vi.spyOn(HTMLDialogElement.prototype, 'close').mockImplementation(function (this: HTMLDialogElement) {
      if (this.open) document.querySelector<HTMLElement>(generate)!.focus()
      this.open = false
    })
    const { page, scroll } = await write(finished())
    expect(document.activeElement).toBe(page.get(generate).element)
    expect(scroll.mock.contexts).toEqual([heading(page)])
  })

  it('says there too why it failed, because the page has gone there', async () => {
    const { page, stream } = await write()
    const reasons = () => page.findAll('.note--wrong').map((note) => note.text())
    expect(reasons()).toEqual([])
    stream.send('error', { code: 'unavailable', message: 'Yapay zekâya şu anda ulaşılamıyor.' })
    stream.end()
    await flushPromises()
    expect(reasons()).toEqual(['Yapay zekâya şu anda ulaşılamıyor.', 'Yapay zekâya şu anda ulaşılamıyor.'])
    expect(heading(page).closest('.row')!.textContent).toContain('Yapay zekâya şu anda ulaşılamıyor.')
  })

  it('stays at the button that only writes the text anew, which is there already', async () => {
    const { api, page, stream, scroll } = await write()
    stream.send('error', { code: 'unavailable', message: 'Yapay zekâya şu anda ulaşılamıyor.' })
    stream.end()
    await flushPromises()
    expect(scroll).toHaveBeenCalledTimes(1)
    api.once('GENERATE', openStream().reply)
    await button(page, 'Metinleri yeniden yaz').trigger('click') // without a mouse or a key, as by a screen reader
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(2)
    expect(scroll).toHaveBeenCalledTimes(1)
  })
})

describe('a text that was written for another audience', () => {
  const words = 'Bu metin önceki hedef kitleye göre yazıldı. Yeniden okuyun ya da yeniden yazın.'

  it('is marked after a condition was removed, and doesn\'t block the approval', async () => {
    fakeApi(finished())
    const { page } = await openApp(path)
    expect(page.text()).not.toContain(words)
    await button(page, 'Kaldır').trigger('click')
    expect(page.text()).toContain(words)
    await page.get(approve).trigger('click')
    await flushPromises()
    expect(isOpen(page, 'Kampanya onaylansın mı?')).toBe(true)
  })

  it('is not any more once the condition is back', async () => {
    fakeApi(finished())
    const { page } = await openApp(path)
    await button(page, 'Kaldır').trigger('click')
    await button(page, 'Geri al').trigger('click')
    expect(page.text()).not.toContain(words)
  })

  it('is not any more once the same cities are ticked, in whatever order', async () => {
    const start = finished()
    start.campaign.rule = { conditions: [{ kind: 'city', op: 'in', values: ['İstanbul', 'Ankara'] }] }
    fakeApi(start)
    const { page } = await openApp(path)
    await button(page, 'Değiştir').trigger('click')
    const istanbul = page.get('.cities input')
    await istanbul.setValue(false)
    expect(page.text()).toContain(words)
    await istanbul.setValue(true) // it is the last one now
    expect(page.text()).not.toContain(words)
    await page.findAll('.cities input')[2]!.setValue(true)
    expect(page.text()).toContain(words)
  })

  it('is not any more once one of the texts was edited, until the next change', async () => {
    fakeApi(finished())
    const { page } = await openApp(path)
    await page.findAll('button').filter((b) => b.text().startsWith('Değiştir'))[1]!.trigger('click')
    await page.get('input[inputmode=numeric]').setValue('7')
    expect(page.text()).toContain(words)
    await page.get(sms).setValue('elle yazılmış')
    expect(page.text()).not.toContain(words)
    await page.get('input[inputmode=numeric]').setValue('8')
    expect(page.text()).toContain(words)
  })

  it('is not any more once it was written anew, also if it is the same one again', async () => {
    const api = fakeApi(finished())
    const stream = openStream()
    api.once('GENERATE', stream.reply)
    const { page } = await openApp(path)
    await button(page, 'Kaldır').trigger('click')
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    await button(page, 'Metinleri değiştir').trigger('click')
    await flushPromises()
    expect(page.text()).not.toContain(words) // nothing of it is on the screen
    api.state.campaign.revision = 5
    stream.send('content_final', { revision: 5 })
    stream.end()
    await flushPromises()
    expect(valueOf(page, sms)).toBe(finished().campaign.draft.sms_body)
    expect(page.text()).not.toContain(words)
  })

  it('still is if the writing failed', async () => {
    const api = fakeApi(finished())
    api.once('GENERATE', () => apiError(500, 'internal', 'Beklenmeyen bir sorun oluştu.'))
    const { page } = await openApp(path)
    await button(page, 'Kaldır').trigger('click')
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    await button(page, 'Metinleri değiştir').trigger('click')
    await flushPromises()
    expect(page.text()).toContain(words)
  })

  it('is no topic without a text', async () => {
    fakeApi(withoutText())
    const { page } = await openApp(path)
    await button(page, 'Kaldır').trigger('click')
    expect(page.text()).not.toContain(words)
  })
})

describe('leaving the page', () => {
  it('stays and shows the notice when the last save ends in a conflict', async () => {
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    elsewhere(api)
    await page.get(sms).setValue('benim metnim')
    await router.push('/')
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(page.text()).toContain('Kampanya başka bir yerde değiştirildi')
    expect(page.findAll('textarea').some((t) => t.element.value === 'benim metnim')).toBe(true)

    // With the notice open, a link and a reload ask.
    expect(asksBeforeReload()).toBe(true)
    const leaving = router.push('/')
    await flushPromises()
    expect(isOpen(page, 'yalnızca bu sayfada')).toBe(true)
    await button(page, 'Sayfada kal').trigger('click')
    await leaving
    expect(router.currentRoute.value.fullPath).toBe(path)

    await button(page, 'Bu uyarıyı kapat').trigger('click')
    expect(asksBeforeReload()).toBe(false)
    await router.push('/')
    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('goes on if an older notice is closed while it saves', async () => {
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    elsewhere(api)
    await page.get(sms).setValue('benim metnim')
    await page.get(approve).trigger('click')
    await flushPromises()
    const slow = later()
    api.once('PATCH', slow.reply)
    await page.get('#email_body').setValue('son anda')
    const leaving = router.push('/')
    await flushPromises()
    await button(page, 'Bu uyarıyı kapat').trigger('click')
    slow.answer(json(finished({ revision: 10 })))
    await leaving
    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('asks about a brief that is not applied, also while messages are being generated', async () => {
    const api = fakeApi(withoutText())
    const { page, router } = await openApp(path)
    expect(asksBeforeReload()).toBe(false)
    await page.get(brief).setValue('Yeni istek')
    expect(asksBeforeReload()).toBe(true)
    let leaving = router.push('/')
    await flushPromises()
    expect(isOpen(page, 'Kampanya isteğindeki değişiklik uygulanmadı')).toBe(true)
    await button(page, 'Sayfada kal').trigger('click')
    await leaving

    api.once('GENERATE', openStream().reply)
    await button(page, 'Metinleri yeniden yaz').trigger('click')
    await flushPromises()
    leaving = router.push('/')
    await flushPromises()
    expect(isOpen(page, 'Kampanya isteğindeki değişiklik uygulanmadı')).toBe(true)
    expect(api.sent('GENERATE')[0]?.signal?.aborted).toBe(false)
    await button(page, 'Kaydetmeden çık').trigger('click')
    await leaving
    expect(router.currentRoute.value.fullPath).toBe('/')
    expect(api.sent('GENERATE')[0]?.signal?.aborted).toBe(true)
  })

  it('says that it is saving, and asks when that takes more than 3 seconds', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    const slow = later()
    api.once('PATCH', slow.reply)
    await page.get(sms).setValue('yavaş')
    const leaving = router.push('/')
    await vi.advanceTimersByTimeAsync(100)
    expect(page.text()).toContain('Sayfadan çıkmadan önce kaydediliyor')
    expect(isOpen(page, 'Kaydedilmeyen')).toBe(false)
    await vi.advanceTimersByTimeAsync(3000)
    expect(isOpen(page, 'kaydedildiği doğrulanamadı')).toBe(true)

    // The save still ends well, so there is nothing to ask any more.
    slow.answer(json(finished({ revision: 4 })))
    await leaving
    expect(router.currentRoute.value.fullPath).toBe('/')
  })

  it('does not save later what was left behind', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    const slow = later()
    api.once('PATCH', slow.reply)
    await page.get(sms).setValue('ilk hali')
    await vi.advanceTimersByTimeAsync(600)
    await page.get(sms).setValue('vazgeçilen hali')
    const leaving = router.push('/')
    await vi.advanceTimersByTimeAsync(3000)
    await button(page, 'Kaydetmeden çık').trigger('click')
    await leaving
    api.state.campaign.revision = 4
    slow.answer(json(finished({ revision: 4 })))
    await vi.advanceTimersByTimeAsync(5000)
    expect(api.sent('PATCH').map((c) => c.body.sms_body)).toEqual(['ilk hali'])
  })

  it('does not save it in the moment of leaving either', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    const slow = later()
    api.once('PATCH', slow.reply)
    await page.get(sms).setValue('ilk hali')
    await vi.advanceTimersByTimeAsync(600)
    await page.get(sms).setValue('vazgeçilen hali')
    const leaving = router.push('/')
    await vi.advanceTimersByTimeAsync(3000)
    api.state.campaign.revision = 4
    button(page, 'Kaydetmeden çık').element.click()
    slow.answer(json(finished({ revision: 4 }))) // before the page is gone
    await leaving
    await vi.advanceTimersByTimeAsync(5000)
    expect(api.sent('PATCH')).toHaveLength(1)
  })

  it('shows a conflict that comes while it asks', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    const slow = later()
    api.once('PATCH', slow.reply)
    await page.get(sms).setValue('yavaş')
    const leaving = router.push('/')
    await vi.advanceTimersByTimeAsync(3000)
    elsewhere(api)
    slow.answer(apiError(409, 'conflict', 'Kampanya bu arada değişti.'))
    await leaving
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(isOpen(page, 'Kaydedilmeyen')).toBe(false)
    expect(page.text()).toContain('Kampanya başka bir yerde değiştirildi')
  })
})

describe('a request of ours that arrives late', () => {
  // A1
  it('an approval: shows the corrected text, and that the messages have the old one', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page, router } = await openApp(path)
    api.once('APPROVE', noConnection)
    await page.get(approve).trigger('click')
    await flushPromises()
    await page.get('[data-testid="confirm-approve"]').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Kampanya henüz onaylanmadı, tekrar deneyin.')

    await page.get(sms).setValue('düzeltilmiş metin')
    api.state.campaign.status = 'approved'
    await vi.advanceTimersByTimeAsync(600)
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(page.text()).toContain('Kampanya siz yazarken onaylandı')
    expect(page.text()).toContain('Mesajlar sunucuda kayıtlı olan metinle oluşturuldu')
    expect(page.findAll('textarea').map((t) => [t.element.value, t.element.readOnly])).toEqual([['düzeltilmiş metin', true]])
  })

  // A2
  it('a brief: keeps the newer one as not applied, and shows the text for the old one', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page } = await openApp(path)
    api.once('PATCH', noConnection)
    await page.get(brief).setValue('İlk istek')
    await page.get(generate).trigger('click')
    await flushPromises()
    await button(page, 'Uygula ve oluştur').trigger('click')
    await flushPromises()
    expect(page.text()).toContain('İstek henüz uygulanmadı')

    await page.get(brief).setValue('Daha yeni istek')
    await page.get(sms).setValue('eski isteğe yazılan')
    Object.assign(api.state, onlyBrief())
    Object.assign(api.state.campaign, { brief: 'İlk istek', revision: 4 })
    await vi.advanceTimersByTimeAsync(600)
    expect(page.text()).toContain('Önceki isteğiniz geç de olsa uygulandı')
    expect(page.text()).not.toContain('İstek henüz uygulanmadı')
    expect(page.findAll('textarea').filter((t) => t.element.readOnly).map((t) => t.element.value)).toEqual(['eski isteğe yazılan'])
    expect(valueOf(page, brief)).toBe('Daha yeni istek')
    expect(page.text()).toContain('Bu değişiklik henüz uygulanmadı.')
    expect(page.text()).not.toContain('kampanyanın son hali') // the field doesn't show it
    expect(page.text()).not.toContain('Aşağıdaki hedef kitle ve mesajlar') // there are none
    expect(page.text()).not.toContain('Değişen:')
    expect(page.get(generate).text()).toBe('İsteği uygula ve yeniden oluştur')
    expect(asksBeforeReload()).toBe(true)
    expect(page.text()).toContain('Hedef kitle henüz belli değil')
  })
})

// B
describe('a save by somebody else that holds our change and more', () => {
  it('shows the text that we have never seen, before anything can be approved', async () => {
    const api = fakeApi(finished())
    const { page } = await openApp(path)
    api.once('PATCH', () => {
      Object.assign(api.state.campaign, { revision: 4, channels: ['sms'], draft: { ...api.state.campaign.draft, sms_body: 'hiç görülmemiş metin' } })
      return noConnection()
    })
    await page.get('#channel-email').setValue(false)
    await page.get(approve).trigger('click')
    await flushPromises()
    expect(isOpen(page, 'Kampanya onaylansın mı?')).toBe(false)
    expect(page.text()).toContain('Kampanya başka bir yerde değiştirildi')
    expect(page.text()).toContain('Değişen: SMS metni.')
    expect(valueOf(page, sms)).toBe('hiç görülmemiş metin')
    expect(api.sent('APPROVE')).toHaveLength(0)
  })
})

describe('a campaign that somebody else approves', () => {
  /** Approves it elsewhere, while `change` is being typed here. */
  async function approvedElsewhere(change: (page: VueWrapper) => Promise<void>) {
    const api = fakeApi(finished())
    const opened = await openApp(path)
    await change(opened.page)
    api.state.campaign.status = 'approved'
    api.state.campaign.approved_at = '2026-12-30T08:00:00Z'
    await opened.page.get(approve).trigger('click')
    await flushPromises()
    return { api, ...opened }
  }

  it('shows only what was typed and the way to its page', async () => {
    const { api, page, router } = await approvedElsewhere((page) => page.get(sms).setValue('geç kaldı'))
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(page.text()).toContain('Kampanya başka bir yerde onaylandı')
    expect(page.findAll('textarea').map((t) => [t.element.value, t.element.readOnly])).toEqual([['geç kaldı', true]])
    expect(page.find(approve).exists()).toBe(false)
    expect(page.find('main input').exists()).toBe(false)
    expect(api.sent('APPROVE')).toHaveLength(0)

    const link = page.findAll('main a').find((a) => a.attributes('href') === `${path}/tracking`)
    expect(link?.exists()).toBe(true)
    expect(asksBeforeReload()).toBe(true)
    const leaving = router.push(`${path}/tracking`)
    await flushPromises()
    await button(page, 'Kaydetmeden çık').trigger('click')
    await leaving
    expect(router.currentRoute.value.fullPath).toBe(`${path}/tracking`)
  })

  it('says that a change of the audience came too late', async () => {
    const { page, router } = await approvedElsewhere((page) => button(page, 'Kaldır').trigger('click'))
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(page.text()).toContain('Hedef kitledeki değişikliğiniz uygulanmadı.')
  })

  it('keeps a brief that was being typed', async () => {
    vi.useFakeTimers()
    const api = fakeApi(finished())
    const { page } = await openApp(path)
    await page.get(sms).setValue('geç kaldı')
    await page.get(brief).setValue('Yeni istek')
    api.state.campaign.status = 'approved'
    await vi.advanceTimersByTimeAsync(600)
    expect(page.findAll('textarea').map((t) => t.element.value)).toEqual(['Yeni istek', 'geç kaldı'])
    expect(page.text()).toContain('Sizin yazdığınız: kampanya isteği')
  })

  it('goes to its page if there is nothing to show', async () => {
    const { router } = await approvedElsewhere((page) => page.get(sms).setValue(finished().campaign.draft.sms_body + ' '))
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}/tracking`)
  })
})

describe('an older notice, when the campaign is approved', () => {
  /** Our SMS was replaced by somebody else, and the notice with it is still open. */
  async function withNotice() {
    const api = fakeApi(finished())
    const opened = await openApp(path)
    elsewhere(api)
    await opened.page.get(sms).setValue('benim metnim')
    await opened.page.get(approve).trigger('click')
    await flushPromises()
    expect(opened.page.text()).toContain('Değişen: SMS metni.')
    return { api, ...opened }
  }

  async function approveHere(page: VueWrapper) {
    await page.get(approve).trigger('click')
    await flushPromises()
    await page.get('[data-testid="confirm-approve"]').trigger('click')
    await flushPromises()
  }

  /** Only what is true now, and the text to be copied. */
  function expectOnlyTheText(page: VueWrapper, texts: string[]) {
    expect(page.text()).toContain('Mesajlar sunucuda kayıtlı olan metinle oluşturuldu')
    expect(page.text()).not.toContain('Aşağıda kampanyanın son hali var')
    expect(page.text()).not.toContain('Değişen:')
    expect(page.text()).not.toContain('başka bir yerde değiştirildi')
    expect(page.findAll('textarea').map((t) => [t.element.value, t.element.readOnly])).toEqual(texts.map((text) => [text, true]))
    expect(document.activeElement?.id).toBe('conflict')
  }

  it('by the marketer', async () => {
    const { page, router } = await withNotice()
    await approveHere(page)
    expect(router.currentRoute.value.fullPath).toBe(path)
    expectOnlyTheText(page, ['benim metnim'])
  })

  /** Something to save, but nothing that could get lost. */
  async function saveNothingNew(page: VueWrapper) {
    await page.get('#email_body').setValue(`${valueOf(page, '#email_body')} `)
    await page.get(approve).trigger('click')
    await flushPromises()
  }

  it('by somebody else', async () => {
    const { api, page } = await withNotice()
    api.state.campaign.status = 'approved'
    await saveNothingNew(page)
    expectOnlyTheText(page, ['benim metnim'])
    expect(page.text()).toContain('Kampanya başka bir yerde onaylandı')
  })

  it('by the marketer, late', async () => {
    const { api, page } = await withNotice()
    api.once('APPROVE', noConnection)
    await approveHere(page)
    expect(page.text()).toContain('Kampanya henüz onaylanmadı')
    api.state.campaign.status = 'approved'
    await saveNothingNew(page)
    expectOnlyTheText(page, ['benim metnim'])
    expect(page.text()).not.toContain('başka bir yerde')
    expect(page.text()).not.toContain('onayladınız') // it could be somebody else's too
  })

  it('has nothing to show if the marketer has put the text back before', async () => {
    const { page, router } = await withNotice()
    await page.get(sms).setValue('benim metnim')
    await approveHere(page)
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(`${path}/tracking`)
  })
})

describe('a new brief', () => {
  const newBrief = 'Yeni istek'

  async function apply(api: ReturnType<typeof fakeApi>, onceOpen = () => {}) {
    api.once('GENERATE', openStream().reply)
    const opened = await openApp(path)
    onceOpen()
    await opened.page.get(brief).setValue(newBrief)
    await opened.page.get(generate).trigger('click')
    await flushPromises()
    await button(opened.page, 'Uygula ve oluştur').trigger('click')
    await flushPromises()
    return opened
  }

  it('locks the page while it is being applied', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', later().reply)
    const { page } = await apply(api)
    for (const field of [brief, sms]) expect(page.get<HTMLTextAreaElement>(field).element.disabled).toBe(true)
    expect(page.get(generate).attributes('aria-disabled')).toBe('true')
  })

  it('is a conflict if somebody else was faster, and stays in its field', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', (call) => {
      elsewhere(api)
      return apiError(409, 'conflict', `Kampanya bu arada değişti (${call.path}).`)
    })
    const { page } = await apply(api)
    expect(page.text()).toContain('Kampanya başka bir yerde değiştirildi')
    expect(valueOf(page, brief)).toBe(newBrief)
    expect(api.sent('GENERATE')).toHaveLength(0)
  })

  it('goes on if only the answer got lost', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', api.answerLost)
    const { page } = await apply(api)
    expect(page.text()).not.toContain('Kampanya başka bir yerde')
    expect(api.sent('GENERATE').map((c) => c.body)).toEqual([{ revision: 4, part: 'all' }])
  })

  it('says what is known if it did not arrive', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', noConnection)
    const { page } = await apply(api)
    expect(page.text()).toContain('İstek henüz uygulanmadı, tekrar deneyin.')
    expect(valueOf(page, brief)).toBe(newBrief)
    expect(api.sent('GENERATE')).toHaveLength(0)
    expect(valueOf(page, sms)).toBe('Merhaba {{first_name}}!')
  })

  it('says that it does not know, until the campaign can be read', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', api.answerLost)
    const { page } = await apply(api, () => api.once('GET', noConnection))
    expect(page.text()).toContain('uygulanıp uygulanmadığı bilinmiyor')
    expect(page.text()).not.toContain('İstek uygulanmadı')

    await button(page, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(page.text()).not.toContain('bilinmiyor')
    expect(page.text()).not.toContain('Kampanya başka bir yerde')
    expect(valueOf(page, brief)).toBe(newBrief)
    expect(page.get(generate).text()).toBe('Hedef kitleyi ve mesajları oluştur')
  })

  it('shows why the server refuses it', async () => {
    const api = fakeApi(finished())
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'brief', code: 'too_long', message: '2100 karakter, en fazla 2000 olabilir.' }] }))
    const { page } = await apply(api)
    expect(page.text()).toContain('2100 karakter')
    expect(document.activeElement?.id).toBe('brief')
  })

  it('is applied although a condition is refused', async () => {
    const api = fakeApi(finished())
    const { page } = await openApp(path)
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Koşullar geçersiz.' }] }))
    await page.findAll('button').filter((b) => b.text().startsWith('Değiştir'))[1]!.trigger('click')
    await page.get('input[inputmode=numeric]').setValue('0')
    await page.get(approve).trigger('click')
    await flushPromises()
    expect(page.text()).toContain('Koşullar geçersiz.')

    api.once('GENERATE', openStream().reply)
    await page.get(brief).setValue(newBrief)
    await page.get(generate).trigger('click')
    await flushPromises()
    await button(page, 'Uygula ve oluştur').trigger('click')
    await flushPromises()
    expect(api.state.campaign.brief).toBe(newBrief)
    expect(api.sent('GENERATE')).toHaveLength(1)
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
