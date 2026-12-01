<script lang="ts">
// ESCAPE BELONGS TO THE TOP DIALOG, and only to it.
//
// Every open modal listens on `document`, so without this one press would reach all of them
// and dismissing a confirmation would take the dialog underneath it too.
//
// A stack in mount order, so the newest wins. It cannot be a DOM query: two dialogs from
// different components sit in different places in the tree and share one overlay class.
//
// The same stack is the drawing order: each dialog takes its depth as z-index. The order in
// the document cannot do that, a teleported dialog lands where its Teleport was mounted,
// so a confirmation mounted with the app would be drawn under a dialog teleported later.
//
// IT HAS TO BE THIS BLOCK, not the one below. A `const` at the top of <script setup>
// is compiled INTO setup(), so every dialog would get a stack of its own holding only
// itself - indistinguishable from no check at all.
const openModals: symbol[] = []

// The overlay's z-index in the stylesheet, a dialog adds its depth in the stack to it.
const BASE_LAYER = 1000

// Ids for the heading each dialog is labelled by.
let dialogs = 0

// What Tab moves between inside a dialog.
const FOCUSABLE = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[contenteditable="true"]',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

// The fields a dialog opens on, before its buttons.
const FIELDS = [
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
].join(',')

function shown(el: HTMLElement): boolean {
  return el.getClientRects().length > 0
}
</script>

<script setup lang="ts">
// Every dialog in the console is this component.
//
// Left to each view, closing one becomes three different things.
// A bare @click.self closes the dialog when a drag that started inside it happens to end on
// the overlay, so selecting text in a field and releasing past the edge throws the form away.
// Escape usually ends up unhandled.
//
// Mount it behind v-if, which is what every call site already does with its own showX flag.
// That matters: the keydown listener then lives exactly as long as the open dialog.
// Registering it when the VIEW mounts instead means a page with three dialogs arms three Escape
// handlers that fire whether anything is open or not.
import { nextTick, onMounted, onUnmounted, ref } from 'vue'
import { formReady } from '../composables/formCheck'

const props = withDefaults(
  defineProps<{
    // Heading text. Use the header slot instead when it is not a plain string.
    title?: string
    // Extra class on the box, from the width scale in the stylesheet:
    // modal-w440 through modal-w900.
    size?: string
    // Wrap body and footer in a form, so a footer submit button and the Enter key both reach
    // @submit. Twenty of these dialogs are forms.
    form?: boolean
    // Neither the overlay nor Escape closes it - only whatever the footer offers.
    // For the dialogs that show a secret exactly once: a stray Escape there costs
    // the reader the only copy of a token.
    persistent?: boolean
    // A form's usual footer, Cancel and the submit button, drawn here when the footer slot is
    // left out: the button's text, its text while busy, and whether it is.
    submitLabel?: string
    busyLabel?: string
    busy?: boolean
  }>(),
  {
    title: '',
    size: '',
    form: false,
    persistent: false,
    submitLabel: '',
    busyLabel: '',
    busy: false,
  },
)

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'submit'): void
}>()

// A click that STARTS on the overlay and ENDS on the overlay is a click outside the box.
// Anything else is a drag, and @click.self cannot tell the two apart because
// it only ever sees the release.
const startedOnOverlay = ref(false)

function watchClickStart(event: MouseEvent) {
  startedOnOverlay.value = event.target === event.currentTarget
}

function confirmClickEnd(event: MouseEvent) {
  if (props.persistent) return

  if (startedOnOverlay.value && event.target === event.currentTarget) {
    emit('close')
  }
  startedOnOverlay.value = false
}

const id = Symbol('modal')
const titleId = `modal-title-${++dialogs}`
const box = ref<HTMLElement | null>(null)
const layer = ref(BASE_LAYER)
// Where the focus was when the dialog opened, given back when it closes.
let opener: HTMLElement | null = null

function focusables(): HTMLElement[] {
  return [...(box.value?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? [])].filter(shown)
}

