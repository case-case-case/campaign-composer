import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import ConfirmDialog from './ConfirmDialog.vue'

const props = { open: true, title: 'Emin misiniz?', confirm: 'Evet', busy: false }

it('is a modal dialog with a name, and closes on Escape', async () => {
  const dialog = mount(ConfirmDialog, { props: { ...props, open: false }, attachTo: document.body })
  const element = dialog.get('dialog').element as HTMLDialogElement
  expect(element.open).toBe(false)
  await dialog.setProps({ open: true })
  expect(element.open).toBe(true)
  expect(document.getElementById(element.getAttribute('aria-labelledby')!)?.textContent).toBe('Emin misiniz?')
  element.dispatchEvent(new Event('cancel', { cancelable: true }))
  expect(dialog.emitted('cancel')).toHaveLength(1)
})

it('keeps the focus inside, in both directions', async () => {
  const dialog = mount(ConfirmDialog, { props, attachTo: document.body })
  const [cancel, confirm] = dialog.findAll('button').map((b) => b.element)
  const press = (shiftKey: boolean) => {
    const event = new KeyboardEvent('keydown', { key: 'Tab', shiftKey, bubbles: true, cancelable: true })
    document.activeElement!.dispatchEvent(event)
    return event.defaultPrevented
  }
  confirm!.focus()
  expect(press(false)).toBe(true)
  expect(document.activeElement).toBe(cancel)
  expect(press(true)).toBe(true)
  expect(document.activeElement).toBe(confirm)
  expect(press(true)).toBe(false) // the browser goes to the first button itself
})

it('can be neither confirmed nor closed while it is busy', async () => {
  const dialog = mount(ConfirmDialog, { props: { ...props, busy: true }, attachTo: document.body })
  expect(dialog.findAll('button').every((b) => b.element.disabled)).toBe(true)
  const escape = new Event('cancel', { cancelable: true })
  dialog.get('dialog').element.dispatchEvent(escape)
  expect(escape.defaultPrevented).toBe(true)
  expect(dialog.emitted('cancel')).toBeUndefined()
})
