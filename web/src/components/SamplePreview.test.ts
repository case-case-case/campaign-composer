import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { Channel } from '../api'
import { finished, withoutText } from '../testing/data'
import SamplePreview from './SamplePreview.vue'

const preview = (channel: Channel, answer = finished(), person = 0) =>
  mount(SamplePreview, {
    props: { channel, sample: answer.review.samples[person], draft: answer.campaign.draft, hint: '' },
  })

describe('SamplePreview', () => {
  it('shows the text that the server has written for this person', () => {
    expect(preview('sms').text()).toContain('Merhaba Merve!')
    expect(preview('email').text()).toContain('Sepetin seni bekliyor')
  })

  it('says that a person without a text is not reached by this channel, if there is a text', () => {
    const text = preview('sms', finished(), 1).text()
    expect(text).toContain('Can')
    expect(text).toContain('SMS gitmeyecek')
    expect(text).not.toContain('henüz')
  })

  it('says that there is no text yet, if there is none', () => {
    const text = preview('sms', withoutText()).text()
    expect(text).toContain('SMS metni henüz yok')
    expect(text).not.toContain('gitmeyecek')
  })

  it('names the text that is missing', () => {
    const answer = finished()
    answer.review.samples[0]!.email_subject = ''
    expect(preview('email', answer).text()).toContain('E-posta konusu henüz yok')
  })

  it('shows markup in a text as text', () => {
    const answer = finished()
    answer.review.samples[0]!.sms_body = '<b>Merve</b>'
    const page = preview('sms', answer)
    expect(page.text()).toContain('<b>Merve</b>')
    expect(page.find('b').exists()).toBe(false)
  })
})
