<script setup lang="ts">
// Change the account password.
//
// A card and a dialog, and the one thing the page around it has to know afterwards:
// the server signs every OTHER session out on a password change, so the session list
// is stale the moment this succeeds.
import { computed } from 'vue'
import { authApi, PASSWORD_MIN_LENGTH } from '../../api/auth'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import PasswordManagerHint from '../../components/PasswordManagerHint.vue'
import { useFormDialog } from '../../composables/useFormDialog'

defineProps<{ email?: string }>()

const emit = defineEmits<{
  /** The password changed, so every other session is now gone. */
  (e: 'changed'): void
}>()

const {
  form,
  open: openForm,
  submit: send,
  busy: acting,
} = useFormDialog<{ current: string; next: string }>()
const busy = computed(() => acting.value !== '')

function open() {
  openForm({ current: '', next: '' })
}

function submit() {
  const f = form.value
  if (!f || busy.value) return

  return send(() => authApi.changePassword(f.current, f.next), {
    success: 'Password changed. Every other session was signed out.',
    error: 'Failed to change the password',
    after: () => emit('changed'),
  })
}
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>Password</h2>
    </div>

    <div class="card-body">
      <p class="text-sm text-muted mb-4">
        Changing it signs out every other session. This one stays.
      </p>
      <button class="btn btn-secondary" @click="open">Change password</button>
    </div>

    <BaseModal v-if="form" title="Change password" form @submit="submit" @close="form = null">
      <PasswordManagerHint :email="email" />

      <FormField label="Current password" for="current-password" field="current_password">
        <input
          id="current-password"
          v-model="form.current"
          type="password"
          class="form-input"
          autocomplete="current-password"
          required
        />
      </FormField>

      <FormField
        label="New password"
        for="new-password"
        field="password"
        :hint="`At least ${PASSWORD_MIN_LENGTH} characters.`"
      >
        <input
          id="new-password"
          v-model="form.next"
          type="password"
          class="form-input"
          autocomplete="new-password"
          :minlength="PASSWORD_MIN_LENGTH"
          required
        />
      </FormField>

      <template #footer>
        <button type="button" class="btn btn-secondary" @click="form = null">Cancel</button>
        <button
          type="submit"
          class="btn btn-primary"
          :disabled="busy || !form.current || form.next.length < PASSWORD_MIN_LENGTH"
        >
          {{ busy ? 'Saving...' : 'Change password' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
