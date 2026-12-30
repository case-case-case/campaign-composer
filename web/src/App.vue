<script setup lang="ts">
import { RouterLink, RouterView } from 'vue-router'
import LlmBadge from './components/LlmBadge.vue'
</script>

<template>
  <header class="row top">
    <div class="row__write">
      <span class="name" lang="en">Smart Campaign Composer</span>
      <nav><RouterLink to="/">Kampanyalar</RouterLink></nav>
    </div>
    <div class="row__result"><LlmBadge /></div>
  </header>
  <RouterView v-slot="{ Component, route }">
    <component :is="Component" :key="route.path" />
  </RouterView>
</template>

<style scoped>
.top > * {
  display: flex;
  flex-wrap: wrap;
  gap: 0 2rem;
  align-items: center;
  padding-block: 0.875rem;
}

.name {
  font-weight: 640;
}

.top a {
  display: block;
  padding-block: 0.375rem;
}

.top a[aria-current='page'] {
  color: var(--ink);
  text-decoration: none;
}

@media (max-width: 60rem) {
  .top > * {
    gap: 0 1rem;
    justify-content: space-between;
    padding-block: 0.5rem;
    font-size: var(--small);
  }
}
</style>
