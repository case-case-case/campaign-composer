<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, RouterLink, useRouter } from 'vue-router'
import { ApiError, messageOf, type Channel } from '../api'
import ApprovalPanel from '../components/ApprovalPanel.vue'
import AudiencePanel from '../components/AudiencePanel.vue'
import BriefForm from '../components/BriefForm.vue'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import ConflictNotice from '../components/ConflictNotice.vue'
import GenerateStatus from '../components/GenerateStatus.vue'
import MessageEditor from '../components/MessageEditor.vue'
import SamplePreview from '../components/SamplePreview.vue'
import StateMessage from '../components/StateMessage.vue'
import { useDraft } from '../composables/useDraft'
import { useGenerate } from '../composables/useGenerate'
import { useMeta } from '../composables/useMeta'
import { goTo } from '../goTo'
import { takeCreated } from '../justCreated'

const props = defineProps<{ id: string }>()
const router = useRouter()
const { meta, loadMeta } = useMeta()

const draft = useDraft(props.id)
const { campaign, review, conflict, loadError } = draft
const generator = useGenerate(draft)
const { running } = generator

const briefChanged = ref(false)
const briefProblem = ref('')
const applying = ref(false)
const person = ref(0) // whose messages the previews show

const locked = computed(() => running.value || applying.value || loadError.value !== null)
const hasText = computed(() => Object.values(campaign.value?.draft ?? {}).some((text) => text !== ''))
const samples = computed(() => review.value?.samples ?? [])
const sample = computed(() => samples.value[Math.min(person.value, samples.value.length - 1)])
const personName = (s: { first_name: string; city: string }) => `${s.first_name || 'Adı kayıtlı değil'}, ${s.city}`

function closeConflict() {
  conflict.value = null
  document.querySelector('main')?.focus()
}

function hintFor(channel: Channel): string {
  const states = (channel === 'sms' ? (['sms_body'] as const) : (['email_subject', 'email_body'] as const)).map(draft.stateOf)
  if (states.includes('unsaved')) return 'son kaydedilen metin'
  return states.includes('saving') ? 'güncelleniyor' : ''
}

/** Everything in the audience is new when all is generated, and only the text otherwise. */
const live = computed(() =>
  running.value && generator.part.value === 'all'
    ? { segment: generator.segment.value, counts: generator.counts.value, step: generator.step.value }
    : null,
)
const streamed = computed(() => (running.value ? generator.text.value : null))
const writesText = computed(() => running.value && generator.step.value === 'text')

async function load() {
  void loadMeta()
  await draft.load()
  if (takeCreated(props.id) && campaign.value && !campaign.value.rule) void generator.start('all')
}
onMounted(load)

// An approved campaign has its own page. Text that couldn't be saved stays here
// until it is copied.
watch([campaign, conflict], () => {
  if (campaign.value?.status === 'approved' && !conflict.value?.texts.length) {
    void router.replace(`/campaigns/${props.id}/tracking`)
  }
})

// This is at the top, while the marketer may be typing further down.
watch(conflict, async (now) => {
  if (!now) return
  await nextTick()
  goTo('conflict')
})

// The last failure is old news as soon as the marketer goes on by hand.
watch(draft.saveState, (state) => {
  if (state === 'saving' && !running.value) generator.error.value = ''
})

/* Questions before something is lost ---------------------------------------- */

interface Question {
  title: string
  words: string
  confirm: string
  cancel?: string
  answer: (yes: boolean) => void
}
const question = shallowRef<Question | null>(null)

function ask(asked: Omit<Question, 'answer'>): Promise<boolean> {
  question.value?.answer(false)
  return new Promise((resolve) => {
    question.value = {
      ...asked,
      answer: (yes) => {
        question.value = null
        resolve(yes)
      },
    }
  })
}

/* Generating ----------------------------------------------------------------- */

async function submitBrief(brief: string, changed: boolean) {
  if (locked.value) return
  briefProblem.value = ''
  const audience = campaign.value!.rule !== null
  if (changed) {
    if (audience && !(await ask({
      title: 'Yeni istek uygulansın mı?',
      words: 'Şimdiki hedef kitle, koşullarda yaptığınız değişiklikler ve mesaj metinleri silinir. Hepsi yeni isteğe göre oluşturulur.',
      confirm: 'Uygula ve oluştur',
    }))) return
    if (!(await apply(brief))) return
  } else if (audience && (draft.edited.audience || (draft.edited.text && hasText.value)) && !(await ask({
    title: 'Hepsi yeniden oluşturulsun mu?',
    words: 'Hedef kitle ve mesaj metinleri baştan oluşturulur. Elle yaptığınız değişiklikler kaybolur.',
    confirm: 'Yeniden oluştur',
  }))) return
  await generator.start('all')
}

async function apply(brief: string): Promise<boolean> {
  applying.value = true
  try {
    return await draft.saveBrief(brief)
  } catch (error) {
    const wrong = error instanceof ApiError && error.problems.find((p) => p.field === 'brief')
    briefProblem.value = wrong ? wrong.message : `${messageOf(error)} İstek uygulanmadı.`
    return false
  } finally {
    applying.value = false
    if (briefProblem.value) void nextTick(() => goTo('brief'))
  }
}

async function rewrite() {
  if (locked.value) return
  if (hasText.value && draft.edited.text && !(await ask({
    title: 'Metinler değiştirilsin mi?',
    words: 'SMS ve e-posta metni yeniden yazılır. Elle yaptığınız değişiklikler kaybolur.',
    confirm: 'Metinleri değiştir',
  }))) return
  await generator.start('messages')
}

