<script setup lang="ts">
// A file or directory picker in the console's own look: a button and what was chosen, the browser's input hidden.
withDefaults(
  defineProps<{
    id: string
    // What was chosen, empty for nothing yet.
    chosen?: string
    label?: string
    again?: string
    empty?: string
    accept?: string
    directory?: boolean
    // Several files in one pick.
    multiple?: boolean
  }>(),
  {
    chosen: '',
    label: 'Choose file',
    again: 'Choose another',
    empty: 'No file chosen',
    accept: undefined,
    directory: false,
    multiple: false,
  },
)

const emit = defineEmits<{ pick: [files: FileList] }>()

function onChange(ev: Event) {
  const input = ev.target as HTMLInputElement
  if (input.files?.length) emit('pick', input.files)
  // The same file chosen again after a failure is a change too.
  input.value = ''
}
</script>

<template>
  <div class="file-pick">
    <label class="btn btn-secondary btn-sm">
      {{ chosen ? again : label }}
      <input
        :id="id"
        type="file"
        hidden
        :accept="accept"
        :webkitdirectory="directory || undefined"
        :directory="directory || undefined"
        :multiple="directory || multiple || undefined"
        @change="onChange"
      />
    </label>
    <span class="text-sm" :class="{ 'text-muted': !chosen }">{{ chosen || empty }}</span>
  </div>
</template>

<style scoped>
.file-pick {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.file-pick span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
