import { onBeforeUnmount, ref } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import type { useQuestion } from './useQuestion'

/** How long a click on a link may wait for a save, before the marketer is asked. */
const patience = 3000

/**
 * Asks before the page is left and something would be lost. `unsaved` says what
 * that is, or nothing. `save` can still save it, and returns false if the page
 * has to be seen first. `abandon` runs when the marketer leaves without it.
 */
export function useLeaving(
  { ask, answer }: ReturnType<typeof useQuestion>,
  unsaved: () => string,
  save: () => Promise<boolean> = async () => true,
  abandon: () => void = () => {},
) {
  const saving = ref(false) // a click on a link waits for the save
  let leaving = false // the marketer wants to go somewhere else

  async function mayLeave(): Promise<boolean> {
    leaving = true
    const mayGo = await decide()
    leaving = mayGo
    return mayGo
  }

  async function decide(): Promise<boolean> {
    if (!unsaved()) return true
    saving.value = true
    const ending = save()
    let timer: ReturnType<typeof setTimeout> | undefined
    const slow = new Promise<true>((resolve) => (timer = setTimeout(() => resolve(true), patience)))
    const mayGo = await Promise.race([ending, slow])
    clearTimeout(timer)
    saving.value = false
    if (!mayGo) return false

    const words = unsaved()
    if (!words) return true
    const question = { title: 'Kaydedilmeyen değişiklikler var', words, confirm: 'Kaydetmeden çık', cancel: 'Sayfada kal' }
    const answered = ask(question)
    // A slow save can still end while the question is open, and answers it then.
    void ending.then((ok) => {
      if (!ok) answer(false, question)
      else if (!unsaved()) answer(true, question)
    })
    const yes = await answered
    if (yes) abandon()
    return yes
  }
  onBeforeRouteLeave(mayLeave)
  onBeforeRouteUpdate(mayLeave)

  /** For a reload and for closing the window. The browser asks with words of its own. */
  function beforeUnload(event: BeforeUnloadEvent) {
    if (unsaved()) event.preventDefault()
  }
  window.addEventListener('beforeunload', beforeUnload)
  onBeforeUnmount(() => window.removeEventListener('beforeunload', beforeUnload))

  return { saving, isLeaving: () => leaving }
}
