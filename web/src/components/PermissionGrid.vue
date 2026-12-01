<script setup lang="ts">
// The permission editor of a project role: a checkbox grid over the catalogue
// the server sends, so a resource added there appears here with no change.
// A box is drawn only where the resource has that action.
import { computed } from 'vue'
import type { PermissionDefinition } from '../api/types'

const props = defineProps<{
  /** The selected "resource:action" strings, or "*". */
  modelValue: string[]
  catalog: PermissionDefinition[]
  readonly?: boolean
}>()

const emit = defineEmits<{
  'update:modelValue': [value: string[]]
}>()

const selected = computed(() => new Set(props.modelValue))
const wildcard = computed(() => selected.value.has('*'))

// Every row's boxes line up under the same headings, even where a resource
// has only some of the actions.
const columns = ['read', 'write', 'delete']

function emitSet(next: Set<string>) {
  emit('update:modelValue', [...next].sort())
}

function has(resource: string, action: string): boolean {
  return selected.value.has(`${resource}:${action}`)
}

function toggle(resource: string, action: string) {
  if (props.readonly) return
  const next = new Set(selected.value)
  const key = `${resource}:${action}`
  if (next.has(key)) {
    next.delete(key)
  } else {
    next.add(key)
    // Changing or deleting what cannot be seen is not a thing.
    if (action !== 'read') next.add(`${resource}:read`)
  }
  emitSet(next)
}

function toggleWildcard() {
  if (props.readonly) return
  emitSet(wildcard.value ? new Set() : new Set(['*']))
}
</script>

<template>
  <div>
    <label class="checkbox-label wildcard-row">
      <input type="checkbox" :checked="wildcard" :disabled="readonly" @change="toggleWildcard" />
      <span>
        <strong>Everything in the project</strong>
        <small class="form-hint">Including resources a later version adds.</small>
      </span>
    </label>

    <div v-if="!wildcard" class="perm-grid">
      <div class="perm-row perm-head">
        <div></div>
        <div v-for="a in columns" :key="a" class="perm-col">{{ a }}</div>
      </div>
      <div v-for="r in catalog" :key="r.resource" class="perm-row">
        <div>
          <div class="perm-label">{{ r.label }}</div>
          <div class="perm-desc">{{ r.description }}</div>
        </div>
        <div v-for="a in columns" :key="a" class="perm-col">
          <input
            v-if="r.actions.includes(a)"
            type="checkbox"
            :aria-label="`${r.label} ${a}`"
            :disabled="readonly"
            :checked="has(r.resource, a)"
            @change="toggle(r.resource, a)"
          />
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.perm-grid {
  display: grid;
  gap: 2px;
  margin-top: 12px;
}

.perm-row {
  display: grid;
  grid-template-columns: 1fr 64px 64px 64px;
  align-items: center;
  padding: 6px 8px;
  border-radius: var(--radius-sm);
}

.perm-row:hover {
  background: var(--bg-hover);
}

.perm-head {
  color: var(--text-secondary);
  font-size: 11px;
  letter-spacing: 0.04em;
  text-transform: uppercase;
}

.perm-head:hover {
  background: none;
}

.perm-col {
  text-align: center;
}

.perm-label {
  font-size: 13px;
  font-weight: 500;
}

.perm-desc {
  color: var(--text-secondary);
  font-size: 12px;
}

.wildcard-row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--border-secondary);
  border-radius: var(--radius-sm);
}

.wildcard-row .form-hint {
  display: block;
  margin-top: 2px;
}
</style>
