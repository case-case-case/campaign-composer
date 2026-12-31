<script setup lang="ts">
import { computed, reactive, useTemplateRef } from 'vue'
import type { Channel, MessageState, Totals } from '../api'
import { formatNumber } from '../format'
import { keepFocus } from '../keepFocus'
import { capital, channelNames } from '../names'
import { formatClock, stateMeanings, stateNames, stateOrder, sumOf, totalOf } from '../trackingWords'
import StateMark from './StateMark.vue'

/** Every message of the campaign, counted once. The bars show the same numbers. */
const props = defineProps<{ totals: Totals; channels: Channel[]; at: number; live: boolean }>()

const opened = reactive(new Set<MessageState>())
const toggle = (state: MessageState) => void (opened.delete(state) || opened.add(state))

/** Nobody should have to look for what these mean. */
function alwaysOpen(state: MessageState): boolean {
  const some = sumOf(props.totals).by(state) > 0
  return some && (state === 'unknown' || (state === 'failed' && props.totals.completed))
}

const rows = computed(() =>
  stateOrder.map((state) => ({ state, fixed: alwaysOpen(state), open: alwaysOpen(state) || opened.has(state) })),
)

// The button of a state goes away when its explanation can't be closed any more.
const table = useTemplateRef('table')
keepFocus(table, [() => props.totals], (lost) => document.getElementById(lost.getAttribute('aria-controls') ?? ''))
</script>

<template>
  <table ref="table" class="states">
    <caption>
      Mesajların durumu
      <span class="quiet">{{ totals.completed ? 'Son hali' : live ? 'Şu anda' : `Saat ${formatClock(at)}, eski olabilir` }}</span>
    </caption>
    <thead>
      <tr>
        <th scope="col"><span class="sr-only">Durum</span></th>
        <th v-for="channel in channels" :key="channel" scope="col">{{ capital(channelNames[channel]) }}</th>
      </tr>
    </thead>
    <tbody>
      <template v-for="{ state, fixed, open } in rows" :key="state">
        <tr :class="{ explained: open }">
          <th scope="row">
            <span class="name">
              <StateMark :state="state" />
              <template v-if="fixed">{{ stateNames[state] }}</template>
              <button
                v-else
                type="button"
                class="link"
                :aria-expanded="open"
                :aria-controls="`meaning-${state}`"
                @click="toggle(state)"
              >
                {{ stateNames[state] }}<span class="sr-only"> ne demek?</span>
              </button>
            </span>
          </th>
          <td
            v-for="channel in channels"
            :key="channel"
            :data-testid="`${channel}-${state}`"
            :class="{ none: totals.channels[channel][state] === 0 }"
          >{{ formatNumber(totals.channels[channel][state]) }}</td>
        </tr>
        <tr v-if="open" :id="`meaning-${state}`" tabindex="-1">
          <td class="meaning" :colspan="channels.length + 1">{{ stateMeanings[state] }}</td>
        </tr>
        <tr v-if="state === 'pending' && !totals.completed" class="part" data-testid="retrying">
          <th scope="row">bunlardan yeniden denenecek</th>
          <td v-for="channel in channels" :key="channel">{{ formatNumber(totals.channels[channel].retrying) }}</td>
        </tr>
      </template>
    </tbody>
    <tfoot>
      <tr>
        <th scope="row">Toplam</th>
        <td v-for="channel in channels" :key="channel" :data-testid="`total-${channel}`">{{ formatNumber(totalOf(totals.channels[channel])) }}</td>
      </tr>
    </tfoot>
  </table>
</template>

<style scoped>
.states {
  width: 100%;
  border-collapse: collapse;
}

caption {
  padding-bottom: 0.25rem;
  font-size: var(--large);
  font-weight: 640;
  text-align: start;
}

caption .quiet {
  margin-inline-start: 0.5rem;
  font-weight: 400;
}

th {
  font-weight: 400;
  text-align: start;
}

thead th {
  color: var(--ink-soft);
  font-size: var(--small);
}

thead th:not(:first-child),
tbody td:not(.meaning),
tfoot td {
  width: 6.5rem;
  text-align: end;
}

tbody tr:not(.part) > *,
tfoot tr > * {
  border-top: 1px solid var(--line);
}

th,
td {
  padding: 0.375rem 0;
}

.name {
  display: flex;
  gap: 0.625rem;
  align-items: center;
}

.link {
  color: inherit;
  text-decoration-color: var(--field-line);
  text-decoration-style: dotted;
}

.none,
.part > * {
  color: var(--ink-soft);
}

.part > * {
  padding-top: 0;
  font-size: var(--small);
}

.part th,
tbody .meaning {
  padding-inline-start: 1.625rem;
}

tbody tr > .meaning {
  padding-top: 0;
  border-top: 0;
  color: var(--ink-soft);
  font-size: var(--small);
}

.explained > * {
  padding-bottom: 0;
}

tfoot tr > * {
  border-top: 1px solid var(--field-line);
  font-weight: 640;
}

@media (max-width: 30rem) {
  thead th:not(:first-child),
  tbody td:not(.meaning),
  tfoot td {
    width: 4.75rem;
  }
}
</style>
