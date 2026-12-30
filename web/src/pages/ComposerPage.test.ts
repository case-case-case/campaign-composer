import { flushPromises } from '@vue/test-utils'
import { expect, it } from 'vitest'
import { button, hasButton, openApp } from '../testing/app'
import { id, onlyBrief } from '../testing/data'
import { apiError, fakeApi, later } from '../testing/fakeApi'

const path = `/campaigns/${id}`

it('shows the brief of a campaign', async () => {
  fakeApi(onlyBrief())
  const { page } = await openApp(path)
  expect(page.text()).toContain('Kampanya taslağı')
  expect(page.text()).toContain(onlyBrief().campaign.brief)
})

it('shows that it is loading, that nobody answers, and that there is no such campaign', async () => {
  const api = fakeApi(onlyBrief())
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
