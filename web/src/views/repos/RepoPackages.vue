<script setup lang="ts">
// A repository's packages: narrowed by format, place and name, paged, with an upload that takes files dropped on it,
// of the format chosen.
import { computed, reactive, ref, watch } from 'vue'
import { reposApi } from '../../api/repos'
import { apiErrorMessage } from '../../api/client'
import type { Package, RepoFormat, RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useListPage } from '../../composables/useListPage'
import { useQueryRef } from '../../composables/urlState'
import { useAction } from '../../composables/useAction'
import { useRowLink } from '../../composables/rowLink'
import { formatDate, timeAgo } from '../../composables/formatDate'
import { humanSize } from '../../composables/format'
import { FORMATS, formatInfo, formatLabel } from '../../composables/repoFormats'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import Pagination from '../../components/Pagination.vue'
import FilePick from '../../components/FilePick.vue'
import Notice from '../../components/Notice.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const project = useProjectStore()
const rowLink = useRowLink()
const { act } = useAction()
const repo = computed(() => props.info.repo)
const canUpload = computed(() => project.can('packages:write'))
const canDelete = computed(() => project.can('packages:delete'))

const formatFilter = useQueryRef('format')
const dist = useQueryRef('dist')
const arch = useQueryRef('arch')
const search = useQueryRef('q')
const several = computed(() => repo.value.formats.length > 1)
const inFormat = computed(() =>
  props.info.dists.filter((d) => !formatFilter.value || d.format === formatFilter.value),
)
const dists = computed(() => [...new Set(inFormat.value.map((d) => d.dist))].filter(Boolean))
const arches = computed(() => [...new Set(inFormat.value.map((d) => d.arch))])
const hasDist = computed(() => props.info.dists.some((d) => d.dist))

const list = useListPage<Package>({
  size: 50,
  fetch: async (page) => {
    const res = await reposApi.packages(repo.value.id, {
      ...page,
      format: formatFilter.value || undefined,
      dist: dist.value || undefined,
      arch: arch.value || undefined,
      q: search.value || undefined,
    })

    return { items: res.data.packages ?? [], total: res.data.total }
  },
  error: 'Failed to load the packages',
  filters: [formatFilter, dist, arch],
  search,
  events: (e) => e.repo_id === repo.value.id && e.type.startsWith('package.'),
})

defineExpose({ reload: () => list.load(true) })

function where(p: Package): string {
  return [p.dist, p.component].filter(Boolean).join(' / ') || '-'
}

