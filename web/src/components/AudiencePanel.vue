<script setup lang="ts">
import { computed, nextTick, ref, shallowRef, useId, watch } from 'vue'
import type { Condition, Counts, Rule } from '../api'
import type { Draft } from '../composables/useDraft'
import type { Segment, Step } from '../composables/useGenerate'
import { formatNumber } from '../format'
import { goTo } from '../goTo'
import { canonical } from '../same'
import ConditionEditor from './ConditionEditor.vue'

/** `live` is the audience that is being generated, which can't be changed yet. */
const props = defineProps<{
  draft: Draft
  cities: string[]
  locked: boolean
  live?: { segment: Segment | null; counts: Counts | null; step: Step } | null
}>()

const problemId = useId()
const open = ref<number | null>(null)
watch(() => props.locked, () => (open.value = null))

const { draft } = props
const problem = computed(() => {
  const reported = draft.review.value?.problems.find((p) => p.field === 'audience' && p.code !== 'no_audience')
  return draft.refused.value.rule ?? reported?.message
})
const rule = computed(() => draft.form.rule)
const cityMissing = computed(() => rule.value?.conditions.some((c) => c.kind === 'city' && c.values.length === 0))
const state = computed(() => draft.stateOf('rule'))
const settled = computed(() => state.value === 'saved')
const instead = computed(() => {
  if (state.value === 'saving') return 'Koşul güncelleniyor'
  return draft.unsure.value ? 'Koşulun kaydedildiği doğrulanamadı' : 'Koşul kaydedilmedi'
})
const unsupported = computed(() => (props.live ? props.live.segment?.unsupported : draft.campaign.value?.unsupported) ?? [])

/**
 * The sentence that the server has written for a condition. For one that it
 * hasn't seen yet there is none, and an old one would be wrong.
 */
function describe(condition: Condition, index: number): string | undefined {
  const sentences = draft.review.value?.description ?? []
  if (settled.value) return sentences[index]
  const known = draft.campaign.value?.rule?.conditions ?? []
  return sentences[known.findIndex((c) => canonical(c) === canonical(condition))]
}

const lines = computed(() =>
  (rule.value?.conditions ?? []).map((condition, index) => ({ condition, words: describe(condition, index) })),
)

function change(index: number, condition: Condition) {
  draft.save({ rule: { conditions: rule.value!.conditions.map((c, i) => (i === index ? condition : c)) } })
}

// A new condition only comes from a new brief, which clears everything. So
// removals can be taken back until the rule changes in another way.
const removals = shallowRef<{ before: Rule; after: Rule }[]>([])
const lastRemoval = computed(() => removals.value.at(-1))
const canUndo = computed(() => lastRemoval.value !== undefined && rule.value === lastRemoval.value.after && !props.locked)

async function remove(index: number) {
  const before = rule.value!
  const earlier = canUndo.value ? removals.value : []
  const after = { conditions: before.conditions.filter((_, i) => i !== index) }
  open.value = null
  draft.save({ rule: after })
  removals.value = [...earlier, { before, after }]
  await nextTick()
  goTo('undo-condition') // the button that had the focus is gone
}

async function undo() {
  draft.save({ rule: lastRemoval.value!.before })
  removals.value = removals.value.slice(0, -1)
  await nextTick()
  goTo(canUndo.value ? 'undo-condition' : 'audience')
}

const counts = computed(() => (props.live ? props.live.counts : draft.review.value?.counts))
const channels = computed(() => (props.live ? props.live.segment?.channels : draft.form.channels) ?? [])
</script>

