import { flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { finished, onlyBrief } from '../testing/data'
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

describe('a page that is gone while it waits', () => {
  // E
  it('sends nothing after it has found out what happened to a save', async () => {
    const { api, draft, leave } = await open()
    api.once('PATCH', noConnection)
    api.once('GET', noConnection)
    draft.save({ sms_body: 'yeni' })
    await pause(600)
    const reading = later()
    api.once('GET', reading.reply)
    const flushing = draft.flush()
    await flushPromises()
    leave()
    reading.answer(json(api.state))
    expect(await flushing).toBe('failed')
    expect(api.sent('PATCH')).toHaveLength(1)
  })

  it('does not apply a brief after the save before it', async () => {
    const { api, draft, leave } = await open()
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'yeni' })
    draft.form.brief = 'Yeni istek'
    const applying = draft.saveBrief()
    await flushPromises()
    leave()
    slow.answer(json(finished({ revision: 4 })))
    expect(await applying).toBe('unsaved')
    expect(bodies(api)).toEqual([{ revision: 3, sms_body: 'yeni' }])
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

describe('a change by somebody else', () => {
  it('loads the campaign again and shows "Kampanya başka bir yerde değiştirildi"', async () => {
    const { api, draft } = await open()
    draft.edited.text = draft.edited.audience = false
    elsewhere(api, {}, { sms_body: 'başkasının metni' })
    draft.save({ sms_body: 'benim metnim' })
    await pause(600)
    expect(draft.conflict.value).toMatchObject({
      message: 'Kampanya başka bir yerde değiştirildi',
      changed: ['sms_body'],
      texts: [{ field: 'sms_body', text: 'benim metnim' }],
      parts: [],
    })
    expect(draft.form.sms_body).toBe('başkasının metni')
    expect(draft.campaign.value?.revision).toBe(4)
    expect(draft.saveState.value).toBe('saved')
    // Somebody may have written that text by hand.
    expect({ ...draft.edited }).toEqual({ audience: false, text: true })
  })

  it('leaves what we have typed in another field, and saves it', async () => {
    const { api, draft } = await open()
    elsewhere(api, {}, { sms_body: 'başkasının metni' })
    draft.save({ email_body: 'benim metnim' })
    await pause(600)
    expect(draft.conflict.value).toMatchObject({ texts: [], parts: [] })
    expect(draft.form).toMatchObject({ sms_body: 'başkasının metni', email_body: 'benim metnim' })
    await pause(600)
    expect(api.state.campaign.draft).toMatchObject({ sms_body: 'başkasının metni', email_body: 'benim metnim' })
    expect(draft.saveState.value).toBe('saved')
  })

  it('is not reported if it changes nothing for us', async () => {
    const { api, draft } = await open()
    elsewhere(api) // only the revision
    draft.save({ sms_body: 'yeni' })
    expect(await draft.flush()).toBe('saved')
    expect(draft.conflict.value).toBeNull()
    expect(api.state.campaign.draft.sms_body).toBe('yeni')
  })

  // B
  it('is seen next to a change of ours in the same save', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ channels: ['sms'] })
    await pause(600)
    elsewhere(api, { channels: ['sms'] }, { sms_body: 'hiç görmediğimiz metin' })
    expect(await draft.flush()).toBe('conflict')
    expect(draft.form.sms_body).toBe('hiç görmediğimiz metin')
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya başka bir yerde değiştirildi', texts: [], parts: [] })
  })

  it('keeps what is typed while the campaign is being loaded again', async () => {
    const { api, draft } = await open()
    elsewhere(api, {}, { sms_body: 'onların' })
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
    elsewhere(api, { rule: { conditions: [] }, channels: ['email'] })
    draft.save({ rule: inAnkara, channels: ['sms'] })
    await pause(600)
    expect(draft.conflict.value?.parts).toEqual(['rule', 'channels'])
    expect(draft.form.channels).toEqual(['email'])
  })

  it('names a refused condition too, and an approval as what it is', async () => {
    const { api, draft } = await open()
    api.once('PATCH', wrongRule)
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] } })
    await pause(600)
    Object.assign(api.state.campaign, { status: 'approved' })
    draft.save({ sms_body: 'geç kaldı' })
    await pause(600)
    expect(draft.conflict.value).toMatchObject({
      message: 'Kampanya başka bir yerde onaylandı',
      texts: [{ field: 'sms_body', text: 'geç kaldı' }],
      parts: ['rule'],
    })
  })

  it('keeps the texts of an earlier one', async () => {
    const { api, draft } = await open()
    elsewhere(api, { rule: { conditions: [] } }, { sms_body: 'onların' })
    draft.save({ sms_body: 'ilk', rule: inAnkara })
    await pause(600)
    elsewhere(api, { channels: ['email'] }, { sms_body: 'yine onların' })
    draft.save({ sms_body: 'ikinci', channels: ['sms'] })
    await pause(600)
    expect(draft.conflict.value?.texts.map((t) => t.text)).toEqual(['ilk', 'ikinci'])
    expect(draft.conflict.value?.parts).toEqual(['rule', 'channels'])
    expect(draft.conflict.value?.changed).toEqual(['rule', 'channels', 'sms_body'])
  })

  it('is one also with the text of a save that was refused for it', async () => {
    const { api, draft } = await open()
    elsewhere(api, {}, { sms_body: 'aynı metin' })
    const loading = later()
    api.once('GET', loading.reply)
    draft.save({ sms_body: 'aynı metin' })
    await pause(600)
    draft.save({ sms_body: 'daha yeni' })
    loading.answer(json(api.state))
    await flushPromises()
    expect(draft.form.sms_body).toBe('aynı metin')
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'daha yeni' }])
  })

  it('is not taken for a save of ours that can no longer arrive', async () => {
    const { api, draft } = await open()
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'A' })
    await pause(600)
    elsewhere(api, {}, { sms_body: 'X' })
    expect(await draft.flush()).toBe('conflict')
    draft.conflict.value = null

    elsewhere(api, {}, { sms_body: 'A' })
    await draft.load()
    expect(draft.form.sms_body).toBe('A')
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya başka bir yerde değiştirildi', texts: [] })
  })

  it('is no news once the campaign is approved and nothing was typed', async () => {
    const { api, draft } = await open()
    elsewhere(api, { status: 'approved' }, { sms_body: 'onların' })
    await draft.load()
    expect(draft.campaign.value?.status).toBe('approved')
    expect(draft.conflict.value).toBeNull()
  })

  it('makes flush say so, so that nothing is approved or generated by mistake', async () => {
    const { api, draft } = await open()
    elsewhere(api, {}, { email_body: 'onların' })
    draft.save({ sms_body: 'benim' })
    expect(await draft.flush()).toBe('conflict')
  })

  it('waits if the campaign cannot be read, and keeps the text', async () => {
    const { api, draft } = await open()
    elsewhere(api, {}, { sms_body: 'onların' })
    api.once('GET', noConnection)
    draft.save({ sms_body: 'benim' })
    expect(await draft.flush()).toBe('failed')
    expect(draft.form.sms_body).toBe('benim')
    expect(await draft.flush()).toBe('conflict')
    expect(draft.conflict.value?.texts).toHaveLength(1)
  })

  it('leaves a brief that is being typed in its field, unless the brief itself was replaced', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'Yeni istek'
    elsewhere(api, {}, { sms_body: 'onların' })
    draft.save({ sms_body: 'benim' })
    await pause(600)
    expect(draft.form.brief).toBe('Yeni istek')
    expect(draft.briefChanged.value).toBe(true)
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'benim' }])

    elsewhere(api, { brief: 'Onların isteği', rule: null }, { sms_body: '', email_subject: '', email_body: '' })
    await draft.load()
    expect(draft.form.brief).toBe('Onların isteği')
    expect(draft.conflict.value?.texts).toContainEqual({ field: 'brief', text: 'Yeni istek' })
  })
})

