<script setup lang="ts">
// One package: where it is, its digests, who uploaded it and what its format read from it.
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { reposApi } from '../../api/repos'
import type { Package } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { formatDate } from '../../composables/formatDate'
import { humanSize, prettyJSON } from '../../composables/format'
import { formatLabel } from '../../composables/repoFormats'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import CopyButton from '../../components/CopyButton.vue'
import DangerFooter from '../../components/DangerFooter.vue'

const route = useRoute()
const router = useRouter()
const project = useProjectStore()
const { act } = useAction()
const pkg = ref<Package | null>(null)
const repoID = computed(() => String(route.params.repo))

const { loading } = useLoad(
  async (stale) => {
    const res = (await reposApi.getPackage(repoID.value, String(route.params.id))).data.package
    if (!stale()) pkg.value = res
  },
  'Failed to load the package',
  { watch: () => route.params.id },
)

// A deb carries its control paragraph as written, every other format what it read, shown as JSON.
const control = computed(() => {
  const c = pkg.value?.fields?.control

  return typeof c === 'string' ? c : ''
})
const fields = computed(() => {
  const f = { ...(pkg.value?.fields ?? {}) }
  delete f.control
  // A signature is bytes, not something to read.
  delete f.detached_sig

  return Object.keys(f).length ? prettyJSON(f) : ''
})

const digests = computed(() =>
  pkg.value
    ? [
        { label: 'SHA-256', value: pkg.value.sha256 },
        { label: 'SHA-512', value: pkg.value.sha512 },
        { label: 'SHA-1', value: pkg.value.sha1 },
        { label: 'MD5', value: pkg.value.md5 },
      ]
    : [],
)

function remove() {
  const p = pkg.value
  if (!p) return

  return act('delete', () => reposApi.removePackage(repoID.value, p.id), {
    confirm: {
      title: 'Delete package',
      message: `Delete ${p.name} ${p.version} (${p.arch})? The index is published again without it.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Package deleted',
    error: 'Failed to delete the package',
    after: () => router.push(`/repos/${repoID.value}`),
  })
}
</script>

<template>
  <div>
    <LoadingBlock v-if="loading && !pkg" />
    <EmptyState v-else-if="!pkg" title="Package not found" />

    <template v-else>
      <PageHeader>
        <template #title>
          <div>
            <h1>
              {{ pkg.name }} <span class="text-muted code-font version">{{ pkg.version }}</span>
            </h1>
            <p v-if="pkg.summary" class="header-sub">{{ pkg.summary }}</p>
          </div>
        </template>
        <router-link class="btn btn-secondary" :to="`/repos/${repoID}`">Repository</router-link>
        <a class="btn btn-secondary" :href="reposApi.fileURL(repoID, pkg.id)" download>Download</a>
      </PageHeader>

      <div class="card">
        <div class="card-header"><h2>Package</h2></div>
        <div class="card-body">
          <dl class="facts">
            <dt>Format</dt>
            <dd>{{ formatLabel(pkg.format) }}</dd>
            <dt>Architecture</dt>
            <dd>{{ pkg.arch }}</dd>
            <template v-if="pkg.dist">
              <dt>Dist</dt>
              <dd>
                {{ pkg.dist }}<template v-if="pkg.component"> / {{ pkg.component }}</template>
              </dd>
            </template>
            <dt>Size</dt>
            <dd>{{ humanSize(pkg.size) }}</dd>
            <dt>Path</dt>
            <dd class="code-font break">{{ pkg.format }}/{{ pkg.path }}</dd>
            <dt>Uploaded</dt>
            <dd>
              {{ formatDate(pkg.created_at) }}
              <span v-if="pkg.uploaded_by" class="text-muted">by {{ pkg.uploaded_by }}</span>
            </dd>
          </dl>
        </div>
      </div>

      <div class="card mt-4">
        <div class="card-header"><h2>Digests</h2></div>
        <div class="card-body">
          <dl class="facts">
            <template v-for="d in digests" :key="d.label">
              <dt>{{ d.label }}</dt>
              <dd class="flex items-center gap-2">
                <code class="break">{{ d.value }}</code>
                <CopyButton :value="d.value" />
              </dd>
            </template>
          </dl>
        </div>
      </div>

      <div v-if="control" class="card mt-4">
        <div class="card-header"><h2>Control</h2></div>
        <pre class="code-block m-0 raw">{{ control }}</pre>
      </div>

      <div v-if="fields" class="card mt-4">
        <div class="card-header"><h2>Metadata</h2></div>
        <pre class="code-block m-0 raw">{{ fields }}</pre>
      </div>

      <DangerFooter
        text="Deleting the package takes it out of the repository and its index."
        label="Delete package"
        :allowed="project.can('packages:delete')"
        @remove="remove"
      />
    </template>
  </div>
</template>

<style scoped>
.version {
  font-size: 0.7em;
  font-weight: 400;
}

.break {
  word-break: break-all;
}

.raw {
  max-height: 480px;
  overflow: auto;
  border: 0;
  border-radius: 0 0 var(--radius) var(--radius);
}
</style>
