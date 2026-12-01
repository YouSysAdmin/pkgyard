<script lang="ts">
// Ids for the list and its options, unique per box, so the input can name the active option.
let boxes = 0
</script>

<script setup lang="ts">
// A select for a list too long to list. A plain <select> of every package or repository
// works for ten and falls over for ten thousand, both on the wire and in the eye.
// Here the options come from a search the caller runs against the server as the person types,
// so the page never holds more than one screen of candidates.
//
// The list is TELEPORTED to body and positioned from the input, like ActionMenu,
// so a dialog or a filter bar does not clip it.
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'

export interface SearchOption {
  value: string
  label: string
  hint?: string
}

const props = withDefaults(
  defineProps<{
    modelValue: string
    /** The label of the current value when the caller knows it. */
    label?: string
    /** Runs the search, called with the text typed so far. */
    search: (q: string) => Promise<SearchOption[]>
    placeholder?: string
    /** Offered at the top of the list as the empty value, e.g. "Any repository". */
    emptyLabel?: string
    id?: string
    /** Filter bar width, or the width of the form it sits in. */
    size?: 'filter' | 'full'
    /** Keep the box empty after a pick, for callers collecting several. */
    collect?: boolean
    /** The box's name where no label names it by id. */
    ariaLabel?: string
  }>(),
  { placeholder: 'Type to search', size: 'full' },
)

const emit = defineEmits<{
  'update:modelValue': [value: string]
  select: [option: SearchOption | null]
}>()

const open = ref(false)
const text = ref(props.label ?? '')
const options = ref<SearchOption[]>([])
const loading = ref(false)
// The row the arrows are on: an option, -1 the empty choice, -2 none.
const active = ref(-2)
const failed = ref(false)
const listId = `search-select-${++boxes}`
const optionId = (i: number) => `${listId}-${i < 0 ? 'empty' : i}`
const selectedLabel = ref(props.label ?? '')
const box = ref<HTMLElement | null>(null)
const sheet = ref<HTMLElement | null>(null)
const style = ref<{ top: string; left: string; width: string }>({
  top: '0px',
  left: '0px',
  width: '200px',
})

watch(
  () => props.label,
  (l) => {
    selectedLabel.value = l ?? ''
    if (!open.value) text.value = selectedLabel.value
  },
)

watch(
  () => props.modelValue,
  (v) => {
    if (!v) {
      selectedLabel.value = ''
      if (!open.value) text.value = ''
    }
  },
)

let timer: ReturnType<typeof setTimeout> | undefined
let seq = 0

async function run(q: string) {
  const mine = ++seq
  loading.value = true
  try {
    const found = await props.search(q)
    if (mine !== seq) return
    options.value = found
    failed.value = false
    active.value = found.length ? 0 : -2
  } catch {
    if (mine !== seq) return
    options.value = []
    failed.value = true
  } finally {
    if (mine === seq) loading.value = false
  }
}

// Opens the list on a click or Arrow Down, from the start of the search.
function openList() {
  if (open.value) return
  open.value = true
  text.value = ''
  void run('')
}

// Focus alone opens nothing, a dialog focusing the box must not cover itself with a list. The label
// shown is selected, so typing replaces it.
function onFocus(e: FocusEvent) {
  const input = e.target as HTMLInputElement
  input.select()
}

function onInput() {
  if (!open.value) open.value = true
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => void run(text.value.trim()), 250)
}

function choose(o: SearchOption | null) {
  if (o && !props.collect) {
    selectedLabel.value = o.label
  } else if (!o) {
    selectedLabel.value = ''
  }

  emit('update:modelValue', o && !props.collect ? o.value : '')
  emit('select', o)
  close()
}

function clear() {
  choose(null)
}

// The focus stays in the box, a keyboard goes on from where it was. A click or ArrowDown opens it again.
function close() {
  open.value = false
  text.value = props.collect ? '' : selectedLabel.value
}