<template>
  <section id="audience" class="row" tabindex="-1" aria-labelledby="audience-title">
    <div class="row__write stack">
      <h2 id="audience-title">Hedef kitle</h2>

      <template v-if="live">
        <p v-if="!live.segment" class="quiet">Koşullar istekten çıkarılıyor.</p>
        <ul v-else class="conditions">
          <li v-for="(line, index) in live.segment.description" :key="index" class="condition">{{ line }}</li>
        </ul>
      </template>
      <p v-else-if="!rule" class="quiet">Henüz belli değil. Kampanya isteğinden oluşturulur.</p>

      <template v-else>
        <ul v-if="lines.length > 0" class="conditions" aria-label="Hepsi birden sağlanması gereken koşullar">
          <li v-for="({ condition, words }, index) in lines" :key="index" class="condition">
            <div class="line">
              <span v-if="words">{{ words }}</span>
              <span v-else class="quiet">{{ instead }}</span>
              <span class="actions">
                <button
                  type="button"
                  class="link"
                  :disabled="locked"
                  :aria-expanded="open === index"
                  @click="open = open === index ? null : index"
                >
                  {{ open === index ? 'Kapat' : 'Değiştir' }}<span class="sr-only">: {{ words }}</span>
                </button>
                <button type="button" class="link" :disabled="locked" @click="remove(index)">
                  Kaldır<span class="sr-only">: {{ words }}</span>
                </button>
              </span>
            </div>
            <ConditionEditor
              v-if="open === index"
              :condition="condition"
              :cities="cities"
              :problem-id="draft.refused.value.rule ? problemId : undefined"
              @change="change(index, $event)"
            />
          </li>
        </ul>
        <p v-else-if="settled" class="conditions condition">{{ draft.review.value?.description.join(' ') }}</p>
        <p v-else class="conditions condition quiet">{{ instead }}</p>

        <p v-if="problem" :id="problemId" class="problem">
          {{ problem }}
          <template v-if="draft.refused.value.rule">
            <template v-if="cityMissing">En az bir şehir seçin.</template>
            Sayılar tam sayı, gün sayısı 1 ile 365 arasında olmalı.
          </template>
        </p>
        <p v-if="canUndo">
          Koşul kaldırıldı.
          <button id="undo-condition" type="button" class="link" @click="undo">Geri al</button>
        </p>
        <p class="quiet">Yeni bir koşul eklemek için yukarıdaki kampanya isteğini değiştirin.</p>
      </template>

      <div v-if="unsupported.length > 0" class="note note--calm">
        <p>İsteğin bu kısmı hedef kitleye uygulanamadı:</p>
        <ul>
          <li v-for="(part, index) in unsupported" :key="index">“{{ part }}”</li>
        </ul>
      </div>
    </div>

    <div class="row__result stack">
      <template v-if="live && !counts">
        <p class="quiet">{{ live.step === 'audience' ? 'Kaç kişi olduğu henüz belli değil.' : 'Kişiler sayılıyor.' }}</p>
      </template>
      <template v-else-if="counts && (live || rule)">
        <p v-if="state === 'saving'" class="quiet">Kişi sayısı güncelleniyor.</p>
        <p v-else-if="state === 'unsaved'" class="quiet">Koşullar kaydedilince kişiler yeniden sayılır.</p>
        <template v-else>
          <p v-if="!live && lines.length === 0">
            Koşul yok: <strong class="count">{{ formatNumber(counts.matching) }} kişinin</strong> tamamı seçili.
          </p>
          <p v-else><strong class="count">{{ formatNumber(counts.matching) }} kişi</strong> bu koşullara uyuyor.</p>
          <p class="outcome">
            Onaylarsanız
            <template v-if="channels.includes('sms')"><strong class="count">{{ formatNumber(counts.sms) }} kişiye SMS</strong></template>
            <template v-if="channels.length === 2">, </template>
            <template v-if="channels.includes('email')"><strong class="count">{{ formatNumber(counts.email) }} kişiye e-posta</strong></template>
            gider.
          </p>
          <p class="quiet">Bir kanala izin vermemiş olanlara o kanaldan mesaj gitmez.</p>
        </template>
      </template>
    </div>
  </section>
</template>

<style scoped>
.condition {
  padding: 0.625rem 0.875rem;
  border-radius: 8px;
  background: var(--side);
}

.condition + .condition {
  margin-top: 0.375rem;
}

.line {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 1.25rem;
  font-size: 0.9375rem;
  align-items: baseline;
  justify-content: space-between;
}

.line > :first-child {
  flex: 1 1 16rem;
}

.editor {
  padding-top: 0.875rem;
  border-top: 1px solid var(--line);
  margin-block: 0.625rem 0.375rem;
}

.outcome {
  font-size: var(--large);
  line-height: 1.35;
}
</style>
