<script setup lang="ts">
// The project's signing keys: made here or imported, the public half shown, the secret never.
import { computed, ref } from 'vue'
import { keysApi } from '../../api/keys'
import type { SigningKey } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import { useLoad } from '../../composables/useLoad'
import { formatDate } from '../../composables/formatDate'
import { saveBlob } from '../../composables/download'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import CopyButton from '../../components/CopyButton.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const project = useProjectStore()
const keys = ref<SigningKey[]>([])
const shown = ref<SigningKey | null>(null)
const canWrite = computed(() => project.can('keys:write') && !!project.current)

const { loading, load } = useLoad(async (stale) => {
  const res = (await keysApi.list()).data.keys ?? []
  if (!stale()) keys.value = res
}, 'Failed to load the keys')

const { form, open, submit, busy, act } = useFormDialog<{
  name: string
  mode: 'generate' | 'import'
  algorithm: string
  privateKey: string
}>()

function create() {
  open({ name: '', mode: 'generate', algorithm: 'rsa4096', privateKey: '' })
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    () =>
      keysApi.create(
        f.mode === 'import'
          ? { name: f.name, private_key: f.privateKey }
          : { name: f.name, algorithm: f.algorithm },
      ),
    {
      success: f.mode === 'import' ? 'Key imported' : 'Key made',
      error: f.mode === 'import' ? 'Failed to import the key' : 'Failed to make the key',
      after: load,
    },
  )
}

function remove(k: SigningKey) {
  return act('delete', () => keysApi.remove(k.id), {
    confirm: {
      title: 'Delete key',
      message: `Delete ${k.name}? Its secret is gone for good, nothing it signed can be signed again with it.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Key deleted',
    error: 'Failed to delete the key',
    after: load,
  })
}

function download(k: SigningKey) {
  saveBlob(new Blob([k.public_key], { type: 'application/pgp-keys' }), `${k.name}.asc`)
}
</script>

<template>
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Signing keys</h1>
          <p class="header-sub">
            OpenPGP keys the project's repositories sign their indexes and packages with. A
            repository made without one signs with the key named default.
          </p>
        </div>
      </template>
      <button v-if="canWrite" class="btn btn-primary" @click="create">New key</button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && keys.length === 0" />
      <EmptyState
        v-else-if="keys.length === 0"
        title="No keys yet"
        text="The first repository makes the default key, or make one here."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Algorithm</th>
              <th>Fingerprint</th>
              <th class="text-right">Repositories</th>
              <th>Created</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="k in keys" :key="k.id">
              <td class="cell-title">
                {{ k.name }}
                <div class="text-sm text-muted">{{ k.identity }}</div>
              </td>
              <td>{{ k.algorithm }}</td>
              <td class="code-font text-sm">{{ k.fingerprint }}</td>
              <td class="text-right">{{ k.repos }}</td>
              <td class="cell-nowrap">
                {{ formatDate(k.created_at) }}
                <div v-if="k.created_by" class="text-sm text-muted">{{ k.created_by }}</div>
              </td>
              <td class="text-right table-actions">
                <ActionMenu>
                  <button class="action-menu-item" @click="shown = k">Public key</button>
                  <button
                    v-if="project.can('keys:delete') && k.repos === 0"
                    class="action-menu-item action-menu-item-danger"
                    @click="remove(k)"
                  >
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
      title="New signing key"
      form
      :submit-label="form.mode === 'import' ? 'Import' : 'Make'"
      :busy-label="form.mode === 'import' ? 'Importing...' : 'Making...'"
      :busy="busy === 'save'"
      @submit="save"
      @close="form = null"
    >
      <FormField label="Name" for="k-name" field="name" required>
        <input
          id="k-name"
          v-model.trim="form.name"
          class="form-input"
          pattern="[a-z][a-z0-9_\-]*"
          autocomplete="off"
          required
        />
      </FormField>
      <div class="tabs" role="tablist">
        <button
          type="button"
          class="tab"
          :class="{ active: form.mode === 'generate' }"
          @click="form.mode = 'generate'"
        >
          Make on the server
        </button>
        <button
          type="button"
          class="tab"
          :class="{ active: form.mode === 'import' }"
          @click="form.mode = 'import'"
        >
          Import
        </button>
      </div>
      <FormField
        v-if="form.mode === 'generate'"
        label="Algorithm"
        for="k-algorithm"
        field="algorithm"
        :hint="
          form.algorithm === 'rsa4096'
            ? 'Read by every client, older rpm and apk included. apk repositories need it.'
            : 'Small and fast, for recent apt, dnf and pacman. apk cannot use it.'
        "
      >
        <select id="k-algorithm" v-model="form.algorithm" class="form-select">
          <option value="rsa4096">RSA 4096</option>
          <option value="ed25519">Ed25519</option>
        </select>
      </FormField>
      <FormField
        v-else
        label="Private key"
        for="k-private"
        field="private_key"
        hint="gpg --export-secret-keys --armor, without a passphrase: the server signs unattended."
        required
      >
        <textarea
          id="k-private"
          v-model="form.privateKey"
          class="form-textarea code-font"
          rows="8"
          placeholder="-----BEGIN PGP PRIVATE KEY BLOCK-----"
          required
        />
      </FormField>
    </BaseModal>

    <BaseModal
      v-if="shown"
      :title="`Public key ${shown.name}`"
      size="modal-w720"
      @close="shown = null"
    >
      <p class="text-sm text-muted">
        {{ shown.identity }}, <span class="code-font">{{ shown.fingerprint }}</span>
      </p>
      <pre class="code-block pem">{{ shown.public_key }}</pre>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="download(shown)">Download</button>
        <CopyButton :value="shown.public_key" variant="btn btn-secondary" />
        <button type="button" class="btn btn-primary" @click="shown = null">Close</button>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
.pem {
  max-height: 360px;
  overflow: auto;
  font-size: 11px;
}
</style>
