/** Takes the marketer to a field or a section, also without a mouse. */
export function goTo(id: string) {
  const target = document.getElementById(id)
  target?.scrollIntoView({ block: 'center' })
  target?.focus({ preventScroll: true })
}
