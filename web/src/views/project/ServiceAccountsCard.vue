<script setup lang="ts">
// The project's service accounts: what CI acts as, with one of the project's roles and a
// token that always expires. Shown to the project's owners and administrators only.
import { ref } from 'vue'
import { serviceAccountsApi } from '../../api/serviceAccounts'
import type { ProjectRole, ServiceAccount, ServiceAccountToken } from '../../api/types'
import { useFormDialog } from '../../composables/useFormDialog'
import { formatDate, timeAgo } from '../../composables/formatDate'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'
import SecretOnceDialog from '../../components/SecretOnceDialog.vue'
import { useLoad } from '../../composables/useLoad'
import StatusBadge from '../../components/StatusBadge.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const props = defineProps<{ projectId: string; projectName: string; roles: ProjectRole[] }>()

const { form, open, submit, busy, act } = useFormDialog<{
  id: string
  name: string
  description: string
  role: string
}>()

const accounts = ref<ServiceAccount[]>([])
const {
  form: tokenForm,
  open: openToken,
  submit: submitToken,
} = useFormDialog<{ account: ServiceAccount; name: string; days: number }>()
const created = ref<{ account: string; name: string; secret: string; expires: string } | null>(null)

const soon = 14 * 24 * 3600 * 1000

const { loading, load } = useLoad(
  async () => {
    const res = await serviceAccountsApi.list(props.projectId)
    accounts.value = res.data.service_accounts ?? []
  },
  'Failed to load the service accounts',
  { quiet: true },
)

/** Whether a token expires within two weeks, or already has. */
function expiresSoon(t: ServiceAccountToken): boolean {
  return new Date(t.expires_at).getTime() - Date.now() < soon
}

function add() {
  open({ id: '', name: '', description: '', role: props.roles[0]?.id ?? '' })
}

function edit(a: ServiceAccount) {
  open({ id: a.id, name: a.name, description: a.description, role: a.role_id })
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      if (f.id) {
        await serviceAccountsApi.update(props.projectId, f.id, {
          description: f.description,
          role: f.role,
        })
      } else {
        await serviceAccountsApi.create(props.projectId, {
          name: f.name.trim(),
          description: f.description,
          role: f.role,
        })
      }
    },
    {
      success: f.id ? 'Service account updated' : 'Service account created',
      error: 'Failed to save the service account',
      after: load,
    },
  )
}

