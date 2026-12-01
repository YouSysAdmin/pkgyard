<script setup lang="ts">
// The project's repositories, and a new one.
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { reposApi } from '../../api/repos'
import { keysApi } from '../../api/keys'
import type { Repo, RepoType, SigningKey, Visibility } from '../../api/types'
import { useEventStream } from '../../api/eventstream'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import { useLoad } from '../../composables/useLoad'
import { useRowLink } from '../../composables/rowLink'
import { formatDate } from '../../composables/formatDate'
import { humanSize } from '../../composables/format'
import { CREDENTIALS_HINT, formatLabel, takeCredentials } from '../../composables/repoFormats'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import ProxySelect from '../../components/ProxySelect.vue'
import StatusBadge from '../../components/StatusBadge.vue'

const project = useProjectStore()
const router = useRouter()
const rowLink = useRowLink()

const repos = ref<Repo[]>([])
const keys = ref<SigningKey[]>([])
const canWrite = computed(() => project.can('repos:write'))
const showProject = computed(() => !project.current)

const { loading, load } = useLoad(async (stale) => {
  const res = (await reposApi.list()).data.repos ?? []
  if (!stale()) repos.value = res
}, 'Failed to load the repositories')

useEventStream((e) => {
  if (e.type.startsWith('repo.') || e.type.startsWith('package.')) void load(true)
})

const { form, open, submit, busy } = useFormDialog<{
  name: string
  type: RepoType
  upstream: string
  private: string
  proxy: string
  mirror: string
  username: string
  password: string
  visibility: Visibility
  description: string
  signingKey: string
}>()

async function create() {
  open({
    name: '',
    type: 'system',
    upstream: '',
    private: '',
    proxy: '',
    mirror: '',
    username: '',
    password: '',
    visibility: 'private',
    description: '',
    signingKey: '',
  })
  if (project.can('keys:read')) {
    try {
      keys.value = (await keysApi.list()).data.keys ?? []
    } catch {
      // Without the list the default key is taken, which is what most want anyway.
      keys.value = []
    }
  }
}

// What each type is, for the dialog.
const TYPE_HINTS: Record<RepoType, string> = {
  system:
    'apt, rpm, pacman and apk packages of the same software side by side, signed with a key of the project.',
  npm: 'An npm registry: packages published with npm publish, and with an upstream every other package from it.',
  gem: 'A RubyGems source: with an upstream a mirror of it for Bundler, without one the gems pushed to it.',
  pypi: 'A Python package index: files uploaded with twine, and with an upstream every other project from it.',
  oci: 'Container images and OCI artifacts pushed with docker, podman, crane, oras or helm, any path inside the repository.',
}

const TYPE_LABELS: Record<RepoType, string> = {
  system: 'System packages',
  npm: 'npm registry',
  gem: 'RubyGems source',
  pypi: 'Python package index',
  oci: 'Container registry (OCI)',
}

// What the upstream is to each type, for the dialog.
const UPSTREAM_HINTS: Record<RepoType, string> = {
  system: '',
  npm: 'What the repository does not hold is fetched from it and kept. Empty, it serves its own packages alone.',
  pypi: 'What the repository does not hold is fetched from it and kept. Empty, it serves its own packages alone.',
  gem: 'The RubyGems source it mirrors, as https://rubygems.org. Empty, a private source gem push writes to.',
  oci: 'The registry it mirrors, as https://registry-1.docker.io for Docker Hub, or https://ghcr.io. Empty, it holds the images pushed to it.',
}

// The OS repositories a system repository may mirror, and where each is usually read from.
const OS_MIRRORS = [
  {
    value: 'apt',
    label: 'A mirror of an apt repository (Debian, Ubuntu)',
    example: 'https://deb.debian.org/debian',
  },
  {
    value: 'rpm',
    label: 'A mirror of an rpm repository (Fedora, Rocky)',
    example: 'https://dl.rockylinux.org/pub/rocky',
  },
  { value: 'arch', label: 'A mirror of Arch Linux', example: 'https://geo.mirror.pkgbuild.com' },
  {
    value: 'apk',
    label: 'A mirror of Alpine Linux',
    example: 'https://dl-cdn.alpinelinux.org/alpine',
  },
]

function chooseMirror() {
  const f = form.value
  if (!f) return
  f.upstream = OS_MIRRORS.find((m) => m.value === f.mirror)?.example ?? ''
}

