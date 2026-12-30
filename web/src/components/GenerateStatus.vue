<script setup lang="ts">
import { computed } from 'vue'
import type { Generator, Step } from '../composables/useGenerate'

/** The steps of a generation while it runs, and why the last one failed. */
const props = defineProps<{ generator: Generator }>()

const names: Record<Step, string> = {
  audience: 'Hedef kitle belirleniyor',
  counts: 'Kişiler sayılıyor',
  text: 'Mesajlar yazılıyor',
}
const finished: Partial<typeof names> = { audience: 'Hedef kitle belirlendi', counts: 'Kişiler sayıldı' }
const order: Step[] = ['audience', 'counts', 'text']

const steps = computed(() => {
  const { part, step } = props.generator
  const shown = part.value === 'all' ? order : order.slice(2)
  const now = shown.indexOf(step.value)
  return shown.map((name, i) => {
    if (i < now) return { words: finished[name], state: 'done', hint: '' }
    return i === now ? { words: names[name], state: 'now', hint: 'sürüyor' } : { words: names[name], state: 'next', hint: 'bekliyor' }
  })
})
const current = computed(() => (props.generator.again.value ? 'Metin yeniden yazılıyor' : names[props.generator.step.value]))
</script>

<template>
  <div v-if="generator.running.value" class="stack">
    <ol>
      <li v-for="{ words, state, hint } in steps" :key="words" :class="state">
        <span>{{ words }}</span> <span class="quiet">{{ hint }}</span>
      </li>
    </ol>
    <p v-if="generator.again.value" class="note">İlk metin denetimden geçmedi, yeniden yazılıyor.</p>
  </div>
  <p v-else-if="generator.error.value" class="note note--wrong">{{ generator.error.value }}</p>
  <!-- Always there, because a new element isn't read out reliably. -->
  <p class="sr-only" role="status">{{ generator.running.value ? current : generator.error.value }}</p>
</template>

<style scoped>
li {
  display: flex;
  gap: 1rem;
  justify-content: space-between;
  padding: 0.375rem 0 0.375rem 0.875rem;
  border-inline-start: 5px solid var(--line);
}

.done {
  border-color: var(--action);
}

.now {
  border-color: var(--notice);
  font-weight: 640;
}

.next {
  color: var(--ink-soft);
}
</style>
