import { onBeforeUnmount, ref } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import type { useQuestion } from './useQuestion'

/** How long a click on a link may wait for a save, before the marketer is asked. */
const patience = 3000

/**
 * Asks before the page is left and something would be lost. `unsaved` says what
 * that is, or nothing. `save` can still save it, and returns false if the page
 * has to be seen first.
 */
export function useLeaving(
  { ask, answer }: ReturnType<typeof useQuestion>,
  unsaved: () => string,
  save: () => Promise<boolean> = async () => true,
) {
  const leaving = ref(false) // waits for the save

  async function mayLeave(): Promise<boolean> {
    if (!unsaved()) return true
    leaving.value = true
    const saving = save()
    let timer: ReturnType<typeof setTimeout> | undefined
    const slow = new Promise<true>((resolve) => (timer = setTimeout(() => resolve(true), patience)))
    const mayGo = await Promise.race([saving, slow])
    clearTimeout(timer)
    leaving.value = false
    if (!mayGo) return false

    const words = unsaved()
    if (!words) return true
    const question = { title: 'Kaydedilmeyen değişiklikler var', words, confirm: 'Kaydetmeden çık', cancel: 'Sayfada kal' }
    const answered = ask(question)
    // A slow save can still end while the question is open, and answers it then.
    void saving.then((ok) => {
      if (!ok) answer(false, question)
      else if (!unsaved()) answer(true, question)
    })
    return answered
  }
  onBeforeRouteLeave(mayLeave)
  onBeforeRouteUpdate(mayLeave)

  /** For a reload and for closing the window. The browser asks with words of its own. */
  function beforeUnload(event: BeforeUnloadEvent) {
    if (unsaved()) event.preventDefault()
  }
  window.addEventListener('beforeunload', beforeUnload)
  onBeforeUnmount(() => window.removeEventListener('beforeunload', beforeUnload))

  return { leaving }
}
