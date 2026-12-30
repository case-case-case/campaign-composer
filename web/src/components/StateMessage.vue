<script setup lang="ts">
/** Takes the place of a page that is loading or has nothing to show. */
defineProps<{ title: string; busy?: boolean; retry?: () => void }>()
</script>

<template>
  <div class="row row--last">
    <div class="row__write stack" :aria-busy="busy || undefined">
      <h1 role="status">{{ title }}</h1>
      <slot />
      <div v-if="retry" class="actions">
        <button type="button" class="button" @click="retry">Tekrar dene</button>
      </div>
    </div>
    <div class="row__result" />
  </div>
</template>

<style scoped>
h1 {
  font-size: var(--large);
}
</style>