describe('a request of ours that arrives late', () => {
  // A1
  it('an approval: the text corrected since then is shown, not dropped', async () => {
    const { api, draft } = await open()
    api.once('APPROVE', noConnection)
    expect(await draft.approve([])).toBe('lost')
    draft.save({ sms_body: 'düzeltilmiş metin' })
    api.state.campaign.status = 'approved'
    await pause(600)
    expect(draft.campaign.value?.status).toBe('approved')
    expect(draft.form.sms_body).toBe(finished().campaign.draft.sms_body)
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'düzeltilmiş metin' }])
    expect(draft.conflict.value?.message).not.toContain('başka bir yerde')
  })

  it('an approval: is not meant when somebody else approves a later revision', async () => {
    const { api, draft } = await open()
    api.once('APPROVE', noConnection)
    expect(await draft.approve([])).toBe('lost')
    elsewhere(api, {}, { email_body: 'onların' })
    await draft.load()
    draft.conflict.value = null
    draft.save({ sms_body: 'yeni' })
    api.state.campaign.status = 'approved'
    await pause(600)
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya başka bir yerde onaylandı' })
  })

  // A2
  it('a brief: a newer one stays in its field, and what was typed for the old one is shown', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'İlk istek'
    api.once('PATCH', noConnection)
    expect(await draft.saveBrief()).toBe('lost')
    draft.save({ sms_body: 'eski isteğe yazılan' })
    draft.form.brief = 'Daha yeni istek'
    elsewhere(api, { brief: 'İlk istek', rule: null }, { sms_body: '', email_subject: '', email_body: '' })
    await pause(600)
    expect(draft.conflict.value?.texts).toEqual([{ field: 'sms_body', text: 'eski isteğe yazılan' }])
    expect(draft.conflict.value?.message).not.toContain('başka bir yerde')
    expect(draft.form).toMatchObject({ brief: 'Daha yeni istek', rule: null, sms_body: '' })
    expect(draft.briefChanged.value).toBe(true)

    // It can be applied from there.
    expect(await draft.saveBrief()).toBe('done')
    expect(api.state.campaign.brief).toBe('Daha yeni istek')
  })

  it('a brief: the audience does not vanish without a word if nothing was typed', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'İlk istek'
    api.once('PATCH', noConnection)
    expect(await draft.saveBrief()).toBe('lost')
    elsewhere(api, { brief: 'İlk istek', rule: null }, { sms_body: '', email_subject: '', email_body: '' })
    expect(await draft.approve([])).toBe('conflict')
    expect(draft.conflict.value).toMatchObject({ message: 'Önceki isteğiniz geç de olsa uygulandı', texts: [], parts: [] })
  })

  it('a brief: is not meant when somebody else applies the same one that was only typed here', async () => {
    const { api, draft } = await open(onlyBrief())
    draft.form.brief = 'Aynı istek'
    elsewhere(api, { brief: 'Aynı istek' })
    await draft.load()
    expect(draft.briefChanged.value).toBe(false)
    expect(draft.conflict.value).toBeNull()
  })

  it('a brief: is not meant either when it was another one, but the audience does not vanish without a word', async () => {
    const { api, draft } = await open()
    draft.form.brief = 'İlk istek'
    api.once('PATCH', noConnection)
    expect(await draft.saveBrief()).toBe('lost')
    draft.form.brief = 'Aynı istek'
    elsewhere(api, { brief: 'Aynı istek', rule: null }, { sms_body: '', email_subject: '', email_body: '' })
    await draft.load()
    expect(draft.form.rule).toBeNull()
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya başka bir yerde değiştirildi', texts: [], parts: [] })
  })

  // D
  it('a save: a text that was typed back meanwhile stays, and is saved again', async () => {
    const { api, draft } = await open()
    const before = draft.form.sms_body
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'vazgeçilen' })
    await pause(600)
    draft.save({ sms_body: before })
    elsewhere(api, {}, { sms_body: 'vazgeçilen' })
    draft.save({ email_body: 'başka bir alan' })
    expect(await draft.flush()).toBe('saved')
    expect(draft.form.sms_body).toBe(before)
    expect(api.state.campaign.draft.sms_body).toBe(before)
    expect(draft.conflict.value).toBeNull()
  })

  // D, too
  it('a save, and somebody else has changed something as well: the text typed back is not dropped', async () => {
    for (const theirs of [{ email_body: 'onların' }, { sms_body: 'onların' }]) {
      const { api, draft } = await open()
      const before = draft.form.sms_body
      api.once('PATCH', noConnection)
      draft.save({ sms_body: 'vazgeçilen' })
      await pause(600)
      draft.save({ sms_body: before })
      elsewhere(api, { revision: 5 }, { sms_body: 'vazgeçilen', ...theirs })
      expect(await draft.flush()).toBe('conflict')
      const shown = draft.form.sms_body === before || draft.conflict.value?.texts.some((t) => t.text === before)
      expect(shown).toBe(true)
    }
  })

  // F
  it('a save that an approval finds: the page goes on saving what is open', async () => {
    const { api, draft } = await open()
    const before = draft.form.sms_body
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'vazgeçilen' })
    await pause(600)
    draft.save({ sms_body: before })
    expect(await draft.flush()).toBe('saved')
    elsewhere(api, {}, { sms_body: 'vazgeçilen' })
    expect(await draft.approve([])).toBe('lost')
    expect(draft.saveState.value).toBe('saving')
    await pause(600)
    expect(draft.saveState.value).toBe('saved')
    expect(api.state.campaign.draft.sms_body).toBe(before)
  })
})

