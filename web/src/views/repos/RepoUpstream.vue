<script setup lang="ts">
// What an OS mirror's upstream offers, read out of the indexes the mirror keeps, each package with
// its version and whether the mirror keeps it already. Nothing is fetched for this list.
import { computed } from 'vue'
import { reposApi, type UpstreamPackage } from '../../api/repos'
import type { RepoInfo } from '../../api/types'
import { useListPage } from '../../composables/useListPage'
import { useQueryRef } from '../../composables/urlState'
import { humanSize } from '../../composables/format'
import EmptyState from '../../components/EmptyState.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import Notice from '../../components/Notice.vue'
import Pagination from '../../components/Pagination.vue'

const props = defineProps<{ info: RepoInfo }>()

const repo = computed(() => props.info.repo)
const search = useQueryRef('q')
const cached = useQueryRef('cached')

const list = useListPage<UpstreamPackage>({
  size: 50,
  fetch: async (page) => {
    const res = await reposApi.upstreamPackages(repo.value.id, {
      ...page,
      q: search.value || undefined,
      cached: cached.value || undefined,
    })

    return { items: res.data.packages ?? [], total: res.data.total }
  },
  error: 'Failed to load the upstream packages',
  filters: [cached],
  search,
})
</script>

<template>
  <div>
    <Notice kind="info" class="mb-4">
      What <span class="code-font">{{ info.upstream?.url }}</span> offers, by the indexes the mirror
      keeps. A package is cached once a machine installs it through the mirror. A target the Refresh
      tab keeps fresh is listed without a machine asking first.
    </Notice>

    <div class="filter-bar">
      <input
        v-model="search"
        type="search"
        class="form-input w-search"
        placeholder="Package name"
        aria-label="Package name"
      />
      <select v-model="cached" class="form-select w-filter" aria-label="Cached">
        <option value="">Cached or not</option>
        <option value="true">Cached</option>
        <option value="false">Not cached</option>
      </select>
    </div>

    <div class="card">
      <LoadingBlock v-if="list.loading.value && list.items.value.length === 0" />
      <EmptyState
        v-else-if="list.items.value.length === 0"
        :text="
          search || cached
            ? 'No package matches.'
            : 'No index of the upstream kept yet, it comes with the first update of a machine or a refresh.'
        "
      />
      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Package</th>
              <th>Version</th>
              <th>Arch</th>
              <th class="text-right">Size</th>
              <th>Cached</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in list.items.value" :key="p.target + p.path">
              <td>
                <span class="code-font">{{ p.name }}</span>
                <div class="text-sm text-muted code-font">{{ p.target }}</div>
              </td>
              <td class="code-font cell-nowrap">{{ p.version }}</td>
              <td class="code-font">{{ p.arch }}</td>
              <td class="text-right text-nowrap">{{ p.size ? humanSize(p.size) : '' }}</td>
              <td>
                <span v-if="p.cached" class="badge badge-success badge-sm">cached</span>
                <span v-else class="text-muted">no</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <Pagination :pageable="list.pageable.value" @page="list.goToPage" />
    </div>
  </div>
</template>
