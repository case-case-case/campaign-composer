import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { CampaignAnswer } from '../api'
import { useDraft } from '../composables/useDraft'
import { finished, id } from '../testing/data'
import { fakeApi } from '../testing/fakeApi'
import MessageEditor from './MessageEditor.vue'

const tooLong = { field: 'sms_body', code: 'too_long', message: '“Abdurrahman Can” adı için 167 karakter oluyor, en fazla 160 olabilir.', length: 167, limit: 160 }

async function open(start: CampaignAnswer = finished(), props: object = {}) {
  const api = fakeApi(start)
  const draft = useDraft(id)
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
    expect(editor.text()).toContain('henüz denetleniyor')
  })

  it('shows the characters after personalisation and the number of SMS', async () => {
    const { editor } = await open(finished({}, { sms_parts: 2 }))
    // "Merhaba Merve!" as the server has written it, not the text with the variable.
    expect(editor.text()).toContain('En uzun örnekte 14 karakter, sınır 160')
    expect(editor.text()).toContain('2 SMS')
  })

  it('shows the length and the reason that the server gives for a text that is too long', async () => {
    const { editor } = await open(finished({}, { problems: [tooLong] }))
    expect(editor.text()).toContain('En uzun haliyle 167 karakter, sınır 160')
    const text = editor.get(field)
    expect(text.attributes('aria-invalid')).toBe('true')
    const described = text.attributes('aria-describedby')!.split(' ').map((name) => document.getElementById(name)?.textContent)
    expect(described.join(' ')).toContain('Abdurrahman Can')
  })

  it('says that the numbers are being updated until the server has answered', async () => {
    vi.useFakeTimers()
    const { api, editor } = await open()
    api.review = () => ({ sms_parts: 3, problems: [tooLong] })
    await editor.get(field).setValue('çok uzun bir metin')
    expect(editor.text()).toContain('Sayılar güncelleniyor')
    expect(editor.text()).not.toContain('14 karakter')
    await vi.advanceTimersByTimeAsync(600)
    expect(editor.text()).toContain('167 karakter')
    expect(editor.text()).toContain('3 SMS')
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

  it('has a label for every field', async () => {
    const { editor } = await open(finished(), { channel: 'email' })
    await flushPromises()
    for (const input of editor.findAll('input, textarea')) {
      expect((input.element as HTMLInputElement).labels).toHaveLength(1)
    }
  })
})
