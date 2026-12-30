import { nextTick, watch, type Ref, type WatchSource } from 'vue'

/**
 * An update can take away the element that has the focus, and somebody with a
 * keyboard would have to start again at the top. `place` gets the focus then.
 * `changes` is everything that can take away an element in `root`.
 */
export function keepFocus(
  root: Readonly<Ref<HTMLElement | null>>,
  changes: WatchSource[],
  place: (lost: Element) => HTMLElement | null | undefined,
) {
  watch(changes, async () => {
    const element = document.activeElement
    if (!element || !root.value?.contains(element)) return
    await nextTick()
    if (document.activeElement === document.body) place(element)?.focus({ preventScroll: true })
  })
}