describe('an older notice, when the campaign is approved', () => {
  const frozen = 'Mesajlar sunucuda kayıtlı olan metinle oluşturuldu ve artık değiştirilemez.'

  /** A text and a condition of ours have been replaced, and the notice is still open. */
  async function withNotice() {
    const opened = await open()
    elsewhere(opened.api, { rule: { conditions: [] } }, { sms_body: 'onların' })
    opened.draft.save({ sms_body: 'benim', rule: inAnkara })
    await pause(600)
    expect(opened.draft.conflict.value).toMatchObject({ changed: ['rule', 'sms_body'], parts: ['rule'] })
    return opened
  }

  it('by us: only has the text, and says which one the messages have', async () => {
    const { draft } = await withNotice()
    expect(await draft.approve([])).toBe('done')
    expect(draft.conflict.value).toEqual({
      message: 'Kampanyayı onayladınız', details: frozen, changed: [], parts: [], texts: [{ field: 'sms_body', text: 'benim' }],
    })
  })

  it('by somebody else: the same', async () => {
    const { api, draft } = await withNotice()
    api.state.campaign.status = 'approved'
    await draft.load()
    expect(draft.conflict.value).toEqual({
      message: 'Kampanya başka bir yerde onaylandı', details: frozen, changed: [], parts: [], texts: [{ field: 'sms_body', text: 'benim' }],
    })
  })

  it('by us, and it lands late: the same, with what was typed since then', async () => {
    const { api, draft } = await withNotice()
    api.once('APPROVE', noConnection)
    expect(await draft.approve([])).toBe('lost')
    draft.save({ email_body: 'düzeltilmiş' })
    api.state.campaign.status = 'approved'
    await pause(600)
    expect(draft.conflict.value).toEqual({
      message: 'Kampanya siz yazarken onaylandı', details: frozen, changed: [], parts: [],
      texts: [{ field: 'sms_body', text: 'benim' }, { field: 'email_body', text: 'düzeltilmiş' }],
    })
  })

  it('by us, and only the answer is lost: says that it is approved, and not by whom', async () => {
    const { api, draft } = await withNotice()
    api.once('APPROVE', api.answerLost)
    await draft.approve([])
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya onaylandı', details: frozen, texts: [{ text: 'benim' }] })
  })

  it('by somebody else, after our approval got lost: does not say that we approved', async () => {
    const { api, draft } = await withNotice()
    api.once('APPROVE', noConnection)
    expect(await draft.approve([])).toBe('lost')
    elsewhere(api, { status: 'approved' }, { email_body: 'onların son hali' })
    draft.save({ email_subject: `${draft.form.email_subject} ` }) // nothing that could get lost
    await pause(600)
    expect(draft.campaign.value?.status).toBe('approved')
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya onaylandı', details: frozen, texts: [{ text: 'benim' }] })
  })

  it('leaves out a text that was approved, and is gone without any', async () => {
    const { api, draft } = await withNotice()
    draft.save({ sms_body: 'benim ' }) // copied back from the notice
    expect(await draft.flush()).toBe('saved')
    expect(draft.conflict.value?.texts).toHaveLength(1)
    api.once('APPROVE', noConnection)
    expect(await draft.approve([])).toBe('lost')
    draft.save({ email_body: 'düzeltilmiş' })
    api.state.campaign.status = 'approved'
    await pause(600)
    expect(draft.conflict.value?.texts).toEqual([{ field: 'email_body', text: 'düzeltilmiş' }])

    const second = await withNotice()
    second.draft.save({ sms_body: 'benim' })
    expect(await second.draft.flush()).toBe('saved')
    expect(await second.draft.approve([])).toBe('done')
    expect(second.draft.conflict.value).toBeNull()
  })
})

