<script setup lang="ts">
// One repository: its packages, how a machine is pointed at it, and its settings, with what waits to be published.
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { reposApi } from '../../api/repos'
import type { RepoFormat, RepoInfo } from '../../api/types'
import { useEventStream } from '../../api/eventstream'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { useQueryRef } from '../../composables/urlState'
import { humanSize, plural } from '../../composables/format'
import { formatLabel } from '../../composables/repoFormats'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import StatusBadge from '../../components/StatusBadge.vue'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'
import RepoPackages from './RepoPackages.vue'
import RepoSetup from './RepoSetup.vue'
import RepoDists from './RepoDists.vue'
import RepoImages from './RepoImages.vue'
import RepoSync from './RepoSync.vue'
import RepoRefresh from './RepoRefresh.vue'
import RepoCache from './RepoCache.vue'
import RepoUpstream from './RepoUpstream.vue'
import RepoSettings from './RepoSettings.vue'

const route = useRoute()
const project = useProjectStore()
const { busy, act } = useAction()
const info = ref<RepoInfo | null>(null)
const tab = useQueryRef('tab', 'packages')

// A gem or OCI repository with an upstream mirrors it, it holds nothing of its own to list.
const mirrorOnly = computed(
  () =>
    (info.value?.repo.type === 'gem' ||
      info.value?.repo.type === 'oci' ||
      info.value?.repo.type === 'system') &&
    !!info.value.upstream,
)
const TABS = computed(() =>
  [
    { id: 'packages', label: 'Packages' },
    { id: 'images', label: 'Images' },
    { id: 'upstream', label: 'Upstream' },
    { id: 'cache', label: 'Cache' },
    { id: 'sync', label: 'Sync' },
    { id: 'refresh', label: 'Refresh' },
    { id: 'dists', label: 'Dists' },
    { id: 'setup', label: 'Set up a machine' },
    { id: 'settings', label: 'Settings' },
  ]
    .filter((t) => t.id !== 'packages' || (!mirrorOnly.value && info.value?.repo.type !== 'oci'))
    .filter((t) => t.id !== 'images' || info.value?.repo.type === 'oci')
    .filter((t) => t.id !== 'sync' || (info.value?.repo.type === 'oci' && !!info.value.upstream))
    .filter(
      (t) => t.id !== 'refresh' || (info.value?.repo.type === 'system' && !!info.value.upstream),
    )
    .filter(
      (t) => t.id !== 'upstream' || (info.value?.repo.type === 'system' && !!info.value.upstream),
    )
    .filter((t) => t.id !== 'cache' || (!!info.value?.upstream && info.value.repo.type !== 'oci'))
    .filter((t) => t.id !== 'dists' || (info.value?.repo.type === 'system' && !mirrorOnly.value)),
)
watch(
  () => info.value?.repo.type,
  (type) => {
    if ((type === 'gem' || type === 'system') && mirrorOnly.value && tab.value === 'packages')
      tab.value = 'cache'
    if (type === 'oci' && tab.value === 'packages') tab.value = 'images'
    if (type && type !== 'oci' && tab.value === 'images') tab.value = 'packages'
  },
)

const { loading, load } = useLoad(
  async (stale) => {
    const res = (await reposApi.get(String(route.params.repo))).data
    if (!stale()) info.value = res
  },
  'Failed to load the repository',
  { watch: () => route.params.repo },
)

useEventStream((e) => {
  if (info.value && e.repo_id === info.value.repo.id) void load(true)
})

// Where a publish request is, its format and dist.
function place(p: { format: RepoFormat; dist: string }): string {
  return [formatLabel(p.format), p.dist].filter(Boolean).join(' ')
}

const failing = computed(() => info.value?.pending.filter((p) => p.last_error) ?? [])
const waiting = computed(() => info.value?.pending.filter((p) => !p.last_error) ?? [])

