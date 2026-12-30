import { describe, expect, it } from 'vitest'
import { reasonWords, stateNames, stateOrder } from './trackingWords'

describe('words about sending', () => {
  it('has a word for every state', () => {
    expect(stateOrder.map((state) => stateNames[state]).toSorted()).toEqual(
      ['Atlandı', 'Başarısız', 'Bekliyor', 'Belirsiz', 'Gönderiliyor', 'Kabul edildi'].toSorted(),
    )
  })

  it.each([
    ['http_500', 'Sağlayıcıda hata oluştu'],
    ['http_503', 'Sağlayıcıda hata oluştu'],
    ['http_429', 'Sağlayıcı yavaşlatma istedi'],
    ['http_400', 'Sağlayıcı isteği reddetti'],
    ['http_302', 'Sağlayıcı beklenmeyen bir yanıt verdi'],
    ['timeout', 'Sağlayıcı zamanında yanıt vermedi'],
    ['connection_lost', 'Yanıt gelmeden bağlantı koptu'],
    ['unreachable', 'Sağlayıcıya ulaşılamadı'],
    ['consent_withdrawn', 'Kişi izni geri çekti'],
    ['attempts_used_up', 'Deneme hakkı bitti'],
    ['something_new', 'something_new'],
    ['http_', 'http_'],
    ['constructor', 'constructor'],
  ])('explains %s', (code, words) => expect(reasonWords(code)).toBe(words))
})
