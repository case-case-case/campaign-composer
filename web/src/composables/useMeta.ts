import { shallowRef } from 'vue'
import { getMeta, type Meta } from '../api'

const meta = shallowRef<Meta | null>(null)
let loading: Promise<void> | null = null

/** What the server says about itself. It is the same on every page. */
export function useMeta() {
  return { meta, loadMeta }
}

/** Asks once. After a failure the next call asks again; the page shows that failure. */
async function loadMeta(): Promise<void> {
  if (meta.value) return
  loading ??= getMeta()
    .then((answer) => void (meta.value = answer))
    .catch(() => {})
    .finally(() => (loading = null))
  await loading
}

/** For tests, where every test has its own server. */
export function forgetMeta() {
  meta.value = null
  loading = null
}
