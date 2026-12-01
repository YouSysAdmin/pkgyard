<script setup lang="ts">
// One webhook: its settings, its secret made again, a test delivery, and what was delivered with how it went.
import { computed, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { webhooksApi, type WebhookInfo } from '../../api/webhooks'
import { reposApi } from '../../api/repos'
import type { Repo, WebhookDelivery } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { useAutoRefresh } from '../../composables/useAutoRefresh'
import { formatDate, timeAgo } from '../../composables/formatDate'
import { prettyJSON } from '../../composables/format'
import { EVENT_LABELS } from '../../composables/webhookEvents'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import FormField from '../../components/FormField.vue'
import ProxySelect from '../../components/ProxySelect.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import BaseModal from '../../components/BaseModal.vue'
import SecretOnceDialog from '../../components/SecretOnceDialog.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'
import RefreshControl from '../../components/RefreshControl.vue'
import DangerFooter from '../../components/DangerFooter.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const route = useRoute()
const router = useRouter()
const project = useProjectStore()
const { busy, act } = useAction()
const canWrite = computed(() => project.can('webhooks:write'))

const info = ref<WebhookInfo | null>(null)
const events = ref<string[]>([])
const repos = ref<Repo[]>([])
const secret = ref('')

const form = reactive({
  name: '',
  url: '',
  repo: '',
  all: true,
  events: [] as string[],
  active: true,
  proxy: '',
})

function fill(i: WebhookInfo) {
  const w = i.webhook
  Object.assign(form, {
    name: w.name,
    url: w.url,
    repo: w.repo ?? '',
    all: w.events.length === 0,
    events: [...w.events],
    active: w.active,
    proxy: w.proxy ?? '',
  })
}

const { loading, load } = useLoad(
  async (stale) => {
    const [res, list] = await Promise.all([
      webhooksApi.get(String(route.params.webhook)),
      events.value.length ? null : webhooksApi.list(),
    ])
    if (stale()) return
    const first = !info.value
    info.value = res.data
    if (list) events.value = list.data.events ?? []
    if (first) fill(res.data)
  },
  'Failed to load the webhook',
  { watch: () => route.params.webhook },
)

watch(
  () => canWrite.value,
  async (can) => {
    if (!can) return
    try {
      repos.value = (await reposApi.list()).data.repos ?? []
    } catch {
      repos.value = []
    }
  },
  { immediate: true },
)

// Polled while a delivery waits, so a try shows how it went without a reload.
const pending = computed(() => info.value?.deliveries.some((d) => d.state === 'pending') ?? false)
const refresher = useAutoRefresh(() => load(true), {
  intervalMs: 5000,
  storageKey: 'pkgyard.webhook.auto',
  autoDefault: true,
  pauseWhen: () => !pending.value,
})

const name = computed(() => info.value?.webhook.name ?? '')
const id = computed(() => info.value?.webhook.id ?? '')

function save() {
  return act(
    'save',
    async () => {
      const res = await webhooksApi.update(id.value, {
        name: form.name,
        url: form.url,
        repo: form.repo,
        events: form.all ? [] : form.events,
        active: form.active,
        proxy: form.proxy || 'direct',
      })
      info.value = res.data
      // A page opened by the old name follows the webhook by its id.
      if (route.params.webhook !== res.data.webhook.id) {
        await router.replace({ params: { webhook: res.data.webhook.id } })
      }
    },
    { success: 'Webhook saved', error: 'Failed to save the webhook' },
  )
}

function rotate() {
  return act(
    'rotate',
    async () => {
      const res = await webhooksApi.update(id.value, { rotate_secret: true })
      secret.value = res.data.secret ?? ''
    },
    {
      confirm: {
        title: 'Make a new secret',
        message:
          'Deliveries are signed with the new secret from now on, the endpoint has to check them with it.',
        confirmText: 'Make a new secret',
      },
      error: 'Failed to make a new secret',
    },
  )
}

function ping() {
  return act('ping', () => webhooksApi.ping(id.value), {
    success: 'A test delivery is on its way',
    error: 'Failed to send a test delivery',
    after: () => load(true),
  })
}

function again(d: WebhookDelivery) {
  return act(`again-${d.id}`, () => webhooksApi.redeliver(id.value, d.id), {
    success: 'Sent again, with the same event id',
    error: 'Failed to send the delivery again',
    after: () => load(true),
  })
}

function remove() {
  return act('delete', () => webhooksApi.remove(id.value), {
    confirm: {
      title: 'Delete webhook',
      message: `Delete ${name.value} with its deliveries? Its endpoint is told of nothing from now on.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Webhook deleted',
    error: 'Failed to delete the webhook',
    after: () => router.push('/webhooks'),
  })
}

// A delivery opened to read the body it posts.
const shown = ref<{ delivery: WebhookDelivery; payload: string } | null>(null)
async function show(d: WebhookDelivery) {
  const res = (await webhooksApi.delivery(id.value, d.id)).data
  shown.value = { delivery: res.delivery, payload: prettyJSON(res.payload) }
}

function outcome(d: WebhookDelivery): string {
  if (d.state === 'pending' && d.attempts > 0) return `next try ${timeAgo(d.next_attempt_at)}`
  if (d.state === 'pending') return 'waiting for its first try'

  return d.last_error || `${d.response_status} in ${d.duration_ms} ms`
}
</script>

<template>
  <div>
    <LoadingBlock v-if="loading && !info" />
    <EmptyState v-else-if="!info" title="Webhook not found" />

    <template v-else>
      <PageHeader>
        <template #title>
          <div>
            <h1>
              {{ info.webhook.name }}
              <StatusBadge
                :status="info.webhook.active ? 'on' : 'off'"
                scope="factor"
                class="ml-2"
              />
            </h1>
            <p class="header-sub code-font">{{ info.webhook.url }}</p>
          </div>
        </template>
        <button v-if="canWrite" class="btn btn-secondary" :disabled="busy === 'ping'" @click="ping">
          Send a test
        </button>
      </PageHeader>

      <form class="card mb-4" @submit.prevent="save">
        <div class="card-header"><h2>Settings</h2></div>
        <div class="card-body">
          <div class="form-row">
            <FormField label="Name" for="wd-name" field="name">
              <input
                id="wd-name"
                v-model.trim="form.name"
                class="form-input"
                pattern="[a-z][a-z0-9_\-]*"
                :disabled="!canWrite"
                required
              />
            </FormField>
            <FormField label="Repository" for="wd-repo" field="repo">
              <select id="wd-repo" v-model="form.repo" class="form-select" :disabled="!canWrite">
                <option value="">Every repository of the project</option>
                <option v-if="form.repo && !repos.length" :value="form.repo">
                  {{ form.repo }}
                </option>
                <option v-for="r in repos" :key="r.id" :value="r.name">{{ r.name }}</option>
              </select>
            </FormField>
          </div>
          <FormField label="URL" for="wd-url" field="url">
            <input
              id="wd-url"
              v-model.trim="form.url"
              type="url"
              class="form-input code-font"
              :disabled="!canWrite"
              required
            />
          </FormField>
          <ProxySelect
            id="wd-proxy"
            v-model="form.proxy"
            :disabled="!canWrite"
            hint="The proxy of the server deliveries go out through, or none."
          />
          <FormField label="Events" field="events">
            <label class="checkbox-label">
              <input v-model="form.all" type="checkbox" :disabled="!canWrite" />
              <span>Every event, those added later too</span>
            </label>
            <div v-if="!form.all" class="events">
              <label v-for="e in events" :key="e" class="checkbox-label">
                <input v-model="form.events" type="checkbox" :value="e" :disabled="!canWrite" />
                <span
                  ><span class="code-font">{{ e }}</span>
                  <span class="text-muted">{{ EVENT_LABELS[e] }}</span></span
                >
              </label>
            </div>
          </FormField>
          <label class="checkbox-label">
            <input v-model="form.active" type="checkbox" :disabled="!canWrite" />
            <span>Active, off sends nothing and fails what waits</span>
          </label>
        </div>
        <div v-if="canWrite" class="card-body pt-0 flex gap-2">
          <button type="submit" class="btn btn-primary" :disabled="busy === 'save'">
            {{ busy === 'save' ? 'Saving...' : 'Save' }}
          </button>
          <button
            type="button"
            class="btn btn-secondary"
            :disabled="busy === 'rotate'"
            @click="rotate"
          >
            Make a new secret
          </button>
        </div>
      </form>

      <div class="card">
        <div class="card-header">
          <h2>Deliveries</h2>
          <RefreshControl :refresher="refresher" />
        </div>
        <div v-if="info.deliveries.length === 0" class="card-body text-sm text-muted">
          None yet. Send a test to try the address and the secret.
        </div>
        <div v-else class="table-wrapper">
          <table>
            <thead>
              <tr>
                <th>When</th>
                <th>Event</th>
                <th>State</th>
                <th class="text-right">Tries</th>
                <th>Outcome</th>
                <th class="text-right"></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="d in info.deliveries" :key="d.id">
                <td class="cell-nowrap" :title="formatDate(d.created_at)">
                  {{ timeAgo(d.created_at) }}
                </td>
                <td class="code-font" :title="EVENT_LABELS[d.event]">{{ d.event }}</td>
                <td><StatusBadge :status="d.state" scope="delivery" /></td>
                <td class="text-right">{{ d.attempts }}</td>
                <td class="text-sm outcome" :title="d.last_error">{{ outcome(d) }}</td>
                <td class="text-right table-actions">
                  <ActionMenu>
                    <button class="action-menu-item" @click="show(d)">Body</button>
                    <button
                      v-if="canWrite"
                      class="action-menu-item"
                      :disabled="busy === `again-${d.id}`"
                      @click="again(d)"
                    >
                      Send again
                    </button>
                  </ActionMenu>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <DangerFooter
        text="Deleting the webhook deletes its deliveries. Its endpoint is told of nothing after."
        label="Delete webhook"
        :allowed="project.can('webhooks:delete')"
        @remove="remove"
      />
    </template>

    <BaseModal
      v-if="shown"
      :title="`${shown.delivery.event} delivery`"
      size="modal-w640"
      @close="shown = null"
    >
      <p class="text-sm text-muted mt-0">
        Event {{ shown.delivery.event_id }}, delivery {{ shown.delivery.id }}. Posted with
        X-Pkgyard-Event, X-Pkgyard-Delivery and X-Pkgyard-Signature-256.
      </p>
      <div class="flex justify-end mb-2"><CopyButton :value="shown.payload" /></div>
      <pre class="code-block m-0 payload">{{ shown.payload }}</pre>
    </BaseModal>

    <SecretOnceDialog v-if="secret" title="New secret" size="modal-w640" @close="secret = ''">
      <Notice kind="warning" class="mb-4">
        The secret is shown this once. Deliveries are signed with it from now on.
      </Notice>
      <div class="flex items-center gap-2">
        <code class="secret">{{ secret }}</code>
        <CopyButton :value="secret" />
      </div>
    </SecretOnceDialog>
  </div>
</template>

<style scoped>
.events {
  display: grid;
  gap: 6px;
  margin-top: 8px;
}

.outcome {
  max-width: 320px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.payload {
  max-height: 420px;
  overflow: auto;
}

.secret {
  word-break: break-all;
}
</style>
