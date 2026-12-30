<script setup lang="ts">
import { computed } from 'vue'
import type { Channel, DraftText, Meta, TextField } from '../api'
import type { Draft } from '../composables/useDraft'
import { formatNumber } from '../format'

/** `streamed` is a text that is arriving now. Nothing of it is saved. */
const props = defineProps<{
  draft: Draft
  channel: Channel
  locked: boolean
  streamed: DraftText | null
  limits: Meta['limits'] | undefined
}>()

const { draft } = props
const order: Channel[] = ['sms', 'email']
const name = props.channel === 'sms' ? 'SMS' : 'e-posta'

const on = computed(() => draft.form.channels.includes(props.channel))
const isLast = computed(() => on.value && draft.form.channels.length === 1)

function toggle(event: Event) {
  const wanted = (event.target as HTMLInputElement).checked
  draft.save({ channels: order.filter((c) => (c === props.channel ? wanted : draft.form.channels.includes(c))) })
}

/** The numbers are about the people, so they depend on the conditions too. */
const audience = computed(() => draft.stateOf('rule'))

const fields = computed(() =>
  props.channel === 'sms'
    ? [describe('sms_body', 'SMS metni', props.limits?.sms)]
    : [describe('email_subject', 'Konu', props.limits?.subject), describe('email_body', 'E-posta metni', props.limits?.email_body)],
)

function describe(field: TextField, label: string, limit: number | undefined) {
  const review = draft.review.value
  const problems = (review?.problems ?? []).filter((p) => p.field === field)
  const messages = [draft.refused.value[field], ...problems.map((p) => p.message)].filter((m) => m !== undefined)
  return {
    field,
    label,
    messages: props.streamed ? [] : messages,
    size: size(field, limit),
    describedBy: [`${field}-size`, ...(messages.length > 0 ? [`${field}-problems`] : [])].join(' '),
  }
}

/** How long the text gets for the person who makes it longest, if that is known. */
function size(field: TextField, limit: number | undefined): string {
  if (props.streamed) return 'Uzunluk, metin tamamlanınca denetlenir.'
  if (draft.stateOf(field) === 'unsaved') return draft.unsure.value ? 'Bu metnin kaydedildiği doğrulanamadı.' : 'Bu metin kaydedilmedi.'
  if (audience.value === 'unsaved') return 'Hedef kitle kaydedilince uzunluk yeniden hesaplanır.'
  if (draft.stateOf(field) === 'saving' || audience.value === 'saving') return 'Sayılar güncelleniyor.'
  const longest = draft.review.value?.lengths[field]
  if (longest) return `En uzun haliyle ${formatNumber(longest)} karakter${limit ? `, sınır ${formatNumber(limit)}` : ''}.`
  return limit ? `Sınır ${formatNumber(limit)} karakter.` : ''
}

const parts = computed(() => {
  const count = draft.review.value?.sms_parts ?? 0
  if (props.channel !== 'sms' || props.streamed || draft.stateOf('sms_body') !== 'saved' || audience.value !== 'saved' || count === 0) return ''
  if (count === 1) return 'Kişi başına 1 SMS olarak gider.'
  return `Kişi başına en fazla ${count} SMS olarak gider; ş, ğ, ı gibi harfler bir SMS'e sığan karakter sayısını azaltır.`
})

function type(field: TextField, event: Event) {
  draft.save({ [field]: (event.target as HTMLTextAreaElement).value })
}

const valueOf = (field: TextField) => (props.streamed ?? draft.form)[field]
</script>

<template>
  <section class="stack" :aria-labelledby="`${channel}-title`">
    <div class="head">
      <h3 :id="`${channel}-title`">{{ channel === 'sms' ? 'SMS' : 'E-posta' }}</h3>
      <label class="check">
        <input :id="`channel-${channel}`" type="checkbox" :checked="on" :disabled="locked || isLast" @change="toggle" />
        <span>Bu kampanyada {{ name }} gönder</span>
      </label>
    </div>
    <p v-if="isLast && !locked" class="quiet">En az bir kanal açık kalmalı.</p>
    <p v-if="draft.refused.value.channels" class="problem">{{ draft.refused.value.channels }}</p>

    <p v-if="!on" class="quiet">
      Kapalı: kimseye {{ name }} gitmeyecek.
      <template v-if="channel === 'sms' ? draft.form.sms_body : draft.form.email_body">Yazdığınız metin duruyor.</template>
    </p>
    <template v-else>
      <p v-if="streamed" class="note">Taslak: metin geliyor ve henüz denetlenmedi. Bitene kadar değiştirilemez.</p>
      <div v-for="{ field, label, messages, size: words, describedBy } in fields" :key="field">
        <label class="label" :for="field">{{ label }}</label>
        <input
          v-if="field === 'email_subject'"
          :id="field"
          class="field"
          :class="{ 'field--draft': streamed }"
          type="text"
          autocomplete="off"
          :value="valueOf(field)"
          :disabled="locked"
          :aria-invalid="messages.length > 0 ? true : undefined"
          :aria-describedby="describedBy"
          @input="type(field, $event)"
        />
        <textarea
          v-else
          :id="field"
          class="field"
          :class="{ 'field--draft': streamed }"
          :data-testid="field === 'sms_body' ? 'sms-body' : 'email-body'"
          :rows="field === 'sms_body' ? 3 : 8"
          :value="valueOf(field)"
          :disabled="locked"
          :aria-invalid="messages.length > 0 ? true : undefined"
          :aria-describedby="describedBy"
          @input="type(field, $event)"
        />
        <ul v-if="messages.length > 0" :id="`${field}-problems`" class="problem">
          <li v-for="message in messages" :key="message">{{ message }}</li>
        </ul>
        <p :id="`${field}-size`" class="quiet">{{ words }} {{ field === 'sms_body' ? parts : '' }}</p>
      </div>
    </template>
  </section>
</template>

<style scoped>
#sms_body {
  min-height: 6rem;
}

#email_body {
  min-height: 13rem;
}

.head {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 1.5rem;
  align-items: baseline;
  justify-content: space-between;
}

.problem,
.quiet {
  margin-top: 0.375rem;
}
</style>
