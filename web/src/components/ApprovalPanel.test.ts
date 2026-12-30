import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import type { CampaignAnswer } from '../api'
import { useDraft } from '../composables/useDraft'
import { button } from '../testing/app'
import { finished, id, onlyBrief } from '../testing/data'
import { apiError, fakeApi, later, noConnection } from '../testing/fakeApi'
import ApprovalPanel from './ApprovalPanel.vue'

const everyone = { key: 'targets_everyone', message: 'Hedef kitle çok geniş.' }
const link = { key: 'foreign_urls', message: 'İstekte olmayan bağlantı var.' }
const problem = { field: 'sms_body', code: 'too_long', message: 'SMS çok uzun.' }

async function open(start: CampaignAnswer = finished(), props: object = {}) {
  const api = fakeApi(start)
  const draft = useDraft(id)
  await draft.load()
  const panel = mount(ApprovalPanel, { props: { draft, running: false, briefChanged: false, ...props }, attachTo: document.body })
  const approve = panel.get<HTMLButtonElement>('[data-testid="approve"]')
  const confirm = panel.get<HTMLButtonElement>('[data-testid="confirm-approve"]')
  const dialog = panel.get('dialog').element as HTMLDialogElement
  return { api, draft, panel, approve, confirm, dialog }
}

describe('ApprovalPanel', () => {
  it('is disabled with problems, and lists each one', async () => {
    const { panel, approve } = await open(finished({}, { problems: [problem, { field: 'email_body', code: 'empty', message: 'E-posta metni boş.' }] }))
    expect(approve.element.disabled).toBe(true)
    // Each says which text it is about, once.
    expect(panel.findAll('li').map((li) => li.text())).toEqual(['SMS metni: SMS çok uzun.', 'E-posta metni boş.'])
  })

  it('takes the marketer to the field of a problem', async () => {
    const { panel } = await open(finished({}, { problems: [problem] }))
    const field = document.createElement('textarea')
    field.id = 'sms_body'
    document.body.append(field)
    await button(panel, 'SMS çok uzun.').trigger('click')
    expect(document.activeElement).toBe(field)
  })

  it('leads to the brief as long as there is no audience', async () => {
    const { panel } = await open(onlyBrief())
    const brief = document.createElement('textarea')
    brief.id = 'brief'
    document.body.append(brief)
    await button(panel, 'Hedef kitle henüz belli değil').trigger('click')
    expect(document.activeElement).toBe(brief)
  })

  it('is disabled while running, and says why', async () => {
    const { panel, approve } = await open(finished(), { running: true })
    expect(approve.element.disabled).toBe(true)
    expect(panel.text()).toContain('oluşturulurken onaylanamaz')
  })

  it('is disabled while a change of the brief is not applied', async () => {
    const { panel, approve } = await open(finished(), { briefChanged: true })
    expect(approve.element.disabled).toBe(true)
    expect(panel.text()).toContain('Kampanya isteğindeki değişiklik uygulanmadı')
  })

  it('is never called ready while something is not checked or not saved', async () => {
    vi.useFakeTimers()
    const { api, draft, panel, approve } = await open()
    expect(panel.text()).toContain('Onaya hazır')
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'yeni' })
    await flushPromises()
    expect(panel.get('h2').text()).toBe('Değişiklikler denetleniyor')
    await vi.advanceTimersByTimeAsync(600)
    expect(panel.text()).not.toContain('Onaya hazır')
    expect(panel.text()).toContain('Son değişiklikler kaydedilmedi.')
    expect(approve.element.disabled).toBe(true)
    await button(panel, 'Tekrar dene').trigger('click')
    await flushPromises()
    expect(panel.get('h2').text()).toBe('Onaya hazır')
  })

  it('leaves out the problems of a channel that has just been turned off', async () => {
    const { draft, panel } = await open(finished({}, { problems: [problem] }))
    draft.save({ channels: ['email'] })
    await flushPromises()
    expect(panel.text()).not.toContain('SMS çok uzun.')
  })

  it('has a checkbox for each confirmation and sends their keys', async () => {
    const { api, draft, panel, approve, confirm, dialog } = await open(finished({}, { confirmations: [everyone, link] }))
    const boxes = panel.findAll('input[type=checkbox]')
    expect(boxes).toHaveLength(2)
    await boxes[0]!.setValue(true)
    expect(approve.element.disabled).toBe(true)
    await boxes[1]!.setValue(true)
    expect(approve.element.disabled).toBe(false)

    await approve.trigger('click')
    await flushPromises()
    expect(dialog.open).toBe(true)
    expect(api.sent('APPROVE')).toHaveLength(0)
    await confirm.trigger('click')
    await flushPromises()
    expect(api.sent('APPROVE').map((c) => c.body)).toEqual([{ revision: 3, confirmed: ['targets_everyone', 'foreign_urls'] }])
    expect(draft.campaign.value?.status).toBe('approved')
  })

  it('repeats the numbers in the dialog and says that there is no way back', async () => {
    const { panel, approve } = await open(finished({ channels: ['sms'] }))
    await approve.trigger('click')
    await flushPromises()
    const words = panel.get('dialog').text()
    expect(words).toContain('233')
    expect(words).not.toContain('287')
    expect(words).toContain('geri alınamaz')
  })

  it('unticks the confirmations when the revision changes', async () => {
    vi.useFakeTimers()
    const { draft, panel, approve } = await open(finished({}, { confirmations: [everyone] }))
    await panel.get('input[type=checkbox]').setValue(true)
    draft.save({ sms_body: 'yeni' })
    await vi.advanceTimersByTimeAsync(600)
    expect(panel.get<HTMLInputElement>('input[type=checkbox]').element.checked).toBe(false)
    expect(approve.element.disabled).toBe(true)
  })

  it('waits for a pending save, and asks with the numbers after it', async () => {
    const { api, draft, panel, approve, dialog } = await open()
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'yeni' })
    await approve.trigger('click')
    await flushPromises()
    expect(api.sent('PATCH')).toHaveLength(1)
    expect(dialog.open).toBe(false)

    slow.answer(new Response(JSON.stringify(finished({ revision: 4 }, { counts: { matching: 9, sms: 7, email: 8 } }))))
    await flushPromises()
    expect(dialog.open).toBe(true)
    expect(panel.get('dialog').text()).toContain('7')
  })

  it('does not ask if that save brings a new problem or a new confirmation', async () => {
    const { api, draft, panel, approve, dialog } = await open()
    api.review = () => ({ confirmations: [link] })
    draft.save({ sms_body: 'https://example.com' })
    await approve.trigger('click')
    await flushPromises()
    expect(dialog.open).toBe(false)
    expect(document.activeElement?.id).toBe('approval-title') // the button is disabled now
    expect(panel.text()).toContain('İstekte olmayan bağlantı var.')
    expect(api.sent('APPROVE')).toHaveLength(0)
  })

  it('takes the question back when the campaign changes under it', async () => {
    vi.useFakeTimers()
    const { draft, approve, dialog } = await open()
    await approve.trigger('click')
    await flushPromises()
    expect(dialog.open).toBe(true)
    draft.save({ sms_body: 'son anda' })
    await vi.advanceTimersByTimeAsync(600)
    expect(dialog.open).toBe(false)
  })

  it('approves once, however often the button is pressed', async () => {
    const { api, approve, confirm } = await open()
    const slow = later()
    api.once('APPROVE', slow.reply)
    await approve.trigger('click')
    await flushPromises()
    confirm.element.click()
    confirm.element.click()
    await flushPromises()
    expect(confirm.element.disabled).toBe(true)
    confirm.element.click()
    slow.answer(new Response(JSON.stringify(finished({ status: 'approved' }))))
    await flushPromises()
    expect(api.sent('APPROVE')).toHaveLength(1)
  })

  it('shows why the server refuses, also what no review has said', async () => {
    const { api, panel, approve, confirm, dialog } = await open()
    api.once('APPROVE', () => apiError(422, 'invalid', 'Kampanya bu haliyle onaylanamaz.', { problems: [{ field: 'sms_body', code: 'empty', message: 'Bu metin bazı kişiler için boş kalıyor.' }] }))
    await approve.trigger('click')
    await flushPromises()
    await confirm.trigger('click')
    await flushPromises()
    expect(dialog.open).toBe(false)
    expect(panel.text()).toContain('Kampanya bu haliyle onaylanamaz.')
    expect(panel.text()).toContain('Bu metin bazı kişiler için boş kalıyor.')
  })

  it('finds out whether the campaign was approved when the answer got lost', async () => {
    const { api, draft, panel, approve, confirm } = await open()
    api.once('APPROVE', noConnection)
    await approve.trigger('click')
    await flushPromises()
    await confirm.trigger('click')
    await flushPromises()
    expect(draft.campaign.value?.status).toBe('draft')
    expect(panel.text()).toContain('Kampanya onaylanmadı')

    api.once('APPROVE', () => {
      api.state.campaign.status = 'approved'
      return noConnection()
    })
    await approve.trigger('click')
    await flushPromises()
    await confirm.trigger('click')
    await flushPromises()
    expect(draft.campaign.value?.status).toBe('approved')
    expect(panel.text()).not.toContain('Kampanya onaylanmadı')
  })

  it('does not claim to know if it cannot find out', async () => {
    const { api, panel, approve, confirm } = await open()
    api.once('APPROVE', noConnection)
    api.once('GET', noConnection)
    await approve.trigger('click')
    await flushPromises()
    await confirm.trigger('click')
    await flushPromises()
    expect(panel.text()).toContain('onaylanıp onaylanmadığı bilinmiyor')
    expect(approve.element.disabled).toBe(true)
  })
})
