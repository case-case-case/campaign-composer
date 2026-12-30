/**
 * Text as the server stores it: one kind of line break, no other control
 * characters but tab, composed letters, nothing around it.
 */
export const normal = (text: string) =>
  text.replaceAll(/\r\n?/g, '\n').replaceAll(/[^\P{Cc}\n\t]/gu, '').normalize('NFC').trim()

/** Conditions and channels as one text. The order of the names in an object means nothing. */
export const canonical = (value: unknown) =>
  JSON.stringify(value, (_, v: unknown) =>
    v && typeof v === 'object' && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))) : v,
  )

/** Whether the server would store the same for both. */
export function same(a: unknown, b: unknown): boolean {
  if (typeof a === 'string' && typeof b === 'string') return normal(a) === normal(b)
  return canonical(a) === canonical(b)
}
