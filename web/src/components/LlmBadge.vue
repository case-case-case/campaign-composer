<script setup lang="ts">
import { computed } from 'vue'
import { useMeta } from '../composables/useMeta'

const { meta, loadMeta } = useMeta()
void loadMeta()

const isMock = computed(() => meta.value?.llm === 'mock')
</script>

<template>
  <p v-if="meta" class="badge">
    <template v-if="isMock">
      <strong>Mock LLM</strong>
      <span>Metinler hazır kalıplardan gelir, gerçek yapay zekâ değil.</span>
    </template>
    <template v-else>
      <strong>Yapay zekâ</strong>
      <span>{{ meta.llm }}</span>
    </template>
  </p>
</template>

<style scoped>
.badge {
  display: flex;
  gap: 0.25rem 0.625rem;
  align-items: baseline;
  color: #c3d5d9;
  font-size: var(--small);
  line-height: 1.35;
}

.badge strong {
  flex: none;
  color: var(--paper);
  font-weight: 600;
}
</style>
