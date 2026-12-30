import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { finished } from '../testing/data'
import { draftOfTest } from '../testing/draft'
import { apiError, fakeApi, json, later, noAnswer, noConnection } from '../testing/fakeApi'

beforeEach(() => void vi.useFakeTimers())

const pause = (ms: number) => vi.advanceTimersByTimeAsync(ms)

async function open(start = finished()) {
  const api = fakeApi(start)
  const { draft, leave } = draftOfTest()
  await draft.load()
  return { api, draft, leave }
}

type Api = Awaited<ReturnType<typeof open>>['api']

/** Somebody else changes the campaign. */
function elsewhere(api: Api, change: object = {}, text: object = {}) {
  const { campaign } = api.state
  Object.assign(campaign, { revision: campaign.revision + 1, ...change })
  Object.assign(campaign.draft, text)
}

const bodies = (api: Api) => api.sent('PATCH').map((c) => c.body)
const inAnkara = { conditions: [{ kind: 'city' as const, op: 'in' as const, values: ['Ankara'] }] }
const wrongRule = () =>
  apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Koşullar geçersiz.' }] })

describe('saving', () => {
  it('waits until typing has stopped for 600 ms and sends only what changed', async () => {
    const { api, draft } = await open()
    draft.save({ sms_body: 'M' })
    await pause(500)
    draft.save({ sms_body: 'Me' })
    await pause(599)
    expect(api.sent('PATCH')).toHaveLength(0)
    await pause(1)
    expect(bodies(api)).toEqual([{ revision: 3, sms_body: 'Me' }])
    expect(draft.saveState.value).toBe('saved')
  })

  it('sends nothing for a text that is back to what is saved', async () => {
    const { api, draft } = await open()
    const { sms_body, rule } = draft.form
    draft.save({ sms_body: 'M' })
    draft.save({ sms_body, rule: structuredClone(rule!) })
    await pause(600)
    expect(api.sent('PATCH')).toHaveLength(0)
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

    api.state.campaign.revision = 4
    first.answer(json(finished({ revision: 4 })))
    await flushPromises()
    expect(bodies(api)).toEqual([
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
    await pause(5000)
    expect(api.sent('PATCH')).toHaveLength(1)

    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'Merhaba dün' })
    await pause(600)
    draft.save({ sms_body: 'Merhaba dünya' })
    slow.answer(json(finished({ revision: 5 })))
    await flushPromises()
    expect(draft.form.sms_body).toBe('Merhaba dünya')
  })

  it('shows a refusal at its field and still saves the rest', async () => {
    const { api, draft } = await open()
    api.once('PATCH', wrongRule)
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] }, sms_body: 'yeni' })
    await pause(600)
    expect(draft.refused.value).toEqual({ rule: 'Koşullar geçersiz.' })
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
    expect(draft.saveState.value).toBe('refused')
    expect(draft.stateOf('rule')).toBe('unsaved')
    expect(await draft.flush()).toBe('refused')
    expect(api.sent('PATCH')).toHaveLength(2)

    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 7 }] } })
    expect(draft.refused.value).toEqual({})
    expect(await draft.flush()).toBe('saved')
  })
})

describe('a save without an answer', () => {
  it('is not saved if the campaign says so, and is sent again only on request', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    expect(draft.saveState.value).toBe('failed')
    expect(draft.unsure.value).toBe(false)
    expect(draft.form.sms_body).toBe('yeni')
    await pause(60_000)
    expect(api.sent('PATCH')).toHaveLength(1)

    expect(await draft.flush()).toBe('saved')
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
    expect(draft.saveState.value).toBe('saved')
    expect(draft.failure.value).toBe('')
  })

  it('stays open as long as the campaign cannot be read', async () => {
    const { api, draft } = await open()
    api.once('PATCH', api.answerLost)
    api.once('GET', noConnection)
    draft.save({ sms_body: 'yeni ' })
    await pause(600)
    expect(draft.saveState.value).toBe('failed')
    expect(draft.unsure.value).toBe(true)
    expect(draft.failure.value).toContain('ulaşılamıyor')

    expect(await draft.flush()).toBe('saved')
    expect(draft.unsure.value).toBe(false)
    expect(draft.conflict.value).toBeNull()
    expect(api.sent('PATCH')).toHaveLength(1)
    expect(draft.campaign.value?.revision).toBe(4)
  })

  it('counts as saved if the campaign has it', async () => {
    const { api, draft } = await open()
    api.once('PATCH', api.answerLost)
    draft.save({ sms_body: 'yeni', rule: inAnkara })
    await pause(600)
    expect(draft.saveState.value).toBe('saved')
    expect(draft.conflict.value).toBeNull()
  })

  it('also if the server says that something broke', async () => {
    const { api, draft } = await open()
    api.once('PATCH', (call) => {
      void api.answerLost(call).catch(() => {})
      return apiError(500, 'internal', 'Beklenmeyen bir sorun oluştu.')
    })
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    expect(draft.saveState.value).toBe('saved')
    expect(draft.conflict.value).toBeNull()
  })

  it('never puts an older text of ours back into the field', async () => {
    const { api, draft } = await open()
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'Merhaba' })
    await pause(600)
    draft.save({ sms_body: 'Merhaba dünya' })
    elsewhere(api, {}, { sms_body: 'Merhaba' }) // our first save has arrived
    slow.fail()
    await flushPromises()
    expect(draft.form.sms_body).toBe('Merhaba dünya')
    expect(draft.conflict.value).toBeNull()
    expect(await draft.flush()).toBe('saved')
    expect(bodies(api)).toEqual([
      { revision: 3, sms_body: 'Merhaba' },
      { revision: 4, sms_body: 'Merhaba dünya' },
    ])
  })

  it('is still recognised as ours when it arrives late', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    expect(draft.saveState.value).toBe('failed')
    elsewhere(api, {}, { sms_body: 'yeni' })
    expect(await draft.flush()).toBe('saved')
    expect(draft.conflict.value).toBeNull()
  })

  it('lets a newer text go on when an older one arrives late', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'eski' })
    await pause(600)
    draft.save({ sms_body: 'yeni' })
    elsewhere(api, {}, { sms_body: 'eski' })
    expect(await draft.flush()).toBe('saved')
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
    expect(draft.conflict.value).toBeNull()
  })

  it('does not wait forever', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noAnswer)
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    expect(draft.saveState.value).toBe('saving')
    await pause(30_000)
    expect(draft.saveState.value).toBe('failed')
    expect(draft.form.sms_body).toBe('yeni')
  })
})

