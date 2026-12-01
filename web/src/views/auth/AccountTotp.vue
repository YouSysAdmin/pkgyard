<script setup lang="ts">
// The authenticator app as a second factor.
//
// Enrolment is two steps: the server hands out a secret that is NOT yet in use, and only a code
// proving the app holds it turns it on, so an abandoned setup leaves the account as it was.
import { computed, ref } from 'vue'
import QRCode from 'qrcode'
import { authApi } from '../../api/auth'
import { useAuthStore } from '../../stores/auth'
import { useAction } from '../../composables/useAction'
import { formReady } from '../../composables/formCheck'
import FormField from '../../components/FormField.vue'
import CopyButton from '../../components/CopyButton.vue'
import StatusBadge from '../../components/StatusBadge.vue'

const emit = defineEmits<{
  /** Recovery codes came with the account's first second factor. */
  (e: 'codes', codes: string[]): void
}>()

const auth = useAuthStore()
const { busy, act } = useAction()

const on = computed(() => auth.user?.totp_enabled === true)

const pending = ref<{ secret: string; qr: string } | null>(null)
const setupPassword = ref('')
const code = ref('')

function start() {
  if (!setupPassword.value) return

  return act(
    'start',
    async () => {
      const res = await authApi.totpSetup(setupPassword.value)
      setupPassword.value = ''
      pending.value = {
        secret: res.data.secret,
        // Drawn in the browser, the otpauth URL carries the secret.
        qr: await QRCode.toDataURL(res.data.otpauth_url, { width: 220, margin: 1 }),
      }
      code.value = ''
    },
    { error: 'Could not start the setup' },
  )
}

function enable() {
  if (!code.value) return
  let codes: string[] | undefined

  return act(
    'enable',
    async () => {
      const res = await authApi.totpEnable(code.value)
      pending.value = null
      code.value = ''
      codes = res.data.recovery_codes
    },
    {
      success: 'The authenticator is on',
      error: 'That code was not accepted',
      after: () => {
        if (codes) emit('codes', codes)
        return auth.loadUser()
      },
    },
  )
}

function disable() {
  if (!code.value) return

  return act(
    'disable',
    async () => {
      await authApi.totpDisable(code.value)
      code.value = ''
    },
    {
      confirm: {
        title: 'Remove the authenticator',
        message: 'Signing in will no longer ask for its codes. Continue?',
        confirmText: 'Remove',
        variant: 'danger',
      },
      success: 'The authenticator is removed',
      error: 'That code was not accepted',
      after: () => auth.loadUser(),
    },
  )
}
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>Authenticator app</h2>
      <StatusBadge :status="on ? 'on' : 'off'" scope="factor" />
    </div>

    <div class="card-body">
      <template v-if="on">
        <p class="note">
          Signing in asks for a code from the app after the password. To remove it, enter a current
          code.
        </p>
        <form class="code-row" novalidate @submit.prevent="formReady($event) && disable()">
          <FormField label="Code from the app" for="totp-off">
            <input
              id="totp-off"
              v-model="code"
              class="form-input"
              inputmode="numeric"
              pattern="[0-9]*"
              title="Digits only"
              maxlength="6"
              autocomplete="one-time-code"
              placeholder="123456"
              required
            />
          </FormField>
          <button class="btn btn-danger" type="submit" :disabled="!!busy || !code">
            {{ busy ? 'Checking...' : 'Remove' }}
          </button>
        </form>
      </template>

      <template v-else-if="!pending">
        <p class="note">
          A six digit code from an app on your phone, asked after the password. Confirm your
          password to begin.
        </p>
        <form class="code-row" novalidate @submit.prevent="formReady($event) && start()">
          <FormField label="Your password" for="totp-setup-password">
            <input
              id="totp-setup-password"
              v-model="setupPassword"
              class="form-input"
              type="password"
              autocomplete="current-password"
              required
            />
          </FormField>
          <button class="btn btn-primary" type="submit" :disabled="!!busy || !setupPassword">
            {{ busy ? 'Preparing...' : 'Set it up' }}
          </button>
        </form>
      </template>

      <template v-else>
        <p class="note">Scan this with the app, or type the secret in by hand.</p>
        <div class="qr">
          <img :src="pending.qr" alt="Setup QR code" />
        </div>
        <div class="secret">
          <code>{{ pending.secret }}</code>
          <CopyButton :value="pending.secret" />
        </div>
        <form class="code-row" novalidate @submit.prevent="formReady($event) && enable()">
          <FormField label="Code from the app" for="totp-on">
            <input
              id="totp-on"
              v-model="code"
              class="form-input"
              inputmode="numeric"
              pattern="[0-9]*"
              title="Digits only"
              maxlength="6"
              autocomplete="one-time-code"
              placeholder="123456"
              required
            />
          </FormField>
          <button class="btn btn-primary" type="submit" :disabled="!!busy || !code">
            {{ busy ? 'Checking...' : 'Turn on' }}
          </button>
        </form>
        <button class="btn btn-secondary btn-sm mt-4" :disabled="!!busy" @click="pending = null">
          Cancel
        </button>
      </template>
    </div>
  </div>
</template>

<style scoped>
.note {
  margin-bottom: 14px;
  color: var(--text-tertiary);
  font-size: 13px;
}

.qr {
  display: flex;
  justify-content: center;
  margin-bottom: 14px;
}

/* White whatever the theme, an inverted QR code stops most scanners. */
.qr img {
  width: 220px;
  height: 220px;
  border: 1px solid var(--border-primary);
  border-radius: var(--radius);
  background: #fff;
}

.secret {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 16px;
}

.secret code {
  flex: 1;
  padding: 8px 10px;
  border-radius: var(--radius);
  background: var(--bg-tertiary);
  color: var(--text-primary);
  font-size: 12px;
  word-break: break-all;
}

.code-row {
  display: flex;
  align-items: flex-end;
  gap: 12px;
}

.code-row .form-group {
  flex: 1;
  margin-bottom: 0;
}
</style>
