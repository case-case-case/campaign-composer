<script setup lang="ts">
import type { RecentError } from '../api'
import { formatNumber } from '../format'
import { channelNames } from '../names'
import { reasonWords } from '../trackingWords'

/** The last problem of each message that isn't accepted, grouped. */
defineProps<{ errors: RecentError[]; completed: boolean }>()

const most = 10 // groups that the server sends
</script>

<template>
  <section class="row" aria-labelledby="problems-title" data-testid="problems">
    <div class="row__write stack">
      <h2 id="problems-title">Son sorunlar</h2>
      <p v-if="errors.length === 0" class="quiet">Sorunlu mesaj yok.</p>
      <ul v-else>
        <li v-for="{ channel, reason, count } in errors" :key="`${channel} ${reason}`">
          <span class="words">{{ reasonWords(reason) }}</span>
          <strong class="count">{{ formatNumber(count) }} {{ channelNames[channel] }}</strong>
          <small v-if="reasonWords(reason) !== reason">{{ reason }}</small>
        </li>
      </ul>
    </div>
    <div class="row__result stack">
      <template v-if="errors.length > 0">
        <p class="quiet">
          Yalnızca kabul edilmemiş mesajlar sayılır.
          <template v-if="!completed">Yeniden denenip kabul edilenler buradan çıkar.</template>
        </p>
        <p v-if="errors.length >= most" class="quiet">En sık görülen {{ most }} sorun listelenir.</p>
      </template>
    </div>
  </section>
</template>

<style scoped>
li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 0 1rem;
  padding-block: 0.375rem;
  border-top: 1px solid var(--line);
  overflow-wrap: anywhere;
}

small {
  grid-column: 1;
  color: var(--ink-soft);
  font-size: 0.8125rem;
}
</style>
