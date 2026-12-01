<script setup lang="ts">
// The name of a repository or a role: a lowercase slug, the
// rule the server holds them to, so the browser refuses a bad one before the request. The dash is
// escaped: browsers compile a pattern with the v flag, which refuses a bare one in a class.
import FormField from './FormField.vue'

const model = defineModel<string>({ required: true })

withDefaults(
  defineProps<{
    id: string
    // Says the rule under the field, a form that only renames leaves it out.
    hint?: boolean
    placeholder?: string
  }>(),
  { hint: false, placeholder: undefined },
)
</script>

<template>
  <FormField
    label="Name"
    :for="id"
    field="name"
    :hint="hint ? 'Lowercase letters, digits, dash or underscore.' : ''"
    required
  >
    <input
      :id="id"
      v-model="model"
      class="form-input"
      pattern="[a-z][a-z0-9_\-]*"
      title="Lowercase letters, digits, dash or underscore, starting with a letter"
      maxlength="64"
      :placeholder="placeholder"
      required
    />
  </FormField>
</template>
