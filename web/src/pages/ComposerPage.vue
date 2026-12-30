<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { ApiError, messageOf, type Channel, type Sample } from '../api'
import ApprovalPanel from '../components/ApprovalPanel.vue'
import AudiencePanel from '../components/AudiencePanel.vue'
import BriefForm from '../components/BriefForm.vue'
import ConflictNotice from '../components/ConflictNotice.vue'
import GenerateStatus from '../components/GenerateStatus.vue'
import MessageEditor from '../components/MessageEditor.vue'
import QuestionDialog from '../components/QuestionDialog.vue'
import SamplePreview from '../components/SamplePreview.vue'
import StateMessage from '../components/StateMessage.vue'
import { useDraft, type Result } from '../composables/useDraft'
import { useGenerate } from '../composables/useGenerate'
import { useLeaving } from '../composables/useLeaving'
import { useMeta } from '../composables/useMeta'
import { useQuestion } from '../composables/useQuestion'
import { goTo } from '../goTo'
import { takeCreated } from '../justCreated'

const props = defineProps<{ id: string }>()
const router = useRouter()
const { meta, loadMeta } = useMeta()

const draft = useDraft(props.id)
const { campaign, review, conflict, loadError, form, briefChanged } = draft
const generator = useGenerate(draft)
const { running } = generator
const asked = useQuestion()

const briefProblem = ref('')
const applying = ref(false)
const person = ref(0) // whose messages the previews show

const locked = computed(() => running.value || applying.value || loadError.value !== null)
const approved = computed(() => campaign.value?.status === 'approved')
const hasText = computed(() => [form.sms_body, form.email_subject, form.email_body].some((text) => text !== ''))
const samples = computed(() => review.value?.samples ?? [])
const sample = computed(() => samples.value[Math.min(person.value, samples.value.length - 1)])
const personName = (s: Sample) => `${s.first_name || 'Adı kayıtlı değil'}, ${s.city}`

/* What the previews are about ------------------------------------------------ */

type State = ReturnType<typeof draft.stateOf>
const worst = (states: State[]): State => (states.includes('unsaved') ? 'unsaved' : states.includes('saving') ? 'saving' : 'saved')

/** The sample recipients come from the audience and the channels. */
const peopleState = computed(() => worst([draft.stateOf('rule'), draft.stateOf('channels')]))
const peopleHint = computed(
  () => ({ saved: '', saving: 'Alıcılar güncelleniyor.', unsaved: 'Alıcılar önceki hedef kitleden.' })[peopleState.value],
)

function hintFor(channel: Channel): string {
  const text = worst((channel === 'sms' ? (['sms_body'] as const) : (['email_subject', 'email_body'] as const)).map(draft.stateOf))
  if (text === 'unsaved') return 'son kaydedilen metin'
  if (peopleState.value === 'unsaved') return 'önceki hedef kitle'
  return text === 'saving' || peopleState.value === 'saving' ? 'güncelleniyor' : ''
}

/** Everything in the audience is new when all is generated, and only the text otherwise. */
const live = computed(() =>
  running.value && generator.part.value === 'all'
    ? { segment: generator.segment.value, counts: generator.counts.value, step: generator.step.value }
    : null,
)
const streamed = computed(() => (running.value ? generator.text.value : null))
const writesText = computed(() => running.value && generator.step.value === 'text')

/* Loading, and what others do ------------------------------------------------ */

async function load() {
  void loadMeta()
  await draft.load()
  if (takeCreated(props.id) && campaign.value && !campaign.value.rule) void generator.start('all')
}
onMounted(load)

// An approved campaign has its own page. What we had and couldn't save is shown
// first.
watch([campaign, conflict], () => {
  const lost = conflict.value ? conflict.value.texts.length + conflict.value.parts.length : 0
  if (approved.value && lost === 0) void router.replace(`/campaigns/${props.id}/tracking`)
})

// The notice is at the top, while the marketer may be typing further down.
watch(conflict, async (now) => {
  if (!now) return
  await nextTick()
  goTo('conflict')
})

function closeConflict() {
  conflict.value = null
  document.querySelector('main')?.focus()
}

// The last failure is old news as soon as the marketer goes on by hand.
watch(draft.saveState, (state) => {
  if (state === 'saving' && !running.value) generator.error.value = ''
})
// Once the campaign can be read again, or has another brief, the page shows
// whether ours was applied.
watch([loadError, () => campaign.value?.brief], ([error]) => {
  if (!error) briefProblem.value = ''
})

/* Generating ----------------------------------------------------------------- */

