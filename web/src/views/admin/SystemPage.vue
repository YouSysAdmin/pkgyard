<script setup lang="ts">
// About this server: its build, where packages are stored, the replicas and every setting.
import { computed, ref } from 'vue'
import { systemApi } from '../../api/system'
import type { ConfigSetting, SystemInfo } from '../../api/types'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import { humanSize, spanText } from '../../composables/format'
import { useQueryRef } from '../../composables/urlState'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'

const info = ref<SystemInfo | null>(null)
const settings = ref<ConfigSetting[]>([])
const search = useQueryRef('q')
const { busy, act } = useAction()

// Deletes now what the hourly collection would: stored files nothing names, older than the grace.
function collect() {
  let done = ''

  return act(
    'collect',
    async () => {
      const r = (await systemApi.collect()).data
      done = r.deleted
        ? `${r.deleted} files deleted, ${humanSize(r.freed)} freed`
        : `Nothing to delete, files stored in the last ${spanText(r.grace_seconds)} wait for a later collection`
    },
    { success: () => done, error: 'Failed to collect' },
  )
}

const { loading } = useLoad(async () => {
  const [sys, cfg] = await Promise.all([systemApi.get(), systemApi.config()])
  info.value = sys.data
  settings.value = cfg.data.settings
}, 'Failed to load the system information')

// The settings matching the search by key, variable or value, grouped by their section, the key's first part.
const sections = computed(() => {
  const q = search.value.trim().toLowerCase()
  const out: { name: string; settings: ConfigSetting[] }[] = []
  for (const s of settings.value) {
    if (q && ![s.name, s.env, s.value].some((x) => x.toLowerCase().includes(q))) continue
    const name = s.name.split('.')[0]
    if (out.at(-1)?.name !== name) out.push({ name, settings: [] })
    out.at(-1)!.settings.push(s)
  }
  return out
})

// The limits counted in bytes, shown as a size.
const BYTES = new Set(['limits.json_body', 'limits.upload'])

// A Go duration as pkgyard.yaml holds it, 720h or 1h30m, in seconds, null for one that does not read.
function goSeconds(v: string): number | null {
  const units: Record<string, number> = { h: 3600, m: 60, s: 1, ms: 0.001 }
  let total = 0
  const parts = v.match(/(\d+(?:\.\d+)?)(ms|h|m|s)/g)
  if (!parts || parts.join('') !== v) return null
  for (const part of parts) {
    const [, n, unit] = part.match(/(\d+(?:\.\d+)?)(ms|h|m|s)/)!
    total += Number(n) * units[unit!]!
  }

  return total
}

/** A value in words where it reads better, a span as 30 days and a size in MB, '' to show it as written. */
function readable(s: ConfigSetting): string {
  if (s.type === 'duration') {
    const secs = goSeconds(s.value)

    return secs !== null && secs >= 1 ? spanText(secs) : ''
  }

  if (BYTES.has(s.name) && /^\d+$/.test(s.value) && s.value !== '0')
    return humanSize(Number(s.value))

  return ''
}
</script>

<template>
  <div>
    <PageHeader title="System" />

    <LoadingBlock v-if="loading && !info" />
    <EmptyState
      v-else-if="!info"
      title="The system information could not be read"
      text="Reload the page to try again."
    />

    <template v-else>
      <div class="card-grid-2">
        <div class="card">
          <div class="card-header"><h2>Server</h2></div>
          <div class="card-body">
            <dl class="facts">
              <dt>Version</dt>
              <dd>
                <code>{{ info.version }}</code>
              </dd>
              <dt>Public URL</dt>
              <dd>
                <code v-if="info.public_url">{{ info.public_url }}</code>
                <span v-else class="text-muted">not set</span>
              </dd>
              <dt>Package storage</dt>
              <dd>
                <code>{{ info.storage }}</code>
              </dd>
            </dl>
            <div class="flex items-center gap-2 mt-3">
              <button
                class="btn btn-secondary btn-sm"
                :disabled="busy === 'collect'"
                @click="collect"
              >
                Collect garbage now
              </button>
              <span class="text-sm text-muted"
                >Deletes the stored files no package, index, cache or image names any more.</span
              >
            </div>
          </div>
        </div>

        <div class="card wide">
          <div class="card-header">
            <h2>Configuration</h2>
            <input
              v-model="search"
              type="search"
              class="form-input w-search"
              placeholder="Key, variable or value"
            />
          </div>
          <div v-if="sections.length" class="table-wrapper">
            <table>
              <thead>
                <tr>
                  <th>Key</th>
                  <th>Environment variable</th>
                  <th>Value</th>
                </tr>
              </thead>
              <tbody>
                <template v-for="sec in sections" :key="sec.name">
                  <tr class="section-row">
                    <td colspan="3">{{ sec.name }}</td>
                  </tr>
                  <tr v-for="s in sec.settings" :key="s.name">
                    <td>
                      <code>{{ s.name }}</code>
                    </td>
                    <td class="text-sm text-muted code-font">{{ s.env }}</td>
                    <td class="setting-value">
                      <span v-if="s.hidden" class="text-muted">
                        {{ s.set ? 'set, hidden' : 'not set' }}
                      </span>
                      <span v-else-if="s.value !== '' && s.type === 'list'" class="value-list">
                        <code v-for="item in s.value.split(', ')" :key="item">{{ item }}</code>
                      </span>
                      <code v-else-if="s.value !== ''" :title="readable(s) ? s.value : undefined">{{
                        readable(s) || s.value
                      }}</code>
                      <span v-else class="text-muted">not set</span>
                    </td>
                  </tr>
                </template>
              </tbody>
            </table>
          </div>
          <div v-else class="card-body">
            <p class="text-sm text-muted m-0">No setting matches.</p>
          </div>
          <div class="card-body">
            <p class="text-sm text-muted m-0">
              What this server runs with, from pkgyard.yaml, the environment and the defaults.
              Secrets are never shown, a connection string is shown without its password.
            </p>
          </div>
        </div>

        <div class="card wide">
          <div class="card-header"><h2>Read replicas</h2></div>
          <div v-if="info.replicas.length" class="table-wrapper">
            <table>
              <thead>
                <tr>
                  <th>Replica</th>
                  <th>State</th>
                  <th>Lag</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in info.replicas" :key="r.name">
                  <td>
                    <code>{{ r.name }}</code>
                  </td>
                  <td>
                    <StatusBadge :status="r.healthy ? 'in use' : 'left out'" scope="replica" />
                    <div v-if="r.error" class="text-sm text-muted">{{ r.error }}</div>
                  </td>
                  <td class="cell-nowrap">{{ (r.lag / 1e9).toFixed(1) }} s</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-else class="card-body">
            <p class="text-sm text-muted m-0">
              None. Every read goes to the primary. List them in
              <code>database.replica_dsns</code> to read lists and the audit trail from streaming
              replicas.
            </p>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
/* A list setting wraps between its items, never inside one. */
.value-list {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 8px;
}

.section-row td {
  font-weight: 600;
  text-transform: uppercase;
  font-size: 12px;
  letter-spacing: 0.04em;
  color: var(--text-muted);
}

.setting-value {
  word-break: break-all;
}
</style>