describe('an older notice that is closed', () => {
  async function withNotice() {
    const opened = await open()
    elsewhere(opened.api, {}, { sms_body: 'onların' })
    await opened.draft.load()
    expect(opened.draft.conflict.value).not.toBeNull()
    return opened
  }

  it('is no new conflict while a save is on its way', async () => {
    const { api, draft } = await withNotice()
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ email_body: 'benim' })
    const saving = draft.flush()
    await flushPromises()
    draft.conflict.value = null
    elsewhere(api, {}, { email_body: 'benim' }) // it has arrived
    slow.fail()
    expect(await saving).toBe('saved')
    expect(draft.saveState.value).toBe('saved')
  })

  it('is none while the page finds out what happened to the last save', async () => {
    const { api, draft } = await withNotice()
    api.once('PATCH', noConnection)
    api.once('GET', noConnection)
    draft.save({ email_body: 'benim' })
    await pause(600)
    expect(draft.unsure.value).toBe(true)
    const reading = later()
    api.once('GET', reading.reply)
    const saving = draft.flush()
    await flushPromises()
    draft.conflict.value = null
    reading.answer(json(api.state))
    expect(await saving).toBe('saved')
    expect(api.state.campaign.draft.email_body).toBe('benim')
  })

  it('does not hide a new one', async () => {
    const { api, draft } = await withNotice()
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ email_body: 'benim' })
    const saving = draft.flush()
    await flushPromises()
    draft.conflict.value = null
    elsewhere(api, {}, { email_body: 'onların' })
    slow.answer(apiError(409, 'conflict', 'Kampanya bu arada değişti.'))
    expect(await saving).toBe('conflict')
    expect(draft.conflict.value).toMatchObject({ texts: [{ field: 'email_body', text: 'benim' }] })
  })
})