async function submitBrief() {
  if (locked.value) return
  briefProblem.value = ''
  const audience = campaign.value!.rule !== null
  if (briefChanged.value) {
    if (audience && !(await asked.ask({
      title: 'Yeni istek uygulansın mı?',
      words: 'Şimdiki hedef kitle, koşullarda yaptığınız değişiklikler ve mesaj metinleri silinir. Hepsi yeni isteğe göre oluşturulur.',
      confirm: 'Uygula ve oluştur',
    }))) return
    if (!(await applyBrief())) return
  } else if (audience && (draft.edited.audience || (draft.edited.text && hasText.value)) && !(await asked.ask({
    title: 'Hepsi yeniden oluşturulsun mu?',
    words: 'Hedef kitle ve mesaj metinleri baştan oluşturulur. Elle yaptığınız değişiklikler kaybolur.',
    confirm: 'Yeniden oluştur',
  }))) return
  await generator.start('all')
}

/** What to say at the brief if it wasn't applied. A conflict has its own notice. */
const briefResults: Partial<Record<Result | 'unsaved', string>> = {
  lost: 'İstek henüz uygulanmadı, tekrar deneyin.',
  unknown: 'Yanıt alınamadı. İsteğin uygulanıp uygulanmadığı bilinmiyor; kampanyanın son halini yükleyin.',
  unsaved: 'Son değişiklikler kaydedilemediği için istek uygulanmadı.',
}

async function applyBrief(): Promise<boolean> {
  applying.value = true
  try {
    const result = await draft.saveBrief()
    briefProblem.value = briefResults[result] ?? ''
    return result === 'done'
  } catch (error) {
    const wrong = error instanceof ApiError && error.problems.find((p) => p.field === 'brief')
    briefProblem.value = wrong ? wrong.message : `${messageOf(error)} İstek uygulanmadı.`
    return false
  } finally {
    applying.value = false
    if (briefProblem.value) void nextTick(() => goTo(loadError.value ? 'load-error' : 'brief'))
  }
}

async function rewrite() {
  if (locked.value) return
  if (hasText.value && draft.edited.text && !(await asked.ask({
    title: 'Metinler değiştirilsin mi?',
    words: 'SMS ve e-posta metni yeniden yazılır. Elle yaptığınız değişiklikler kaybolur.',
    confirm: 'Metinleri değiştir',
  }))) return
  await generator.start('messages')
}

/* Leaving -------------------------------------------------------------------- */

/** What would be lost with the page, in words for the question. */
function unsaved(): string {
  const list: string[] = []
  if (conflict.value?.texts.length) list.push('Kaydedilemeyen metinleriniz yalnızca bu sayfada duruyor.')
  if (!approved.value && briefChanged.value) list.push('Kampanya isteğindeki değişiklik uygulanmadı.')
  if (!approved.value && draft.saveState.value !== 'saved') {
    const known = draft.saveState.value !== 'saving' && !draft.unsure.value
    list.push(known ? 'Son değişiklikler kaydedilmedi.' : 'Son değişikliklerin kaydedildiği doğrulanamadı.')
  }
  return list.length > 0 ? `${list.join(' ')} Sayfadan çıkarsanız kaybolabilir.` : ''
}

async function saveBeforeLeaving(): Promise<boolean> {
  const before = conflict.value
  await draft.flush()
  return !conflict.value || conflict.value === before // a new conflict has to be seen first
}
const { saving: savesFirst } = useLeaving(asked, unsaved, saveBeforeLeaving, draft.stop)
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

    <!-- Nothing of a draft here: its messages are created, and may be on their way. -->
    <div v-else-if="approved" class="row row--last">
      <div v-if="conflict" class="row__write stack">
        <h1>Kampanya onaylandı</h1>
        <ConflictNotice :conflict="conflict" approved />
        <p><RouterLink :to="`/campaigns/${id}/tracking`">Onaylanan kampanyayı açın</RouterLink></p>
      </div>
      <div class="row__result" />
    </div>

    <template v-else>
      <!-- Always there, because a new element isn't read out reliably. -->
      <p class="sr-only" role="status">{{ generator.news.value }}</p>
      <div class="row">
        <div class="row__write stack">
          <h1>Kampanya taslağı</h1>
          <div v-if="loadError" id="load-error" class="note note--wrong stack" role="status" tabindex="-1">
            <p>{{ loadError.message }} Kampanyanın son hali yüklenemedi; ekrandaki bilgiler eski olabilir.</p>
            <button type="button" class="button" @click="load">Tekrar dene</button>
          </div>
          <ConflictNotice v-if="conflict" :conflict="conflict" :approved="false" @close="closeConflict" />
          <BriefForm
            v-model="form.brief"
            :saved="campaign.brief"
            :action="running || applying ? 'Oluşturuluyor' : campaign.rule ? 'Yeniden oluştur' : 'Hedef kitleyi ve mesajları oluştur'"
            :busy="locked"
            :problem="briefProblem"
            :limit="meta?.limits.brief"
            :second="campaign.rule !== null"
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
              <p v-if="peopleHint" class="quiet">{{ peopleHint }}</p>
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

      <ApprovalPanel :draft="draft" :running="running" :leaving="savesFirst" />
    </template>

    <QuestionDialog :asked="asked" />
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
