import { enableAutoUnmount } from '@vue/test-utils'
import { afterEach, beforeEach, vi } from 'vitest'
import { forgetMeta } from '../composables/useMeta'

enableAutoUnmount(afterEach)

// jsdom has none of these. The real dialog is tried out in a browser.
HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
  this.open = true
}
HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
  if (!this.open) return
  this.open = false
  this.dispatchEvent(new Event('close'))
}
Element.prototype.scrollIntoView ??= () => {}
window.scrollTo = () => {}
window.matchMedia ??= () => ({ matches: false }) as MediaQueryList
// A stream on which nothing ever arrives. FakeEvents stands in for a real one.
globalThis.EventSource ??= class extends EventTarget {
  close() {}
} as unknown as typeof EventSource

beforeEach(() => {
  document.body.innerHTML = ''
  forgetMeta()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})