// Tab and Shift+Tab go round the dialog's own controls, never out to the page under it.
function trapTab(event: KeyboardEvent) {
  const all = focusables()
  if (all.length === 0) {
    event.preventDefault()
    box.value?.focus()

    return
  }

  const first = all[0]!
  const last = all[all.length - 1]!
  const at = document.activeElement
  if (!box.value?.contains(at)) {
    event.preventDefault()
    const target = event.shiftKey ? last : first
    target.focus()
  } else if (event.shiftKey && at === first) {
    event.preventDefault()
    last.focus()
  } else if (!event.shiftKey && at === last) {
    event.preventDefault()
    first.focus()
  }
}

function onKeydown(event: KeyboardEvent) {
  // Not mine to answer. A persistent dialog on top absorbs the press rather than passing it down,
  // which is the point of it being on top.
  if (openModals[openModals.length - 1] !== id) return

  // An editor that indents with Tab has taken the press already.
  if (event.key === 'Tab') {
    if (!event.defaultPrevented) trapTab(event)

    return
  }

  if (event.key !== 'Escape' || props.persistent) return

  emit('close')
}

// The browser's own check runs as the form's, a refused field says why under itself.
function submit(event: Event) {
  if (formReady(event)) emit('submit')
}

// The focus starts on what the dialog marks autofocus, else its first field, else the button that
// answers it, so Enter confirms a question.
function focusFirst() {
  const el = box.value
  if (!el || el.contains(document.activeElement)) return

  const marked = el.querySelector<HTMLElement>('[autofocus]')
  const field = [...el.querySelectorAll<HTMLElement>(FIELDS)].find(shown)
  const buttons = [...el.querySelectorAll<HTMLElement>('.modal-footer button:not([disabled])')]
  const answer =
    buttons.find((b) => b.getAttribute('type') === 'submit') ?? buttons[buttons.length - 1]
  const target = marked ?? field ?? answer ?? el
  target.focus()
}

onMounted(() => {
  opener = document.activeElement instanceof HTMLElement ? document.activeElement : null
  openModals.push(id)
  layer.value = BASE_LAYER + openModals.length - 1
  document.addEventListener('keydown', onKeydown)
  void nextTick(focusFirst)
})

onUnmounted(() => {
  const at = openModals.indexOf(id)
  if (at !== -1) openModals.splice(at, 1)
  document.removeEventListener('keydown', onKeydown)
  // The opener may have gone with the change the dialog made, a row deleted, a dialog closed.
  if (opener?.isConnected) opener.focus()
})
</script>

<template>
  <div
    class="modal-overlay"
    :style="{ zIndex: layer }"
    @mousedown="watchClickStart"
    @mouseup="confirmClickEnd"
  >
    <div
      ref="box"
      class="modal"
      :class="size"
      role="dialog"
      aria-modal="true"
      :aria-labelledby="titleId"
      tabindex="-1"
      @mousedown.stop
      @mouseup.stop
    >
      <div :id="titleId" class="modal-header">
        <slot name="header"
          ><h3>{{ title }}</h3></slot
        >
      </div>

      <!-- The two branches carry the same two rows on purpose. Wrapping
           them in one element that is a form or a div would put an extra
           div around the body of every non-form dialog. -->
      <form v-if="form" novalidate @submit.prevent="submit">
        <div class="modal-body"><slot /></div>
        <div v-if="$slots.footer" class="modal-footer"><slot name="footer" /></div>
        <div v-else-if="submitLabel" class="modal-footer">
          <button type="button" class="btn btn-secondary" @click="emit('close')">Cancel</button>
          <button type="submit" class="btn btn-primary" :disabled="busy">
            {{ busy ? busyLabel || submitLabel : submitLabel }}
          </button>
        </div>
      </form>
      <template v-else>
        <div class="modal-body"><slot /></div>
        <div v-if="$slots.footer" class="modal-footer"><slot name="footer" /></div>
      </template>
    </div>
  </div>
</template>

<style scoped>
/* Focused only when it holds nothing else that takes the focus. */
.modal:focus {
  outline: none;
}
</style>