// The empty choice, when offered, is the row above the first option, -1.
function onKey(e: KeyboardEvent) {
  if (!open.value) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      openList()
    }

    return
  }

  const first = props.emptyLabel ? -1 : 0
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    active.value = Math.min(options.value.length - 1, active.value + 1)
  } else if (e.key === 'ArrowUp') {
    e.preventDefault()
    active.value = Math.max(first, active.value - 1)
  } else if (e.key === 'Enter') {
    e.preventDefault()
    const o = options.value[active.value]
    if (o) choose(o)
    else if (active.value === -1 && props.emptyLabel) choose(null)
  } else if (e.key === 'Escape') {
    // The list's own Escape, a dialog around the box stays open.
    e.stopPropagation()
    close()
  } else if (e.key === 'Tab') {
    close()
  }
}

// Focus leaving the box closes the list. A pick keeps the focus, its mousedown is prevented.
function onBlur() {
  if (open.value) close()
}

function place() {
  const b = box.value?.getBoundingClientRect()
  const s = sheet.value?.getBoundingClientRect()
  if (!b || !s) return
  const top = b.bottom + 4 + s.height > window.innerHeight ? b.top - 4 - s.height : b.bottom + 4
  style.value = { top: `${top}px`, left: `${b.left}px`, width: `${Math.max(b.width, 220)}px` }
}

function onDocumentClick(e: MouseEvent) {
  const n = e.target as Node
  if (!box.value?.contains(n) && !sheet.value?.contains(n)) close()
}

watch(open, async (is) => {
  if (is) {
    await nextTick()
    place()
    document.addEventListener('mousedown', onDocumentClick, true)
    window.addEventListener('scroll', place, true)
    window.addEventListener('resize', place)
  } else {
    document.removeEventListener('mousedown', onDocumentClick, true)
    window.removeEventListener('scroll', place, true)
    window.removeEventListener('resize', place)
  }
})

watch([options, loading], () => void nextTick(place))

onBeforeUnmount(() => {
  if (timer) clearTimeout(timer)
  document.removeEventListener('mousedown', onDocumentClick, true)
  window.removeEventListener('scroll', place, true)
  window.removeEventListener('resize', place)
})
</script>

<template>
  <div ref="box" class="search-select" :class="size === 'filter' ? 'w-filter' : 'w-full'">
    <input
      :id="id"
      v-model="text"
      type="text"
      class="form-input"
      :placeholder="selectedLabel && !open ? '' : placeholder"
      autocomplete="off"
      role="combobox"
      :aria-label="ariaLabel"
      aria-autocomplete="list"
      :aria-expanded="open"
      :aria-controls="open ? listId : undefined"
      :aria-activedescendant="
        open && active >= (emptyLabel ? -1 : 0) ? optionId(active) : undefined
      "
      @focus="onFocus"
      @click="openList"
      @blur="onBlur"
      @input="onInput"
      @keydown="onKey"
    />
    <button
      v-if="modelValue && !collect"
      type="button"
      class="search-select-clear"
      aria-label="Clear"
      @click="clear"
    >
      &times;
    </button>

    <Teleport to="body">
      <div
        v-if="open"
        :id="listId"
        ref="sheet"
        class="search-select-list"
        :style="style"
        role="listbox"
        @mousedown.prevent
      >
        <button
          v-if="emptyLabel"
          :id="optionId(-1)"
          type="button"
          tabindex="-1"
          class="search-select-item"
          :class="{ 'is-active': active === -1 }"
          role="option"
          :aria-selected="!modelValue"
          @mousedown.prevent="choose(null)"
        >
          {{ emptyLabel }}
        </button>
        <button
          v-for="(o, i) in options"
          :id="optionId(i)"
          :key="o.value"
          type="button"
          tabindex="-1"
          class="search-select-item"
          :class="{ 'is-active': i === active }"
          role="option"
          :aria-selected="o.value === modelValue"
          @mouseenter="active = i"
          @mousedown.prevent="choose(o)"
        >
          <span>{{ o.label }}</span>
          <span v-if="o.hint" class="search-select-hint">{{ o.hint }}</span>
        </button>
        <div v-if="loading && options.length === 0" class="search-select-empty">Searching...</div>
        <div v-else-if="failed" class="search-select-empty">
          The search failed, type to try again
        </div>
        <div v-else-if="options.length === 0" class="search-select-empty">
          {{ text ? 'Nothing matches' : 'Nothing to pick' }}
        </div>
      </div>
    </Teleport>
  </div>
</template>