describe('a page that is gone', () => {
  it('saves nothing any more', async () => {
    const { api, draft, leave } = await open()
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'gönderilmiş' })
    await pause(600)
    draft.save({ sms_body: 'geride bırakılan' })
    leave()
    slow.answer(json(finished({ revision: 4 })))
    await pause(5000)
    expect(bodies(api)).toEqual([{ revision: 3, sms_body: 'gönderilmiş' }])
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
    let done: string | undefined
    void draft.flush().then((outcome) => (done = outcome))
    await flushPromises()
    expect(done).toBeUndefined()

    api.state.campaign.revision = 4
    first.answer(json(finished({ revision: 4 })))
    await flushPromises()
    expect(done).toBe('saved')
    expect(api.state.campaign.draft.sms_body).toBe('iki')
  })
})

describe('a conflict', () => {
  it('loads the campaign again and shows "Kampanya başka bir yerde değiştirildi"', async () => {
    const { api, draft } = await open()
    draft.edited.text = draft.edited.audience = false
    elsewhere(api, { revision: 8 }, { sms_body: 'başkasının metni' })
    draft.save({ email_body: 'benim metnim' })
    await pause(600)
    expect(draft.conflict.value).toEqual({
      message: 'Kampanya başka bir yerde değiştirildi',
      texts: [{ field: 'email_body', text: 'benim metnim' }],
      parts: [],
    })
    expect(draft.form.sms_body).toBe('başkasının metni')
    expect(draft.form.email_body).toBe(finished().campaign.draft.email_body)
    expect(draft.campaign.value?.revision).toBe(8)
    expect(draft.saveState.value).toBe('saved')
    // Somebody may have written that text by hand.
    expect({ ...draft.edited }).toEqual({ audience: true, text: true })
  })

  it('keeps what is typed while the campaign is being loaded again', async () => {
    const { api, draft } = await open()
    elsewhere(api)
    const loading = later()
    api.once('GET', loading.reply)
    draft.save({ sms_body: 'benim' })
    await pause(600)
    draft.save({ sms_body: 'benim metnim' })
    loading.answer(json(api.state))
    await flushPromises()
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'benim metnim' }])
  })

  it('names a lost change of the audience and of the channels', async () => {
    const { api, draft } = await open()
    elsewhere(api)
    draft.save({ rule: inAnkara, channels: ['sms'] })
    await pause(600)
    expect(draft.conflict.value?.parts).toEqual(['rule', 'channels'])
    expect(draft.form.channels).toEqual(['sms', 'email'])
  })

  it('names a refused condition too, and an approval as what it is', async () => {
    const { api, draft } = await open()
    api.once('PATCH', wrongRule)
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] } })
    await pause(600)
    Object.assign(api.state.campaign, { status: 'approved' })
    draft.save({ sms_body: 'geç kaldı' })
    await pause(600)
    expect(draft.conflict.value).toEqual({
      message: 'Kampanya başka bir yerde onaylandı',
      texts: [{ field: 'sms_body', text: 'geç kaldı' }],
      parts: ['rule'],
    })
  })

  it('does not call something lost that the other one has too', async () => {
    const { api, draft } = await open()
    elsewhere(api, { revision: 9 }, { sms_body: 'aynı' })
    draft.save({ sms_body: 'aynı' })
    await pause(600)
    expect(draft.conflict.value).toMatchObject({ texts: [], parts: [] })
  })

  it('keeps the texts of an earlier one', async () => {
    const { api, draft } = await open()
    elsewhere(api)
    draft.save({ sms_body: 'ilk', rule: inAnkara })
    await pause(600)
    elsewhere(api)
    draft.save({ sms_body: 'ikinci', channels: ['sms'] })
    await pause(600)
    expect(draft.conflict.value?.texts.map((t) => t.text)).toEqual(['ilk', 'ikinci'])
    expect(draft.conflict.value?.parts).toEqual(['rule', 'channels'])
  })

  it('makes flush say so, so that nothing is approved or generated by mistake', async () => {
    const { api, draft } = await open()
    elsewhere(api)
    draft.save({ sms_body: 'benim' })
    expect(await draft.flush()).toBe('conflict')
  })

  it('waits if the campaign cannot be read, and keeps the text', async () => {
    const { api, draft } = await open()
    elsewhere(api)
    api.once('GET', noConnection)
    draft.save({ sms_body: 'benim' })
    expect(await draft.flush()).toBe('failed')
    expect(draft.form.sms_body).toBe('benim')
    expect(await draft.flush()).toBe('conflict')
    expect(draft.conflict.value?.texts).toHaveLength(1)
  })

  it('leaves a brief that is being typed in its field, but not after an approval', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'Yeni istek'
    elsewhere(api, { brief: 'Onların isteği' })
    draft.save({ sms_body: 'benim' })
    await pause(600)
    expect(draft.form.brief).toBe('Yeni istek')
    expect(draft.briefChanged.value).toBe(true)
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'benim' }])

    api.state.campaign.status = 'approved'
    await draft.load()
    expect(draft.conflict.value?.texts).toContainEqual({ field: 'brief', text: 'Yeni istek' })
  })
})

