import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { CampaignAnswer } from '../api'
import { finished } from '../testing/data'
import { draftOfTest } from '../testing/draft'
import { apiError, fakeApi, noConnection } from '../testing/fakeApi'
import MessageEditor from './MessageEditor.vue'

const tooLong = { field: 'sms_body', code: 'too_long', message: '“Abdurrahman Can” adı için 167 karakter oluyor, en fazla 160 olabilir.', length: 167, limit: 160 }

async function open(start: CampaignAnswer = finished(), props: object = {}) {
  const api = fakeApi(start)
  const { draft } = draftOfTest()
  await draft.load()
  const editor = mount(MessageEditor, {
    props: { draft, channel: 'sms', locked: false, streamed: null, limits: api.meta.limits, ...props },
    attachTo: document.body,
  })
  return { api, draft, editor }
}

const field = '[data-testid="sms-body"]'

describe('MessageEditor', () => {
  it('is disabled while running, and shows the text as it arrives as a draft', async () => {
    const { editor } = await open(finished(), { locked: true, streamed: { sms_body: 'Merhaba {{fi', email_subject: '', email_body: '' } })
    const text = editor.get<HTMLTextAreaElement>(field).element
    expect(text.disabled).toBe(true)
    expect(text.value).toBe('Merhaba {{fi')
    expect(editor.get<HTMLInputElement>('input[type=checkbox]').element.disabled).toBe(true)
    expect(editor.text()).toContain('henüz denetlenmedi')
  })

  it('shows the characters after personalisation and the number of SMS', async () => {
    // The length for the longest person, which only the server knows.
    const { editor } = await open(finished({}, { sms_parts: 2, lengths: { sms_body: 41 } }))
    expect(editor.text()).toContain('En uzun haliyle 41 karakter, sınır 160.')
    expect(editor.text()).toContain('2 SMS')
    expect(editor.text()).toContain('sığan karakter sayısını azaltır')
  })

  it('shows the length and the reason that the server gives for a text that is too long', async () => {
    const { editor } = await open(finished({}, { problems: [tooLong], lengths: { sms_body: 167 } }))
    expect(editor.text()).toContain('En uzun haliyle 167 karakter, sınır 160')
    const text = editor.get(field)
    expect(text.attributes('aria-invalid')).toBe('true')
    const described = text.attributes('aria-describedby')!.split(' ').map((name) => document.getElementById(name)?.textContent)
    expect(described.join(' ')).toContain('Abdurrahman Can')
  })

  it('says that the numbers are being updated until the server has answered', async () => {
    vi.useFakeTimers()
    const { api, editor } = await open()
    api.review = () => ({ sms_parts: 3, problems: [tooLong], lengths: { sms_body: 167 } })
    await editor.get(field).setValue('çok uzun bir metin')
    expect(editor.text()).toContain('Sayılar güncelleniyor')
    expect(editor.text()).not.toContain('41 karakter')
    await vi.advanceTimersByTimeAsync(600)
    expect(editor.text()).toContain('167 karakter')
    expect(editor.text()).toContain('3 SMS')
  })

  it('says that they wait for a changed audience too, and does not show the old ones after a failure', async () => {
    vi.useFakeTimers()
    const { api, draft, editor } = await open()
    api.once('PATCH', noConnection)
    api.once('GET', noConnection)
    draft.save({ rule: { conditions: [] } })
    await editor.vm.$nextTick()
    expect(editor.text()).toContain('Sayılar güncelleniyor')
    await vi.advanceTimersByTimeAsync(600)
    expect(editor.text()).toContain('Hedef kitle kaydedilince uzunluk yeniden hesaplanır.')
    expect(editor.text()).not.toMatch(/\d+ karakter|\d SMS/)
  })

  it('does not claim that a text is not saved if that is not known', async () => {
    vi.useFakeTimers()
    const { api, editor } = await open()
    api.once('PATCH', noConnection)
    await editor.get(field).setValue('yeni')
    await vi.advanceTimersByTimeAsync(600)
    expect(editor.text()).toContain('Bu metin kaydedilmedi.')

    api.once('PATCH', noConnection)
    api.once('GET', noConnection)
    await editor.get(field).setValue('daha yeni')
    await vi.advanceTimersByTimeAsync(600)
    expect(editor.text()).toContain('Bu metnin kaydedildiği doğrulanamadı.')
  })

  it('shows why a change of the channels was refused', async () => {
    vi.useFakeTimers()
    const { api, editor } = await open()
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'channels', code: 'invalid_channels', message: 'Kanal seçimi geçersiz.' }] }))
    await editor.get('input[type=checkbox]').setValue(false)
    await vi.advanceTimersByTimeAsync(600)
    expect(editor.text()).toContain('Kanal seçimi geçersiz.')
  })

  it('saves that a channel is off and hides its problems', async () => {
    vi.useFakeTimers()
    const { api, editor } = await open(finished({}, { problems: [tooLong] }))
    await editor.get('input[type=checkbox]').setValue(false)
    expect(editor.text()).not.toContain('Abdurrahman Can')
    expect(editor.find(field).exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(600)
    expect(api.sent('PATCH')[0]?.body).toEqual({ revision: 3, channels: ['email'] })

    await editor.get('input[type=checkbox]').setValue(true)
    await vi.advanceTimersByTimeAsync(600)
    expect(api.state.campaign.channels).toEqual(['sms', 'email'])
  })

  it('does not let the last channel be turned off', async () => {
    const { editor } = await open(finished({ channels: ['sms'] }))
    expect(editor.get<HTMLInputElement>('input[type=checkbox]').element.disabled).toBe(true)
    expect(editor.text()).toContain('En az bir kanal açık kalmalı')
  })

  it('has a label for every field, with the name that the text has everywhere', async () => {
    const { editor } = await open(finished(), { channel: 'email' })
    await flushPromises()
    expect(editor.get('label[for=email_subject]').text()).toBe('E-posta konusu')
    for (const input of editor.findAll('input, textarea')) {
      expect((input.element as HTMLInputElement).labels).toHaveLength(1)
    }
  })
})
