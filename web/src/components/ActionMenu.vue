<script setup lang="ts">
// The row actions of a table, folded into one button.
//
// Three buttons per row make the row wrap or the table scroll,
// and it is the actions - the least-read cells on the page - that take the room.
// One trigger, and the choices appear only when asked for.
//
// TELEPORTED to body and positioned from the trigger's rectangle: the table sits in an overflow-x:
// auto wrapper, and a popover positioned inside it is clipped at the wrapper's edge - which for
// the last rows is exactly where the menu wants to open. Fixed positioning survives the wrapper.
// Scrolling the page or resizing closes the menu rather than trying to follow.
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'

withDefaults(defineProps<{ label?: string }>(), { label: 'Actions' })

const open = ref(false)
const trigger = ref<HTMLElement | null>(null)
const button = ref<HTMLButtonElement | null>(null)
const sheet = ref<HTMLElement | null>(null)
const style = ref<{ top: string; left: string; maxHeight?: string }>({ top: '0px', left: '0px' })

function place() {
  const t = trigger.value?.getBoundingClientRect()
  const s = sheet.value?.getBoundingClientRect()
  if (!t || !s) return
  // Right edges aligned, below the trigger. Above when it fits there and not below, and a sheet
  // taller than either side takes the larger one and scrolls.
  const below = window.innerHeight - t.bottom - 12
  const above = t.top - 12
  const left = `${Math.max(8, t.right - s.width)}px`
  if (s.height <= below || below >= above) {
    style.value = { top: `${t.bottom + 4}px`, left, maxHeight: `${below}px` }
  } else {
    const h = Math.min(s.height, above)
    style.value = { top: `${t.top - 4 - h}px`, left, maxHeight: `${above}px` }
  }
}

function close() {
  open.value = false
}

// An entry hands focus back to the trigger before the sheet goes, so a dialog the entry opens returns there.
function chosen() {
  button.value?.focus()
  close()
}

function onDocumentClick(e: MouseEvent) {
  const n = e.target as Node
  if (!trigger.value?.contains(n) && !sheet.value?.contains(n)) close()
}

function onKey(e: KeyboardEvent) {
  if (e.key === 'Escape') close()
}

// The page scrolling moves the trigger away, the sheet scrolling its own entries does not.
function onScroll(e: Event) {
  if (!sheet.value?.contains(e.target as Node)) close()
}

watch(open, async (is) => {
  if (is) {
    await nextTick()
    place()
    document.addEventListener('click', onDocumentClick, true)
    document.addEventListener('keydown', onKey)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', close)
  } else {
    document.removeEventListener('click', onDocumentClick, true)
    document.removeEventListener('keydown', onKey)
    window.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', close)
  }
})

onBeforeUnmount(close)
</script>

<template>
  <div ref="trigger" class="action-menu-trigger">
    <button
      ref="button"
      type="button"
      class="btn btn-secondary btn-sm"
      :aria-expanded="open"
      @click="open = !open"
    >
      {{ label }}
      <svg
        width="12"
        height="12"
        viewBox="0 0 16 16"
        fill="none"
        stroke="currentColor"
        stroke-width="1.5"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M4 6l4 4 4-4" />
      </svg>
    </button>

    <!-- Any click inside closes the menu: every entry is an action, and
         an action that leaves its menu open reads as one that did not
         take. -->
    <Teleport to="body">
      <div v-if="open" ref="sheet" class="action-menu" :style="style" @click="chosen">
        <slot />
      </div>
    </Teleport>
  </div>
</template>
