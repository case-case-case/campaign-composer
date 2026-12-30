<script setup lang="ts">
import type { MessageState } from '../api'

/** The colour of a state with a sign on it, so that the colour isn't needed. */
defineProps<{ state: MessageState }>()

const signs: Record<MessageState, string> = {
  sent: 'M4 8.5 7 11.5 12.5 5',
  skipped: 'M4 8H12',
  failed: 'M5 5 11 11M11 5 5 11',
  unknown: 'M5.7 6.2A2.4 2.4 0 1 1 8 8.6V9.4M8 11.9V12',
  sending: 'M4.5 8H11.5M8.5 5 11.5 8 8.5 11',
  pending: 'M8 4.5V8.5L10.5 10',
}
</script>

<template>
  <svg class="mark" :class="`state--${state}`" viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
    <rect width="16" height="16" rx="3" />
    <path :d="signs[state]" />
  </svg>
</template>

<style scoped>
.mark {
  flex: none;
  fill: var(--state);
  forced-color-adjust: none;
}

path {
  fill: none;
  stroke: var(--state-sign, #fff);
  stroke-width: 1.75;
  stroke-linecap: round;
  stroke-linejoin: round;
}
</style>
