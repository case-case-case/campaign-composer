<script setup lang="ts">
import { computed, nextTick, ref, toRef, useTemplateRef, watch } from 'vue'
import { channelOrder } from '../api'
import { useApproval } from '../composables/useApproval'
import type { Draft } from '../composables/useDraft'
import { formatNumber } from '../format'
import { goTo } from '../goTo'
import { channelNames } from '../names'
import ConfirmDialog from './ConfirmDialog.vue'

const props = defineProps<{ draft: Draft; running: boolean; leaving?: boolean }>()

const { draft } = props
const { ticked, confirmations, missing, reasons, ready, busy, asking, refusal, ask, cancel, confirm } = useApproval(
  draft,
  toRef(props, 'running'),
)
const title = useTemplateRef('title')
const open = ref(false) // a wide window always shows the list

/** The button that was pressed can be disabled now, and has lost the focus then. */
async function thenFocus(action: () => Promise<void>) {
  await action()
  await nextTick()
  if (!asking.value && document.activeElement === document.body) title.value?.focus()
}

const state = computed(() => {
  if (props.running) return 'Taslak hazırlanırken onaylanamaz'
  if (draft.saveState.value === 'saving') return 'Değişiklikler denetleniyor'
  if (reasons.value.length > 0) return `Henüz onaylanamaz: ${reasons.value.length} sorun var`
  if (missing.value.length > 0) return `Önce ${missing.value.length} kutuyu işaretleyin`
  return 'Onaya hazır'
})

// Read out only when it is settled, and not after every pause in typing.
const settled = ref('')
watch(state, (words) => {
  if (draft.saveState.value !== 'saving') settled.value = words
}, { immediate: true })

const saving = computed(() => {
  if (props.leaving) return 'Sayfadan çıkmadan önce kaydediliyor.'
  return (
    {
      saved: 'Tüm değişiklikler kaydedildi.',
      saving: 'Kaydediliyor.',
      refused: 'Bazı değişiklikler kaydedilmedi.',
      failed: `${draft.unsure.value ? 'Kaydedildiği doğrulanamadı.' : 'Kaydedilmedi.'} ${draft.failure.value}`,
    }
  )[draft.saveState.value]
})

/** The numbers of what an approval would send, or nothing while they can change. */
const outcome = computed(() => {
  const counts = draft.review.value?.counts
  if (!counts || !draft.campaign.value?.rule || props.running) return []
  const channels = channelOrder.filter((channel) => draft.form.channels.includes(channel))
  return channels.map((channel) => `${formatNumber(counts[channel])} ${channelNames[channel]}`)
})
const people = computed(() => {
  const states = [draft.stateOf('rule'), draft.stateOf('channels')]
  if (states.includes('unsaved')) return 'Kişi sayısı, değişiklik kaydedilince belli olur.'
  return states.includes('saving') ? 'Kişi sayısı güncelleniyor.' : ''
})
const hasList = computed(() => !props.running && reasons.value.length + confirmations.value.length > 0)
</script>

