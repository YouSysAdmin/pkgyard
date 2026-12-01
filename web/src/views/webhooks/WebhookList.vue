<script setup lang="ts">
// The project's webhooks: the endpoints its events are posted to, and a new one.
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { webhooksApi, type WebhookInfo } from '../../api/webhooks'
import { reposApi } from '../../api/repos'
import type { Repo, Webhook } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import { useLoad } from '../../composables/useLoad'
import { useRowLink } from '../../composables/rowLink'
import { timeAgo } from '../../composables/formatDate'
import { EVENT_LABELS, eventsSummary } from '../../composables/webhookEvents'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import ProxySelect from '../../components/ProxySelect.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import SecretOnceDialog from '../../components/SecretOnceDialog.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'

const project = useProjectStore()
const router = useRouter()
const rowLink = useRowLink()
const hooks = ref<Webhook[]>([])
const events = ref<string[]>([])
const repos = ref<Repo[]>([])
const created = ref<WebhookInfo | null>(null)
const canWrite = computed(() => project.can('webhooks:write') && !!project.current)
const showProject = computed(() => !project.current)

const { loading, load } = useLoad(async (stale) => {
  const res = (await webhooksApi.list()).data
  if (stale()) return
  hooks.value = res.webhooks ?? []
  events.value = res.events ?? []
}, 'Failed to load the webhooks')

const { form, open, submit, busy } = useFormDialog<{
  name: string
  url: string
  all: boolean
  events: string[]
  repo: string
  proxy: string
}>()

async function create() {
  open({ name: '', url: '', all: true, events: [], repo: '', proxy: '' })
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
      const res = await webhooksApi.create({
        name: f.name,
        url: f.url,
        events: f.all ? [] : f.events,
        repo: f.repo || undefined,
        proxy: f.proxy || undefined,
      })
      created.value = res.data
    },
    { error: 'Failed to make the webhook', after: load },
  )
}

function closeCreated() {
  const id = created.value?.webhook.id
  created.value = null
  if (id) void router.push(`/webhooks/${id}`)
}
</script>

<template>
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Webhooks</h1>
          <p class="header-sub">
            Endpoints the project's events are posted to as signed JSON: uploads, deletes and
            publishes. A failed delivery is tried again for about an hour.
          </p>
        </div>
      </template>
      <button v-if="canWrite" class="btn btn-primary" @click="create">New webhook</button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && hooks.length === 0" />
      <EmptyState
        v-else-if="hooks.length === 0"
        title="No webhooks"
        text="Tell CI, a chat or a deploy job when a package arrives or an index is published."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th v-if="showProject">Project</th>
              <th>Name</th>
              <th>Events</th>
              <th>Repository</th>
              <th>Active</th>
              <th>Last delivery</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="w in hooks"
              :key="w.id"
              class="row-clickable"
              @click="rowLink($event, `/webhooks/${w.id}`)"
              @auxclick="rowLink($event, `/webhooks/${w.id}`)"
            >
              <td v-if="showProject" class="text-muted">{{ w.project }}</td>
              <td class="cell-title">
                <router-link :to="`/webhooks/${w.id}`" class="row-link">{{ w.name }}</router-link>
                <div class="text-sm text-muted code-font url">{{ w.url }}</div>
              </td>
              <td :title="w.events.join(', ')">{{ eventsSummary(w.events) }}</td>
              <td>{{ w.repo || 'every repository' }}</td>
              <td><StatusBadge :status="w.active ? 'on' : 'off'" scope="factor" /></td>
              <td class="cell-nowrap">
                <template v-if="w.last_state">
                  <StatusBadge :status="w.last_state" scope="delivery" />
                  <span class="text-sm text-muted ml-2">{{ timeAgo(w.last_at) }}</span>
                </template>
                <span v-else class="text-muted">none yet</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="form"
      title="New webhook"
      form
      submit-label="Make"
      busy-label="Making..."
      :busy="busy === 'save'"
      @submit="save"
      @close="form = null"
    >
      <FormField
        label="Name"
        for="w-name"
        field="name"
        hint="Say where it goes, deploy or chat."
        required
      >
        <input
          id="w-name"
          v-model.trim="form.name"
          class="form-input"
          pattern="[a-z][a-z0-9_\-]*"
          autocomplete="off"
          required
        />
      </FormField>
      <FormField
        label="URL"
        for="w-url"
        field="url"
        hint="An http or https address. It must be public unless the server allows private ones."
        required
      >
        <input
          id="w-url"
          v-model.trim="form.url"
          type="url"
          class="form-input code-font"
          placeholder="https://ci.example.com/hooks/pkgyard"
          required
        />
      </FormField>
      <FormField label="Repository" for="w-repo" field="repo">
        <select id="w-repo" v-model="form.repo" class="form-select">
          <option value="">Every repository of the project</option>
          <option v-for="r in repos" :key="r.id" :value="r.name">{{ r.name }}</option>
        </select>
      </FormField>
      <ProxySelect
        id="w-proxy"
        v-model="form.proxy"
        hint="The proxy of the server deliveries go out through, or none."
      />
      <FormField label="Events" field="events">
        <label class="checkbox-label">
          <input v-model="form.all" type="checkbox" />
          <span>Every event, those added later too</span>
        </label>
        <div v-if="!form.all" class="events">
          <label v-for="e in events" :key="e" class="checkbox-label">
            <input v-model="form.events" type="checkbox" :value="e" />
            <span
              ><span class="code-font">{{ e }}</span>
              <span class="text-muted">{{ EVENT_LABELS[e] }}</span></span
            >
          </label>
        </div>
      </FormField>
    </BaseModal>

    <SecretOnceDialog
      v-if="created"
      :title="`Webhook ${created.webhook.name}`"
      size="modal-w640"
      @close="closeCreated"
    >
      <Notice kind="warning" class="mb-4">
        The secret is shown this once and cannot be read again. The endpoint checks each delivery
        with it: X-Pkgyard-Signature-256 is sha256= and the HMAC-SHA256 of the body.
      </Notice>
      <div class="flex items-center gap-2">
        <code class="secret">{{ created.secret }}</code>
        <CopyButton :value="created.secret ?? ''" />
      </div>
    </SecretOnceDialog>
  </div>
</template>

<style scoped>
.secret {
  word-break: break-all;
}

.url {
  max-width: 360px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.events {
  display: grid;
  gap: 6px;
  margin-top: 8px;
}
</style>
