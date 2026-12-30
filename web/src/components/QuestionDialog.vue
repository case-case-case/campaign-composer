<script setup lang="ts">
import type { useQuestion } from '../composables/useQuestion'
import ConfirmDialog from './ConfirmDialog.vue'

defineProps<{ asked: ReturnType<typeof useQuestion> }>()
</script>

<template>
  <ConfirmDialog
    :open="asked.question.value !== null"
    :title="asked.question.value?.title ?? ''"
    :confirm="asked.question.value?.confirm ?? ''"
    :cancel="asked.question.value?.cancel ?? 'Vazgeç'"
    @confirm="asked.answer(true)"
    @cancel="asked.answer(false)"
  >
    <p>{{ asked.question.value?.words }}</p>
  </ConfirmDialog>
</template>