// The upstream a new repository of a type starts with. Empty for gem and oci, where no upstream
// makes a private source or a registry pushed to, and for system, which mirrors nothing by default.
const DEFAULT_UPSTREAMS: Record<RepoType, string> = {
  system: '',
  npm: 'https://registry.npmjs.org',
  pypi: 'https://pypi.org/simple',
  gem: '',
  oci: '',
}

// Another type starts its upstream settings over, what was typed for one type is no other's.
function chooseType() {
  const f = form.value
  if (!f) return
  f.upstream = DEFAULT_UPSTREAMS[f.type]
  f.private = ''
  f.proxy = ''
  f.mirror = ''
  f.username = ''
  f.password = ''
}

// Credentials pasted with the address go to their own fields, the address shown without them.
function takeUpstreamCredentials() {
  const f = form.value
  if (!f) return
  const taken = takeCredentials(f.upstream)
  if (!taken) return
  f.upstream = taken.address
  f.username = taken.username
  f.password = taken.password
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      const res = await reposApi.create({
        name: f.name,
        type: f.type,
        upstream: f.type === 'system' && !f.mirror ? undefined : f.upstream || undefined,
        upstream_format: f.type === 'system' && f.mirror ? f.mirror : undefined,
        upstream_private:
          f.type === 'npm' || f.type === 'pypi'
            ? f.private
                .split(/[\s,]+/)
                .map((n) => n.trim())
                .filter(Boolean)
            : undefined,
        visibility: f.visibility,
        description: f.description,
        signing_key: f.type === 'system' && !f.mirror ? f.signingKey || undefined : undefined,
        proxy: (f.type !== 'system' || f.mirror) && f.upstream ? f.proxy || undefined : undefined,
        upstream_username:
          (f.type !== 'system' || f.mirror) && f.upstream ? f.username || undefined : undefined,
        upstream_password:
          (f.type !== 'system' || f.mirror) && f.upstream ? f.password || undefined : undefined,
      })
      void router.push(`/repos/${res.data.repo.name}`)
    },
    { success: 'Repository created', error: 'Failed to create the repository' },
  )
}
</script>

