<script setup lang="ts">
// The outbound proxy a repository's upstream or a webhook goes out through: direct, the default, or one the server
// names in outbound.proxies. Shown when there is a choice, or when the value is a proxy the server no longer has.
import { computed, onMounted, ref } from 'vue'
import { systemApi } from '../api/system'
import FormField from './FormField.vue'

const props = defineProps<{ id: string; disabled?: boolean; hint?: string }>()
const model = defineModel<string>({ required: true })

const names = ref<string[]>([])
onMounted(async () => {
  try {
    names.value = (await systemApi.proxies()).data.proxies ?? []
  } catch {
    names.value = []
  }
})

const lost = computed(() => !!model.value && !names.value.includes(model.value))
const shown = computed(() => names.value.length > 0 || lost.value)
</script>

<template>
  <FormField
    v-if="shown"
    label="Proxy"
    :for="props.id"
    field="proxy"
    :hint="
      lost
        ? `The server no longer has the proxy ${model}, requests fail until another is picked.`
        : (props.hint ?? 'The proxy of the server requests go out through, or none.')
    "
  >
    <select :id="props.id" v-model="model" class="form-select" :disabled="props.disabled">
      <option value="">Direct, no proxy</option>
      <option v-for="n in names" :key="n" :value="n">{{ n }}</option>
      <option v-if="lost" :value="model">{{ model }} (not configured)</option>
    </select>
  </FormField>
</template>
