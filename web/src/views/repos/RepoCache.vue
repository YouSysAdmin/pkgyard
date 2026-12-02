<script setup lang="ts">
// What a mirror keeps of its upstream: packages and files named by their digest, kept for good, and the indexes
// asked for again, each with when it was fetched and last asked for, searched by its path. A file dropped is fetched
// again when next asked for.
import { computed } from 'vue'
import { reposApi, type CachedFile } from '../../api/repos'
import type { RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useAction } from '../../composables/useAction'
import { useListPage } from '../../composables/useListPage'
import { useQueryRef } from '../../composables/urlState'
import { formatDate } from '../../composables/formatDate'
import { humanSize, plural } from '../../composables/format'
import EmptyState from '../../components/EmptyState.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import Notice from '../../components/Notice.vue'
import Pagination from '../../components/Pagination.vue'
import ActionMenu from '../../components/ActionMenu.vue'
import CopyButton from '../../components/CopyButton.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const project = useProjectStore()
const { busy, act } = useAction()
const repo = computed(() => props.info.repo)
const canWrite = computed(() => project.can('repos:write'))
const search = useQueryRef('q')
const kind = useQueryRef('kind')

const list = useListPage<CachedFile>({
  size: 50,
  fetch: async (page) => {
    const res = await reposApi.cache(repo.value.id, {
      ...page,
      q: search.value || undefined,
      kind: kind.value || undefined,
    })

    return { items: res.data.files ?? [], total: res.data.total }
  },
  error: 'Failed to load the cache',
  filters: [kind],
  search,
})

// A file's name and the directory it is in, a package read by its name.
function name(f: CachedFile): string {
  return f.path.slice(f.path.lastIndexOf('/') + 1)
}

function dir(f: CachedFile): string {
  const i = f.path.lastIndexOf('/')

  return i < 0 ? '' : f.path.slice(0, i)
}

// A package by the name the server read out of its file name, the file below it, an index kept by its digest by
// the index it is, any other file by its path.
function title(f: CachedFile): string {
  return f.name || f.index || name(f)
}

function detail(f: CachedFile): string {
  return f.name ? name(f) : dir(f)
}

function drop(f: CachedFile) {
  return act(`drop-${f.path}`, () => reposApi.dropCachedFile(repo.value.id, f.path), {
    confirm: {
      title: 'Drop cached file',
      message: `Drop ${name(f)}? It is fetched from the upstream again when next asked for.`,
      confirmText: 'Drop',
      variant: 'danger',
    },
    success: 'Dropped from the cache',
    error: 'Failed to drop the file',
    after: () => {
      emit('changed')
      return list.load(true)
    },
  })
}
</script>

<template>
  <div>
    <Notice kind="info" class="mb-4">
      What the mirror keeps of <span class="code-font">{{ info.upstream?.url }}</span>:
      {{ plural(info.cache?.entries ?? 0, 'file') }}, {{ humanSize(info.cache?.bytes ?? 0) }}.
      Packages and the indexes named by their digest are kept for good, the other indexes asked for
      again. Pinned files are kept whatever eviction says, a refresh or a sync rule keeps them.
      Settings clears the whole cache.
    </Notice>

    <div class="filter-bar">
      <input
        v-model="search"
        type="search"
        class="form-input w-search"
        placeholder="Path or package name"
        aria-label="Path or package name"
      />
      <select v-model="kind" class="form-select w-filter" aria-label="Kind">
        <option value="">Packages and indexes</option>
        <option value="packages">Packages</option>
        <option value="indexes">Indexes</option>
      </select>
    </div>

    <div class="card">
      <LoadingBlock v-if="list.loading.value && list.items.value.length === 0" />
      <EmptyState
        v-else-if="list.items.value.length === 0"
        :text="
          search || kind
            ? 'Nothing cached matches.'
            : 'Nothing cached yet, files come as they are asked for.'
        "
      />
      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>File</th>
              <th>Version</th>
              <th>Kind</th>
              <th class="text-right">Size</th>
              <th>Fetched</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="f in list.items.value" :key="f.path">
              <td>
                <div class="flex items-center gap-2">
                  <span class="code-font">{{ title(f) }}</span>
                  <span
                    v-if="f.pinned"
                    class="badge badge-neutral badge-sm"
                    title="Kept whatever eviction says"
                    >pinned</span
                  >
                </div>
                <div class="text-sm text-muted code-font">{{ detail(f) }}</div>
              </td>
              <td class="code-font cell-nowrap">{{ f.version }}</td>
              <td>{{ f.kind }}</td>
              <td class="text-right text-nowrap">{{ humanSize(f.size) }}</td>
              <td class="text-nowrap">
                {{ formatDate(f.fetched_at) }}
                <div class="text-sm text-muted">asked {{ formatDate(f.last_used_at) }}</div>
              </td>
              <td class="text-right table-actions">
                <ActionMenu>
                  <CopyButton
                    :value="f.path"
                    variant="action-menu-item"
                    label="Copy path"
                    announce="Path copied"
                  />
                  <button
                    v-if="canWrite"
                    class="action-menu-item action-menu-item-danger"
                    :disabled="busy === `drop-${f.path}`"
                    @click="drop(f)"
                  >
                    Drop from the cache
                  </button>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <Pagination :pageable="list.pageable.value" @page="list.goToPage" />
    </div>
  </div>
</template>
