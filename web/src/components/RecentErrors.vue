<script setup lang="ts">
import type { RecentError } from '../api'
import { formatNumber } from '../format'
import { channelNames, reasonWords } from '../trackingWords'

/** The last problem of each message that isn't accepted, grouped. */
defineProps<{ errors: RecentError[]; completed: boolean }>()
</script>

<template>
  <section class="stack" aria-labelledby="problems-title" data-testid="problems">
    <h2 id="problems-title">Son sorunlar</h2>
    <p v-if="errors.length === 0" class="quiet">Sorunlu mesaj yok.</p>
    <template v-else>
      <ul>
        <li v-for="{ channel, reason, count } in errors" :key="`${channel} ${reason}`">
          <span class="words">{{ reasonWords(reason) }}</span>
          <strong class="count">{{ formatNumber(count) }} {{ channelNames[channel] }}</strong>
          <small v-if="reasonWords(reason) !== reason">{{ reason }}</small>
        </li>
      </ul>
      <p class="quiet">
        Yalnızca kabul edilmemiş mesajlar sayılır.
        <template v-if="!completed">Yeniden denenip kabul edilenler buradan çıkar.</template>
      </p>
    </template>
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
