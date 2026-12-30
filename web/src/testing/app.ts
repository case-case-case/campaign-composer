import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createMemoryHistory } from 'vue-router'
import App from '../App.vue'
import { createAppRouter } from '../router'

/** Opens the whole app at an address, as a browser would. */
export async function openApp(path: string) {
  const router = createAppRouter(createMemoryHistory())
  await router.push(path)
  const page = mount(App, { global: { plugins: [router] }, attachTo: document.body })
  await flushPromises()
  return { page, router }
}

/** Finds a button by its words. */
export function button(page: VueWrapper, words: string) {
  const found = page.findAll('button').find((b) => b.text().includes(words))
  if (!found) throw new Error(`no button "${words}" in: ${page.text()}`)
  return found
}

export function hasButton(page: VueWrapper, words: string): boolean {
  return page.findAll('button').some((b) => b.text().includes(words))
}
