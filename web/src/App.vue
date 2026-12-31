<script setup lang="ts">
import { RouterLink, RouterView } from 'vue-router'
import LlmBadge from './components/LlmBadge.vue'
</script>

<template>
  <header class="top">
    <div class="inside">
      <span class="name" lang="en">
        <svg viewBox="0 0 28 28" width="28" height="28" aria-hidden="true">
          <rect width="28" height="28" rx="7" />
          <path d="M7 10a3 3 0 0 1 3-3h8a3 3 0 0 1 3 3v5a3 3 0 0 1-3 3h-4.5L10 21.5V18a3 3 0 0 1-3-3z" />
        </svg>
        Smart Campaign Composer
      </span>
      <nav><RouterLink to="/">Kampanyalar</RouterLink></nav>
      <LlmBadge />
    </div>
  </header>
  <RouterView v-slot="{ Component, route }">
    <component :is="Component" :key="route.path" />
  </RouterView>
</template>

<style scoped>
.top {
  padding-inline: var(--edge);
  color: var(--paper);
  background: var(--bar);
}

.inside {
  display: flex;
  flex-wrap: wrap;
  gap: 0 1.75rem;
  align-items: center;
  max-width: calc(var(--write-width) + var(--gap) + var(--result-width));
  min-height: 3.75rem;
  margin-inline: auto;
}

.name {
  display: flex;
  gap: 0.625rem;
  align-items: center;
  font-weight: 640;
}

rect {
  fill: #1f93a8;
}

path {
  fill: var(--paper);
}

.top a {
  display: block;
  padding: 0.375rem 0.75rem;
  border-radius: 8px;
  color: inherit;
  font-weight: 560;
  text-decoration: none;
}

.top a:hover {
  background: rgb(255 255 255 / 10%);
}

.top a[aria-current='page'] {
  background: rgb(255 255 255 / 14%);
}

.top a:focus-visible {
  outline-color: currentcolor;
}

.badge {
  margin-inline-start: auto;
}

@media (max-width: 60rem) {
  .inside {
    gap: 0 0.5rem;
    justify-content: space-between;
    padding-block: 0.5rem 0.75rem;
    font-size: var(--small);
  }

  .name {
    gap: 0.5rem;
  }

  .top a {
    padding-inline: 0.5rem;
  }

  .badge {
    flex-basis: 100%;
    margin: 0.375rem 0 0;
  }
}
</style>
