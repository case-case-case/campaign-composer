import { describe, expect, it } from 'vitest'
import type { MessageState } from './api'
import { completed, message, sending } from './testing/fakeTracking'
import { consentWords, reasonWords, stateMeanings, stateNames, stateOrder, summary } from './trackingWords'

describe('words about sending', () => {
  it('has a word for every state', () => {
    expect(stateOrder.map((state) => stateNames[state]).toSorted()).toEqual(
      ['Atlandı', 'Başarısız', 'Bekliyor', 'Belirsiz', 'Gönderiliyor', 'Kabul edildi'].toSorted(),
    )
  })

  it('does not claim that a message which is being sent has left us', () => {
    // It is reserved first, and can still wait for its turn.
    expect(stateMeanings.sending).toBe('Gönderim için ayrıldı, sağlayıcının yanıtı henüz gelmedi.')
  })

  it.each([
    ['http_500', 'Sağlayıcıda hata oluştu'],
    ['http_503', 'Sağlayıcıda hata oluştu'],
    ['http_429', 'Sağlayıcı yavaşlamamızı istedi'],
    ['http_400', 'Sağlayıcı isteği reddetti'],
    ['http_302', 'Sağlayıcı beklenmeyen bir yanıt verdi'],
    ['timeout', 'Sağlayıcı zamanında yanıt vermedi'],
    ['connection_lost', 'Yanıt gelmeden bağlantı koptu'],
    ['unreachable', 'Sağlayıcıya ulaşılamadı'],
    ['consent_withdrawn', 'Kişi iznini geri çekti'],
    ['attempts_used_up', 'Deneme hakkı bitti'],
    ['something_new', 'something_new'],
    ['http_', 'http_'],
    ['constructor', 'constructor'],
  ])('explains %s', (code, words) => expect(reasonWords(code)).toBe(words))

  it('has a sentence of its own for a campaign with one message', () => {
    const none = { pending: 0, retrying: 0, sending: 0, sent: 0, skipped: 0 }
    expect(summary(sending({ ...none, pending: 1 }, none))).toBe('Tek mesaj henüz sonuçlanmadı.')
    const ends: [MessageState, string][] = [
      ['sent', 'Tek mesajı sağlayıcı kabul etti.'],
      ['skipped', 'Tek mesaj atlandı.'],
      ['failed', 'Tek mesaj başarısız oldu.'],
      ['unknown', 'Tek mesaj belirsiz kaldı.'],
    ]
    for (const [state, words] of ends) expect(summary(completed({ sent: 0, [state]: 1 }, { sent: 0 }))).toBe(words)
  })

  it('says what an opt-out means for the next campaigns', () => {
    expect(consentWords(message(1, { state: 'failed', consent: false }))).toBe(
      'Kişiye bu kanaldan artık kampanya gönderilmeyecek.',
    )
  })
})
