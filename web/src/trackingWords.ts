import type { Channel, ChannelTotals, Message, MessageState, Totals } from './api'
import { formatNumber } from './format'

/**
 * "Kabul edildi" is all we know about a message that was sent: the provider took
 * it. Whether it reached the person, nobody tells us, so no word here says so.
 */
export const stateNames: Record<MessageState, string> = {
  pending: 'Bekliyor',
  sending: 'Gönderiliyor',
  sent: 'Kabul edildi',
  failed: 'Başarısız',
  skipped: 'Atlandı',
  unknown: 'Belirsiz',
}

export const stateMeanings: Record<MessageState, string> = {
  pending: 'Sırasını ya da yeniden denenmeyi bekliyor.',
  sending: 'Sağlayıcıya iletiliyor, yanıtı henüz gelmedi.',
  sent: 'Sağlayıcı mesajı kabul etti; kişiye ulaşıp ulaşmadığını bilmiyoruz.',
  failed: 'Sağlayıcı mesajı reddetti ya da deneme hakkı bitti; mesaj gönderilmedi.',
  skipped: 'Kişi onaydan sonra iznini geri çektiği için mesaj gönderilmedi.',
  unknown: 'Sağlayıcının kabul edip etmediğini bilmiyoruz; kişiye iki kez gitmesin diye yeniden göndermiyoruz.',
}

/** The order in the bars and in the table: first what is settled, then what is left. */
export const stateOrder: MessageState[] = ['sent', 'skipped', 'failed', 'unknown', 'sending', 'pending']

export const channelOrder: Channel[] = ['sms', 'email']
export const channelNames: Record<Channel, string> = { sms: 'SMS', email: 'e-posta' }

const pauses = new Map([
  ['throttled', 'Sağlayıcı yavaşlatma istedi'],
  ['unreachable', 'Sağlayıcıya ulaşılamıyor'],
])
export const pauseWords = (reason: string) => pauses.get(reason) ?? reason

const reasons = new Map([
  ['timeout', 'Sağlayıcı zamanında yanıt vermedi'],
  ['connection_lost', 'Yanıt gelmeden bağlantı koptu'],
  ['unreachable', 'Sağlayıcıya ulaşılamadı'],
  ['http_429', 'Sağlayıcı yavaşlatma istedi'],
  ['consent_withdrawn', 'Kişi iznini geri çekti'],
  ['attempts_used_up', 'Deneme hakkı bitti'],
])

/** Why an attempt failed. A code that we don't know is shown as it is. */
export function reasonWords(code: string): string {
  const known = reasons.get(code)
  if (known) return known
  if (/^http_5\d\d$/.test(code)) return 'Sağlayıcıda hata oluştu'
  if (/^http_4\d\d$/.test(code)) return 'Sağlayıcı isteği reddetti'
  if (/^http_\d+$/.test(code)) return 'Sağlayıcı beklenmeyen bir yanıt verdi'
  return code
}

/** How many messages a channel has. The retries are a part of the waiting ones. */
export const totalOf = (channel: ChannelTotals) => stateOrder.reduce((sum, state) => sum + channel[state], 0)

/** All messages of the campaign, by state. */
export function sumOf(totals: Totals) {
  const by = (state: MessageState) => totals.channels.sms[state] + totals.channels.email[state]
  const left = by('sending') + by('pending')
  const settled = by('sent') + by('skipped') + by('failed') + by('unknown')
  return { by, left, settled, all: left + settled }
}

const onlyMessage: Record<MessageState, string> = {
  pending: 'Tek mesaj henüz sonuçlanmadı.',
  sending: 'Tek mesaj henüz sonuçlanmadı.',
  sent: 'Tek mesajı sağlayıcı kabul etti.',
  skipped: 'Tek mesaj atlandı.',
  failed: 'Tek mesaj başarısız oldu.',
  unknown: 'Tek mesaj belirsiz kaldı.',
}

/** The state of the whole campaign in one sentence. */
export function summary(totals: Totals): string {
  const { by, left, settled, all } = sumOf(totals)
  if (all === 1) return onlyMessage[stateOrder.find((state) => by(state) === 1)!]
  if (left > 0) return `${formatNumber(all)} mesajdan ${formatNumber(settled)} tanesi sonuçlandı.`
  if (by('sent') === all) return `${formatNumber(all)} mesajın tamamını sağlayıcı kabul etti.`
  const parts = [
    [by('sent'), 'tanesini sağlayıcı kabul etti'],
    [by('skipped'), 'tanesi atlandı'],
    [by('failed'), 'tanesi başarısız oldu'],
    [by('unknown'), 'tanesi belirsiz kaldı'],
  ] as const
  const said = parts.filter(([count]) => count > 0).map(([count, words]) => `${formatNumber(count)} ${words}`)
  return `${formatNumber(all)} mesajdan ${said.join(', ')}.`
}

const noLaterCampaign = 'Kişiye bu kanaldan artık kampanya gönderilmeyecek.'

/** What a withdrawn consent, or one that was given again, means for this message. */
export function consentWords({ state, attempts, consent }: Message): string {
  if (consent) return state === 'skipped' ? 'İzin yeniden verildi, ama atlanan mesaj gönderilmez.' : ''
  switch (state) {
    case 'pending':
      return `İzin geri çekildi. ${attempts === 0 ? 'Sırası gelince gönderilmeden atlanacak.' : 'Yeniden denenmeyecek.'}`
    case 'sending':
      return 'İzin geri çekildi. Bu mesaj şu anda gönderiliyor, durdurulamayabilir.'
    case 'sent':
      return `Sağlayıcı bu mesajı kabul etti, geri alınamaz. ${noLaterCampaign}`
    default:
      return noLaterCampaign
  }
}

const clock = new Intl.DateTimeFormat('tr-TR', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
export const formatClock = (time: number | string) => clock.format(new Date(time))
