const number = new Intl.NumberFormat('tr-TR')
const thisYear = new Intl.DateTimeFormat('tr-TR', { day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit' })
const otherYear = new Intl.DateTimeFormat('tr-TR', { dateStyle: 'long', timeStyle: 'short' })

export const formatNumber = (n: number) => number.format(n)

export function formatTime(time: string): string {
  const date = new Date(time)
  return (date.getFullYear() === new Date().getFullYear() ? thisYear : otherYear).format(date)
}

/** Text as the server stores it. It trims, composes letters and unifies line breaks. */
export const normal = (text: string) => text.replaceAll(/\r\n?/g, '\n').normalize('NFC').trim()
