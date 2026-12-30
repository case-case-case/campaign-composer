import { afterEach } from 'vitest'
import { effectScope, type EffectScope } from 'vue'
import { useDraft } from '../composables/useDraft'
import { id } from './data'

let scopes: EffectScope[] = []

/** A draft without a page. It ends with the test, so that no timer fires in the next one. */
export function draftOfTest() {
  const scope = effectScope(true)
  scopes.push(scope)
  return { draft: scope.run(() => useDraft(id))!, leave: () => scope.stop() }
}

afterEach(() => {
  for (const scope of scopes) scope.stop()
  scopes = []
})
