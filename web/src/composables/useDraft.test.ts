import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { finished, id } from '../testing/data'
import { apiError, fakeApi, later, noAnswer, noConnection } from '../testing/fakeApi'
import { useDraft } from './useDraft'

beforeEach(() => void vi.useFakeTimers())

const pause = (ms: number) => vi.advanceTimersByTimeAsync(ms)

async function open(start = finished()) {
  const api = fakeApi(start)
  const draft = useDraft(id)
  await draft.load()
  return { api, draft }
}

describe('saving', () => {
  it('waits until typing has stopped for 600 ms and sends only what changed', async () => {
    const { api, draft } = await open()
    draft.save({ sms_body: 'M' })
    await pause(500)
    draft.save({ sms_body: 'Me' })
    await pause(599)
    expect(api.sent('PATCH')).toHaveLength(0)
    await pause(1)
    expect(api.sent('PATCH').map((c) => c.body)).toEqual([{ revision: 3, sms_body: 'Me' }])
    expect(draft.saveState.value).toBe('saved')
  })

  it('sends one request at a time, each with the newest revision', async () => {
    const { api, draft } = await open()
    const first = later()
    api.once('PATCH', first.reply)
    draft.save({ sms_body: 'bir' })
    await pause(600)
    draft.save({ email_subject: 'iki' })
    await pause(600)
    draft.save({ email_body: 'üç' })
    await pause(5000)
    expect(api.sent('PATCH')).toHaveLength(1)
    expect(draft.saveState.value).toBe('saving')

    first.answer(new Response(JSON.stringify(finished({ revision: 4 }))))
    api.state.campaign.revision = 4
    await flushPromises()
    expect(api.sent('PATCH').map((c) => c.body)).toEqual([
      { revision: 3, sms_body: 'bir' },
      { revision: 4, email_subject: 'iki', email_body: 'üç' },
    ])
    expect(draft.campaign.value?.revision).toBe(5)
  })

  it('never puts the answer of a save over what is being typed', async () => {
    const { api, draft } = await open()
    draft.save({ sms_body: 'Merhaba ' }) // the server saves it without the space
    await pause(600)
    expect(api.state.campaign.draft.sms_body).toBe('Merhaba')
    expect(draft.form.sms_body).toBe('Merhaba ')

    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'Merhaba dün' })
    await pause(600)
    draft.save({ sms_body: 'Merhaba dünya' })
    slow.answer(new Response(JSON.stringify(finished({ revision: 5 }))))
    await flushPromises()
    expect(draft.form.sms_body).toBe('Merhaba dünya')
  })

  it('keeps the text when nobody answers, says so, and tries again on request', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    expect(draft.saveState.value).toBe('failed')
    expect(draft.failure.value).toContain('ulaşılamıyor')
    expect(draft.form.sms_body).toBe('yeni')
    await pause(60_000)
    expect(api.sent('PATCH')).toHaveLength(1)

    expect(await draft.flush()).toBe(true)
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
    expect(draft.saveState.value).toBe('saved')
    expect(draft.failure.value).toBe('')
  })

  it('does not wait forever for an answer', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noAnswer)
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    expect(draft.saveState.value).toBe('saving')
    await pause(30_000)
    expect(draft.saveState.value).toBe('failed')
    expect(draft.form.sms_body).toBe('yeni')
  })

  it('shows a refusal at its field and still saves the rest', async () => {
    const { api, draft } = await open()
    api.once('PATCH', () =>
      apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Koşullar geçersiz.' }] }),
    )
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] }, sms_body: 'yeni' })
    await pause(600)
    expect(draft.refused.value).toEqual({ rule: 'Koşullar geçersiz.' })
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
    expect(draft.saveState.value).toBe('refused')
    expect(await draft.flush()).toBe(false)

    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 7 }] } })
    expect(await draft.flush()).toBe(true)
    expect(draft.refused.value).toEqual({})
  })
})

describe('flush', () => {
  it('sends what is waiting at once, after the request that is on its way', async () => {
    const { api, draft } = await open()
    const first = later()
    api.once('PATCH', first.reply)
    draft.save({ sms_body: 'bir' })
    await pause(600)
    draft.save({ sms_body: 'iki' })
    let done: boolean | undefined
    void draft.flush().then((ok) => (done = ok))
    await flushPromises()
    expect(done).toBeUndefined()

    api.state.campaign.revision = 4
    first.answer(new Response(JSON.stringify(finished({ revision: 4 }))))
    await flushPromises()
    expect(done).toBe(true)
    expect(api.state.campaign.draft.sms_body).toBe('iki')
  })
})

describe('a conflict', () => {
  it('loads the campaign again and shows "Kampanya başka bir yerde değiştirildi"', async () => {
    const { api, draft } = await open()
    Object.assign(api.state.campaign, { revision: 8, draft: { ...api.state.campaign.draft, sms_body: 'başkasının metni' } })
    draft.save({ sms_body: 'benim metnim' })
    await pause(600)
    expect(draft.conflict.value?.message).toBe('Kampanya başka bir yerde değiştirildi')
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'benim metnim' }])
    expect(draft.form.sms_body).toBe('başkasının metni')
    expect(draft.campaign.value?.revision).toBe(8)
    expect(draft.saveState.value).toBe('saved')
  })

  it('keeps what is typed while the campaign is being loaded again', async () => {
    const { api, draft } = await open()
    api.state.campaign.revision = 8
    const loading = later()
    api.once('GET', loading.reply)
    draft.save({ sms_body: 'benim' })
    await pause(600)
    draft.save({ sms_body: 'benim metnim' })
    loading.answer(new Response(JSON.stringify(api.state)))
    await flushPromises()
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'benim metnim' }])
  })

  it('is none if only the answer to our own save got lost', async () => {
    const { api, draft } = await open()
    api.once('PATCH', () => {
      Object.assign(api.state.campaign, { revision: 4, draft: { ...api.state.campaign.draft, sms_body: 'yeni' } })
      return noConnection()
    })
    draft.save({ sms_body: 'yeni ' })
    await pause(600)
    expect(draft.saveState.value).toBe('failed')
    expect(await draft.flush()).toBe(true)
    expect(draft.conflict.value).toBeNull()
    expect(draft.campaign.value?.revision).toBe(4)
  })

  it('makes flush fail, so that nothing is approved or generated by mistake', async () => {
    const { api, draft } = await open()
    api.state.campaign.revision = 8
    draft.save({ sms_body: 'benim' })
    expect(await draft.flush()).toBe(false)
  })
})

describe('the brief', () => {
  it('is saved alone, after everything else, and takes the new state', async () => {
    const { api, draft } = await open()
    draft.save({ sms_body: 'yeni' })
    expect(await draft.saveBrief('Yeni istek')).toBe(true)
    expect(api.sent('PATCH').map((c) => c.body)).toEqual([
      { revision: 3, sms_body: 'yeni' },
      { revision: 4, brief: 'Yeni istek' },
    ])
    expect(draft.form.rule).toBeNull()
    expect(draft.form.sms_body).toBe('')
  })
})
