import type { Campaign, CampaignAnswer, Review } from '../api'

export const id = '2f4a37f5-0c55-4a4e-9a35-0d6f0d5d2c11'

/** A finished draft without problems. */
export function finished(campaign: Partial<Campaign> = {}, review: Partial<Review> = {}): CampaignAnswer {
  return {
    campaign: {
      id,
      brief: "İstanbul'daki müşterilere indirim duyur",
      rule: {
        conditions: [
          { kind: 'city', op: 'in', values: ['İstanbul'] },
          { kind: 'abandoned_cart', within_days: 30 },
        ],
      },
      unsupported: [],
      channels: ['sms', 'email'],
      draft: { sms_body: 'Merhaba {{first_name}}!', email_subject: 'Sepetin seni bekliyor', email_body: 'Merhaba {{first_name}},' },
      revision: 3,
      status: 'draft',
      created_at: '2026-12-30T07:00:00Z',
      approved_at: null,
      ...campaign,
    },
    review: {
      counts: { matching: 351, sms: 233, email: 287 },
      description: ['Şehir: İstanbul', 'Son 30 günde sepete ürün ekledi ve o zamandan beri satın almadı'],
      problems: [],
      confirmations: [],
      samples: [
        { first_name: 'Merve', city: 'İstanbul', sms_body: 'Merhaba Merve!', email_subject: 'Sepetin seni bekliyor', email_body: 'Merhaba Merve,' },
        { first_name: 'Can', city: 'İstanbul', sms_body: '', email_subject: 'Sepetin seni bekliyor', email_body: 'Merhaba Can,' },
      ],
      sms_parts: 1,
      lengths: { sms_body: 41, email_subject: 21, email_body: 40 },
      ...review,
    },
  }
}

/** An audience, and no text yet. */
export function withoutText(): CampaignAnswer {
  return finished(
    { draft: { sms_body: '', email_subject: '', email_body: '' }, revision: 2 },
    {
      problems: [{ field: 'sms_body', code: 'empty', message: 'SMS metni boş.' }],
      samples: [{ first_name: 'Merve', city: 'İstanbul', sms_body: '', email_subject: '', email_body: '' }],
      sms_parts: 0,
      lengths: { sms_body: 0, email_subject: 0, email_body: 0 },
    },
  )
}

/** Only a brief. */
export function onlyBrief(): CampaignAnswer {
  return finished(
    { rule: null, draft: { sms_body: '', email_subject: '', email_body: '' }, revision: 1 },
    {
      counts: { matching: 0, sms: 0, email: 0 },
      description: [],
      samples: [],
      sms_parts: 0,
      lengths: {},
      problems: [{ field: 'audience', code: 'no_audience', message: 'Hedef kitle henüz belli değil.' }],
    },
  )
}
