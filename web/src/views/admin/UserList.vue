<script setup lang="ts">
import { ref } from 'vue'
import { PASSWORD_MIN_LENGTH } from '../../api/auth'
import { usersApi } from '../../api/users'
import type { User, UserRole } from '../../api/types'
import { useAuthStore } from '../../stores/auth'
import { useFormDialog } from '../../composables/useFormDialog'
import { formatDate } from '../../composables/formatDate'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import ActionMenu from '../../components/ActionMenu.vue'
import { useLoad } from '../../composables/useLoad'

const auth = useAuthStore()
const { form, open, submit, busy, act } = useFormDialog<{
  id?: string
  email: string
  password: string
  role: UserRole
  // An edit of the caller's own account, whose password changes on the account page.
  self?: boolean
  // A password exists only for a local account, an identity provider's has none here.
  local?: boolean
}>()

const users = ref<User[]>([])

const ROLES: { value: UserRole; label: string; hint: string }[] = [
  {
    value: 'admin',
    label: 'Administrator',
    hint: 'runs the platform: accounts, projects and the audit trail',
  },
  {
    value: 'member',
    label: 'Member',
    hint: 'works in the projects it belongs to, as far as its role there allows',
  },
]

const { loading, load } = useLoad(async () => {
  users.value = (await usersApi.list()).data.users ?? []
}, 'Failed to load the users')

function create() {
  open({ email: '', password: '', role: 'member' })
}

function edit(u: User) {
  open({
    id: u.id,
    email: u.email,
    password: '',
    role: u.role,
    self: u.id === auth.user?.id,
    local: u.account_type === 'local',
  })
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      if (f.id) {
        await usersApi.update(f.id, {
          email: f.email,
          role: f.role,
          password: f.password || undefined,
        })
      } else {
        await usersApi.create({ email: f.email, password: f.password, role: f.role })
      }
    },
    {
      success: f.id ? 'User updated' : 'User created',
      error: 'Failed to save the user',
      after: load,
    },
  )
}

function toggleDisabled(u: User) {
  return act('disable', () => usersApi.update(u.id, { disabled: !u.disabled }), {
    success: u.disabled ? 'User enabled' : 'User disabled and signed out everywhere',
    error: 'Failed to update the user',
    after: load,
  })
}

/** What the account finishes a sign-in with, for the table. */
function secondFactor(u: User): string {
  if (u.account_type === 'oidc') return 'identity provider'
  const parts = []
  if (u.totp_enabled) parts.push('authenticator')
  if (u.passkeys > 0) parts.push(u.passkeys === 1 ? '1 passkey' : `${u.passkeys} passkeys`)

  return parts.length ? parts.join(', ') : 'none'
}

function resetSecondFactor(u: User) {
  return act('reset', () => usersApi.update(u.id, { reset_second_factor: true }), {
    confirm: {
      title: 'Reset second factor',
      message: `Remove the authenticator, passkeys and recovery codes of ${u.email}? Their sessions end and the next sign-in needs only the password.`,
      confirmText: 'Reset',
      variant: 'danger',
    },
    success: 'Second factor removed',
    error: 'Failed to reset the second factor',
    after: load,
  })
}

function remove(u: User) {
  return act('delete', () => usersApi.remove(u.id), {
    confirm: {
      title: 'Delete user',
      message: `Delete ${u.email}? Their sessions end at once.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'User deleted',
    error: 'Failed to delete the user',
    after: load,
  })
}
</script>

<template>
  <div>
    <PageHeader title="Users">
      <button class="btn btn-primary" @click="create">New user</button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && users.length === 0" />
      <EmptyState v-else-if="users.length === 0" title="No users" />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Email</th>
              <th>Role</th>
              <th>Second factor</th>
              <th>State</th>
              <th>Last signed in</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="u in users" :key="u.id">
              <td class="cell-title">
                {{ u.email }}
                <StatusBadge v-if="u.id === auth.user?.id" status="you" scope="mark" class="ml-2" />
              </td>
              <td>{{ u.role }}</td>
              <td>
                <span :class="{ 'text-muted': secondFactor(u) === 'none' }">{{
                  secondFactor(u)
                }}</span>
              </td>
              <td>
                <StatusBadge :status="u.disabled ? 'disabled' : 'active'" scope="user" />
              </td>
              <td class="cell-nowrap">{{ formatDate(u.last_login_at, 'never') }}</td>
              <td class="text-right table-actions">
                <ActionMenu>
                  <button class="action-menu-item" @click="edit(u)">Edit</button>
                  <template v-if="u.id !== auth.user?.id">
                    <button
                      v-if="u.totp_enabled || u.passkeys > 0"
                      class="action-menu-item"
                      @click="resetSecondFactor(u)"
                    >
                      Reset 2FA
                    </button>
                    <button class="action-menu-item" @click="toggleDisabled(u)">
                      {{ u.disabled ? 'Enable' : 'Disable' }}
                    </button>
                    <button class="action-menu-item action-menu-item-danger" @click="remove(u)">
                      Delete
                    </button>
                  </template>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="form"
      :title="form.id ? 'Edit user' : 'New user'"
      form
      @submit="save"
      @close="form = null"
      :submit-label="form.id ? 'Save' : 'Create'"
      :busy-label="form.id ? 'Saving...' : 'Creating...'"
      :busy="busy === 'save'"
    >
      <FormField label="Email" for="u-email" field="email" required>
        <input
          id="u-email"
          v-model="form.email"
          type="email"
          class="form-input"
          autocomplete="off"
          required
        />
      </FormField>
      <p v-if="form.id && form.self" class="text-sm text-muted">
        Change your own password on
        <router-link to="/profile" @click="form = null">your account page</router-link>.
      </p>
      <p v-else-if="form.id && !form.local" class="text-sm text-muted">
        This account signs in through the identity provider and has no password here.
      </p>
      <FormField
        v-else
        :label="form.id ? 'New password' : 'Password'"
        for="u-password"
        field="password"
        :hint="
          form.id
            ? `Leave empty to keep it. At least ${PASSWORD_MIN_LENGTH} characters.`
            : `At least ${PASSWORD_MIN_LENGTH} characters.`
        "
        :required="!form.id"
      >
        <input
          id="u-password"
          v-model="form.password"
          type="password"
          class="form-input"
          autocomplete="new-password"
          :minlength="PASSWORD_MIN_LENGTH"
          :required="!form.id"
        />
      </FormField>
      <FormField
        label="Role"
        for="u-role"
        field="role"
        :hint="ROLES.find((r) => r.value === form?.role)?.hint"
      >
        <select
          id="u-role"
          v-model="form.role"
          class="form-select"
          :disabled="form.id === auth.user?.id"
        >
          <option v-for="r in ROLES" :key="r.value" :value="r.value">{{ r.label }}</option>
        </select>
      </FormField>
    </BaseModal>
  </div>
</template>
