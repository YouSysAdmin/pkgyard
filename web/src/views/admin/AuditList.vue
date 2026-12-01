<script setup lang="ts">
// Who did what, when, and how it ended: every write through the console, the CLI or the API,
// newest first, as a sentence. The request behind it is in the detail.
import { onMounted, ref } from 'vue'
import { prettyJSON } from '../../composables/format'
import { useListPage } from '../../composables/useListPage'
import { useQueryRef } from '../../composables/urlState'
import { auditApi } from '../../api/audit'
import { usersApi } from '../../api/users'
import { projectsApi } from '../../api/projects'
import type { AuditEntry, Project, User } from '../../api/types'
import { formatDate } from '../../composables/formatDate'
import PageHeader from '../../components/PageHeader.vue'
import ProjectName from '../../components/ProjectName.vue'
import Pagination from '../../components/Pagination.vue'
import RefreshControl from '../../components/RefreshControl.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import BaseModal from '../../components/BaseModal.vue'

const PAGE = 50

const users = ref<User[]>([])
const projects = ref<Project[]>([])
const userId = useQueryRef('user')
const projectId = useQueryRef('project')
const action = useQueryRef('action')
const result = useQueryRef('outcome')
const open = ref<AuditEntry | null>(null)

const {
  loading,
  items: entries,
  pageable,
  goToPage,
  refresher,
} = useListPage<AuditEntry>({
  size: PAGE,
  fetch: async (page) => {
    const res = await auditApi.list({
      user_id: userId.value || undefined,
      project: projectId.value || undefined,
      action: action.value || undefined,
      outcome: result.value || undefined,
      ...page,
    })

    return { items: res.data.entries ?? [], total: res.data.total }
  },
  error: 'Failed to load the audit trail',
  filters: [userId, projectId, action, result],
  refresh: { storageKey: 'pkgyard_audit_auto', autoDefault: true },
})

async function loadUsers() {
  try {
    users.value = (await usersApi.list()).data.users ?? []
  } catch {
    // The filter degrades to the emails in the rows.
  }
}

async function loadProjects() {
  try {
    projects.value = (await projectsApi.list()).data.projects ?? []
  } catch {
    // The filter degrades to the names in the rows.
  }
}

onMounted(() => {
  loadUsers()
  loadProjects()
})

// The outcomes the badge knows. An entry from before outcomes were recorded is judged by its status.
const OUTCOMES = ['ok', 'refused', 'rejected', 'failed']

function what(e: AuditEntry): string {
  return e.summary || e.action
}

function resultOf(e: AuditEntry): string {
  if (OUTCOMES.includes(e.outcome)) return e.outcome
  if (e.status >= 500) return 'failed'
  if (e.status >= 400) return 'rejected'

  return 'ok'
}

/** What the badge says, an ok request is done. */
function resultLabel(e: AuditEntry): string {
  const r = resultOf(e)

  return r === 'ok' ? 'done' : r
}
</script>

<template>
  <div>
    <PageHeader title="Audit">
      <RefreshControl :refresher="refresher" />
    </PageHeader>

    <div class="filter-bar">
      <select v-model="userId" class="form-select w-filter" aria-label="Who">
        <option value="">Anyone</option>
        <option v-for="u in users" :key="u.id" :value="u.id">{{ u.email }}</option>
      </select>
      <select v-model="projectId" class="form-select w-filter" aria-label="Project">
        <option value="">Any project</option>
        <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
      </select>
      <input
        v-model.lazy="action"
        class="form-input search-what"
        type="search"
        placeholder="What, e.g. web-1 or deleted"
        aria-label="What"
      />
      <select v-model="result" class="form-select w-filter" aria-label="Result">
        <option value="">Any result</option>
        <option value="ok">Done</option>
        <option value="refused">Refused</option>
        <option value="rejected">Rejected</option>
        <option value="failed">Failed</option>
      </select>
    </div>

    <div class="card">
      <LoadingBlock v-if="loading && entries.length === 0" />
      <EmptyState
        v-else-if="entries.length === 0"
        title="Nothing recorded"
        text="Every change made through the console, the CLI or the API lands here."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>When</th>
              <th>Who</th>
              <th>Project</th>
              <th>What</th>
              <th>Result</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="e in entries"
              :key="e.id"
              class="row-clickable"
              tabindex="0"
              @click="open = e"
              @keydown.enter.self="open = e"
            >
              <td class="cell-nowrap">{{ formatDate(e.at) }}</td>
              <td class="cell-title cell-nowrap">{{ e.user_email || '-' }}</td>
              <td class="cell-nowrap">
                <ProjectName :id="e.project_id" :name="e.project" none="-" />
              </td>
              <td>{{ what(e) }}</td>
              <td>
                <StatusBadge
                  :status="resultOf(e)"
                  scope="audit"
                  :label="resultLabel(e)"
                  :title="e.error || undefined"
                />
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <Pagination :pageable="pageable" @page="goToPage" />
    </div>

    <BaseModal v-if="open" :title="what(open)" @close="open = null">
      <dl class="facts">
        <dt>Who</dt>
        <dd>{{ open.user_email || '-' }}</dd>
        <dt>Project</dt>
        <dd><ProjectName :id="open.project_id" :name="open.project" none="none named" /></dd>
        <dt>When</dt>
        <dd>{{ formatDate(open.at) }}</dd>
        <dt>From</dt>
        <dd>{{ open.remote_addr || '-' }}</dd>
        <dt>Result</dt>
        <dd>
          <StatusBadge :status="resultOf(open)" scope="audit" :label="resultLabel(open)" />
          <span v-if="open.error" class="ml-2">{{ open.error }}</span>
        </dd>
      </dl>
      <h3 class="mt-3">The request behind it</h3>
      <p class="text-sm text-muted">
        <code>{{ open.method }} {{ open.path }}</code
        >, answered {{ open.status }}
      </p>
      <pre class="code-block">{{ prettyJSON(open.detail) }}</pre>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="open = null">Close</button>
      </template>
    </BaseModal>
  </div>
</template>

<style scoped>
/* Wide enough for the placeholder, which says what to type. */
.search-what {
  width: 260px;
}
</style>
