import { flushPromises } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { finished, onlyBrief, withoutText } from '../testing/data'
import { draftOfTest } from '../testing/draft'
import { apiError, fakeApi, later, noAnswer, noConnection, openStream } from '../testing/fakeApi'
import { useGenerate } from './useGenerate'

async function open(start = onlyBrief()) {
  const api = fakeApi(start)
  const { draft, inside, leave } = draftOfTest()
  await draft.load()
  const stream = openStream()
  api.once('GENERATE', stream.reply)
  return { api, draft, stream, leave, generator: inside(() => useGenerate(draft)) }
}

describe('useGenerate', () => {
  it('shows each step and the text, and loads the saved campaign at the end', async () => {
    const { api, draft, stream, generator } = await open()
    const done = generator.start('all')
    await flushPromises()
    expect(generator.running.value).toBe(true)
    expect(generator.step.value).toBe('audience')
    expect(api.sent('GENERATE')[0]?.body).toEqual({ revision: 1, part: 'all' })

    stream.send('segment', { revision: 2, description: ['Şehir: İstanbul'], unsupported: ['kadınlar'], channels: ['sms'] })
    await flushPromises()
    expect(generator.step.value).toBe('counts')
    expect(generator.segment.value?.description).toEqual(['Şehir: İstanbul'])

    stream.send('audience', { matching: 3, sms: 2, email: 1 })
    stream.send('content_delta', { field: 'sms_body', text: 'Mer' })
    stream.send('content_delta', { field: 'sms_body', text: 'haba' })
    await flushPromises()
    expect(generator.step.value).toBe('text')
    expect(generator.counts.value).toEqual({ matching: 3, sms: 2, email: 1 })
    expect(generator.text.value.sms_body).toBe('Merhaba')

    Object.assign(api.state, finished())
    stream.send('content_final', { revision: 3 })
    stream.end()
    expect(await done).toBe(true)
    expect(generator.running.value).toBe(false)
    expect(draft.campaign.value?.revision).toBe(3)
    expect(draft.form.sms_body).toBe('Merhaba {{first_name}}!')
  })

  it('clears the streamed text on content_reset', async () => {
    const { stream, generator } = await open(withoutText())
    void generator.start('messages')
    await flushPromises()
    expect(generator.step.value).toBe('text')
    stream.send('content_delta', { field: 'email_body', text: 'ilk deneme' })
    await flushPromises()
    stream.send('content_reset', {})
    await flushPromises()
    expect(generator.text.value).toEqual({ sms_body: '', email_subject: '', email_body: '' })
    expect(generator.again.value).toBe(true)
  })

  it('shows an error event, throws the streamed text away and keeps the brief', async () => {
    const { api, draft, stream, generator } = await open()
    const done = generator.start('all')
    await flushPromises()
    stream.send('content_delta', { field: 'sms_body', text: 'yarım' })
    stream.send('error', { code: 'cut_off', message: 'Yanıt yarıda kesildi.' })
    stream.end()
    expect(await done).toBe(false)
    expect(generator.error.value).toBe('Yanıt yarıda kesildi.')
    expect(generator.text.value.sms_body).toBe('')
    expect(generator.running.value).toBe(false)
    expect(api.sent('GET')).toHaveLength(2)
    expect(draft.campaign.value?.brief).toBe(onlyBrief().campaign.brief)
  })

  it('treats a stream that ends too early as a failure', async () => {
    const { api, stream, generator } = await open(withoutText())
    const done = generator.start('messages')
    await flushPromises()
    stream.send('content_delta', { field: 'sms_body', text: 'yarım' })
    stream.end()
    expect(await done).toBe(false)
    expect(generator.error.value).toBe('Bağlantı kesildi. Yeni metin kaydedilmedi, tekrar deneyin.')
    expect(generator.text.value.sms_body).toBe('')
    expect(api.sent('GET')).toHaveLength(2)
  })

  it.each([
    ['nobody answers', noConnection, 'Sunucudan yanıt alınamadı. Yeni metin kaydedilmedi'],
    ['the server refuses', () => apiError(500, 'internal', 'Beklenmeyen bir sorun oluştu.'), 'Beklenmeyen bir sorun'],
  ])('ends with a message when %s', async (_, reply, message) => {
    const api = fakeApi(onlyBrief())
    const { draft, inside } = draftOfTest()
    await draft.load()
    api.once('GENERATE', reply)
    const generator = inside(() => useGenerate(draft))
    expect(await generator.start('all')).toBe(false)
    expect(generator.error.value).toContain(message)
    expect(generator.running.value).toBe(false)
  })

  it('does not give up on a long stream', async () => {
    vi.useFakeTimers()
    const { api, generator } = await open()
    void generator.start('all')
    await vi.advanceTimersByTimeAsync(40_000) // the stream was opened at once
    expect(api.sent('GENERATE')[0]?.signal?.aborted).toBe(false)
  })

  it('gives up on a server that never answers', async () => {
    vi.useFakeTimers()
    const api = fakeApi(onlyBrief())
    const { draft, inside } = draftOfTest()
    await draft.load()
    api.once('GENERATE', noAnswer)
    const generator = inside(() => useGenerate(draft))
    const hanging = generator.start('all')
    await vi.advanceTimersByTimeAsync(30_000)
    expect(await hanging).toBe(false)
    expect(generator.error.value).toContain('Sunucudan yanıt alınamadı')
  })

  // C1
  it('knows its own work also when it can only be loaded later', async () => {
    const { api, draft, stream, generator } = await open(finished())
    const done = generator.start('all')
    await flushPromises()
    const written = finished({ revision: 5, rule: { conditions: [] }, channels: ['sms'], draft: { sms_body: 'üretilen', email_subject: '', email_body: '' } })
    Object.assign(api.state, written)
    stream.send('segment', { revision: 4, description: [], unsupported: [], channels: ['sms'] })
    stream.send('content_final', { revision: 5 })
    api.once('GET', noConnection)
    stream.end()
    await done
    expect(draft.loadError.value).not.toBeNull()

    expect(await draft.load()).toBe(true)
    expect(draft.conflict.value).toBeNull()
    expect(draft.form.sms_body).toBe('üretilen')
    expect({ ...draft.edited }).toEqual({ audience: false, text: false })
  })

  // C2
  it('gives up a refused condition, and does not call its own audience a change by others', async () => {
    const { api, draft, stream, generator } = await open(finished())
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Geçersiz.' }] }))
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] } })
    const done = generator.start('all')
    await flushPromises()
    Object.assign(api.state, finished({ revision: 5, rule: { conditions: [] } }))
    stream.send('segment', { revision: 4, description: [], unsupported: [], channels: ['sms', 'email'] })
    stream.send('content_final', { revision: 5 })
    stream.end()
    await done
    expect(draft.conflict.value).toBeNull()
    expect(draft.refused.value).toEqual({})
    expect(draft.form.rule).toEqual({ conditions: [] })
  })

  it('gives it up when it starts, also if nothing comes of it', async () => {
    const { api, draft, stream, generator } = await open(finished())
    const { rule } = draft.form
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Geçersiz.' }] }))
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] } })
    const done = generator.start('all')
    await flushPromises()
    stream.send('error', { code: 'unavailable', message: 'Ulaşılamıyor.' })
    stream.end()
    await done
    expect(draft.form.rule).toEqual(rule)
    expect(draft.saveState.value).toBe('saved')
  })

  it('is forgotten when it is over: the next change by others is one', async () => {
    const { api, draft, stream, generator } = await open(withoutText())
    const done = generator.start('messages')
    await flushPromises()
    Object.assign(api.state, finished())
    stream.send('content_final', { revision: 3 })
    stream.end()
    await done
    Object.assign(api.state, finished({ revision: 4, draft: { sms_body: 'onların', email_subject: '', email_body: '' } }))
    await draft.load()
    expect(draft.conflict.value?.message).toBe('Kampanya başka bir yerde değiştirildi')
  })

  it('replaces a refused text with new messages', async () => {
    const { api, draft, stream, generator } = await open(finished())
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'sms_body', code: 'too_long', message: 'Çok uzun.' }] }))
    draft.save({ sms_body: 'x'.repeat(10_001) })
    void generator.start('messages')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
    stream.end()
  })

  it('still says what somebody else has changed next to it', async () => {
    const { api, draft, stream, generator } = await open(withoutText())
    const done = generator.start('messages')
    await flushPromises()
    Object.assign(api.state, finished({ revision: 5, channels: ['sms'] }))
    stream.send('error', { code: 'conflict', message: 'Kampanya bu arada değişti.' })
    stream.end()
    await done
    expect(draft.conflict.value).toMatchObject({ message: 'Kampanya başka bir yerde değiştirildi', texts: [], parts: [] })
    expect(draft.edited.text).toBe(true)
  })

  it('does not start for a campaign that has just changed, and says so', async () => {
    const { api, draft, generator } = await open(finished())
    Object.assign(api.state, finished({ revision: 4, channels: ['sms'] }))
    draft.save({ sms_body: 'yeni' })
    expect(await generator.start('messages')).toBe(false)
    expect(api.sent('GENERATE')).toHaveLength(0)
    expect(generator.error.value).toBe('Kampanya değiştiği için başlatılmadı.')
  })

  it('starts nothing on a page that is gone', async () => {
    const { api, draft, leave, generator } = await open(finished())
    const slow = later()
    api.once('PATCH', slow.reply)
    draft.save({ sms_body: 'yeni' })
    const starting = generator.start('all')
    await flushPromises()
    leave()
    slow.answer(new Response(JSON.stringify(finished({ revision: 4 }))))
    expect(await starting).toBe(false)
    expect(await generator.start('all')).toBe(false)
    expect(api.sent('GENERATE')).toHaveLength(0)
  })

  it('saves what is waiting first, and starts from that revision', async () => {
    const { api, draft, stream, generator } = await open(finished())
    draft.save({ channels: ['sms'] })
    void generator.start('messages')
    await flushPromises()
    expect(api.calls.slice(-2).map((c) => [c.method, c.body.revision])).toEqual([
      ['PATCH', 3],
      ['POST', 4],
    ])
    stream.end()
  })

  it('says that only the text is missing if it breaks after the audience', async () => {
    const { api, draft, stream, generator } = await open()
    const done = generator.start('all')
    await flushPromises()
    Object.assign(api.state, withoutText()) // the audience is saved, as revision 2
    stream.send('segment', { revision: 2, description: ['Şehir: İstanbul'], unsupported: [], channels: ['sms', 'email'] })
    stream.end()
    await done
    expect(generator.error.value).toBe('Bağlantı kesildi. Yeni metin kaydedilmedi, tekrar deneyin.')
    expect(draft.form.rule).not.toBeNull()
  })

  it('does not say that the text is not saved when it is, or when it cannot know', async () => {
    const { api, stream, generator } = await open(withoutText())
    const done = generator.start('messages')
    await flushPromises()
    Object.assign(api.state, finished()) // revision 3, and the answer is lost
    stream.end()
    expect(await done).toBe(false)
    expect(generator.error.value).toBe('Bağlantı kesildi. Aşağıda kampanyanın son hali var.')

    const next = openStream()
    api.once('GENERATE', next.reply)
    const again = generator.start('messages')
    await flushPromises()
    api.once('GET', noConnection)
    next.end()
    await again
    expect(generator.error.value).toBe('Bağlantı kesildi. Yeni metnin kaydedilip kaydedilmediği bilinmiyor.')
  })

  it('knows its own text from one that somebody else has written meanwhile', async () => {
    const { api, draft, stream, generator } = await open(withoutText())
    const done = generator.start('messages')
    await flushPromises()
    Object.assign(api.state, finished({ revision: 4 })) // ours was 3
    stream.send('content_final', { revision: 3 })
    stream.end()
    await done
    expect(draft.edited.text).toBe(true)

    const next = openStream()
    api.once('GENERATE', next.reply)
    const again = generator.start('all')
    await flushPromises()
    Object.assign(api.state.campaign, { revision: 6 })
    next.send('segment', { revision: 5, description: [], unsupported: [], channels: ['sms'] })
    next.send('content_final', { revision: 6 })
    next.end()
    await again
    expect({ ...draft.edited }).toEqual({ audience: false, text: false })
    expect(draft.conflict.value).toBeNull()
  })

  it('replaces a refused condition with a new audience, but writes no messages for it', async () => {
    const { api, draft, stream, generator } = await open(finished())
    api.once('PATCH', () => apiError(400, 'bad_input', 'Sorun var.', { problems: [{ field: 'audience', code: 'invalid_rule', message: 'Geçersiz.' }] }))
    draft.save({ rule: { conditions: [{ kind: 'abandoned_cart', within_days: 0 }] } })
    expect(await generator.start('messages')).toBe(false)
    expect(api.sent('GENERATE')).toHaveLength(0)
    expect(generator.error.value).toContain('başlatılmadı')
    void generator.start('all')
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
    stream.end()
  })

  it('does not start if that save fails', async () => {
    const { api, draft, generator } = await open(finished())
    api.once('PATCH', noConnection)
    draft.save({ sms_body: 'yeni' })
    expect(await generator.start('all')).toBe(false)
    expect(api.sent('GENERATE')).toHaveLength(0)
    expect(draft.form.sms_body).toBe('yeni')
    expect(generator.error.value).toContain('başlatılmadı')
  })

  it('runs only once at a time', async () => {
    const { api, stream, generator } = await open()
    void generator.start('all')
    expect(await generator.start('all')).toBe(false)
    await flushPromises()
    expect(api.sent('GENERATE')).toHaveLength(1)
    stream.end()
  })

  it('cancels the request when the page goes', async () => {
    const { api, leave, generator } = await open()
    const done = generator.start('all')
    await flushPromises()
    leave()
    expect(await done).toBe(false)
    expect(api.sent('GENERATE')[0]?.signal?.aborted).toBe(true)
    expect(generator.error.value).toBe('')
  })
})