function publish() {
  if (!info.value) return

  return act('publish', () => reposApi.publish(info.value!.repo.id), {
    success: 'Every index is being built again',
    error: 'Failed to ask for a publish',
    after: () => load(true),
  })
}
</script>

<template>
  <div>
    <LoadingBlock v-if="loading && !info" />
    <EmptyState v-else-if="!info" title="Repository not found" />

    <template v-else>
      <PageHeader>
        <template #title>
          <div>
            <h1>
              {{ info.repo.name }}
              <StatusBadge :status="info.repo.visibility" scope="visibility" class="ml-2" />
            </h1>
            <p class="header-sub">
              <template v-if="info.repo.type === 'npm'">An npm registry of</template
              ><template v-else-if="info.repo.type === 'pypi'">A Python package index of</template
              ><template v-else-if="info.repo.type === 'oci'">A container registry of</template
              ><template v-else-if="mirrorOnly">A mirror of {{ info.upstream?.url }} for</template
              ><template v-else-if="info.repo.type === 'gem'">A private gem source of</template
              ><template v-else-if="info.repo.formats.length"
                >{{ info.repo.formats.map(formatLabel).join(', ') }} packages in</template
              ><template v-else>System packages of</template> {{ info.repo.project
              }}<template v-if="!mirrorOnly"
                >,
                {{ plural(info.repo.package_count, info.repo.type === 'oci' ? 'tag' : 'package') }},
                {{ humanSize(info.repo.size) }}</template
              ><template v-else-if="info.cache?.entries"
                >, {{ plural(info.cache.entries, 'file') }} cached,
                {{ humanSize(info.cache.bytes) }}</template
              >.
              <template v-if="info.repo.description">{{ info.repo.description }}</template>
            </p>
          </div>
        </template>
        <CopyButton :value="info.url" label="Copy address" />
        <a
          v-if="info.repo.browse"
          :href="info.url"
          class="btn btn-secondary"
          target="_blank"
          rel="noopener"
          >Browse files</a
        >
        <button
          v-if="project.can('repos:write') && info.repo.type === 'system' && !mirrorOnly"
          class="btn btn-secondary"
          :disabled="busy === 'publish'"
          @click="publish"
        >
          Publish again
        </button>
      </PageHeader>

      <Notice v-if="failing.length" kind="danger" title="Publishing fails" class="mb-4">
        <div v-for="p in failing" :key="p.format + p.dist">
          <strong>{{ place(p) }}</strong>, {{ plural(p.attempts, 'try', 'tries') }}:
          {{ p.last_error }}
        </div>
      </Notice>
      <Notice v-else-if="waiting.length" kind="info" class="mb-4">
        The index of {{ waiting.map(place).join(', ') }} is being built.
      </Notice>

      <div class="tabs" role="tablist">
        <button
          v-for="t in TABS"
          :key="t.id"
          type="button"
          role="tab"
          class="tab"
          :class="{ active: tab === t.id }"
          :aria-selected="tab === t.id"
          @click="tab = t.id"
        >
          {{ t.label }}
        </button>
      </div>

      <RepoPackages
        v-if="tab === 'packages'"
        :key="info.repo.id"
        :info="info"
        @changed="load(true)"
      />
      <RepoImages v-else-if="tab === 'images'" :info="info" @changed="load(true)" />
      <RepoSync v-else-if="tab === 'sync'" :info="info" @changed="load(true)" />
      <RepoRefresh v-else-if="tab === 'refresh'" :info="info" @changed="load(true)" />
      <RepoUpstream v-else-if="tab === 'upstream'" :info="info" />
      <RepoCache v-else-if="tab === 'cache'" :info="info" @changed="load(true)" />
      <RepoDists v-else-if="tab === 'dists'" :info="info" @changed="load(true)" />
      <RepoSetup v-else-if="tab === 'setup'" :info="info" />
      <RepoSettings
        v-else
        :key="info.repo.id + info.repo.name"
        :info="info"
        @changed="load(true)"
      />
    </template>
  </div>
</template>
