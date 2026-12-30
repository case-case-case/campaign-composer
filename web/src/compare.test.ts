import { describe, expect, it } from 'vitest'
import { cleared, compare, fields, type Field, type Form, type Known, type Sent } from './compare'
import { same } from './same'

const rule = (city: string) => ({ conditions: [{ kind: 'city' as const, op: 'in' as const, values: [city] }] })
const start: Form = { brief: 'istek', rule: rule('İzmir'), channels: ['sms', 'email'], sms_body: 'eski', email_subject: 'konu', email_body: 'metin' }

/** What we know if nothing was typed or sent, except for what a case says. */
function known(typed: Partial<Form> = {}, sent: Sent[] = [], generated: Field[] = []): Known {
  return { saved: start, typed: { ...start, ...typed }, sent, generated }
}
const edit = (values: Partial<Form>): Sent => ({ values })
const brief = (words: string, over: Partial<Form> = {}): Sent => ({ values: { ...cleared, brief: words }, over: { ...start, brief: words, ...over } })
const afterBrief = (words: string, more: Partial<Form> = {}): Form => ({ ...start, ...cleared, brief: words, ...more })

describe('one text', () => {
  // The server had "eski" before. `sent` are saves without an answer, oldest first.
  it.each([
    // what happened                         typed    sent                server    screen   saved    theirs lost
    ['nothing at all',                       'eski',  [],                 'eski',   'eski',  'eski',  false, false],
    ['typed, and not saved yet',             'yeni',  [],                 'eski',   'yeni',  'eski',  false, false],
    ['somebody else, and nothing typed',     'eski',  [],                 'onların', 'onların', 'onların', true, false],
    ['somebody else, and something typed',   'yeni',  [],                 'onların', 'onların', 'onların', true, true],
    ['somebody else typed the same',         'yeni',  [],                 'yeni',   'yeni',  'yeni',  false, false],
    ['our save has arrived',                 'yeni',  ['yeni'],           'yeni',   'yeni',  'yeni',  false, false],
    ['our save has not arrived',             'yeni',  ['yeni'],           'eski',   'yeni',  'eski',  false, false],
    ['our older save has arrived',           'yeni 2', ['yeni'],          'yeni',   'yeni 2', 'yeni', false, false],
    ['the older one of two',                 'yeni 3', ['yeni', 'yeni 2'], 'yeni',  'yeni 3', 'yeni', false, false],
    ['the newer one of two',                 'yeni 3', ['yeni', 'yeni 2'], 'yeni 2', 'yeni 3', 'yeni 2', false, false],
    ['somebody else instead of our save',    'yeni',  ['yeni'],           'onların', 'onların', 'onların', true, true],
    ['typed back, and our save has arrived', 'eski',  ['yeni'],           'yeni',   'eski',  'yeni',  false, false],
    ['typed back, and it has not arrived',   'eski',  ['yeni'],           'eski',   'eski',  'eski',  false, false],
    ['typed back, and somebody else',        'eski',  ['yeni'],           'onların', 'onların', 'onların', true, true],
  ] as const)('%s', (_, typed, sent, server, screen, saved, theirs, lost) => {
    const result = compare(known({ sms_body: typed }, sent.map((sms_body) => edit({ sms_body }))), { ...start, sms_body: server }, false)
    expect(result).toEqual({
      form: { ...start, sms_body: screen },
      saved: { ...start, sms_body: saved },
      theirs: theirs ? ['sms_body'] : [],
      lost: lost ? ['sms_body'] : [],
    })
  })

  it('is the same with spaces around it, which the server removes', () => {
    const { form, saved, theirs } = compare(known({ sms_body: 'yeni ' }, [edit({ sms_body: 'yeni ' })]), { ...start, sms_body: 'yeni' }, false)
    expect([form.sms_body, saved.sms_body, theirs]).toEqual(['yeni ', 'yeni ', []])
  })
})