<template>
  <section class="row approval" aria-labelledby="approval-title">
    <div class="row__write">
      <div class="head">
        <h2 id="approval-title" ref="title" tabindex="-1">{{ state }}</h2>
        <p class="sr-only" role="status">{{ settled }}</p>
        <button v-if="hasList" type="button" class="link narrow" :aria-expanded="open" @click="open = !open">
          {{ open ? 'Gizle' : 'Göster' }}
        </button>
      </div>
      <p class="quiet" :class="{ wide: draft.saveState.value === 'saved' }">
        <span :role="leaving ? 'status' : undefined">{{ saving }}</span>
        <button v-if="draft.saveState.value === 'failed'" type="button" class="link" @click="draft.flush()">Tekrar dene</button>
      </p>

      <div v-if="refusal" class="note note--wrong" role="status">
        <p>{{ refusal.message }}</p>
        <ul>
          <li v-for="{ message, target } in refusal.reasons" :key="message">
            <button v-if="target" type="button" class="link" @click="goTo(target)">{{ message }}</button>
            <template v-else>{{ message }}</template>
          </li>
        </ul>
      </div>

      <div v-if="hasList" class="list" :class="{ 'list--closed': !open }">
        <ul v-if="reasons.length > 0">
          <li v-for="{ message, target } in reasons" :key="message" class="reason">
            <button v-if="target" type="button" class="link" @click="goTo(target)">{{ message }}</button>
            <template v-else>{{ message }}</template>
          </li>
        </ul>
        <label v-for="{ key, message } in confirmations" :key="key" class="check">
          <input v-model="ticked" type="checkbox" :value="key" :disabled="running || busy" />
          <span>{{ message }}</span>
        </label>
      </div>
    </div>

    <div class="row__result">
      <p v-if="outcome.length > 0">
        <span v-if="people" class="quiet">{{ people }}</span>
        <strong v-else>
          <template v-for="(part, index) in outcome" :key="part"><template v-if="index > 0">, </template><span class="count">{{ part }}</span></template>
        </strong>
      </p>
      <button type="button" class="button" data-testid="approve" :disabled="!ready" @click="thenFocus(ask)">Onayla ve gönder</button>
    </div>

    <ConfirmDialog
      :open="asking"
      title="Kampanya onaylansın mı?"
      :confirm="busy ? 'Onaylanıyor' : 'Onayla ve gönder'"
      :busy="busy"
      test-id="confirm-approve"
      @confirm="thenFocus(confirm)"
      @cancel="cancel"
    >
      <p>
        <template v-for="(part, index) in outcome" :key="part">
          <template v-if="index > 0"> ve </template><strong class="count">{{ part }}</strong>
        </template>
        oluşturulur ve gönderilmeye başlanır.
      </p>
      <p>Bu işlem geri alınamaz. Onaydan sonra kampanya değiştirilemez.</p>
      <p class="quiet">Alıcılar onay anında yeniden seçilir, bu yüzden sayılar biraz değişebilir.</p>
    </ConfirmDialog>
  </section>
</template>

<style scoped>
.approval {
  position: sticky;
  /* The browser rounds where it paints this, which can leave a gap below it. */
  bottom: -2px;
  z-index: 1;
  border-top: 1px solid var(--line);
  background: var(--paper);
  box-shadow: 0 -6px 24px rgb(18 50 58 / 9%);
}

.row .row__write {
  padding-block: 0.875rem;
  border: 0;
}

.row__result {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  align-items: flex-start;
  justify-content: center;
  padding-block: 0.875rem;
}

.head {
  display: flex;
  gap: 1rem;
  align-items: baseline;
  justify-content: space-between;
}

h2 {
  font-size: 1.0625rem;
}

.narrow {
  display: none;
}

.button {
  min-width: 11rem;
  white-space: nowrap;
}

.list {
  overflow-y: auto;
  max-height: min(30dvh, 14rem);
  margin-top: 0.375rem;
}

.reason,
.reason .link {
  color: var(--wrong);
}

.check {
  padding: 0.5rem 0.75rem;
  border: 1px solid color-mix(in srgb, var(--notice) 60%, var(--paper));
  border-radius: 8px;
  margin-top: 0.5rem;
  background: var(--notice-pale);
}

.note {
  margin-top: 0.5rem;
}

@media (max-width: 60rem) {
  .row .row__write {
    padding-block: 0.625rem 0.5rem;
  }

  .row__result {
    flex-direction: row;
    gap: 1rem;
    align-items: center;
    justify-content: space-between;
    padding-block: 0.5rem;
  }

  .narrow {
    display: block;
    padding-block: 0;
  }

  .wide {
    display: none;
  }

  .row__result strong {
    display: block;
    font-size: var(--small);
    line-height: 1.3;
  }

  .list {
    max-height: 40dvh;
  }

  .list--closed {
    display: none;
  }
}
</style>
