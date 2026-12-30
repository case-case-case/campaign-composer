<script setup lang="ts">
import { onMounted, shallowRef } from 'vue'
import { RouterLink } from 'vue-router'
import { ApiError, getCampaign, messageOf, type Campaign } from '../api'
import StateMessage from '../components/StateMessage.vue'

const props = defineProps<{ id: string }>()
const campaign = shallowRef<Campaign | null>(null)
const loadError = shallowRef<{ message: string; missing: boolean } | null>(null)

async function load() {
  loadError.value = null
  try {
    campaign.value = (await getCampaign(props.id)).campaign
  } catch (error) {
    loadError.value = { message: messageOf(error), missing: error instanceof ApiError && error.status === 404 }
  }
}
onMounted(load)
</script>

<template>
  <main class="page" tabindex="-1">
    <StateMessage v-if="loadError?.missing" :title="loadError.message">
      <p><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
    </StateMessage>
    <StateMessage v-else-if="loadError" :title="loadError.message" :retry="load">
      <p>Uygulamanın çalıştığından emin olup tekrar deneyin.</p>
    </StateMessage>
    <StateMessage v-else-if="!campaign" title="Kampanya yükleniyor" busy />

    <div v-else class="row row--last">
      <div class="row__write stack">
        <h1>{{ campaign.status === 'approved' ? 'Onaylanan kampanya' : 'Kampanya taslağı' }}</h1>
        <h2>Kampanya isteği</h2>
        <p class="brief">{{ campaign.brief }}</p>
      </div>
      <div class="row__result">
        <p class="quiet">Hedef kitle ve mesajlar burada henüz gösterilmiyor.</p>
      </div>
    </div>
  </main>
</template>

<style scoped>
.brief {
  white-space: pre-wrap;
}
</style>
