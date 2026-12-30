<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, useTemplateRef, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import ApprovedCampaign from '../components/ApprovedCampaign.vue'
import ChannelProgress from '../components/ChannelProgress.vue'
import RecentErrors from '../components/RecentErrors.vue'
import RecipientTable from '../components/RecipientTable.vue'
import StateMessage from '../components/StateMessage.vue'
import StateTable from '../components/StateTable.vue'
import { useProgress } from '../composables/useProgress'
import { useTracking } from '../composables/useTracking'
import { formatNumber, formatTime } from '../format'
import { channelNames, channelOrder, formatClock, summary } from '../trackingWords'

const props = defineProps<{ id: string }>()
const router = useRouter()

const { campaign, review, totals, at, connection, problem, start, retry, stop } = useTracking(props.id)
const { pauses, phase, news } = useProgress(totals, connection)
onMounted(start)
onBeforeUnmount(stop)

watch(connection, (now) => {
  if (now === 'draft') void router.replace(`/campaigns/${props.id}`)
})

// Some buttons are only there without a connection, or only while sending. The
// one that had the focus may be gone now.
const main = useTemplateRef('main')
watch(connection, async () => {
  const inside = main.value?.contains(document.activeElement)
  await nextTick()
  if (inside && document.activeElement === document.body) main.value?.focus({ preventScroll: true })
})

const channels = computed(() => channelOrder.filter((channel) => campaign.value?.channels.includes(channel)))
const live = computed(() => connection.value === 'live')

const phases = { sending: 'Gönderiliyor', paused: 'Gönderime ara verildi', completed: 'Tamamlandı' }
const title = computed(() => {
  if (!phase.value) return 'Gönderim durumu alınıyor'
  const words = phases[phase.value]
  return connection.value === 'reconnecting' ? `Son bilinen durum: ${words.toLocaleLowerCase('tr')}` : words
})

const created = computed(() => channels.value.map((channel) => `${formatNumber(review.value!.counts[channel])} ${channelNames[channel]}`))
</script>

<template>
  <main ref="main" class="page" tabindex="-1">
    <StateMessage v-if="connection === 'unknown'" title="Kampanya bulunamadı">
      <p><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
    </StateMessage>
    <StateMessage v-else-if="connection === 'draft'" title="Bu kampanya henüz onaylanmadı" busy>
      <p><RouterLink :to="`/campaigns/${id}`">Taslağı açın</RouterLink></p>
    </StateMessage>
    <StateMessage v-else-if="!campaign && connection === 'reconnecting'" :title="problem" :retry="retry">
      <p>Uygulamanın çalıştığından emin olun. Bu sayfa kendiliğinden yeniden dener.</p>
    </StateMessage>
    <StateMessage v-else-if="!campaign || !review" title="Kampanya yükleniyor" busy />

    <template v-else>
      <div class="row">
        <div class="row__write stack">
          <h1 data-testid="status">{{ title }}</h1>
          <p v-if="totals" class="summary">{{ summary(totals) }}</p>
          <div v-if="connection === 'reconnecting'" class="note">
            <p>
              <strong>Yeniden bağlanıyor.</strong> {{ problem }}
              <template v-if="totals">Sayılar saat {{ formatClock(at) }} itibarıyla, eski olabilir.</template>
              Gönderim bu sayfaya bağlı değildir.
            </p>
            <button type="button" class="link" @click="retry">Şimdi dene</button>
          </div>
          <ApprovedCampaign :campaign="campaign" :review="review" />
          <p v-if="phase === 'completed'"><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
        </div>
        <div class="row__result stack">
          <p class="created">
            {{ formatNumber(review.counts.matching) }} kişi için
            <template v-for="(part, index) in created" :key="part">
              <template v-if="index > 0"> ve </template><strong class="count">{{ part }}</strong>
            </template>
            oluşturuldu.
          </p>
          <p class="quiet">Kampanya onaylandı: {{ formatTime(campaign.approved_at!) }}</p>
          <p v-if="live" class="quiet">Sayılar canlı, saniyede bir yenilenir.</p>
        </div>
      </div>

      <template v-if="totals">
        <ChannelProgress
          v-for="channel in channels"
          :key="channel"
          :channel="channel"
          :totals="totals.channels[channel]"
          :pause="pauses[channel]"
          :live="live"
        />
        <div class="row">
          <div class="row__write"><StateTable :totals="totals" :channels="channels" :at="at" :live="live" /></div>
          <div class="row__result"><RecentErrors :errors="totals.errors" :completed="totals.completed" /></div>
        </div>
      </template>

      <RecipientTable :id="id" class="recipients" :channels="channels" :totals="totals" />
    </template>

    <!-- Always there, because a new element isn't read out reliably. -->
    <p class="sr-only" role="status" data-testid="news">{{ news }}</p>
  </main>
</template>

<style scoped>
.summary,
.created {
  font-size: var(--large);
  line-height: 1.35;
}

.recipients {
  display: flex;
  flex: 1;
  flex-direction: column;
}
</style>