describe('several parts', () => {
  it('are decided one by one', () => {
    const typed = { rule: rule('Bursa'), sms_body: 'yeni', email_body: 'yeni metin' }
    const server: Form = { ...start, channels: ['sms'], sms_body: 'onların', email_subject: 'onların konusu' }
    expect(compare(known(typed), server, false)).toEqual({
      form: { ...server, rule: rule('Bursa'), email_body: 'yeni metin' },
      saved: server,
      theirs: ['channels', 'sms_body', 'email_subject'],
      lost: ['sms_body'],
    })
  })

  it('does not take our change plus something more for ours', () => {
    const result = compare(known({ channels: ['sms'] }, [edit({ channels: ['sms'] })]), { ...start, channels: ['sms'], sms_body: 'onların' }, false)
    expect(result).toMatchObject({ form: { channels: ['sms'], sms_body: 'onların' }, theirs: ['sms_body'], lost: [] })
  })

  it.each([
    ['rule', rule('Bursa'), rule('Adana')],
    ['channels', ['sms'], ['email']],
  ] as const)('works for the %s too', (part, typed, theirs) => {
    const server = { ...start, [part]: theirs }
    expect(compare(known({ [part]: typed }), server, false)).toMatchObject({ form: server, theirs: [part], lost: [part] })
    expect(compare(known({ [part]: typed }, [edit({ [part]: typed })]), { ...start, [part]: typed }, false)).toMatchObject({ theirs: [], lost: [] })
  })
})

describe('the brief', () => {
  const typed = { sms_body: 'yeni' }

  it.each<[string, Known, Form, Partial<Form>, Field[], Field[]]>([
    ['one that is being typed stays, whatever else changes',
      known({ brief: 'yeni istek', ...typed }), { ...start, email_body: 'onların' },
      { ...start, brief: 'yeni istek', sms_body: 'yeni', email_body: 'onların' }, ['email_body'], []],
    ['replaced by somebody else: everything typed goes',
      known({ brief: 'yeni istek', ...typed }), afterBrief('onların isteği'),
      afterBrief('onların isteği'), ['brief', 'rule', 'sms_body', 'email_subject', 'email_body'], ['brief', 'sms_body']],
    ['replaced by somebody else, and nothing typed',
      known(), afterBrief('onların isteği', { sms_body: 'onların' }),
      afterBrief('onların isteği', { sms_body: 'onların' }), ['brief', 'rule', 'sms_body', 'email_subject', 'email_body'], []],
    ['replaced by somebody else with what we have typed',
      known({ brief: 'yeni istek', ...typed }), afterBrief('yeni istek'),
      afterBrief('yeni istek'), ['rule', 'sms_body', 'email_subject', 'email_body'], ['sms_body']],
    ['replaced by somebody else after ours got no answer: texts that nobody has touched are not lost',
      known({ brief: 'yeni istek' }, [brief('yeni istek')]), afterBrief('onların isteği', { sms_body: 'onların' }),
      afterBrief('onların isteği', { sms_body: 'onların' }), ['brief', 'sms_body'], ['brief']],
    ['ours has arrived',
      known({ brief: 'yeni istek' }, [brief('yeni istek')]), afterBrief('yeni istek'),
      afterBrief('yeni istek'), [], []],
    ['ours has not arrived',
      known({ brief: 'yeni istek', ...typed }, [brief('yeni istek')]), start,
      { ...start, brief: 'yeni istek', sms_body: 'yeni' }, [], []],
    ['ours arrives late: what was typed for the old one goes, a newer brief stays',
      known({ brief: 'daha yeni istek', channels: ['sms'], ...typed }, [brief('yeni istek')]), afterBrief('yeni istek'),
      { ...afterBrief('yeni istek'), brief: 'daha yeni istek' }, [], ['channels', 'sms_body']],
    ['ours arrives late, after it was taken back',
      known({}, [brief('yeni istek')]), afterBrief('yeni istek'),
      { ...afterBrief('yeni istek'), brief: 'istek' }, [], []],
    ['ours arrives late, and somebody else has written a text for it: a newer brief stays',
      known({ brief: 'daha yeni istek' }, [brief('yeni istek')]), afterBrief('yeni istek', { sms_body: 'onların' }),
      { ...afterBrief('yeni istek', { sms_body: 'onların' }), brief: 'daha yeni istek' }, ['sms_body'], []],
    ['ours has arrived: what was on the screen then was given up',
      known({ brief: 'yeni istek', rule: rule('?'), ...typed }, [brief('yeni istek', { rule: rule('?') })]), afterBrief('yeni istek'),
      afterBrief('yeni istek'), [], ['sms_body']],
    ['ours has arrived, and somebody else has written a text for it',
      known({ brief: 'yeni istek' }, [brief('yeni istek')]), afterBrief('yeni istek', { sms_body: 'onların' }),
      afterBrief('yeni istek', { sms_body: 'onların' }), ['sms_body'], []],
  ])('%s', (_, now, server, screen, theirs, lost) => {
    const result = compare(now, server, false)
    expect(result.form).toEqual(screen)
    expect(result.theirs).toEqual(theirs)
    expect(result.lost).toEqual(lost)
  })
})

