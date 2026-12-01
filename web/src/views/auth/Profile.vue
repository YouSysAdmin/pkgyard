<script setup lang="ts">
// The account page: who you are, and every way of getting in.
//
// Assembly. Password and sessions each own a card with their own loading, dialog and failure modes.
// The only thing they share is the grid.
//
// The one edge between them is real and stays: changing a password signs every other session out,
// so the session card is told to reload.
import { computed, ref } from 'vue'
import { authApi } from '../../api/auth'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import { useAuthStore } from '../../stores/auth'
import { formatDate } from '../../composables/formatDate'
import { useFormDialog } from '../../composables/useFormDialog'
import PageHeader from '../../components/PageHeader.vue'
import AccountPassword from './AccountPassword.vue'
import AccountSessions from './AccountSessions.vue'
import AccountTotp from './AccountTotp.vue'
import AccountPasskeys from './AccountPasskeys.vue'
import AccountCLI from './AccountCLI.vue'
import RecoveryCodes from './RecoveryCodes.vue'
import Notice from '../../components/Notice.vue'
import PasswordManagerHint from '../../components/PasswordManagerHint.vue'
import StatusBadge from '../../components/StatusBadge.vue'

const auth = useAuthStore()

const user = computed(() => auth.user)

const sessionCard = ref<InstanceType<typeof AccountSessions> | null>(null)

// The identity provider owns the password and the second factor of its accounts,
// so their cards are not shown.
const local = computed(() => user.value?.account_type !== 'oidc')
// The small cards pair up two a row: with an odd count the CLI card, the last of them, takes the whole
// row, so no cell is left empty before the wide ones.
const smallCards = computed(
  () => 2 + (local.value ? 2 : 0) + (local.value && hasFactor.value ? 1 : 0),
)
const hasFactor = computed(
  () => !!user.value && (user.value.totp_enabled || user.value.passkeys > 0),
)

// Shown once, from whichever card enrolled the first factor.
const shownCodes = ref<string[] | null>(null)
const {
  form: regen,
  open: openRegen,
  submit: submitRegen,
  busy: acting,
} = useFormDialog<{ password: string }>()
const regenBusy = computed(() => acting.value === 'regen')

function regenerate() {
  if (!regen.value?.password) return

  return submitRegen(
    async (f) => {
      shownCodes.value = (await authApi.recoveryCodes(f.password)).data.codes
    },
    { key: 'regen', error: 'Could not make new codes', after: () => auth.loadUser() },
  )
}

const facts = computed(() => {
  const u = user.value
  if (!u) return []

  return [
    {
      label: 'Signs in',
      value: u.account_type === 'oidc' ? 'through the identity provider' : 'with a password',
    },
    { label: 'Created', value: formatDate(u.created_at) },
    { label: 'Last signed in', value: formatDate(u.last_login_at) },
  ]
})

// The cached profile renders first, then this corrects it.
async function refresh() {
  try {
    await auth.loadUser()
  } catch {
    // The cached profile is still on screen and still broadly right.
  }
}

void refresh()
</script>

<template>
  <div>
    <PageHeader title="Your account" />

    <Notice
      v-if="auth.secondFactorRequired"
      kind="warning"
      title="Add a second factor"
      class="mb-4"
    >
      <p>
        This installation asks every account for a second factor after the password. Add an
        authenticator app or a passkey below, the rest of the console opens once one is in.
      </p>
    </Notice>

    <div class="card-grid">
      <div class="card">
        <div class="card-header">
          <h2>{{ user?.email ?? 'Account' }}</h2>
          <StatusBadge
            v-if="user?.role === 'admin'"
            status="admin"
            scope="mark"
            label="administrator"
          />
        </div>

        <div class="card-body">
          <template v-if="user">
            <dl class="facts">
              <template v-for="f in facts" :key="f.label">
                <dt>{{ f.label }}</dt>
                <dd>{{ f.value }}</dd>
              </template>
            </dl>
          </template>
        </div>
      </div>

      <AccountPassword v-if="user && local" :email="user.email" @changed="sessionCard?.reload()" />

      <AccountTotp v-if="user && local" @codes="shownCodes = $event" />

      <div v-if="user && local && hasFactor" class="card">
        <div class="card-header">
          <h2>Recovery codes</h2>
        </div>
        <div class="card-body">
          <p class="text-sm text-muted mb-4">
            Each signs you in once when the authenticator and the passkeys are gone.
            <template v-if="auth.recoveryCodes !== null">
              <strong>{{ auth.recoveryCodes }}</strong> of 10 left.
            </template>
          </p>
          <button class="btn btn-secondary" @click="openRegen({ password: '' })">
            Make new codes
          </button>
        </div>
      </div>

      <AccountCLI
        v-if="user"
        :class="{ wide: smallCards % 2 === 1 }"
        @created="sessionCard?.reload()"
      />

      <AccountPasskeys
        v-if="user && local"
        :email="user.email"
        class="wide"
        @codes="shownCodes = $event"
      />

      <AccountSessions ref="sessionCard" class="wide" />
    </div>

    <RecoveryCodes v-if="shownCodes" :codes="shownCodes" @close="shownCodes = null" />

    <BaseModal
      v-if="regen"
      title="New recovery codes"
      form
      @submit="regenerate"
      @close="regen = null"
    >
      <p class="text-sm mb-4">The codes you hold now stop working.</p>
      <PasswordManagerHint :email="user?.email" />
      <FormField label="Your password" for="regen-password">
        <input
          id="regen-password"
          v-model="regen.password"
          type="password"
          class="form-input"
          autocomplete="current-password"
          required
        />
      </FormField>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="regen = null">Cancel</button>
        <button type="submit" class="btn btn-primary" :disabled="regenBusy || !regen.password">
          {{ regenBusy ? 'Making...' : 'Make new codes' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
/* The small cards pair up, two a row at every width the other pages use, passkeys and sessions get
   the full width. */
.card-grid {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}

@media (max-width: 760px) {
  .card-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

.facts {
  display: grid;
  grid-template-columns: auto 1fr;
  gap: 10px 16px;
  margin: 0;
  font-size: 14px;
}

.facts dt {
  color: var(--text-tertiary);
  font-size: 13px;
  font-weight: 500;
}

.facts dd {
  margin: 0;
  color: var(--text-primary);
}
</style>
