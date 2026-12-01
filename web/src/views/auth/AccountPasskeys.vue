<script setup lang="ts">
// Passkeys of this account, a second factor after the password: a fingerprint, a face,
// a device PIN or a security key. Adding and removing one asks for the password,
// a borrowed session must not change how the account is entered.
import { ref } from 'vue'
import { useAuthStore } from '../../stores/auth'
import { authApi, type Passkey } from '../../api/auth'
import * as webauthn from '../../api/webauthn'
import { apiErrorMessage, apiStatus } from '../../api/client'
import { useNotificationStore } from '../../stores/notification'
import { useAction } from '../../composables/useAction'
import { formatDate } from '../../composables/formatDate'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import PasswordManagerHint from '../../components/PasswordManagerHint.vue'

defineProps<{ email?: string }>()

const emit = defineEmits<{
  /** Recovery codes came with the account's first second factor. */
  (e: 'codes', codes: string[]): void
}>()

const auth = useAuthStore()
const notify = useNotificationStore()

const keys = ref<Passkey[]>([])
const loading = ref(true)

// The server answers 403 for an account the identity provider owns, recorded so the card says
// why instead of offering a button that fails.
const offered = ref(false)
const refusal = ref('')

/** Whether this BROWSER can run the ceremony at all. */
const usable = webauthn.supported()

// Add and remove differ by one field and one verb, so they are one dialog. null means closed.
const dialog = ref<{
  mode: 'add' | 'remove'
  target?: Passkey
  name: string
  password: string
} | null>(null)
const { busy, act } = useAction()

async function load() {
  loading.value = true
  try {
    keys.value = (await authApi.passkeyList()).data.passkeys ?? []
    offered.value = true
  } catch (e) {
    if (apiStatus(e) === 403) {
      offered.value = false
      refusal.value = apiErrorMessage(e, 'Passkeys are not available for this account')

      return
    }

    notify.error(apiErrorMessage(e, 'Failed to load the passkeys'))
  } finally {
    loading.value = false
  }
}

function open(mode: 'add' | 'remove', target?: Passkey) {
  dialog.value = { mode, target, name: '', password: '' }
}

function submit() {
  const d = dialog.value
  if (!d || !d.password) return
  const adding = d.mode === 'add'
  const failed = adding ? 'The passkey could not be saved' : 'The passkey could not be removed'

  return act(
    'save',
    async () => {
      try {
        if (adding) {
          // The password is checked BEFORE the browser prompt, so a wrong one fails without anybody
          // being asked to touch a sensor.
          const begin = await authApi.passkeyRegisterBegin(d.password)
          const credential = await webauthn.createCredential(begin.data as never)
          const res = await authApi.passkeyRegisterFinish(d.name.trim() || 'Passkey', credential)
          if (res.data.recovery_codes) emit('codes', res.data.recovery_codes)
        } else if (d.target) {
          await authApi.passkeyDelete(d.target.id, d.password)
        }
      } catch (e) {
        // A browser ceremony fails without an answer from the server, its reason is put in words here.
        throw new Error(webauthn.errorMessage(e, failed))
      }

      dialog.value = null
    },
    {
      success: adding ? 'Passkey added' : 'Passkey removed',
      error: failed,
      after: async () => {
        await load()
        await auth.loadUser()
      },
    },
  )
}

void load()
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>Passkeys</h2>
      <button v-if="offered && usable" class="btn btn-primary btn-sm" @click="open('add')">
        Add a passkey
      </button>
    </div>

    <LoadingBlock v-if="loading" />

    <div v-else-if="!offered" class="card-body">
      <p class="text-sm text-muted">{{ refusal }}</p>
    </div>

    <div v-else-if="!usable" class="card-body">
      <p class="text-sm text-muted">This browser cannot use passkeys.</p>
    </div>

    <template v-else>
      <EmptyState v-if="keys.length === 0" title="No passkeys yet">
        <p>
          After the password, a touch of your fingerprint, face, device PIN or security key. It
          cannot be phished the way a code can.
        </p>
      </EmptyState>

      <template v-else>
        <div class="table-wrapper">
          <table>
            <thead>
              <tr>
                <th>Name</th>
                <th>Added</th>
                <th>Last used</th>
                <th class="text-right"></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="k in keys" :key="k.id">
                <td>
                  <strong>{{ k.name }}</strong>
                </td>
                <td>{{ formatDate(k.created_at) }}</td>
                <td>{{ formatDate(k.last_used_at, 'Never') }}</td>
                <td class="text-right">
                  <button
                    class="btn btn-secondary btn-sm"
                    :disabled="!!busy"
                    @click="open('remove', k)"
                  >
                    Remove
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="card-body">
          <p class="text-sm text-muted">
            Each of these finishes a sign-in after the password. Adding or removing one asks for the
            password.
          </p>
        </div>
      </template>
    </template>

    <BaseModal
      v-if="dialog"
      :title="dialog.mode === 'add' ? 'Add a passkey' : 'Remove a passkey'"
      form
      @submit="submit"
      @close="dialog = null"
    >
      <FormField
        v-if="dialog.mode === 'add'"
        label="Name"
        for="passkey-name"
        hint="So you can tell it apart later. Defaults to Passkey."
      >
        <input
          id="passkey-name"
          v-model="dialog.name"
          class="form-input"
          placeholder="Laptop fingerprint"
          maxlength="60"
        />
      </FormField>

      <p v-else class="text-sm">
        <strong>{{ dialog.target?.name }}</strong> will no longer finish a sign-in.
      </p>

      <PasswordManagerHint :email="email" />

      <FormField label="Your password" for="passkey-password" hint="Confirms it is you.">
        <input
          id="passkey-password"
          v-model="dialog.password"
          type="password"
          class="form-input"
          autocomplete="current-password"
          required
        />
      </FormField>

      <template #footer>
        <button type="button" class="btn btn-secondary" @click="dialog = null">Cancel</button>
        <button
          type="submit"
          class="btn"
          :class="dialog.mode === 'add' ? 'btn-primary' : 'btn-danger'"
          :disabled="!!busy || !dialog.password"
        >
          {{ busy ? 'Working...' : dialog.mode === 'add' ? 'Continue' : 'Remove' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
