import { reactive, ref, shallowRef } from 'vue'
import { ApiError, listMessages, messageOf, saveConsent, type Message, type MessageFilter, type MessagePage } from '../api'

/** Whether we still wait for what becomes of a message after consent was withdrawn. */
export const isAwaited = (m: Message) => !m.consent && (m.state === 'pending' || m.state === 'sending')

/** Holds one page of the recipient list. It changes only when somebody asks for it. */
export function useRecipients(id: string) {
  const list = shallowRef<MessagePage | null>(null)
  const at = ref(0) // when the page was loaded
  const loading = ref(false)
  const problem = ref('') // why the page couldn't be loaded
  const busy = reactive(new Set<string>()) // messages whose consent is being changed
  const rowProblems = reactive(new Map<string, string>())

  let wanted: MessageFilter | null = null
  let following = false
  let turn: Promise<unknown> = Promise.resolve()

  /** One request after the other, so that an old answer can't replace a newer one. */
  function inTurn<T>(work: () => Promise<T>): Promise<T> {
    const mine = turn.then(work)
    turn = mine.catch(() => {})
    return mine
  }

  /**
   * Loads a page. What is on the screen stays there until the answer comes. It
   * returns false if another page was asked for meanwhile.
   */
  async function load(filter: MessageFilter): Promise<boolean> {
    wanted = filter
    loading.value = true
    await inTurn(async () => {
      if (wanted !== filter) return // a newer one is waiting behind this one
      try {
        const answer = await listMessages(id, filter)
        if (wanted !== filter) return
        list.value = answer
        at.value = Date.now()
        problem.value = ''
        rowProblems.clear()
      } catch (error) {
        problem.value = messageOf(error)
      }
      if (wanted === filter) loading.value = false
    })
    return wanted === filter
  }

  /** Changes one row and leaves the others where they are. */
  function change(message: string, now: Partial<Message>) {
    if (!list.value) return
    list.value = { ...list.value, messages: list.value.messages.map((m) => (m.id === message ? { ...m, ...now } : m)) }
  }

  const pages = new Map<string, number>()

  /**
   * Finds a message whatever its state is now. A filter by state would lose it as
   * soon as the state changes. Without one the list is in the order of the user IDs
   * and never changes, so this halves it until the page is found, and remembers it.
   * `ask` decides when each request has its turn.
   */
  async function reload({ id: message, user_id, channel }: Message, ask: typeof inTurn = (work) => work()) {
    let [first, last] = [1, Infinity]
    let page = pages.get(message) ?? 1
    while (first <= last) {
      const answer = await ask(() => listMessages(id, { state: '', channel, page }))
      const found = answer.messages.find((m) => m.id === message)
      if (found) {
        pages.set(message, page)
        return change(message, found)
      }
      const end = answer.messages.at(-1)
      if (end && end.user_id < user_id) first = page + 1
      else last = page - 1
      last = Math.min(last, answer.pages)
      page = Math.floor((first + last) / 2)
    }
  }

  /** Withdraws or gives back the consent for the channel of this message. */
  async function setConsent(row: Message, granted: boolean) {
    if (busy.has(row.id)) return
    busy.add(row.id)
    rowProblems.delete(row.id)
    let saved = false
    try {
      await inTurn(async () => {
        await saveConsent(row.user_id, row.channel, granted)
        saved = true
        change(row.id, { consent: granted }) // the row can be newer than what was clicked
        await reload(row)
      })
    } catch (error) {
      const refused = error instanceof ApiError && error.status < 500
      const consent = refused ? 'İzin değişmedi.' : 'İznin değişip değişmediği belli değil.'
      rowProblems.set(row.id, saved ? 'İzin değişti, ama mesajın son durumu alınamadı.' : `${messageOf(error)} ${consent}`)
    } finally {
      busy.delete(row.id)
    }
  }

  /** Looks again at the people who were taken out while their message was waiting. */
  async function follow() {
    const awaited = (list.value?.messages ?? []).filter(isAwaited)
    if (following || awaited.length === 0) return
    following = true
    try {
      // Each request queues up again, so that a click waits for one of them at most.
      for (const row of awaited) await reload(row, inTurn)
    } catch {
      // The next change of the totals tries again.
    } finally {
      following = false
    }
  }

  return { list, at, loading, problem, busy, rowProblems, load, setConsent, follow }
}