/* Leaving -------------------------------------------------------------------- */

const unsaved = () => campaign.value?.status === 'draft' && (draft.saveState.value !== 'saved' || briefChanged.value)

async function mayLeave(): Promise<boolean> {
  // A generation is cancelled below, when the page is gone.
  if (running.value || !unsaved()) return true
  await draft.flush()
  if (!unsaved()) return true
  return ask({
    title: 'Kaydedilmeyen değişiklikler var',
    words: briefChanged.value
      ? 'Kampanya isteğindeki değişiklik uygulanmadı. Sayfadan çıkarsanız kaybolur.'
      : 'Son değişiklikler kaydedilemedi. Sayfadan çıkarsanız kaybolur.',
    confirm: 'Kaydetmeden çık',
    cancel: 'Sayfada kal',
  })
}
onBeforeRouteLeave(mayLeave)
onBeforeRouteUpdate(mayLeave)

function beforeUnload(event: BeforeUnloadEvent) {
  if (unsaved()) event.preventDefault() // the browser asks
}
window.addEventListener('beforeunload', beforeUnload)
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', beforeUnload)
  generator.stop()
})
</script>

<template>
  <main class="page" tabindex="-1">
    <template v-if="!campaign">
      <StateMessage v-if="!loadError" title="Kampanya yükleniyor" busy />
      <StateMessage v-else-if="loadError.missing" :title="loadError.message">
        <p><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
      </StateMessage>
      <StateMessage v-else :title="loadError.message" :retry="load">
        <p>Uygulamanın çalıştığından emin olup tekrar deneyin.</p>
      </StateMessage>
    </template>

    <template v-else>
      <div class="row">
        <div class="row__write stack">
          <h1>Kampanya taslağı</h1>
          <div v-if="loadError" id="load-error" class="note note--wrong stack" role="status" tabindex="-1">
            <p>{{ loadError.message }} Kampanyanın son hali yüklenemedi; ekrandaki bilgiler eski olabilir.</p>
            <button type="button" class="button" @click="load">Tekrar dene</button>
          </div>
          <ConflictNotice v-if="conflict" :conflict="conflict" @close="closeConflict" />
          <BriefForm
            :saved="campaign.brief"
            :action="running || applying ? 'Oluşturuluyor' : campaign.rule ? 'Yeniden oluştur' : 'Hedef kitleyi ve mesajları oluştur'"
            :busy="locked"
            :problem="briefProblem"
            :limit="meta?.limits.brief"
            :second="campaign.rule !== null"
            @changed="briefChanged = $event"
            @submit="submitBrief"
          />
        </div>
        <div class="row__result stack">
          <GenerateStatus v-if="generator.part.value === 'all'" :generator="generator" />
          <p v-if="!running" class="quiet">
            İstekten hedef kitle, SMS ve e-posta taslağı hazırlanır. Siz onaylamadan kimseye mesaj gönderilmez.
          </p>
        </div>
      </div>

      <AudiencePanel :draft="draft" :cities="meta?.cities ?? []" :locked="locked" :live="live" />

      <template v-if="campaign.rule || writesText">
        <div class="row">
          <div class="row__write stack">
            <h2>Mesajlar</h2>
            <p v-if="!hasText && !running" class="note">
              Bu hedef kitle için henüz mesaj metni yok. Yeniden oluşturabilir ya da aşağıya kendiniz yazabilirsiniz.
            </p>
            <p class="quiet">
              Metinde <code v-pre>{{first_name}}</code> yerine alıcının adı, <code v-pre>{{city}}</code> yerine şehri gelir.
            </p>
            <button type="button" class="button button--second" :aria-disabled="locked || undefined" @click="rewrite">
              Mesajları yeniden oluştur
            </button>
          </div>
          <div class="row__result stack">
            <GenerateStatus v-if="generator.part.value === 'messages'" :generator="generator" />
            <fieldset v-if="samples.length > 0 && !running">
              <legend class="label">Gerçek alıcılarla önizleme</legend>
              <label v-for="(s, index) in samples" :key="index" class="check">
                <input v-model="person" type="radio" name="person" :value="index" />
                <span>{{ personName(s) }}</span>
              </label>
            </fieldset>
            <p v-else-if="running" class="quiet">Metin tamamlanınca burada gerçek alıcılarla görünür.</p>
          </div>
        </div>

        <div v-for="channel in (['sms', 'email'] as const)" :key="channel" class="row" :class="{ 'row--last': channel === 'email' }">
          <MessageEditor
            class="row__write"
            :draft="draft"
            :channel="channel"
            :locked="locked"
            :streamed="streamed"
            :limits="meta?.limits"
          />
          <div class="row__result">
            <SamplePreview
              v-if="!running && draft.form.channels.includes(channel)"
              :channel="channel"
              :sample="sample"
              :draft="campaign.draft"
              :hint="hintFor(channel)"
            />
          </div>
        </div>
      </template>
      <div v-else class="row row--last" aria-hidden="true"><div class="row__result" /></div>

      <ApprovalPanel :draft="draft" :running="running" :brief-changed="briefChanged" />
    </template>

    <ConfirmDialog
      :open="question !== null"
      :title="question?.title ?? ''"
      :confirm="question?.confirm ?? ''"
      :cancel="question?.cancel ?? 'Vazgeç'"
      @confirm="question?.answer(true)"
      @cancel="question?.answer(false)"
    >
      <p>{{ question?.words }}</p>
    </ConfirmDialog>
  </main>
</template>

<style scoped>
code {
  padding: 0.0625rem 0.25rem;
  color: var(--ink);
  background: var(--side);
  font-family: inherit;
}
</style>
