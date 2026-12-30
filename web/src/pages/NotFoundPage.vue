<script setup lang="ts">
import { RouterLink } from 'vue-router'
import StateMessage from '../components/StateMessage.vue'
</script>

<template>
  <main class="page" tabindex="-1">
    <StateMessage title="Böyle bir sayfa yok">
      <p><RouterLink to="/">Kampanya listesine dönün</RouterLink></p>
    </StateMessage>
  </main>
</template>
