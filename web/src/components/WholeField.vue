<script setup lang="ts">
import { ref, useId, watch } from 'vue'
import type { Whole } from '../api'

/** A whole number. What isn't one is passed on as typed, for the server to refuse. */
const props = defineProps<{ label: string; modelValue: Whole; describedBy?: string | undefined }>()
const emit = defineEmits<{ 'update:modelValue': [value: Whole] }>()

const id = useId()
const text = ref(String(props.modelValue))
const read = (typed: string): Whole => (/^\d{1,9}$/.test(typed.trim()) ? Number(typed) : typed)

// Only what the marketer types is a change, not a value from the server.
function type(event: Event) {
  text.value = (event.target as HTMLInputElement).value
  emit('update:modelValue', read(text.value))
}
// "1.000" stays as it was typed: read as a number it could be 1.
watch(() => props.modelValue, (value) => {
  if (value !== read(text.value)) text.value = String(value)
})
</script>

<template>
  <div>
    <label class="label" :for="id">{{ label }}</label>
    <input
      :id="id"
      :value="text"
      class="field"
      type="text"
      inputmode="numeric"
      autocomplete="off"
      :aria-invalid="describedBy ? true : undefined"
      :aria-describedby="describedBy"
      @input="type"
    />
  </div>
</template>

<style scoped>
.field {
  width: 9rem;
}
</style>
