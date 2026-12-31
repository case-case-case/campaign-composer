<script setup lang="ts">
import { nextTick, onMounted, ref, shallowRef } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { ApiError, createCampaign, listCampaigns, messageOf, type ListedCampaign } from '../api'
import BriefForm from '../components/BriefForm.vue'
import QuestionDialog from '../components/QuestionDialog.vue'
import StateMessage from '../components/StateMessage.vue'
import { useLeaving } from '../composables/useLeaving'
import { useMeta } from '../composables/useMeta'
import { useQuestion } from '../composables/useQuestion'
import { formatTime } from '../format'
import { goTo } from '../goTo'
import { markCreated } from '../justCreated'

const router = useRouter()
const { meta, loadMeta } = useMeta()
const campaigns = shallowRef<ListedCampaign[] | null>(null)
const loadError = ref('')
const writing = ref(false)
const brief = ref('')
const creating = ref(false)
const problem = ref('')

async function load() {
  loadError.value = ''
  void loadMeta()
  try {
    campaigns.value = (await listCampaigns()).campaigns
    writing.value = campaigns.value.length === 0
  } catch (error) {
    loadError.value = messageOf(error)
  }
}
onMounted(load)

async function write() {
  writing.value = true
  await nextTick()
  goTo('brief')
}

const asked = useQuestion()
const isWritten = () => writing.value && brief.value.trim() !== ''
let creation: Promise<void> | null = null

function unsaved(): string {
  if (!isWritten()) return ''
  const words = creating.value ? 'İsteğinizin kaydedildiği doğrulanamadı.' : 'Yazdığınız istek kaydedilmedi.'
  return `${words} Sayfadan çıkarsanız kaybolabilir.`
}
const { isLeaving } = useLeaving(asked, unsaved, async () => {
  await creation
  return true
})

async function giveUp() {
  const question = { title: 'İstek silinsin mi?', words: 'Yazdığınız istek kaydedilmedi ve silinir.', confirm: 'Sil', cancel: 'Yazmaya devam et' }
  if (isWritten() && !(await asked.ask(question))) return
  brief.value = ''
  problem.value = ''
  writing.value = false
}

function create() {
  if (!creating.value) creation = send()
}

async function send() {
  creating.value = true
  problem.value = ''
  try {
    const { campaign } = await createCampaign(brief.value)
    brief.value = '' // it is saved now
    if (isLeaving()) return // the marketer has chosen another page meanwhile
    markCreated(campaign.id)
    await router.push(`/campaigns/${campaign.id}`)
  } catch (error) {
    const wrong = error instanceof ApiError && error.problems.find((p) => p.field === 'brief')
    problem.value = wrong ? wrong.message : messageOf(error)
    await nextTick()
    goTo('brief')
  } finally {
    creating.value = false
  }
}

const pageOf = (c: ListedCampaign) => `/campaigns/${c.id}${c.status === 'approved' ? '/tracking' : ''}`
</script>

<template>
  <main class="page" tabindex="-1">
    <StateMessage v-if="loadError" :title="loadError" :retry="load">
      <p>Uygulamanın çalıştığından emin olup tekrar deneyin.</p>
    </StateMessage>
    <StateMessage v-else-if="!campaigns" title="Kampanyalar yükleniyor" busy />

    <template v-else>
      <div class="wide">
        <div class="head">
          <h1>Kampanyalar</h1>
          <button v-if="!writing" type="button" class="button" @click="write">Yeni kampanya</button>
        </div>
        <p v-if="campaigns.length === 0" class="empty">Henüz kampanya yok. İlkini oluşturmak için isteğinizi yazın.</p>
        <div v-if="writing" class="sheet new">
          <BriefForm
            v-model="brief"
            action="Hedef kitleyi ve mesajları oluştur"
            :busy="creating"
            :problem="problem"
            :limit="meta?.limits.brief"
            @submit="create"
          >
            <button v-if="campaigns.length > 0 && !creating" type="button" class="link" @click="giveUp">
              Vazgeç
            </button>
          </BriefForm>
          <p class="quiet">
            İstekten bir hedef kitle, bir SMS ve bir e-posta taslağı hazırlanır. Siz onaylamadan kimseye mesaj
            gönderilmez.
          </p>
        </div>

        <ul v-if="campaigns.length > 0" class="sheet list" aria-label="Kampanyalar">
          <li v-for="c in campaigns" :key="c.id">
            <RouterLink :to="pageOf(c)" class="brief">{{ c.brief }}</RouterLink>
            <p class="state">
              <span v-if="c.approved_at" class="tag">Onaylandı</span>
              <span v-else class="tag tag--draft">Taslak</span>
              <span class="quiet">{{ formatTime(c.approved_at ?? c.created_at) }}</span>
            </p>
          </li>
        </ul>
      </div>
    </template>
    <QuestionDialog :asked="asked" />
  </main>
</template>

<style scoped>
.wide {
  width: 100%;
  max-width: calc(var(--write-width) + var(--gap) + var(--result-width) + 2 * var(--edge));
  padding: 0 var(--edge) 3rem;
  margin-inline: auto;
}

.head {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem 1.5rem;
  align-items: center;
  justify-content: space-between;
  min-height: 2.625rem;
  margin-bottom: 1.25rem;
}

.empty {
  margin-bottom: 1.25rem;
}

.sheet {
  border: 1px solid var(--line);
  border-radius: var(--corner);
  background: var(--paper);
}

.new {
  display: grid;
  grid-template-columns: minmax(0, 1fr) var(--result-width);
  gap: 1rem var(--gap);
  padding: 1.75rem var(--margin);
  margin-bottom: 1.25rem;
}

.new > .quiet {
  padding-top: 1.75rem;
}

li {
  position: relative;
  display: flex;
  gap: 1rem 2.5rem;
  align-items: center;
  justify-content: space-between;
  padding: 1rem var(--margin);
}

li + li {
  border-top: 1px solid var(--line);
}

li:first-child {
  border-radius: var(--corner) var(--corner) 0 0;
}

li:last-child {
  border-radius: 0 0 var(--corner) var(--corner);
}

li:only-child {
  border-radius: var(--corner);
}

li:hover {
  background: var(--side);
}

.brief {
  display: -webkit-box;
  overflow: hidden;
  max-width: 44rem;
  color: var(--ink);
  font-weight: 520;
  text-decoration: none;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

/* The whole row opens the campaign. */
.brief::after {
  position: absolute;
  inset: 0;
  border-radius: inherit;
  content: '';
}

li:hover .brief {
  color: var(--action-dark);
}

.brief:focus-visible {
  outline: none;
}

li:has(.brief:focus-visible) {
  outline: 2px solid var(--action);
  outline-offset: -2px;
}

.state {
  display: grid;
  flex: none;
  grid-template-columns: 6rem 7.5rem;
  gap: 0.75rem;
  align-items: center;
  justify-items: start;
}

.state .quiet {
  justify-self: end;
}

@media (max-width: 60rem) {
  .wide {
    padding-top: 1.25rem;
  }

  .new {
    grid-template-columns: minmax(0, 1fr);
    padding: 1.25rem 1rem;
  }

  .new > .quiet {
    padding-top: 0;
  }

  li {
    padding: 0.875rem 1rem;
  }
}

@media (max-width: 40rem) {
  li {
    display: block;
  }

  .state {
    display: flex;
    margin-top: 0.5rem;
  }
}
</style>
