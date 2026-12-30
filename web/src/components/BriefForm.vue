<script setup lang="ts">
import { computed } from 'vue'
import { formatNumber } from '../format'
import { same } from '../same'

/**
 * `saved` is the brief that the campaign has now, and empty for a new one.
 * `second` means that there is an audience for it already.
 */
const props = defineProps<{
  saved?: string
  action: string
  busy: boolean
  problem: string
  limit?: number | undefined
  second?: boolean
}>()
const emit = defineEmits<{ submit: [] }>()
const text = defineModel<string>({ required: true })

const isNew = computed(() => !props.saved)
const changed = computed(() => !same(text.value, props.saved ?? ''))

function submit() {
  if (!props.busy) emit('submit')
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
        Bu değişiklik henüz uygulanmadı.
        <template v-if="second">Aşağıdaki hedef kitle ve mesajlar önceki isteğe ait.</template>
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
