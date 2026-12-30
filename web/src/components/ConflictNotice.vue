<script setup lang="ts">
import { ref, useId } from 'vue'
import type { Conflict } from '../composables/useDraft'

/**
 * The campaign has changed under the page. It names what we had there and shows
 * the texts, to be copied.
 */
defineProps<{ conflict: Conflict; approved: boolean }>()
const emit = defineEmits<{ close: [] }>()

const id = useId()
const result = ref<{ index: number; words: string } | null>(null)
const names: Record<Conflict['changed'][number], string> = {
  brief: 'kampanya isteği',
  rule: 'hedef kitle',
  channels: 'kanallar',
  sms_body: 'SMS metni',
  email_subject: 'e-posta konusu',
  email_body: 'e-posta metni',
}
const lost: Record<Conflict['parts'][number], string> = {
  rule: 'Hedef kitledeki değişikliğiniz uygulanmadı.',
  channels: 'Kanal seçimindeki değişikliğiniz uygulanmadı.',
}

async function copy(index: number, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    result.value = { index, words: 'Kopyalandı.' }
  } catch {
    // The browser doesn't allow it, so the marketer has to do the last step.
    ;(document.getElementById(`${id}-${index}`) as HTMLTextAreaElement).select()
    result.value = { index, words: 'Metin seçildi. Kopyalamak için Ctrl+C ya da Cmd+C tuşlarına basın.' }
  }
}
</script>

<template>
  <div id="conflict" class="note stack" role="group" tabindex="-1" :aria-labelledby="`${id}-title`">
    <h2 :id="`${id}-title`">{{ conflict.message }}</h2>
    <p>{{ conflict.details }}</p>
    <p v-if="conflict.changed.length > 0">Değişen: {{ conflict.changed.map((field) => names[field]).join(', ') }}.</p>
    <ul v-if="conflict.parts.length > 0">
      <li v-for="part in conflict.parts" :key="part"><strong>{{ lost[part] }}</strong></li>
    </ul>
    <p v-if="conflict.texts.length > 0">Kaydedilemeyen metinleriniz:</p>
    <div v-for="({ field, text }, index) in conflict.texts" :key="index">
      <label class="label" :for="`${id}-${index}`">Sizin yazdığınız: {{ names[field] }}</label>
      <textarea :id="`${id}-${index}`" class="field" rows="3" readonly :value="text" />
      <div class="actions">
        <button type="button" class="link" @click="copy(index, text)">Kopyala</button>
        <span v-if="result?.index === index" class="quiet" role="status">{{ result.words }}</span>
      </div>
    </div>
    <button v-if="!approved" type="button" class="button button--second" @click="emit('close')">Bu uyarıyı kapat</button>
  </div>
</template>
