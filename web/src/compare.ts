import type { Campaign, Channel, DraftText, Rule } from './api'
import { same } from './same'

/** Everything that can be changed on the page of a draft. */
export interface Form extends DraftText {
  brief: string
  rule: Rule | null
  channels: Channel[]
}

export type Field = keyof Form

export const fields: Field[] = ['brief', 'rule', 'channels', 'sms_body', 'email_subject', 'email_body']

export const formOf = (c: Campaign): Form => ({ brief: c.brief, rule: c.rule, channels: c.channels, ...c.draft })

/** What the server does to a campaign together with a new brief. */
export const cleared = { rule: null, sms_body: '', email_subject: '', email_body: '' }

/** A request without an answer. It can have arrived, or still arrive. */
export interface Sent {
  /** What the campaign has once it has arrived. */
  values: Partial<Form>
  /** Only for a brief: the screen when it was sent, which the marketer agreed to lose. */
  over?: Form
}

export interface Known {
  /** The last values that the server has confirmed. */
  saved: Form
  /** What is on the screen. */
  typed: Form
  sent: Sent[]
  /** What a generation of ours replaces, whatever it writes. */
  generated: Field[]
}

export interface Comparison {
  /** What the screen shows from now on, and what of it is saved. */
  form: Form
  saved: Form
  /** Changed by somebody else. */
  theirs: Field[]
  /** Typed, and not on the screen any more. */
  lost: Field[]
}

/**
 * Puts a campaign as it was just loaded next to what we know, one field at a
 * time. Whether somebody else has changed it can't be said for a whole campaign:
 * one save can hold our change and one of theirs.
 *
 * What is typed stays on the screen as long as nobody else has changed that
 * field. The audience and the text belong to their brief, so another brief takes
 * them away, whoever it came from. An approval takes everything.
 */
export function compare({ saved, typed, sent, generated }: Known, server: Form, approved: boolean): Comparison {
  const result: Comparison = { form: { ...typed }, saved: { ...saved }, theirs: [], lost: [] }
  const newBrief = !same(server.brief, saved.brief)
  const agreed = newBrief ? sent.findLast(({ values, over }) => over && same(values.brief, server.brief))?.over : undefined

  for (const field of fields) {
    const has = (other: unknown) => same(server[field], other)
    const isOurs = has(saved[field]) || sent.some(({ values }) => field in values && has(values[field]))

    if (generated.includes(field)) {
      copy(server, field, result.form, result.saved)
    } else if (has(typed[field])) {
      copy(typed, field, result.saved) // as it was typed, so that it isn't sent again
    } else if (isOurs && !approved && (!newBrief || field === 'brief')) {
      if (!has(saved[field])) copy(server, field, result.saved)
    } else {
      copy(server, field, result.form, result.saved)
      if (!isOurs) result.theirs.push(field)
      if (wasTyped(field) && !(agreed && same(typed[field], agreed[field]))) result.lost.push(field)
    }
  }
  return result

  /** Also something that was typed back after a save which may have arrived. */
  function wasTyped(field: Field): boolean {
    if (!same(typed[field], saved[field])) return true
    return sent.some(({ values, over }) => field in values && (!over || field === 'brief') && !same(values[field], typed[field]))
  }
}

function copy<F extends Field>(from: Form, field: F, ...to: Form[]) {
  for (const form of to) form[field] = from[field]
}
