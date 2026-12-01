<script setup lang="ts">
// Sign in: the password first, always. An account with a second factor then finishes with a passkey
// or a code. Single sign-on, when the server offers it, stands in for the password and lands back
// here for the second step when the account has one of its own.
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { authApi, type SecondFactorAsk } from '../../api/auth'
import { apiErrorMessage } from '../../api/client'
import * as webauthn from '../../api/webauthn'
import { useAuthStore } from '../../stores/auth'
import { safeReturnPath } from '../../composables/useReturnPath'
import AuthPage from '../../components/AuthPage.vue'
import { enterConsole } from '../../composables/session'
import FormField from '../../components/FormField.vue'

const route = useRoute()
const auth = useAuthStore()

const email = ref('')
const password = ref('')
const code = ref('')
const loading = ref(false)
const error = ref('')
const sso = ref<{ name: string; start_url: string } | null>(null)

// Set once the first factor is in. Null is the password form.
const step = ref<{ methods: SecondFactorAsk['methods'] } | null>(null)
const hasPasskey = computed(() => step.value?.methods.includes('passkey') && webauthn.supported())
const hasTOTP = computed(() => step.value?.methods.includes('totp'))
// A passkey the account has, on a browser that cannot use one.
const passkeyUnusable = computed(
  () => step.value?.methods.includes('passkey') && !webauthn.supported(),
)
const codeInput = ref<HTMLInputElement | null>(null)

// The second step, with the code field focused when there is no passkey to wait for: autofocus
// counts only when a page loads, this form appears in place of the password one.
async function secondStep(methods: SecondFactorAsk['methods']) {
  step.value = { methods }
  if (hasPasskey.value) {
    void usePasskey()

    return
  }

  await nextTick()
  codeInput.value?.focus()
}

onMounted(async () => {
  const qErr = route.query.error as string | undefined
  if (qErr) error.value = qErr

  try {
    sso.value = (await authApi.options()).data.oidc ?? null
  } catch {
    // The password form works without it.
  }

  // Single sign-on came back for the second step.
  if (route.query.second_factor) {
    try {
      const res = await authApi.pending()
      email.value = res.data.email
      await secondStep(res.data.methods)
    } catch (e) {
      error.value = apiErrorMessage(e, 'The sign-in expired, start again')
    }
  }
})

function done() {
  // A document boundary, not a route change, see composables/session.ts.
  enterConsole(safeReturnPath(route.query.next))
}

async function submitPassword() {
  if (!email.value || !password.value) return
  loading.value = true
  error.value = ''
  try {
    const ask = await auth.login(email.value, password.value)
    password.value = ''
    if (!ask) return done()

    // A passkey is one touch, so it is offered straight away.
    await secondStep(ask.methods)
  } catch (e: unknown) {
    error.value = apiErrorMessage(e, 'Sign in failed')
  } finally {
    loading.value = false
  }
}

async function submitCode() {
  if (!code.value) return
  loading.value = true
  error.value = ''
  try {
    await authApi.secondFactor(code.value.trim())
    done()
  } catch (e: unknown) {
    code.value = ''
    error.value = apiErrorMessage(e, 'The code is not valid')
  } finally {
    loading.value = false
  }
}

async function usePasskey() {
  loading.value = true
  error.value = ''
  try {
    const begin = await authApi.passkeyLoginBegin()
    const credential = await webauthn.getCredential(begin.data as never)
    await authApi.passkeyLoginFinish(credential)
    done()
  } catch (e: unknown) {
    error.value = webauthn.errorMessage(e, 'The passkey could not be verified')
  } finally {
    loading.value = false
  }
}

function restart() {
  step.value = null
  code.value = ''
  error.value = ''
}
</script>

<template>
  <AuthPage :title="step ? 'Confirm it is you' : 'Sign in to PkgYard'">
    <div v-if="error" class="alert alert-danger" role="alert">{{ error }}</div>

    <form v-if="!step" class="auth-form" @submit.prevent="submitPassword">
      <FormField label="Email" for="email">
        <input
          id="email"
          v-model="email"
          type="email"
          class="form-input"
          autocomplete="username"
          required
        />
      </FormField>
      <FormField label="Password" for="password">
        <input
          id="password"
          v-model="password"
          type="password"
          class="form-input"
          autocomplete="current-password"
          required
        />
      </FormField>
      <button class="btn btn-primary btn-block" type="submit" :disabled="loading">
        {{ loading ? 'Signing in...' : 'Sign in' }}
      </button>

      <template v-if="sso">
        <div class="auth-or">or</div>
        <a class="btn btn-secondary btn-block" :href="sso.start_url">Sign in with {{ sso.name }}</a>
      </template>
    </form>

    <div v-else class="auth-form">
      <p class="text-sm text-muted mb-4">
        {{ email }} has a second factor.
        <template v-if="hasPasskey && hasTOTP">Use a passkey or a code.</template>
        <template v-else-if="hasPasskey">Use your passkey, or a recovery code.</template>
        <template v-else-if="passkeyUnusable && !hasTOTP"
          >This browser cannot use your passkey. Enter a recovery code, or sign in from a browser
          that supports passkeys.</template
        >
        <template v-else>Enter the code from your authenticator app.</template>
      </p>

      <button
        v-if="hasPasskey"
        class="btn btn-primary btn-block mb-4"
        type="button"
        :disabled="loading"
        @click="usePasskey"
      >
        {{ loading ? 'Waiting for the passkey...' : 'Use a passkey' }}
      </button>

      <form @submit.prevent="submitCode">
        <FormField
          :label="hasTOTP ? 'Code' : 'Recovery code'"
          for="code"
          :hint="hasTOTP ? 'Six digits from the app, or a recovery code.' : undefined"
        >
          <input
            id="code"
            ref="codeInput"
            v-model="code"
            class="form-input"
            autocomplete="one-time-code"
            inputmode="text"
            :autofocus="!hasPasskey"
            required
          />
        </FormField>
        <button
          class="btn btn-block"
          :class="hasPasskey ? 'btn-secondary' : 'btn-primary'"
          type="submit"
          :disabled="loading || !code"
        >
          Continue
        </button>
      </form>

      <button class="btn btn-secondary btn-block mt-4" type="button" @click="restart">
        Start over
      </button>
    </div>
  </AuthPage>
</template>
