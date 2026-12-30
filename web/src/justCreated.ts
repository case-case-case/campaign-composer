let created = ''

/**
 * Remembers in memory that a campaign was just created, so that its page starts
 * to generate. In the address or the history, a reload would start it again.
 */
export function markCreated(id: string) {
  created = id
}

export function takeCreated(id: string): boolean {
  const yes = created === id
  created = ''
  return yes
}
