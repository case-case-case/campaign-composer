<script setup lang="ts">
import { computed } from 'vue'
import type { Channel, DraftText, Sample } from '../api'
import { capital, channelNames, textNames } from '../names'

/**
 * What one real recipient gets, in the words of the server. `draft` is the text
 * that the sample was made from. It tells why a text is empty: there is none
 * yet, or this person doesn't get this channel. `hint` says if that text is an
 * older one than in the editor.
 */
const props = defineProps<{ channel: Channel; sample?: Sample | undefined; draft: DraftText; hint: string }>()

const name = computed(() => props.sample?.first_name || 'Adı kayıtlı olmayan bu kişi')
const state = computed(() => {
  const { channel, draft, sample } = props
  const written = channel === 'sms' ? draft.sms_body : draft.email_subject || draft.email_body
  const received = channel === 'sms' ? sample?.sms_body : sample?.email_subject || sample?.email_body
  if (!written) return 'unwritten'
  if (!sample) return 'nobody'
  return received ? 'received' : 'unreached'
})
</script>

<template>
  <figure :class="channel === 'sms' ? 'phone' : 'mail'">
    <figcaption class="caption">
      {{ channel === 'sms' ? 'Telefonda' : 'Gelen kutusunda' }}
      <span v-if="hint">({{ hint }})</span>
    </figcaption>
    <div class="screen">
      <p v-if="state === 'unwritten'" class="none">{{ capital(channelNames[channel]) }} metni henüz yok.</p>
      <p v-else-if="state === 'nobody'" class="none">Önizlenecek bir alıcı yok.</p>
      <p v-else-if="state === 'unreached'" class="none">
        {{ name }} {{ channelNames[channel] }} almaya izin vermemiş. Bu kişiye
        {{ channelNames[channel] }} gitmeyecek.
      </p>
      <p v-else-if="channel === 'sms'" class="bubble">{{ sample!.sms_body }}</p>
      <template v-else>
        <p class="subject">{{ sample!.email_subject || `${capital(textNames.email_subject)} henüz yok` }}</p>
        <p class="body">{{ sample!.email_body || 'Metin henüz yok' }}</p>
      </template>
    </div>
  </figure>
</template>

<style scoped>
.caption {
  margin-bottom: 0.5rem;
  color: var(--ink-soft);
  font-size: var(--small);
}

.none {
  color: var(--ink-soft);
  font-family: var(--text-font);
  font-size: var(--small);
}

.screen {
  background: var(--paper);
  font-family: var(--device-font);
  font-size: 1rem;
  line-height: 1.4;
  overflow-wrap: anywhere;
}

/* The upper end of a phone, cut off by the next row. */
.phone .screen {
  position: relative;
  min-height: 13rem;
  padding: 3.25rem 1.125rem 1.5rem;
  border: 3px solid var(--ink);
  border-bottom: 0;
  border-radius: 2.5rem 2.5rem 0 0;
  margin-bottom: -1.75rem;
}

.phone .screen::before {
  position: absolute;
  top: 1rem;
  left: 50%;
  width: 4.5rem;
  height: 0.5rem;
  border-radius: 1rem;
  background: var(--ink);
  content: '';
  translate: -50% 0;
}

.bubble {
  width: fit-content;
  max-width: 92%;
  padding: 0.625rem 0.875rem;
  border-radius: 1.125rem 1.125rem 1.125rem 0.25rem;
  background: var(--side);
  white-space: pre-wrap;
}

.mail .screen {
  padding: 1rem 1.125rem 1.25rem;
  box-shadow: 0 1px 0 var(--line);
}

.subject {
  padding-bottom: 0.625rem;
  border-bottom: 1px solid var(--line);
  margin-bottom: 0.875rem;
  font-weight: 650;
}

.body {
  white-space: pre-wrap;
}

@media (max-width: 60rem) {
  .phone .screen {
    max-width: 23rem;
    margin-inline: auto;
    margin-bottom: -1.25rem;
  }
}
</style>
