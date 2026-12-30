<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { formatNumber, normal } from '../format'

/** `saved` is the brief that the campaign has now, and empty for a new one. */
const props = defineProps<{
  saved?: string
  action: string
  busy: boolean
  problem: string
  limit?: number | undefined
  second?: boolean
}>()
const emit = defineEmits<{ submit: [brief: string, changed: boolean]; changed: [changed: boolean] }>()

const text = ref(props.saved ?? '')
const isNew = computed(() => !props.saved)
// The server trims a brief, so this is the same one to it.
const changed = computed(() => normal(text.value) !== normal(props.saved ?? ''))
watch(changed, (value) => emit('changed', value))
watch(() => props.saved, (now, before) => {
  if (normal(text.value) === normal(before ?? '')) text.value = now ?? ''
})

function submit() {
  if (!props.busy) emit('submit', text.value, changed.value)
}
</script>

<template>
  <form class="stack" @submit.prevent="submit">
    <div>
      <label class="label" for="brief">Kampanya isteği</label>
      <textarea
        id="brief"
        v-model="text"
        class="field brief"
        data-testid="brief"
        rows="4"
        :disabled="busy"
        :aria-invalid="problem ? true : undefined"
        :aria-describedby="problem ? 'brief-problem brief-hint' : 'brief-hint'"
      />
    </div>
    <p v-if="problem" id="brief-problem" class="problem">{{ problem }}</p>
    <p id="brief-hint" class="quiet">
      <template v-if="changed && !isNew">
        Bu değişiklik henüz uygulanmadı. Aşağıdaki hedef kitle ve mesajlar önceki isteğe ait.
      </template>
      <template v-else>
        Kime, ne göndermek istediğinizi yazın.
        <template v-if="limit">En fazla {{ formatNumber(limit) }} karakter.</template>
        <template v-if="isNew">
          Örneğin: “Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki kullanıcılara %30 indirim
          hatırlatması gönder.”
        </template>
      </template>
    </p>
    <div class="actions">
      <button
        type="submit"
        class="button"
        :class="{ 'button--second': second && !changed && !busy }"
        data-testid="generate"
        :aria-disabled="busy || undefined"
      >
        {{ changed && !isNew ? 'İsteği uygula ve yeniden oluştur' : action }}
      </button>
      <button v-if="changed && !isNew && !busy" type="button" class="link" @click="text = saved ?? ''">
        Değişikliği geri al
      </button>
      <slot />
    </div>
  </form>
</template>

<style scoped>
.brief {
  min-height: 7.5rem;
}
</style>
