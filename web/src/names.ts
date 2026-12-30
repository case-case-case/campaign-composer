import type { Channel, TextField } from './api'

/** What the marketer reads for a channel and for a text, inside a sentence. */
export const channelNames: Record<Channel, string> = { sms: 'SMS', email: 'e-posta' }
export const textNames: Record<TextField, string> = {
  sms_body: 'SMS metni',
  email_subject: 'e-posta konusu',
  email_body: 'e-posta metni',
}

/** The same words alone or at the start of a sentence. */
export const capital = (words: string) => words.charAt(0).toLocaleUpperCase('tr') + words.slice(1)
