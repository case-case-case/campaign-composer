<script setup lang="ts">
import { ref } from 'vue'
import type { Campaign, Review } from '../api'
import { capital, textNames } from '../names'

/** What was approved. It can't change any more, so it only takes little room. */
defineProps<{ campaign: Campaign; review: Review }>()

const open = ref(false)
</script>

<template>
  <section class="stack" aria-labelledby="approved-title">
    <h2 id="approved-title" class="sr-only">Onaylanan kampanya</h2>
    <div class="request">
      <p class="brief" :class="{ 'brief--short': !open }">{{ campaign.brief }}</p>
      <ul class="quiet" aria-label="Hedef kitle">
        <li v-for="(line, index) in review.description" :key="index">{{ line }}</li>
      </ul>
    </div>
    <details @toggle="open = ($event.target as HTMLDetailsElement).open">
      <summary>İsteğin tamamı ve onaylanan metinler</summary>
      <dl>
        <template v-if="campaign.channels.includes('sms')">
          <dt>{{ capital(textNames.sms_body) }}</dt>
          <dd>{{ campaign.draft.sms_body }}</dd>
        </template>
        <template v-if="campaign.channels.includes('email')">
          <dt>{{ capital(textNames.email_subject) }}</dt>
          <dd>{{ campaign.draft.email_subject }}</dd>
          <dt>{{ capital(textNames.email_body) }}</dt>
          <dd>{{ campaign.draft.email_body }}</dd>
        </template>
      </dl>
    </details>
  </section>
</template>

<style scoped>
.brief,
dd {
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}

.brief--short {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 3;
}

summary {
  width: fit-content;
  padding-block: 0.25rem;
  color: var(--action);
  cursor: pointer;
}

.request,
dl {
  padding: 0.125rem 0 0.125rem 1rem;
  border-inline-start: 5px solid var(--line);
}

.request ul {
  margin-top: 0.375rem;
}

dl {
  margin: 0.5rem 0 0;
}

dt {
  font-weight: 620;
}

dd {
  margin: 0;
}

dd + dt {
  margin-top: 0.75rem;
}
</style>
