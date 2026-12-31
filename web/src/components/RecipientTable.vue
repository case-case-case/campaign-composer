<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  channelOrder,
  filterQuery,
  type Channel,
  type Message,
  type MessageFilter,
  type MessagePage,
  type MessageState,
  type Totals,
} from '../api'
import { isAwaited, useRecipients } from '../composables/useRecipients'
import { formatNumber } from '../format'
import { keepFocus } from '../keepFocus'
import { capital, channelNames } from '../names'
import { consentWords, formatClock, reasonWords, stateNames, stateOrder } from '../trackingWords'
import StateMark from './StateMark.vue'

/** Who gets the messages, one page at a time. The filters are in the address. */
const props = defineProps<{ id: string; channels: Channel[]; totals: Totals | null }>()

const route = useRoute()
const router = useRouter()
const title = useTemplateRef('title')
const { list, at, loading, problem, busy, rowProblems, load, setConsent, follow } = useRecipients(props.id)

/** What the address asks for. Anything that isn't a filter counts as none. */
const filter = computed<MessageFilter>(() => {
  const { state, channel, page } = route.query
  return {
    state: stateOrder.find((known) => known === state) ?? '',
    channel: props.channels.find((known) => known === channel) ?? '',
    page: /^[1-9]\d{0,8}$/.test(String(page)) ? Number(page) : 1,
  }
})
const choose = (change: Partial<MessageFilter>) =>
  router.replace({ query: filterQuery({ ...filter.value, page: 1, ...change }) })

/** There are fewer pages than before, because messages have changed their state. */
const isTooFar = (page: MessagePage | null) => page !== null && page.page > page.pages

const said = ref('') // for a screen reader

const refresh = () => load({ ...filter.value })
/** Loads the list for somebody who has asked for it, and tells what came of it. */
async function ask() {
  if ((await refresh()) && !isTooFar(list.value)) said.value = result()
}

/** The words differ for each filter, because the same ones again aren't read out. */
function result(): string {
  if (problem.value) return `Liste yüklenemedi. ${problem.value}`
  const { state, channel } = filter.value
  const { total, page, pages } = list.value!
  const found = total === 0 ? 'mesaj yok' : `${formatNumber(total)} mesaj${pages > 1 ? `, sayfa ${page} / ${pages}` : ''}`
  return `${state ? stateNames[state] : 'Hepsi'}${channel && `, ${channelNames[channel]}`}: ${found}.`
}

void refresh()
watch(
  () => JSON.stringify(filter.value),
  () => {
    // The address has already changed when the page is being left.
    if (route.params.id === props.id) void ask()
  },
)
watch(list, (now) => {
  if (now && isTooFar(now)) void choose({ page: now.pages })
})

const completed = computed(() => props.totals?.completed ?? false)
watch(completed, () => void refresh())

/** How many messages are settled. Only then can one that we wait for have changed. */
const settled = computed(() =>
  channelOrder.map((channel) => {
    const now = props.totals?.channels[channel]
    return now ? now.sent + now.failed + now.skipped + now.unknown : 0
  }).join(),
)
watch(settled, () => {
  if (!completed.value) void follow()
})

async function turnTo(page: number) {
  if (page < 1 || page > (list.value?.pages ?? 1)) return
  // The address already has a page that is being loaded, or that couldn't be.
  if (page !== filter.value.page) await choose({ page })
  else if (problem.value && !loading.value) void ask()
  await nextTick()
  title.value?.scrollIntoView({ block: 'start' })
  title.value?.focus({ preventScroll: true })
}

const nameOf = (m: Message) => `${m.first_name} ${m.last_name}`.trim() || 'Adı kayıtlı değil'

/** What is worth knowing about the state besides its name. */
function detail(m: Message): string {
  if (m.state === 'sent') return `${m.sent_at ? formatClock(m.sent_at) : ''}${m.attempts > 1 ? `, ${m.attempts}. denemede` : ''}`
  if (!m.last_error) return ''
  const reason = reasonWords(m.last_error)
  if (m.state === 'unknown') return `${reason}. Daha önceki bir deneme kabul edilmiş olabilir.`
  // Without consent there is no next attempt.
  return m.state === 'pending' && m.consent ? `Yeniden denenecek: ${reason}` : reason
}

