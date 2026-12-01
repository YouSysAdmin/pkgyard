<script setup lang="ts">
// A session for the CLI, made here, the only way the CLI signs in: every factor is checked
// in the browser. The token is a session like this one, listed below and ended the same way.
import { computed, ref } from 'vue'
import { authApi } from '../../api/auth'
import { formatDate } from '../../composables/formatDate'
import SecretOnceDialog from '../../components/SecretOnceDialog.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'
import { useAction } from '../../composables/useAction'

const emit = defineEmits<{ (e: 'created'): void }>()

const made = ref<{ token: string; expires_at: string } | null>(null)
const { busy: acting, act } = useAction()
const busy = computed(() => acting.value !== '')

// The token is pasted at the prompt, which does not echo it, so it stays out of shell history.
const command = `pkgyard login --server ${window.location.origin}`

function make() {
  return act('make', async () => (made.value = (await authApi.cliToken()).data), {
    error: 'Could not make a token',
    after: () => emit('created'),
  })
}
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>Command line</h2>
    </div>

    <div class="card-body">
      <p class="text-sm text-muted mb-4">
        <code>pkgyard login</code> takes a token made here, never a password. The token is a session
        of this account, signed in with every factor it has.
      </p>
      <button class="btn btn-secondary" :disabled="busy" @click="make">Sign in the CLI</button>
    </div>

    <SecretOnceDialog v-if="made" title="Sign in the CLI" @close="made = null">
      <Notice kind="warning" title="Shown once" class="mb-4">
        <p>
          The token is a session of this account until {{ formatDate(made.expires_at) }}. Run the
          command on the machine the CLI is on, it ends with Sign out in Sessions below.
        </p>
      </Notice>
      <p class="text-sm mb-2">Run</p>
      <div class="code-block cli-command">{{ command }}</div>
      <p class="text-sm mt-4 mb-2">and paste the token at its prompt</p>
      <div class="code-block cli-command">{{ made.token }}</div>
      <CopyButton
        :value="made.token"
        label="Copy the token"
        copied-label="Copied"
        variant="btn btn-secondary btn-sm mt-4"
      />
    </SecretOnceDialog>
  </div>
</template>

<style scoped>
.cli-command {
  word-break: break-all;
  user-select: all;
}
</style>