describe('load', () => {
  it('marks everything as edited, unless nothing has changed', async () => {
    const { api, draft } = await open()
    draft.edited.text = draft.edited.audience = false
    await draft.load()
    expect(draft.edited.text).toBe(false)
    elsewhere(api, {}, { sms_body: 'elle yazılmış' })
    await draft.load()
    expect({ ...draft.edited }).toEqual({ audience: true, text: true })
  })
})

describe('the brief', () => {
  it('is saved alone, after everything else, and takes the new state', async () => {
    const { api, draft } = await open()
    draft.save({ sms_body: 'yeni' })
    draft.form.brief = 'Yeni istek '
    expect(draft.briefChanged.value).toBe(true)
    expect(await draft.saveBrief()).toBe('done')
    expect(bodies(api)).toEqual([
      { revision: 3, sms_body: 'yeni' },
      { revision: 4, brief: 'Yeni istek ' },
    ])
    expect(draft.form.rule).toBeNull()
    expect(draft.form.sms_body).toBe('')
    expect(draft.briefChanged.value).toBe(false)
  })

  it('does not wait for a refused condition, which it replaces', async () => {
    const { api, draft } = await open()
    api.once('PATCH', wrongRule)
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] } })
    await pause(600)
    draft.form.brief = 'Yeni istek'
    expect(await draft.saveBrief()).toBe('done')
    expect(api.state.campaign.brief).toBe('Yeni istek')
    expect(draft.refused.value).toEqual({})
    expect(draft.saveState.value).toBe('saved')
  })

  it('is not sent if something else could not be saved', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'yeni' })
    draft.form.brief = 'Yeni istek'
    expect(await draft.saveBrief()).toBe('unsaved')
    expect(bodies(api)).toHaveLength(1)
  })

  it('knows after a lost answer whether it was applied', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'Yeni istek'
    api.once('PATCH', noConnection)
    expect(await draft.saveBrief()).toBe('lost')
    expect(draft.form.brief).toBe('Yeni istek')
    expect(draft.form.rule).not.toBeNull()

    api.once('PATCH', api.answerLost)
    expect(await draft.saveBrief()).toBe('done')
    expect(draft.conflict.value).toBeNull()
    expect(draft.form.rule).toBeNull()
  })

  it('says that it does not know, and finds out when the campaign is loaded', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'Yeni istek'
    api.once('PATCH', api.answerLost)
    api.once('GET', noConnection)
    expect(await draft.saveBrief()).toBe('unknown')
    expect(draft.loadError.value).not.toBeNull()

    expect(await draft.load()).toBe(true)
    expect(draft.loadError.value).toBeNull()
    expect(draft.failure.value).toBe('')
    expect(draft.conflict.value).toBeNull()
    expect(draft.briefChanged.value).toBe(false)
    expect(draft.form.rule).toBeNull()
  })

  it('is a conflict if somebody else was faster', async () => {
    const { api, draft } = await open()
    elsewhere(api)
    draft.form.brief = 'Yeni istek'
    expect(await draft.saveBrief()).toBe('conflict')
    expect(draft.conflict.value).not.toBeNull()
    expect(draft.form.brief).toBe('Yeni istek')
    expect(api.state.campaign.brief).toBe(finished().campaign.brief)
  })
})
