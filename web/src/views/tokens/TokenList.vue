<script setup lang="ts">
// The project's access tokens: what machines read private repositories with and CI uploads with.
import { computed, ref } from 'vue'
import { tokensApi } from '../../api/tokens'
import { reposApi } from '../../api/repos'
import type { AccessToken, Repo, TokenPermission } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import { useLoad } from '../../composables/useLoad'
import { formatDate, isPast, timeAgo } from '../../composables/formatDate'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import SecretOnceDialog from '../../components/SecretOnceDialog.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'

const project = useProjectStore()
const tokens = ref<AccessToken[]>([])
const repos = ref<Repo[]>([])
const created = ref<{ token: AccessToken; secret: string } | null>(null)
const canWrite = computed(() => project.can('tokens:write') && !!project.current)

const { loading, load } = useLoad(async (stale) => {
  const res = (await tokensApi.list()).data.tokens ?? []
  if (!stale()) tokens.value = res
}, 'Failed to load the tokens')

const PERMISSION_HINTS: Record<TokenPermission, string> = {
  read: 'Reads the repositories, what apt, dnf, pacman and apk need.',
  write: 'Reads and uploads packages, what CI needs. It deletes nothing.',
  delete:
    'Reads, uploads and deletes packages: npm unpublish, gem yank, an image deleted from the registry.',
}

const { form, open, submit, busy, act } = useFormDialog<{
  name: string
  permission: TokenPermission
  repo: string
  days: number
}>()

async function create() {
  open({ name: '', permission: 'read', repo: '', days: 0 })
  try {
    repos.value = (await reposApi.list()).data.repos ?? []
  } catch {
    repos.value = []
  }
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      const res = await tokensApi.create({
        name: f.name,
        permission: f.permission,
        repo: f.repo || undefined,
        expires_in_days: f.days || undefined,
      })
      created.value = res.data
    },
    { error: 'Failed to make the token', after: load },
  )
}

function revoke(t: AccessToken) {
  return act('revoke', () => tokensApi.remove(t.id), {
    confirm: {
      title: 'Revoke token',
      message: `Revoke ${t.name}? Whatever holds it is refused from now on.`,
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
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Access tokens</h1>
          <p class="header-sub">
            A machine reads a private repository with a read token, a CI job uploads with a write
            token. Each works in this project, or in one repository, and nowhere else.
          </p>
        </div>
      </template>
      <button v-if="canWrite" class="btn btn-primary" @click="create">New token</button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && tokens.length === 0" />
      <EmptyState
        v-else-if="tokens.length === 0"
        title="No tokens"
        text="A public repository needs none."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Permission</th>
              <th>Repository</th>
              <th>Expires</th>
              <th>Last used</th>
              <th>Created</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="t in tokens" :key="t.id">
              <td class="cell-title">{{ t.name }}</td>
              <td><StatusBadge :status="t.permission" scope="permission" /></td>
              <td>{{ t.repo || 'every repository' }}</td>
              <td class="cell-nowrap">
                <StatusBadge v-if="isPast(t.expires_at)" status="expired" scope="token" />
                <template v-else>{{ t.expires_at ? formatDate(t.expires_at) : 'never' }}</template>
              </td>
              <td class="cell-nowrap">{{ timeAgo(t.last_used_at) }}</td>
              <td class="cell-nowrap">
                {{ formatDate(t.created_at) }}
                <div v-if="t.created_by" class="text-sm text-muted">{{ t.created_by }}</div>
              </td>
              <td class="text-right table-actions">
                <button
                  v-if="project.can('tokens:delete')"
                  class="btn btn-secondary btn-sm"
                  :disabled="busy === 'revoke'"
                  @click="revoke(t)"
                >
                  Revoke
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="form"
      title="New access token"
      form
      submit-label="Make"
      busy-label="Making..."
      :busy="busy === 'save'"
      @submit="save"
      @close="form = null"
    >
      <FormField
        label="Name"
        for="t-name"
        field="name"
        hint="Say what holds it, web-servers or github."
        required
      >
        <input
          id="t-name"
          v-model.trim="form.name"
          class="form-input"
          pattern="[a-z][a-z0-9_\-]*"
          autocomplete="off"
          required
        />
      </FormField>
      <FormField
        label="Permission"
        for="t-permission"
        field="permission"
        :hint="PERMISSION_HINTS[form.permission]"
      >
        <select id="t-permission" v-model="form.permission" class="form-select">
          <option value="read">Read</option>
          <option value="write">Read and write</option>
          <option value="delete">Read, write and delete</option>
        </select>
      </FormField>
      <FormField label="Repository" for="t-repo" field="repo">
        <select id="t-repo" v-model="form.repo" class="form-select">
          <option value="">Every repository of the project</option>
          <option v-for="r in repos" :key="r.id" :value="r.name">{{ r.name }}</option>
        </select>
      </FormField>
      <FormField
        label="Expires in days"
        for="t-days"
        field="expires_in_days"
        hint="0 never expires."
      >
        <input
          id="t-days"
          v-model.number="form.days"
          type="number"
          min="0"
          max="3650"
          class="form-input"
        />
      </FormField>
    </BaseModal>

    <SecretOnceDialog
      v-if="created"
      :title="`Token ${created.token.name}`"
      size="modal-w640"
      @close="created = null"
    >
      <Notice kind="warning" class="mb-4">
        The secret is shown this once and cannot be read again. A repository's Set up a machine tab
        writes it into the commands.
      </Notice>
      <div class="flex items-center gap-2">
        <code class="secret">{{ created.secret }}</code>
        <CopyButton :value="created.secret" />
      </div>
    </SecretOnceDialog>
  </div>
</template>

<style scoped>
.secret {
  word-break: break-all;
}
</style>