async function press(m: Message) {
  if (busy.has(m.id)) return
  await setConsent(m, !m.consent)
  const now = list.value?.messages.find((row) => row.id === m.id)
  if (!now) return
  const words = rowProblems.get(m.id) || consentWords(now) || (now.consent ? 'İzin yeniden verildi.' : 'İzin geri çekildi.')
  said.value = `${nameOf(now)}, ${channelNames[now.channel]}: ${words}`
}
watch(list, (now, before) => {
  const awaited = new Set(before?.messages.filter(isAwaited).map((m) => m.id))
  const m = now?.messages.find((row) => awaited.has(row.id) && !isAwaited(row))
  if (m && !busy.has(m.id)) said.value = `${nameOf(m)}, ${channelNames[m.channel]}: ${stateNames[m.state]}.`
})

const section = useTemplateRef('section')
keepFocus(section, [list, problem], () => title.value)
</script>

<template>
  <section ref="section" aria-labelledby="recipients-title">
    <div class="row">
      <div class="row__write stack">
        <h2 id="recipients-title" ref="title" tabindex="-1">Alıcılar</h2>
        <div class="filters">
          <div>
            <label class="label" for="filter-state">Durum</label>
            <select
              id="filter-state"
              class="field"
              :value="filter.state"
              @change="choose({ state: ($event.target as HTMLSelectElement).value as MessageState | '' })"
            >
              <option value="">Hepsi</option>
              <option v-for="state in stateOrder" :key="state" :value="state">{{ stateNames[state] }}</option>
            </select>
          </div>
          <div v-if="channels.length > 1">
            <label class="label" for="filter-channel">Kanal</label>
            <select
              id="filter-channel"
              class="field"
              :value="filter.channel"
              @change="choose({ channel: ($event.target as HTMLSelectElement).value as Channel | '' })"
            >
              <option value="">Hepsi</option>
              <option v-for="channel in channels" :key="channel" :value="channel">{{ capital(channelNames[channel]) }}</option>
            </select>
          </div>
        </div>
      </div>
      <div class="row__result stack">
        <p v-if="problem" class="note note--wrong">
          Liste yüklenemedi. {{ problem }} <template v-if="list">Ekrandaki, önceki listedir.</template>
        </p>
        <p v-else-if="list && !completed" class="quiet">
          Liste {{ formatClock(at) }} itibarıyla. Kendiliğinden yenilenmez, gönderim sürerken eskiyebilir.
        </p>
        <!-- One button for both, so that it keeps the focus. -->
        <button v-if="problem || (list && !completed)" type="button" class="button button--second" @click="ask">
          {{ problem ? 'Tekrar dene' : 'Listeyi yenile' }}
        </button>
      </div>
    </div>

    <div class="row">
      <div class="row__write stack">
        <p v-if="!list && !problem">Alıcılar yükleniyor.</p>
        <template v-if="list">
          <p class="quiet">
            “Bu kanaldan çıkar” bir simülasyondur: kişi iznini geri çekmiş gibi olur. Bekleyen bir mesajın nasıl
            atlandığını böyle izleyebilirsiniz. Küçük bir kampanya birkaç saniyede biter; denemesi daha büyük bir hedef
            kitle ile kolaydır.
          </p>
          <p v-if="list.messages.length === 0">Bu filtreye uyan mesaj yok.</p>
          <!-- The roles keep it a table where the narrow layout turns rows into blocks. -->
          <table v-else role="table" aria-labelledby="recipients-title" :aria-busy="loading" :class="{ loading }">
            <thead role="rowgroup">
              <tr role="row">
                <th role="columnheader" scope="col">Kişi</th>
                <th role="columnheader" scope="col">Kanal</th>
                <th role="columnheader" scope="col">Durum</th>
                <th role="columnheader" scope="col">İzin</th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr v-for="m in list.messages" :key="m.id" role="row" data-testid="recipient">
                <td role="cell" class="person">
                  {{ nameOf(m) }}
                  <span class="quiet">{{ m.recipient }}</span>
                </td>
                <td role="cell" class="channel">{{ capital(channelNames[m.channel]) }}</td>
                <td role="cell" class="state">
                  <span class="name"><StateMark :state="m.state" />{{ stateNames[m.state] }}</span>
                  <span v-if="detail(m)" class="quiet">{{ detail(m) }}</span>
                </td>
                <td role="cell" class="consent">
                  <button
                    type="button"
                    class="link"
                    data-testid="opt-out"
                    :aria-disabled="busy.has(m.id) || undefined"
                    @click="press(m)"
                  >
                    {{ m.consent ? 'Bu kanaldan çıkar (simülasyon)' : 'Yeniden ekle (simülasyon)'
                    }}<span class="sr-only">: {{ nameOf(m) }}, {{ channelNames[m.channel] }}</span>
                  </button>
                  <span v-if="busy.has(m.id)" class="quiet">Kaydediliyor.</span>
                  <span v-else-if="rowProblems.has(m.id)" class="problem">{{ rowProblems.get(m.id) }}</span>
                  <span v-else-if="consentWords(m)" class="quiet">{{ consentWords(m) }}</span>
                </td>
              </tr>
            </tbody>
          </table>
          <nav class="actions" aria-label="Alıcı sayfaları">
            <button
              type="button"
              class="button button--second"
              :aria-disabled="list.page <= 1 || undefined"
              @click="turnTo(list.page - 1)"
            >
              Önceki
            </button>
            <span>Sayfa {{ formatNumber(list.page) }} / {{ formatNumber(list.pages) }}</span>
            <button
              type="button"
              class="button button--second"
              :aria-disabled="list.page >= list.pages || undefined"
              @click="turnTo(list.page + 1)"
            >
              Sonraki
            </button>
            <span class="quiet">{{ formatNumber(list.total) }} mesaj</span>
          </nav>
        </template>
        <p class="sr-only" role="status" data-testid="said">{{ said }}</p>
      </div>
      <div class="row__result" />
    </div>
  </section>
