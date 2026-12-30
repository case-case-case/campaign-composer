import { shallowRef } from 'vue'

export interface Question {
  title: string
  words: string
  confirm: string
  cancel?: string
}

/** Asks before something is lost. A second question answers the first one with no. */
export function useQuestion() {
  const question = shallowRef<Question | null>(null)
  let resolve: ((yes: boolean) => void) | null = null

  function ask(asked: Question): Promise<boolean> {
    answer(false)
    question.value = asked
    return new Promise((done) => (resolve = done))
  }

  /** With `only`, nothing happens if another question is open by now. */
  function answer(yes: boolean, only?: Question) {
    if (only && question.value !== only) return
    question.value = null
    resolve?.(yes)
    resolve = null
  }

  return { question, ask, answer }
}
