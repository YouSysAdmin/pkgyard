<script setup lang="ts">
// A secret the server answers once and never again: the dialog stays until the person says Done,
// a click outside does not lose it. What is shown and how it is copied is the slot's.
import BaseModal from './BaseModal.vue'

withDefaults(defineProps<{ title: string; size?: string }>(), { size: '' })
const emit = defineEmits<{ close: [] }>()
</script>

<template>
  <BaseModal :title="title" :size="size" persistent @close="emit('close')">
    <slot />
    <template #footer>
      <button type="button" class="btn btn-primary" @click="emit('close')">Done</button>
    </template>
  </BaseModal>
</template>