function remove(a: ServiceAccount) {
  return act('remove', () => serviceAccountsApi.remove(props.projectId, a.id), {
    confirm: {
      title: 'Delete service account',
      message: `Delete ${a.name}? Its tokens stop working at once.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Service account deleted',
    error: 'Failed to delete the service account',
    after: load,
  })
}

function newToken(a: ServiceAccount) {
  openToken({ account: a, name: '', days: 90 })
}

function createToken() {
  const f = tokenForm.value
  if (!f) return

  return submitToken(
    async () => {
      const res = await serviceAccountsApi.createToken(props.projectId, f.account.id, {
        name: f.name.trim(),
        expires_in_days: f.days,
      })
      created.value = {
        account: f.account.name,
        name: res.data.token.name,
        secret: res.data.secret,
        expires: res.data.token.expires_at,
      }
    },
    { key: 'token', error: 'Failed to create the token', after: load },
  )
}

function revoke(a: ServiceAccount, t: ServiceAccountToken) {
  return act('revoke', () => serviceAccountsApi.revokeToken(props.projectId, a.id, t.id), {
    confirm: {
      title: 'Revoke token',
      message: `Revoke ${t.name} of ${a.name}? Whatever uses it is refused from then on.`,
      confirmText: 'Revoke',
      variant: 'danger',
    },
    success: 'Token revoked',
    error: 'Failed to revoke the token',
    after: load,
  })
}
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>Service accounts</h2>
      <button class="btn btn-primary btn-sm" :disabled="loading" @click="add">
        Add service account
      </button>
    </div>

    <LoadingBlock v-if="loading && accounts.length === 0" />
    <EmptyState
      v-else-if="accounts.length === 0"
      title="No service accounts"
      :text="`A service account lets CI act in ${projectName} with a token, never a password. It cannot sign or manage members.`"
    />

    <div v-else class="table-wrapper">
      <table>
        <thead>
          <tr>
            <th>Name</th>
            <th>Role</th>
            <th>Tokens</th>
            <th class="text-right"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in accounts" :key="a.id">
            <td class="cell-title">
              {{ a.name }}
              <div v-if="a.description" class="text-sm text-muted">{{ a.description }}</div>
            </td>
            <td>{{ a.role || '-' }}</td>
            <td>
              <span v-if="a.tokens.length === 0" class="text-muted">none</span>
              <div v-for="t in a.tokens" :key="t.id" class="text-sm">
                <span class="cell-title">{{ t.name }}</span>
                <span class="text-muted"> expires {{ formatDate(t.expires_at) }}</span>
                <StatusBadge
                  v-if="expiresSoon(t)"
                  status="expiring"
                  scope="token"
                  label="expires soon"
                  class="ml-2"
                />
                <span class="text-muted" :title="timeAgo(t.last_used_at)"
                  >, used {{ formatDate(t.last_used_at, 'never') }}</span
                >
                <button class="btn btn-secondary btn-sm ml-2" @click="revoke(a, t)">Revoke</button>
              </div>
            </td>
            <td class="text-right table-actions">
              <ActionMenu>
                <button class="action-menu-item" @click="newToken(a)">New token</button>
                <button class="action-menu-item" @click="edit(a)">Edit</button>
                <button class="action-menu-item action-menu-item-danger" @click="remove(a)">
                  Delete
                </button>
              </ActionMenu>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>

  <BaseModal
    v-if="form"
    :title="form.id ? `Edit ${form.name}` : 'Add service account'"
    form
    @submit="save"
    @close="form = null"
    :submit-label="form.id ? 'Save' : 'Create'"
    :busy-label="form.id ? 'Saving...' : 'Creating...'"
    :busy="busy === 'save'"
  >
    <FormField
      label="Name"
      for="sa-name"
      field="name"
      hint="Lowercase letters, digits and dashes, unique in the project."
      required
    >
      <input
        id="sa-name"
        v-model="form.name"
        class="form-input"
        autocomplete="off"
        :disabled="!!form.id"
        required
      />
    </FormField>
    <FormField label="Description" for="sa-description" field="description">
      <input id="sa-description" v-model="form.description" class="form-input" />
    </FormField>
    <FormField
      label="Role"
      for="sa-role"
      field="role"
      hint="What it may do in the project. It never signs or manages members, whatever the role holds."
      required
    >
      <select id="sa-role" v-model="form.role" class="form-select" required>
        <option v-for="r in roles" :key="r.id" :value="r.id">{{ r.name }}</option>
      </select>
    </FormField>
  </BaseModal>

  <BaseModal
    v-if="tokenForm"
    :title="`New token for ${tokenForm.account.name}`"
    form
    @submit="createToken"
    @close="tokenForm = null"
    submit-label="Create"
    busy-label="Creating..."
    :busy="busy === 'token'"
  >
    <FormField
      label="Name"
      for="sat-name"
      field="name"
      hint="What uses it, such as the CI system."
      required
    >
      <input
        id="sat-name"
        v-model="tokenForm.name"
        class="form-input"
        autocomplete="off"
        required
      />
    </FormField>
    <FormField
      label="Expires in days"
      for="sat-days"
      field="expires_in_days"
      hint="Every token expires. The server sets the longest allowed."
      required
    >
      <input
        id="sat-days"
        v-model.number="tokenForm.days"
        type="number"
        min="1"
        class="form-input"
        required
      />
    </FormField>
  </BaseModal>

  <SecretOnceDialog
    v-if="created"
    :title="`Token ${created.name} created`"
    size="modal-w640"
    @close="created = null"
  >
    <Notice kind="warning" class="mb-4">
      The secret is shown this once and cannot be read again. Keep it in the CI secret store as
      PKGYARD_TOKEN.
    </Notice>
    <p class="text-sm">
      Token of {{ created.account }}, expires {{ formatDate(created.expires) }}.
    </p>
    <pre class="code-block">{{ created.secret }}</pre>
    <div class="flex gap-2">
      <CopyButton :value="created.secret" label="Copy secret" />
    </div>
  </SecretOnceDialog>
</template>
