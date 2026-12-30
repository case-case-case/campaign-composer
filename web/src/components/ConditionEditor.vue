<script setup lang="ts">
import { useId } from 'vue'
import type { Condition } from '../api'
import WholeField from './WholeField.vue'

/** The values of one condition. What they mean is said by the server, not here. */
const props = defineProps<{ condition: Condition; cities: string[]; problemId?: string | undefined }>()
const emit = defineEmits<{ change: [condition: Condition] }>()

const id = useId()

function change(values: object) {
  emit('change', { ...props.condition, ...values } as Condition)
}

function toggleCity(city: string, on: boolean) {
  if (props.condition.kind !== 'city') return
  const { values } = props.condition
  change({ values: on ? [...values, city] : values.filter((v) => v !== city) })
}

const valueOf = (event: Event) => (event.target as HTMLSelectElement).value
const isOn = (event: Event) => (event.target as HTMLInputElement).checked

function changeEvent(value: string) {
  const [event, did] = value.split(' ')
  change({ event, did: did === 'yes' })
}
</script>

<template>
  <div class="editor">
    <template v-if="condition.kind === 'city'">
      <div>
        <label class="label" :for="id">Kimler</label>
        <select :id="id" class="field" :value="condition.op" @change="change({ op: valueOf($event) })">
          <option value="in">Bu şehirlerde yaşayanlar</option>
          <option value="not_in">Bu şehirler dışında yaşayanlar</option>
        </select>
      </div>
      <fieldset :aria-describedby="problemId">
        <legend class="label">Şehirler</legend>
        <p v-if="cities.length === 0" class="quiet">Şehir listesi yüklenemedi. Sayfayı yenileyin.</p>
        <div class="cities">
          <label v-for="city in cities" :key="city" class="check">
            <input type="checkbox" :checked="condition.values.includes(city)" @change="toggleCity(city, isOn($event))" />
            {{ city }}
          </label>
        </div>
      </fieldset>
    </template>

    <template v-else-if="condition.kind === 'event'">
      <div>
        <label class="label" :for="id">Ne yaptı</label>
        <select
          :id="id"
          class="field"
          :value="`${condition.event} ${condition.did ? 'yes' : 'no'}`"
          @change="changeEvent(valueOf($event))"
        >
          <option value="cart_add yes">Sepete ürün ekledi</option>
          <option value="cart_add no">Sepete ürün eklemedi</option>
          <option value="purchase yes">Satın alma yaptı</option>
          <option value="purchase no">Satın alma yapmadı</option>
        </select>
      </div>
      <WholeField label="Son kaç günde" :model-value="condition.within_days" :described-by="problemId" @update:model-value="change({ within_days: $event })" />
    </template>

    <WholeField
      v-else-if="condition.kind === 'abandoned_cart'"
      label="Son kaç günde"
      :model-value="condition.within_days"
      :described-by="problemId"
      @update:model-value="change({ within_days: $event })"
    />

    <template v-else-if="condition.kind === 'purchase_count' || condition.kind === 'total_spent'">
      <div>
        <label class="label" :for="id">Sınır</label>
        <select :id="id" class="field" :value="condition.op" @change="change({ op: valueOf($event) })">
          <option value="gte">En az</option>
          <option value="lte">En fazla</option>
        </select>
      </div>
      <WholeField
        v-if="condition.kind === 'purchase_count'"
        label="Satın alma sayısı"
        :model-value="condition.value"
        :described-by="problemId"
        @update:model-value="change({ value: $event })"
      />
      <WholeField
        v-else
        label="Tutar (TL)"
        :model-value="condition.amount_try"
        :described-by="problemId"
        @update:model-value="change({ amount_try: $event })"
      />
      <WholeField label="Son kaç günde" :model-value="condition.within_days" :described-by="problemId" @update:model-value="change({ within_days: $event })" />
    </template>

    <template v-else-if="condition.kind === 'signed_up'">
      <div>
        <label class="label" :for="id">Ne zaman kaydoldu</label>
        <select :id="id" class="field" :value="condition.op" @change="change({ op: valueOf($event) })">
          <option value="within">Şu kadar gün içinde</option>
          <option value="before">Şu kadar günden daha önce</option>
        </select>
      </div>
      <WholeField label="Gün" :model-value="condition.days" :described-by="problemId" @update:model-value="change({ days: $event })" />
    </template>
  </div>
</template>

<style scoped>
.editor {
  display: flex;
  flex-wrap: wrap;
  gap: 1rem 1.25rem;
}

fieldset {
  flex: 1 1 100%;
  min-width: 0;
}

.cities {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(8.5rem, 1fr));
  gap: 0 1rem;
}
</style>