function remove(p: Package) {
  return act(`delete-${p.id}`, () => reposApi.removePackage(repo.value.id, p.id), {
    confirm: {
      title: 'Delete package',
      message: `Delete ${p.name} ${p.version} (${p.arch}) from ${where(p)}? The index is published again without it.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Package deleted',
    error: 'Failed to delete the package',
    after: () => {
      emit('changed')

      return list.load(true)
    },
  })
}

// The upload: the format and where the files go, and each file's progress and outcome.
const upFormat = ref<RepoFormat>(
  repo.value.formats.find((f) => FORMATS.some((x) => x.value === f)) ?? 'apt',
)
const format = computed(() => formatInfo(upFormat.value))
const upDists = computed(() =>
  [
    ...new Set(props.info.dists.filter((d) => d.format === upFormat.value).map((d) => d.dist)),
  ].filter(Boolean),
)
const target = reactive({
  dist: upDists.value[0] ?? '',
  component: format.value.componentDefault,
})
watch(upFormat, () => {
  target.dist = upDists.value[0] ?? ''
  target.component = format.value.componentDefault
})

interface Upload {
  key: number
  name: string
  progress: number
  state: 'waiting' | 'sending' | 'done' | 'failed'
  message: string
}
const uploads = ref<Upload[]>([])
const dragging = ref(false)
let counter = 0
let queue = Promise.resolve()

function pick(files: FileList | File[]) {
  for (const file of Array.from(files)) {
    const u = reactive<Upload>({
      key: counter++,
      name: file.name,
      progress: 0,
      state: 'waiting',
      message: '',
    })
    uploads.value.unshift(u)
    // One at a time, a dozen large packages at once would only slow each other.
    queue = queue.then(() => send(file, u))
  }
}

async function send(file: File, u: Upload) {
  u.state = 'sending'
  try {
    const res = await reposApi.upload(
      repo.value.id,
      file,
      {
        format: upFormat.value,
        dist: format.value.dist ? target.dist : undefined,
        component: format.value.component ? target.component : undefined,
      },
      (f) => (u.progress = f),
    )
    const p = res.data.package
    u.state = 'done'
    u.message = `${p.name} ${p.version} ${p.arch}`
    emit('changed')
    await list.load(true)
  } catch (e) {
    u.state = 'failed'
    u.message = apiErrorMessage(e, 'Upload failed')
  }
}

function drop(e: DragEvent) {
  dragging.value = false
  if (e.dataTransfer?.files.length) pick(e.dataTransfer.files)
}

const uploadReady = computed(() => !format.value.dist || target.dist.trim() !== '')
</script>

<template>
  <div>
    <Notice v-if="repo.type === 'npm'" kind="info" class="mb-4">
      Packages come with <span class="code-font">npm publish</span>, from a machine set up as the
      Set up a machine tab says, with a write token.
    </Notice>
    <Notice v-if="repo.type === 'gem'" kind="info" class="mb-4">
      Gems come with <span class="code-font">gem push</span>, a write token as the API key, as the
      Set up a machine tab says.
    </Notice>
    <Notice v-if="repo.type === 'pypi'" kind="info" class="mb-4">
      Files come with <span class="code-font">twine upload</span>, a write token as the password, as
      the Set up a machine tab says.
    </Notice>
    <div v-if="canUpload && repo.type === 'system'" class="card mb-4">
      <div class="card-header"><h2>Upload</h2></div>
      <div class="card-body">
        <div class="form-row mb-3">
          <div class="form-group">
            <label class="form-label" for="up-format">Format</label>
            <select id="up-format" v-model="upFormat" class="form-select">
              <option v-for="f in FORMATS" :key="f.value" :value="f.value">{{ f.label }}</option>
            </select>
          </div>
          <div v-if="format.dist" class="form-group">
            <label class="form-label" for="up-dist">{{ format.dist }}</label>
            <input
              id="up-dist"
              v-model.trim="target.dist"
              class="form-input"
              :placeholder="format.distExample"
              list="up-dists"
            />
            <datalist id="up-dists">
              <option v-for="d in upDists" :key="d" :value="d" />
            </datalist>
          </div>
          <div v-if="format.component" class="form-group">
            <label class="form-label" for="up-component">{{ format.component }}</label>
            <input
              id="up-component"
              v-model.trim="target.component"
              class="form-input"
              :placeholder="format.componentDefault"
            />
          </div>
        </div>

        <div
          class="drop-zone"
          :class="{ dragging, disabled: !uploadReady }"
          @dragover.prevent="dragging = uploadReady"
          @dragleave="dragging = false"
          @drop.prevent="uploadReady && drop($event)"
        >
          <p class="m-0 text-sm text-muted">
            <template v-if="uploadReady"> Drop {{ format.accept }} files here, or </template>
            <template v-else
              >Name the {{ format.dist.toLowerCase() }} first, then drop files or</template
            >
          </p>
          <FilePick
            id="up-files"
            :accept="format.accept"
            multiple
            label="Choose files"
            again="Choose more"
            @pick="uploadReady && pick($event)"
          />
        </div>

        <ul v-if="uploads.length" class="uploads">
          <li v-for="u in uploads" :key="u.key" class="upload">
            <span class="upload-name">{{ u.name }}</span>
            <span v-if="u.state === 'sending'" class="text-sm text-muted"
              >{{ Math.round(u.progress * 100) }}%</span
            >
            <span v-else-if="u.state === 'waiting'" class="text-sm text-muted">waiting</span>
            <span v-else-if="u.state === 'done'" class="text-sm text-success">{{ u.message }}</span>
            <span v-else class="text-sm text-danger">{{ u.message }}</span>
          </li>
        </ul>
      </div>
    </div>

    <div class="filter-bar">
      <input
        v-model="search"
        type="search"
        class="form-input w-search"
        placeholder="Package name"
        aria-label="Package name"
      />
      <select
        v-if="several"
        v-model="formatFilter"
        class="form-select w-filter"
        aria-label="Format"
      >
        <option value="">Every format</option>
        <option v-for="f in repo.formats" :key="f" :value="f">{{ formatLabel(f) }}</option>
      </select>
      <select v-if="dists.length > 1" v-model="dist" class="form-select w-filter" aria-label="Dist">
        <option value="">Every dist</option>
        <option v-for="d in dists" :key="d" :value="d">{{ d }}</option>
      </select>
      <select
        v-if="arches.length > 1"
        v-model="arch"
        class="form-select w-filter"
        aria-label="Architecture"
      >
        <option value="">Every architecture</option>
        <option v-for="a in arches" :key="a" :value="a">{{ a }}</option>
      </select>
    </div>

    <div class="card">
      <LoadingBlock v-if="list.loading.value && list.items.value.length === 0" />
      <EmptyState
        v-else-if="list.items.value.length === 0"
        :text="search || formatFilter || dist || arch ? 'No package matches.' : 'No packages yet.'"
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Version</th>
              <th>Arch</th>
              <th v-if="several">Format</th>
              <th v-if="hasDist">Dist</th>
              <th class="text-right">Size</th>
              <th>Uploaded</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="p in list.items.value"
              :key="p.id"
              class="row-clickable"
              @click="rowLink($event, `/repos/${repo.id}/packages/${p.id}`)"
              @auxclick="rowLink($event, `/repos/${repo.id}/packages/${p.id}`)"
            >
              <td class="cell-title">
                <router-link :to="`/repos/${repo.id}/packages/${p.id}`" class="row-link">{{
                  p.name
                }}</router-link>
                <div v-if="p.summary" class="text-sm text-muted summary">{{ p.summary }}</div>
              </td>
              <td class="code-font cell-nowrap">{{ p.version }}</td>
              <td>{{ p.arch }}</td>
              <td v-if="several">{{ formatLabel(p.format) }}</td>
              <td v-if="hasDist">{{ where(p) }}</td>
              <td class="text-right cell-nowrap">{{ humanSize(p.size) }}</td>
              <td
                class="cell-nowrap"
                :title="`${formatDate(p.created_at)}${p.uploaded_by ? ` by ${p.uploaded_by}` : ''}`"
              >
                {{ timeAgo(p.created_at) }}
              </td>
              <td class="text-right table-actions">
                <ActionMenu>
                  <a class="action-menu-item" :href="reposApi.fileURL(repo.id, p.id)" download
                    >Download</a
                  >
                  <button
                    v-if="canDelete"
                    class="action-menu-item action-menu-item-danger"
                    @click="remove(p)"
                  >
                    Delete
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

<style scoped>
.drop-zone {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 12px;
  padding: 28px 16px;
  border: 1px dashed var(--border-primary);
  border-radius: var(--radius);
  background: var(--bg-secondary);
  transition:
    border-color var(--transition),
    background var(--transition);
}

.drop-zone.dragging {
  border-color: var(--text-primary);
  background: var(--bg-hover);
}

.drop-zone.disabled {
  opacity: 0.7;
}

.uploads {
  margin: 12px 0 0;
  padding: 0;
  list-style: none;
}

.upload {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 0;
  font-size: 13px;
}

.upload + .upload {
  border-top: 1px solid var(--border-primary);
}

.upload-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.summary {
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