describe('an approved campaign', () => {
  it.each<[string, Known, Form, Field[]]>([
    ['nothing typed', known(), start, []],
    ['nothing typed, and changed before', known(), { ...start, sms_body: 'onların' }, []],
    ['with what we have saved', known({ sms_body: 'yeni' }, [edit({ sms_body: 'yeni' })]), { ...start, sms_body: 'yeni' }, []],
    ['before our text', known({ sms_body: 'yeni' }), start, ['sms_body']],
    ['with an older text of ours', known({ sms_body: 'yeni 2' }, [edit({ sms_body: 'yeni' })]), { ...start, sms_body: 'yeni' }, ['sms_body']],
    ['with a text that we have typed back', known({}, [edit({ sms_body: 'yeni' })]), { ...start, sms_body: 'yeni' }, ['sms_body']],
    ['with a late brief of ours, before a newer one', known({ brief: 'daha yeni istek' }, [brief('yeni istek')]), afterBrief('yeni istek'), ['brief']],
    ['before our brief, rule and channels', known({ brief: 'yeni istek', rule: rule('Bursa'), channels: ['sms'] }), start, ['brief', 'rule', 'channels']],
  ])('%s: the screen shows what was approved', (_, now, server, lost) => {
    const result = compare(now, server, true)
    expect(result.form).toEqual(server)
    expect(result.lost).toEqual(lost)
  })
})

describe('a generation of ours', () => {
  const all: Field[] = ['rule', 'channels', 'sms_body', 'email_subject', 'email_body']
  const written: Form = { ...start, rule: rule('Bursa'), channels: ['sms'], sms_body: 'üretilen' }

  it('replaces its parts without a word', () => {
    expect(compare(known({}, [], all), written, false)).toEqual({ form: written, saved: written, theirs: [], lost: [] })
  })
  it('says nothing about the other parts', () => {
    const now = known({ brief: 'yeni istek' }, [], ['sms_body', 'email_subject', 'email_body'])
    expect(compare(now, written, false)).toMatchObject({ form: { ...written, brief: 'yeni istek' }, theirs: ['rule', 'channels'], lost: [] })
  })
})

// Every combination of what can be typed, sent and loaded, for each part and in
// each situation. The rules here are the promises to the marketer.
describe('whatever comes together', () => {
  const values: { [F in Field]: Form[F][] } = {
    brief: ['istek', 'B', 'C', 'D'],
    rule: [rule('İzmir'), rule('B'), rule('C'), null],
    channels: [['sms', 'email'], ['sms'], ['email'], ['email', 'sms']],
    sms_body: ['eski', 'B', 'C', ''],
    email_subject: ['konu', 'B', 'C', ''],
    email_body: ['metin', 'B', 'C', ''],
  }
  const situations = ['draft', 'approved', 'other brief', 'our brief'] as const

  it.each(fields.flatMap((field) => situations.map((situation) => [field, situation] as const)))('%s, %s', (field, situation) => {
    for (const typed of values[field]) for (const server of values[field]) for (const first of [undefined, ...values[field]]) for (const second of [undefined, ...values[field]]) {
      const sent = [first, second].filter((v) => v !== undefined).map((v) => (field === 'brief' ? brief(v as string) : edit({ [field]: v })))
      if (situation === 'our brief') sent.push(brief('E'))
      const now: Form = { ...start, ...(situation === 'other brief' && { brief: 'F' }), ...(situation === 'our brief' && { brief: 'E' }), [field]: server }
      const before = known({ [field]: typed }, sent)
      const { form, saved, theirs, lost } = compare(before, now, situation === 'approved')

      const wasTyped = !same(typed, start[field])
      const onScreen = same(form[field], typed)
      // Nothing that was typed disappears without being named.
      if (wasTyped && !onScreen) expect(lost).toContain(field)
      // Only what isn't on the screen is called lost.
      if (lost.includes(field)) expect(onScreen).toBe(false)
      // The screen shows what was typed or what the server has, and knows which.
      expect(onScreen || same(form[field], server)).toBe(true)
      expect(same(saved[field], server)).toBe(true)
      if (situation === 'approved') expect(form).toEqual({ ...now, [field]: form[field] })
      // Somebody else is named only for a value that we have neither had nor sent.
      const ours = [start[field], typed, ...sent.map((s) => s.values[field])].some((v) => v !== undefined && same(v, server))
      expect(theirs.includes(field)).toBe(!ours)
    }
  })
})
