<script setup lang="ts">
// The front page: what is happening in the project's repositories as it happens.
import { computed, ref } from 'vue'
import { reposApi } from '../../api/repos'
import type { Repo } from '../../api/types'
import { useLoad } from '../../composables/useLoad'
import { humanSize } from '../../composables/format'
import StatCard from '../../components/StatCard.vue'
import { formatDate, timeAgo } from '../../composables/formatDate'
import { useEventStream, type StreamEvent } from '../../api/eventstream'
import PageHeader from '../../components/PageHeader.vue'
import EmptyState from '../../components/EmptyState.vue'
import { useProjectStore } from '../../stores/project'

const project = useProjectStore()

const allowed = computed(() => !project.hasNoProjects && project.can('repos:read'))

const repos = ref<Repo[]>([])
const { load } = useLoad(async (stale) => {
  if (!allowed.value) return
  const res = (await reposApi.list()).data.repos ?? []
  if (!stale()) repos.value = res
}, 'Failed to load the repositories')

const totals = computed(() => ({
  packages: repos.value.reduce((n, r) => n + r.package_count, 0),
  size: repos.value.reduce((n, r) => n + r.size, 0),
  private: repos.value.filter((r) => r.visibility === 'private').length,
}))

// The live feed, newest first, capped so a busy server does not grow the page forever.
interface Activity {
  key: number
  at: string
  text: string
}
const activity = ref<Activity[]>([])
let counter = 0

// An event in words: what happened, to what, where.
function describe(e: StreamEvent): Activity | null {
  const repo = e.repo || 'a repository'
  const p = e.payload ?? {}
  const pkg = `${p.name ?? ''} ${p.version ?? ''} ${p.arch ?? ''}`.trim()
  const text: Partial<Record<StreamEvent['type'], string>> = {
    'repo.created': `${repo} created`,
    'repo.changed': `${repo} changed`,
    'repo.deleted': `${repo} deleted`,
    'repo.published': `${repo} published ${[p.format, p.dist].filter(Boolean).join(' ')}`.trim(),
    'package.uploaded': `${pkg} uploaded to ${repo}`,
    'package.deleted': `${pkg} deleted from ${repo}`,
  }
  const t = text[e.type]
  if (!t) return null

  return { key: counter++, at: e.at ?? new Date().toISOString(), text: t }
}

useEventStream((e) => {
  if (e.type !== 'system.connected') void load(true)
  const a = describe(e)
  if (!a) return
  activity.value = [a, ...activity.value].slice(0, 50)
})
</script>

<template>
  <div>
    <PageHeader title="Dashboard" />

    <EmptyState
      v-if="project.hasNoProjects"
      title="No project yet"
      text="An administrator adds you to a project, its repositories show here then."
    />

    <EmptyState
      v-else-if="!allowed"
      title="Nothing to show"
      text="Your role in this project does not read repositories."
    />

    <template v-else>
      <div class="stats-grid mb-4">
        <StatCard
          label="Repositories"
          icon="ok"
          :value="String(repos.length)"
          :sub="`${totals.private} private`"
        />
        <StatCard
          label="Packages"
          icon="activity"
          :value="String(totals.packages)"
          sub="in every repository"
        />
        <StatCard
          label="Stored"
          icon="waiting"
          :value="humanSize(totals.size)"
          sub="package files, indexes aside"
        />
      </div>

      <div class="card">
        <div class="card-header">
          <h2>Live activity</h2>
          <span class="text-sm text-muted">as it happens</span>
        </div>
        <div v-if="activity.length === 0" class="card-body text-sm text-muted">Nothing yet.</div>
        <ul v-else class="feed">
          <li v-for="a in activity" :key="a.key" class="feed-item">
            <span class="feed-time" :title="timeAgo(a.at)">{{ formatDate(a.at) }}</span>
            <span class="feed-text" :title="a.text">{{ a.text }}</span>
          </li>
        </ul>
      </div>
    </template>
  </div>
</template>

<style scoped>
.feed {
  margin: 0;
  padding: 4px 0;
  max-height: 360px;
  overflow-y: auto;
  list-style: none;
}

.feed-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 16px;
  font-size: 13px;
}

.feed-item + .feed-item {
  border-top: 1px solid var(--border-primary);
}

.feed-time {
  flex-shrink: 0;
  color: var(--text-muted);
  font-variant-numeric: tabular-nums;
}

.feed-text {
  overflow: hidden;
  color: var(--text-primary);
  white-space: nowrap;
  text-overflow: ellipsis;
}
</style>