</template>

<style scoped>
/* Both rows are about the same list. */
.row:first-child > * {
  padding-bottom: 0;
}

.row + .row .row__write {
  padding-top: 1.25rem;
  border-top: 0;
}

.filters {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem 1.25rem;
}

.filters > * {
  flex: 1 1 8rem;
  max-width: 12rem;
}

table {
  width: 100%;
  border-collapse: collapse;
}

.loading {
  opacity: 0.6;
}

th {
  padding: 0;
  color: var(--ink-soft);
  font-size: var(--small);
  font-weight: 400;
  text-align: start;
}

/* The channel takes what its name needs. */
th:nth-child(1) {
  width: 36%;
}

th:nth-child(3) {
  width: 27%;
}

th:nth-child(4) {
  width: 24%;
}

td {
  padding: 0.625rem 1rem 0.625rem 0;
  border-top: 1px solid var(--line);
  overflow-wrap: anywhere;
  vertical-align: top;
}

td:last-child {
  padding-inline-end: 0;
}

.channel {
  white-space: nowrap;
}

.consent {
  font-size: var(--small);
}

.consent .link {
  padding-top: 0;
}

.consent .link:not(:hover) {
  text-decoration: none;
}

.person .quiet,
.state > .quiet,
.consent > span {
  display: block;
}

.name {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  white-space: nowrap;
}

@media (max-width: 60rem) {
  .row:first-child > * {
    padding-bottom: 1.25rem;
  }
}

/* On a phone, and where the sheet is too narrow for four columns. */
@media (max-width: 40rem), (min-width: 60rem) and (max-width: 72rem) {
  table,
  tbody {
    display: block;
  }

  /* Each cell says what it is, so the names of the columns are only read out. */
  thead {
    position: absolute;
    overflow: hidden;
    width: 1px;
    height: 1px;
    clip-path: inset(50%);
  }

  tbody tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 0.25rem 1rem;
    padding-block: 0.75rem;
    border-top: 1px solid var(--line);
  }

  td {
    padding: 0;
    border: 0;
  }

  .state,
  .consent {
    grid-column: 1 / -1;
  }
}
</style>
