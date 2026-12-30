import { mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { button, hasButton } from '../testing/app'
import { finished } from '../testing/data'
import { draftOfTest } from '../testing/draft'
import { apiError, fakeApi, noConnection } from '../testing/fakeApi'
import AudiencePanel from './AudiencePanel.vue'

beforeEach(() => void vi.useFakeTimers())

async function open(start = finished()) {
  const api = fakeApi(start)
  const { draft } = draftOfTest()
  await draft.load()
  const panel = mount(AudiencePanel, { props: { draft, cities: api.meta.cities, locked: false }, attachTo: document.body })
  return { api, draft, panel }
}

const save = () => vi.advanceTimersByTimeAsync(600)

describe('AudiencePanel', () => {
  it('describes a condition only in the words of the server', async () => {
    const { api, panel } = await open()
    api.review = () => ({ description: ['Şehir: İstanbul', 'Son 7 günde (sunucunun metni)'] })
    await panel.findAll('button').filter((b) => b.text().startsWith('Değiştir'))[1]!.trigger('click')
    await panel.get('input[inputmode=numeric]').setValue('7')
    expect(panel.text()).not.toContain('Son 30 günde')
    expect(panel.text()).toContain('Koşul güncelleniyor')
    await save()
    expect(panel.text()).toContain('Son 7 günde (sunucunun metni)')
    expect(api.sent('PATCH')[0]?.body.rule).toEqual({
      conditions: [
        { kind: 'city', op: 'in', values: ['İstanbul'] },
        { kind: 'abandoned_cart', within_days: 7 },
      ],
    })
  })

  it('offers the cities that the server knows', async () => {
    const { api, panel } = await open()
    await button(panel, 'Değiştir').trigger('click')
    const cities = panel.findAll('input[type=checkbox]')
    expect(cities.map((c) => (c.element as HTMLInputElement).labels?.[0]?.textContent?.trim())).toEqual(api.meta.cities)
    await cities[1]!.setValue(true)
    await save()
    expect(api.state.campaign.rule?.conditions[0]).toEqual({ kind: 'city', op: 'in', values: ['İstanbul', 'Ankara'] })
  })

  it('sends a number that it cannot read as it was typed, for the server to refuse', async () => {
    const { api, panel } = await open()
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Koşullar geçersiz.' }] }))
    await panel.findAll('button').filter((b) => b.text().startsWith('Değiştir'))[1]!.trigger('click')
    const days = panel.get<HTMLInputElement>('input[inputmode=numeric]')
    await days.setValue('1.000')
    await save()
    expect(api.sent('PATCH')[0]?.body.rule).toMatchObject({ conditions: [{}, { within_days: '1.000' }] })
    expect(days.element.value).toBe('1.000')
    expect(panel.text()).toContain('Koşullar geçersiz.')
    expect(document.getElementById(days.attributes('aria-describedby')!)?.textContent).toContain('Koşullar geçersiz.')
  })

  it('says what is wrong with a refused condition: first that no city is ticked, if none is', async () => {
    const { api, panel } = await open()
    const problem = () => panel.get('.problem').text().replace(/\s+/g, ' ')
    const refuse = () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Koşullar geçersiz.' }] })
    api.once('PATCH', refuse)
    await panel.findAll('button').filter((b) => b.text().startsWith('Değiştir'))[1]!.trigger('click')
    await panel.get('input[inputmode=numeric]').setValue('0')
    await save()
    expect(problem()).toBe('Koşullar geçersiz. Sayılar tam sayı, gün sayısı 1 ile 365 arasında olmalı.')

    await panel.get('input[inputmode=numeric]').setValue('30')
    await panel.findAll('button').find((b) => b.text().startsWith('Değiştir'))!.trigger('click')
    api.once('PATCH', refuse)
    await panel.findAll('input[type=checkbox]')[0]!.setValue(false)
    await save()
    expect(problem()).toBe(
      'Koşullar geçersiz. En az bir şehir seçin. Sayılar tam sayı, gün sayısı 1 ile 365 arasında olmalı.',
    )
  })

  it('does not speak of conditions when there are none', async () => {
    const { panel } = await open(finished({ rule: { conditions: [] } }, { counts: { matching: 5000, sms: 3000, email: 4000 }, description: ['Tüm kullanıcılar'] }))
    expect(panel.text()).toContain('Koşul yok: 5.000 kişinin tamamı seçili.')
    expect(panel.text()).not.toContain('bu koşullara uyuyor')
    const some = await open()
    expect(some.panel.text()).toContain('351 kişi bu koşullara uyuyor.')
    expect(some.panel.text()).not.toContain('Koşul yok')
  })

  it('sends nothing when a value comes from the server', async () => {
    const { api, draft, panel } = await open()
    await panel.findAll('button').filter((b) => b.text().startsWith('Değiştir'))[1]!.trigger('click')
    api.state.campaign.revision = 9
    api.state.campaign.rule = { conditions: [api.state.campaign.rule!.conditions[0]!, { kind: 'abandoned_cart', within_days: 90 }] }
    await draft.load()
    await save()
    expect(panel.get<HTMLInputElement>('input[inputmode=numeric]').element.value).toBe('90')
    expect(api.sent('PATCH')).toHaveLength(0)
  })

  it('shows no old numbers while the audience is being saved, or could not be', async () => {
    const { api, panel } = await open()
    api.once('PATCH', noConnection)
    await button(panel, 'Kaldır').trigger('click')
    expect(panel.text()).toContain('Kişi sayısı güncelleniyor')
    expect(panel.text()).not.toContain('351')
    await save()
    expect(panel.text()).toContain('Koşullar kaydedilince kişiler yeniden sayılır')
    expect(panel.text()).not.toContain('351')
  })

  it('removes a condition and can take that back', async () => {
    const { api, panel } = await open()
    await panel.findAll('button').filter((b) => b.text().startsWith('Kaldır'))[0]!.trigger('click')
    expect(panel.text()).not.toContain('Şehir: İstanbul')
    await save()
    expect(api.state.campaign.rule?.conditions).toEqual([{ kind: 'abandoned_cart', within_days: 30 }])

    await button(panel, 'Geri al').trigger('click')
    await save()
    expect(api.state.campaign.rule?.conditions).toHaveLength(2)
    expect(hasButton(panel, 'Geri al')).toBe(false)
  })

  it('takes back several removals, one after the other', async () => {
    const { api, panel } = await open()
    await button(panel, 'Kaldır').trigger('click')
    await button(panel, 'Kaldır').trigger('click')
    await save()
    expect(api.state.campaign.rule?.conditions).toEqual([])
    await button(panel, 'Geri al').trigger('click')
    await button(panel, 'Geri al').trigger('click')
    await save()
    expect(api.state.campaign.rule).toEqual(finished().campaign.rule)
  })

  it('offers no way back after another change, which it would undo as well', async () => {
    const { panel } = await open()
    await button(panel, 'Kaldır').trigger('click')
    await button(panel, 'Değiştir').trigger('click')
    await panel.get('input[inputmode=numeric]').setValue('7')
    expect(hasButton(panel, 'Geri al')).toBe(false)
  })

  it('says where new conditions come from', async () => {
    const { panel } = await open()
    expect(panel.text()).toContain('kampanya isteğini değiştirin')
  })
})
