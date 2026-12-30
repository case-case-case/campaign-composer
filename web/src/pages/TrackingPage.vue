<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import StateMessage from '../components/StateMessage.vue'
import { useDraft } from '../composables/useDraft'
import { formatNumber, formatTime } from '../format'

const props = defineProps<{ id: string }>()
const router = useRouter()
const { campaign, review, loadError, load } = useDraft(props.id)

const approved = computed(() => (campaign.value?.status === 'approved' ? campaign.value : null))

async function open() {
  await load()
  if (campaign.value?.status === 'draft') await router.replace(`/campaigns/${props.id}`)
}
onMounted(open)
</script>

<template>
  <main class="page" tabindex="-1">
    <StateMessage v-if="loadError?.missing" :title="loadError.message">
      <p><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
    </StateMessage>
    <StateMessage v-else-if="loadError" :title="loadError.message" :retry="open">
      <p>Uygulamanın çalıştığından emin olup tekrar deneyin.</p>
    </StateMessage>
    <StateMessage v-else-if="!approved || !review" title="Kampanya yükleniyor" busy />

    <div v-else class="row row--last">
      <div class="row__write stack">
        <h1>Kampanya onaylandı</h1>
        <p class="quiet">{{ formatTime(approved.approved_at!) }}</p>
        <h2>Kampanya isteği</h2>
        <p class="brief">{{ approved.brief }}</p>
        <h2>Hedef kitle</h2>
        <ul>
          <li v-for="(line, index) in review.description" :key="index">{{ line }}</li>
        </ul>
        <p><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
      </div>
      <div class="row__result stack">
        <p class="created">
          {{ formatNumber(review.counts.matching) }} kişi için
          <strong>{{ formatNumber(review.counts.sms) }} SMS</strong> ve
          <strong>{{ formatNumber(review.counts.email) }} e-posta</strong> oluşturuldu.
        </p>
        <p class="quiet">Onaylanan kampanya artık değiştirilemez.</p>
      </div>
    </div>
  </main>
</template>

<style scoped>
h2 {
  margin-top: 1.75rem;
}

.brief {
  white-space: pre-wrap;
}

.created {
  font-size: var(--large);
  line-height: 1.35;
}
</style>
