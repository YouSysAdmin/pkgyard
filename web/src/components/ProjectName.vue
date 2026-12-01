<script setup lang="ts">
// Whose an object is, for lists and pages seen across every project.
// A name the server joined in is used as is, otherwise it is looked up.
import { computed } from 'vue'
import { useProjectStore } from '../stores/project'

const props = withDefaults(
  defineProps<{
    id?: string
    name?: string
    /** What an object of no project is: shared. */
    none?: string
  }>(),
  { id: '', name: '', none: 'shared' },
)

const project = useProjectStore()
const text = computed(() => props.name || project.nameOf(props.id))
</script>

<template>
  <span v-if="text">{{ text }}</span>
  <span v-else class="text-muted">{{ none }}</span>
</template>