describe('load', () => {
  it('saves what turns out to be open', async () => {
    const { api, draft } = await open()
    const before = draft.form.sms_body
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'vazgeçilen' })
    await pause(600)
    draft.save({ sms_body: before })
    expect(await draft.flush()).toBe('saved')
    api.once('APPROVE', noConnection)
    api.once('GET', noConnection)
    expect(await draft.approve([])).toBe('unknown')
    elsewhere(api, {}, { sms_body: 'vazgeçilen' }) // the first save arrives after all
    await draft.load()
    await pause(600)
    expect(api.state.campaign.draft.sms_body).toBe(before)
    expect(draft.saveState.value).toBe('saved')
  })

  it('marks as edited what somebody else has changed, and nothing else', async () => {
    const { api, draft } = await open()
    draft.edited.text = draft.edited.audience = false
    await draft.load()
    expect({ ...draft.edited }).toEqual({ audience: false, text: false })
    elsewhere(api, {}, { sms_body: 'elle yazılmış' })
    await draft.load()
    expect({ ...draft.edited }).toEqual({ audience: false, text: true })
    elsewhere(api, { channels: ['sms'] })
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
    expect(draft.conflict.value).toMatchObject({ message: 'Önceki isteğiniz geç de olsa uygulandı', texts: [], parts: [] })
    expect(draft.briefChanged.value).toBe(false)
    expect(draft.form.rule).toBeNull()
  })

  it('is a conflict if somebody else was faster', async () => {
    const { api, draft } = await open()
    elsewhere(api, {}, { sms_body: 'onların' })
    draft.form.brief = 'Yeni istek'
    expect(await draft.saveBrief()).toBe('conflict')
    expect(draft.conflict.value).not.toBeNull()
    expect(draft.form.brief).toBe('Yeni istek')
    expect(api.state.campaign.brief).toBe(finished().campaign.brief)
  })
})