<template>
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Repositories</h1>
          <p class="header-sub">
            System packages for apt, dnf, pacman and apk, npm registries, RubyGems sources and
            Python package indexes, each served at its own address.
          </p>
        </div>
      </template>
      <button v-if="canWrite && project.current" class="btn btn-primary" @click="create">
        New repository
      </button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && repos.length === 0" />
      <EmptyState
        v-else-if="repos.length === 0"
        title="No repositories yet"
        text="Make one for what the project ships, then push its .deb, .rpm, pacman and .apk packages to it from CI or the console."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th v-if="showProject">Project</th>
              <th>Name</th>
              <th>Type</th>
              <th>Visibility</th>
              <th class="text-right">Packages</th>
              <th class="text-right">Size</th>
              <th>Signing key</th>
              <th>Created</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in repos"
              :key="r.id"
              class="row-clickable"
              @click="rowLink($event, `/repos/${r.id}`)"
              @auxclick="rowLink($event, `/repos/${r.id}`)"
            >
              <td v-if="showProject" class="text-muted">{{ r.project }}</td>
              <td class="cell-title">
                <router-link :to="`/repos/${r.id}`" class="row-link">{{ r.name }}</router-link>
                <div v-if="r.description" class="text-sm text-muted">{{ r.description }}</div>
              </td>
              <td>
                {{ TYPE_LABELS[r.type] }}
                <div v-if="r.type === 'system' && r.formats.length" class="text-sm text-muted">
                  {{ r.formats.map(formatLabel).join(', ') }}
                </div>
              </td>
              <td><StatusBadge :status="r.visibility" scope="visibility" /></td>
              <td class="text-right">{{ r.package_count }}</td>
              <td class="text-right cell-nowrap">{{ humanSize(r.size) }}</td>
              <td class="text-muted">{{ r.signing_key }}</td>
              <td class="cell-nowrap">{{ formatDate(r.created_at) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="form"
      title="New repository"
      form
      submit-label="Create"
      busy-label="Creating..."
      :busy="busy === 'save'"
      @submit="save"
      @close="form = null"
    >
      <FormField
        label="Name"
        for="r-name"
        field="name"
        hint="Lowercase letters, digits, - and _. It is part of the repository's address."
        required
      >
        <input
          id="r-name"
          v-model="form.name"
          class="form-input"
          autocomplete="off"
          pattern="[a-z][a-z0-9_\-]*"
          required
        />
      </FormField>
      <FormField label="Type" for="r-type" field="type" :hint="TYPE_HINTS[form.type]">
        <select id="r-type" v-model="form.type" class="form-select" @change="chooseType">
          <option v-for="(label, t) in TYPE_LABELS" :key="t" :value="t">{{ label }}</option>
        </select>
      </FormField>
      <FormField
        v-if="form.type === 'system'"
        label="Holds"
        for="r-mirror"
        field="upstream_format"
        :hint="
          form.mirror
            ? 'A mirror of a distribution\'s repository, served as it signed it. Machines trust the distribution\'s key as without the mirror.'
            : 'The packages uploaded to it, its indexes signed with a key of the project.'
        "
      >
        <select id="r-mirror" v-model="form.mirror" class="form-select" @change="chooseMirror">
          <option value="">Uploaded packages</option>
          <option v-for="m in OS_MIRRORS" :key="m.value" :value="m.value">{{ m.label }}</option>
        </select>
      </FormField>
      <FormField
        v-if="form.type !== 'system' || form.mirror"
        label="Upstream"
        for="r-upstream"
        field="upstream"
        :hint="
          form.mirror
            ? 'The repository\'s address as machines name it in their sources, the mirror is put in its place.'
            : UPSTREAM_HINTS[form.type]
        "
      >
        <input
          id="r-upstream"
          v-model.trim="form.upstream"
          type="url"
          class="form-input code-font"
          @change="takeUpstreamCredentials"
        />
      </FormField>
      <FormField
        v-if="(form.type === 'npm' || form.type === 'pypi') && form.upstream"
        :label="form.type === 'npm' ? 'Private scopes' : 'Private names'"
        for="r-private"
        field="upstream_private"
        :hint="
          form.type === 'npm'
            ? 'Scopes the projects publish under, never asked of the upstream, so nobody publishing there under them reaches the projects.'
            : 'Names the projects upload under, never asked of the upstream, so nobody uploading them there reaches the projects. acme-* stands for every name it begins.'
        "
      >
        <input
          id="r-private"
          v-model="form.private"
          class="form-input code-font"
          :placeholder="form.type === 'npm' ? '@acme' : 'acme-*'"
          spellcheck="false"
        />
      </FormField>
      <template v-if="(form.type !== 'system' || form.mirror) && form.upstream">
        <FormField
          label="Upstream user"
          for="r-up-user"
          field="upstream_username"
          :hint="CREDENTIALS_HINT"
        >
          <input
            id="r-up-user"
            v-model.trim="form.username"
            class="form-input"
            autocomplete="off"
          />
        </FormField>
        <FormField
          label="Upstream password or token"
          for="r-up-password"
          field="upstream_password"
          hint="Kept sealed on the server, never shown again."
        >
          <input
            id="r-up-password"
            v-model="form.password"
            type="password"
            class="form-input"
            autocomplete="new-password"
          />
        </FormField>
      </template>
      <ProxySelect
        v-if="(form.type !== 'system' || form.mirror) && form.upstream"
        id="r-proxy"
        v-model="form.proxy"
        hint="The proxy of the server the upstream is reached through, or none."
      />
      <FormField
        label="Visibility"
        for="r-visibility"
        field="visibility"
        :hint="
          form.visibility === 'public'
            ? 'Anyone who reaches the server reads it, no token needed.'
            : 'Read with an access token of the project, or by its members.'
        "
      >
        <select id="r-visibility" v-model="form.visibility" class="form-select">
          <option value="private">Private</option>
          <option value="public">Public</option>
        </select>
      </FormField>
      <FormField
        v-if="keys.length && form.type === 'system' && !form.mirror"
        label="Signing key"
        for="r-key"
        field="signing_key"
        hint="The project's default key when none is chosen, made now if it has none. apk packages need an RSA key."
      >
        <select id="r-key" v-model="form.signingKey" class="form-select">
          <option value="">Default</option>
          <option v-for="k in keys" :key="k.id" :value="k.name">
            {{ k.name }} ({{ k.algorithm }})
          </option>
        </select>
      </FormField>
      <FormField label="Description" for="r-description" field="description">
        <input id="r-description" v-model="form.description" class="form-input" />
      </FormField>
    </BaseModal>
  </div>
</template>
