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
      <div class="row">
        <div class="row__write stack">
          <div class="head">
            <h1>Kampanyalar</h1>
            <button v-if="!writing" type="button" class="button" @click="write">Yeni kampanya</button>
          </div>
          <p v-if="campaigns.length === 0">Henüz kampanya yok. İlkini oluşturmak için isteğinizi yazın.</p>
          <BriefForm
            v-if="writing"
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
        </div>
        <div class="row__result">
          <p v-if="writing" class="quiet">
            İstekten bir hedef kitle, bir SMS ve bir e-posta taslağı hazırlanır. Siz onaylamadan kimseye mesaj
            gönderilmez.
          </p>
        </div>
      </div>

      <ul v-if="campaigns.length > 0" class="list" aria-label="Kampanyalar">
        <li v-for="c in campaigns" :key="c.id" class="row">
          <div class="row__write">
            <RouterLink :to="pageOf(c)" class="brief">{{ c.brief }}</RouterLink>
          </div>
          <p class="row__result">
            <template v-if="c.approved_at">
              <strong>Onaylandı</strong>
              <span class="quiet">{{ formatTime(c.approved_at) }}</span>
            </template>
            <template v-else>
              <strong class="draft">Taslak</strong>
              <span class="quiet">{{ formatTime(c.created_at) }}</span>
            </template>
          </p>
        </li>
      </ul>
      <div class="row row--last" aria-hidden="true"><div class="row__result" /></div>
    </template>
    <QuestionDialog :asked="asked" />
  </main>
</template>

<style scoped>
.head {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem 1.5rem;
  align-items: center;
  justify-content: space-between;
}

.list .row__write {
  padding-block: 0;
  border-top: 1px solid var(--line);
}

.list .row__result {
  display: flex;
  flex-direction: column;
  padding-block: 1rem;
}

.brief {
  display: -webkit-box;
  overflow: hidden;
  margin-block: 1rem;
  color: var(--ink);
  text-decoration-color: var(--line);
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

.brief:hover {
  color: var(--action);
  text-decoration-color: currentcolor;
}

.brief:focus-visible {
  outline-offset: 4px;
}

/* Marked, because it still waits for the marketer. */
.draft {
  align-self: start;
  box-shadow: inset 0 -0.5em var(--notice);
}

@media (max-width: 60rem) {
  .list .row__write {
    padding-inline: 0;
    margin-inline: var(--edge);
  }

  .list .brief {
    margin-block: 0.875rem 0.625rem;
  }

  .list .row__result {
    flex-direction: row;
    gap: 0.75rem;
    align-items: baseline;
    justify-content: flex-start;
    padding-block: 0.375rem;
  }

  .draft {
    align-self: baseline;
  }

  .row--last {
    display: none;
  }
}
</style>
