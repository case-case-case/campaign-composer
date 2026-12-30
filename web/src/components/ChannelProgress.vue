<script setup lang="ts">
import { computed } from 'vue'
import type { Channel, ChannelTotals } from '../api'
import { formatNumber } from '../format'
import { capital, channelNames } from '../names'
import { pauseWords, stateNames, stateOrder, totalOf } from '../trackingWords'

/** One channel: how much of it is settled, what was accepted, and why it waits. */
const props = defineProps<{ channel: Channel; totals: ChannelTotals; pause: string; live: boolean; completed: boolean }>()

const name = channelNames[props.channel]
const left = computed(() => props.totals.pending + props.totals.sending)
const all = computed(() => totalOf(props.totals))
const parts = computed(() => stateOrder.map((state) => ({ state, count: props.totals[state] })).filter((p) => p.count > 0))
</script>

<template>
  <section class="row" :aria-labelledby="`progress-${channel}`">
    <div class="row__write">
      <div class="head">
        <h2 :id="`progress-${channel}`">{{ capital(name) }}</h2>
        <p v-if="all > 0">
          <strong>{{ formatNumber(all - left) }}</strong> / {{ formatNumber(all) }} sonuçlandı
        </p>
        <p v-else>Mesaj oluşturulmadı</p>
      </div>
      <!-- The table below has the same numbers with their names. -->
      <div class="bar" aria-hidden="true">
        <span
          v-for="{ state, count } in parts"
          :key="state"
          class="part"
          :class="`state--${state}`"
          :style="{ flexGrow: count }"
          :title="`${stateNames[state]}: ${formatNumber(count)}`"
        />
      </div>
    </div>

    <div v-if="all > 0" class="row__result">
      <p class="accepted">
        <strong class="count">{{ formatNumber(totals.sent) }} {{ name }}</strong> kabul edildi
      </p>
      <div class="now" :class="{ 'now--open': !completed }">
        <p v-if="left === 0" class="quiet">Bu kanalda bekleyen mesaj kalmadı.</p>
        <!-- Without a connection nobody knows what is happening now. -->
        <template v-else-if="live">
          <p v-if="pause" class="note">
            <strong>{{ pauseWords(pause) }}.</strong> Mesajlar kaybolmaz, gönderim kendiliğinden sürer.
          </p>
          <p v-else-if="totals.per_second > 0">Saniyede {{ formatNumber(totals.per_second) }} {{ name }}</p>
          <p v-else class="quiet">Son 5 saniyede kabul edilen {{ name }} yok.</p>
        </template>
      </div>
    </div>
    <div v-else class="row__result" />
  </section>
</template>

<style scoped>
.row > * {
  padding-block: 1rem;
}

.head {
  display: flex;
  flex-wrap: wrap;
  gap: 0 1.5rem;
  align-items: baseline;
  justify-content: space-between;
}

.bar {
  display: flex;
  gap: 2px;
  height: 0.875rem;
  overflow: hidden;
  border-radius: 0.4375rem;
  margin-top: 0.625rem;
}

.bar:empty {
  background: var(--side);
}

.part {
  flex: 0 0 0;
  /* A single message among thousands has to be seen too. */
  min-width: 4px;
  background: var(--state);
  forced-color-adjust: none;
  transition: flex-grow 0.4s ease-out;
}

.accepted {
  font-size: var(--large);
  line-height: 1.35;
}

/* The provider asks for a break every few seconds. Nothing may jump then. */
.now--open {
  min-height: 3.75rem;
}

.now {
  padding-top: 0.25rem;
}

.note {
  padding: 0.4375rem 0.75rem;
  font-size: var(--small);
  line-height: 1.4;
}
</style>
