<script setup lang="ts">
// One choice from a select, asked in a dialog: the repository or project a
// bulk action takes. The options are the slot, the page words the rest.
import BaseModal from './BaseModal.vue'
import FormField from './FormField.vue'

withDefaults(
  defineProps<{
    title: string
    label: string
    /** The select's id, unique on the page. */
    id: string
    hint?: string
    /** The submit button's text. */
    submit: string
    /** Nothing to submit yet. */
    disabled?: boolean
  }>(),
  { hint: '', disabled: false },
)

const model = defineModel<string | null>({ required: true })

defineEmits<{ submit: []; close: [] }>()
</script>

<template>
  <BaseModal
    :title="title"
    size="modal-w440"
    form
    @submit="$emit('submit')"
    @close="$emit('close')"
  >
    <FormField :label="label" :for="id" :hint="hint">
      <select :id="id" v-model="model" class="form-select">
        <slot />
      </select>
    </FormField>
    <template #footer>
      <button type="button" class="btn btn-secondary" @click="$emit('close')">Cancel</button>
      <button type="submit" class="btn btn-primary" :disabled="disabled">{{ submit }}</button>
    </template>
  </BaseModal>
</template>
