<script setup lang="ts">
import { computed } from 'vue'
import { stepNames, type Generator, type Step } from '../composables/useGenerate'

/** The steps of a generation while it runs, and why the last one failed. */
const props = defineProps<{ generator: Generator }>()

const finished: Partial<typeof stepNames> = { audience: 'Hedef kitle belirlendi', counts: 'Kişiler sayıldı' }
const order: Step[] = ['audience', 'counts', 'text']

const steps = computed(() => {
  const { part, step } = props.generator
  const shown = part.value === 'all' ? order : order.slice(2)
  const now = shown.indexOf(step.value)
  return shown.map((name, i) => {
    if (i < now) return { words: finished[name], state: 'done', hint: '' }
    return i === now ? { words: stepNames[name], state: 'now', hint: 'sürüyor' } : { words: stepNames[name], state: 'next', hint: 'bekliyor' }
  })
})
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
</template>

<style scoped>
li {
  display: flex;
  gap: 1rem;
  justify-content: space-between;
  padding: 0.375rem 0 0.375rem 0.875rem;
  border-inline-start: 3px solid var(--line);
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
