<script setup lang="ts">
// The card closing a detail page: what deleting the object does, and the button for who may.
defineProps<{
  /** What goes with the object and what stays. */
  text: string
  /** The button, Delete group. */
  label: string
  allowed?: boolean
}>()
const emit = defineEmits<{ remove: [] }>()
</script>

<template>
  <div class="card mt-4">
    <div class="card-body flex items-center justify-between">
      <span class="text-sm text-muted">{{ text }}</span>
      <button v-if="allowed" class="btn btn-danger btn-sm" @click="emit('remove')">
        {{ label }}
      </button>
    </div>
  </div>
</template>
