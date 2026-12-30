<script setup lang="ts">
import { onMounted, useId, useTemplateRef, watch } from 'vue'

/**
 * Asks before something that can't be taken back. In a modal dialog the browser
 * makes the page behind it unreachable and gives the focus back at the end.
 */
const props = defineProps<{
  open: boolean
  title: string
  confirm: string
  cancel?: string
  busy?: boolean
  testId?: string
}>()
const emit = defineEmits<{ confirm: []; cancel: [] }>()

const title = useId()
const words = useId()
const dialog = useTemplateRef('dialog')

function show() {
  if (props.open && !dialog.value!.open) dialog.value!.showModal()
  if (!props.open) dialog.value!.close()
}
onMounted(show)
watch(() => props.open, show, { flush: 'post' })

function escape(event: Event) {
  event.preventDefault() // the page decides, through `open`
  if (!props.busy) emit('cancel')
}

/** Tab would go on to the buttons of the browser itself. */
function stayInside(event: KeyboardEvent) {
  const buttons = [...dialog.value!.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')]
  const leaving = event.shiftKey ? buttons[0] : buttons.at(-1)
  if (document.activeElement !== leaving && buttons.length > 0) return
  event.preventDefault()
  ;(event.shiftKey ? buttons.at(-1) : buttons[0])?.focus()
}

/** The browser closes it by itself on a second Escape. */
function closed() {
  if (props.open && props.busy) dialog.value!.showModal()
  else if (props.open) emit('cancel')
}
</script>

<template>
  <dialog ref="dialog" :aria-labelledby="title" :aria-describedby="words" @cancel="escape" @close="closed" @keydown.tab="stayInside">
    <h2 :id="title">{{ props.title }}</h2>
    <div :id="words" class="stack"><slot /></div>
    <div class="actions">
      <button type="button" class="button button--second" :disabled="busy" @click="emit('cancel')">
        {{ cancel ?? 'Vazgeç' }}
      </button>
      <button type="button" class="button" :data-testid="testId" :disabled="busy" @click="emit('confirm')">
        {{ confirm }}
      </button>
    </div>
  </dialog>
</template>

<style scoped>
dialog {
  width: min(32rem, 100vw - 2rem);
  max-height: calc(100dvh - 2rem);
  padding: 1.5rem;
  border: 0;
  border-radius: 10px;
  color: var(--ink);
  background: var(--paper);
  box-shadow: 0 1.5rem 4rem rgb(18 50 58 / 35%);
}

dialog::backdrop {
  background: rgb(18 50 58 / 55%);
}

h2 {
  margin-bottom: 0.75rem;
}

.actions {
  justify-content: flex-end;
  margin-top: 1.5rem;
}

@media (max-width: 30rem) {
  .actions > * {
    flex: 1 1 100%;
  }
}
</style>
