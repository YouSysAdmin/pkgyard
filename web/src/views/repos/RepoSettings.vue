<script setup lang="ts">
// What may change of a repository: its name, visibility and description, and by its type a system one's retention,
// architectures, browsing, key and package signing, or an npm or gem one's upstream.
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { reposApi } from '../../api/repos'
import { keysApi } from '../../api/keys'
import type { RepoInfo, SigningKey, SignPackages, Visibility } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useAction } from '../../composables/useAction'
import FormField from '../../components/FormField.vue'
import ProxySelect from '../../components/ProxySelect.vue'
import { humanSize, plural } from '../../composables/format'
import { CREDENTIALS_HINT, takeCredentials } from '../../composables/repoFormats'
import DangerFooter from '../../components/DangerFooter.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const router = useRouter()
const project = useProjectStore()
const { busy, act } = useAction()
const repo = computed(() => props.info.repo)
const canWrite = computed(() => project.can('repos:write'))

const form = reactive({
  name: repo.value.name,
  visibility: repo.value.visibility as Visibility,
  description: repo.value.description,
  signingKey: repo.value.signing_key,
  signPackages: repo.value.sign_packages as SignPackages,
  keepVersions: repo.value.keep_versions,
  protectedTags: (repo.value.protected_tags ?? []).join(', '),
  arches: (repo.value.architectures ?? []).join(', '),
  browse: repo.value.browse,
  upstream: props.info.upstream?.url ?? '',
  private: (props.info.upstream?.private ?? []).join(', '),
  proxy: props.info.upstream?.proxy ?? '',
  username: props.info.upstream?.username ?? '',
  password: '',
  forgetPassword: false,
  resign: props.info.upstream?.resign ?? false,
  upstreamKey: '',
  upstreamKeyUrl: '',
})

// A mirror of an OS repository, apt's indexes signed again with the repository's key when asked.
const osMirror = computed(() => repo.value.type === 'system' && !!props.info.upstream)
const canResign = computed(() => osMirror.value)
const upstreamApk = computed(() => props.info.upstream?.format === 'apk')

// The private names typed, when they differ from what the upstream has.
function privateChanged(): string[] | undefined {
  if ((repo.value.type !== 'npm' && repo.value.type !== 'pypi') || !form.upstream.trim())
    return undefined
  const now = form.private
    .split(/[\s,]+/)
    .map((n) => n.trim())
    .filter(Boolean)

  return now.join(',') !== (props.info.upstream?.private ?? []).join(',') ? now : undefined
}

// The upstream typed, when it differs, "" for one dropped.
function upstreamChanged(): string | undefined {
  const now = form.upstream.trim()

  return now !== (props.info.upstream?.url ?? '') ? now : undefined
}

const cached = computed(() => {
  const c = props.info.cache

  return c && c.entries
    ? `${plural(c.entries, 'file')}, ${humanSize(c.bytes)} cached.`
    : 'Nothing cached yet.'
})

// A system repository that holds uploads, a mirror of an OS repository is set as the other mirrors are.
const system = computed(() => repo.value.type === 'system' && !props.info.upstream)
const UPSTREAM_EXAMPLES: Record<string, string> = {
  npm: 'https://registry.npmjs.org',
  pypi: 'https://pypi.org/simple',
  oci: 'https://registry-1.docker.io',
}
const upstreamExample = computed(() => UPSTREAM_EXAMPLES[repo.value.type] ?? 'https://rubygems.org')

// The architectures typed, empty for the defaults.
const archList = computed(() =>
  form.arches
    .split(/[\s,]+/)
    .map((a) => a.trim().toLowerCase())
    .filter(Boolean),
)
const archesChanged = computed(
  () => archList.value.join(',') !== [...(repo.value.architectures ?? [])].join(','),
)

const keys = ref<SigningKey[]>([])
onMounted(async () => {
  if (!project.can('keys:read')) return
  try {
    keys.value = (await keysApi.list()).data.keys ?? []
  } catch {
    keys.value = []
  }
})

// Credentials pasted with the address go to their own fields, the address shown without them.
function takeUpstreamCredentials() {
  const taken = takeCredentials(form.upstream)
  if (!taken) return
  form.upstream = taken.address
  form.username = taken.username
  form.password = taken.password
  form.forgetPassword = false
}

function save() {
  return act(
    'save',
    async () => {
      const res = await reposApi.update(repo.value.id, {
        name: form.name,
        visibility: form.visibility,
        description: form.description,
        ...(system.value
          ? {
              signing_key: form.signingKey !== repo.value.signing_key ? form.signingKey : undefined,
              sign_packages: form.signPackages,
              keep_versions: form.keepVersions,
              architectures: archesChanged.value ? archList.value : undefined,
              browse: form.browse,
            }
          : {
              upstream: upstreamChanged(),
              upstream_private: privateChanged(),
              proxy:
                form.upstream.trim() && form.proxy !== (props.info.upstream?.proxy ?? '')
                  ? form.proxy || 'direct'
                  : undefined,
              ...(repo.value.type === 'oci' && !props.info.upstream
                ? {
                    keep_versions: form.keepVersions,
                    protected_tags: form.protectedTags
                      .split(/[\s,]+/)
                      .map((t) => t.trim())
                      .filter(Boolean),
                  }
                : {}),
              ...(form.upstream.trim()
                ? {
                    upstream_username:
                      form.username !== (props.info.upstream?.username ?? '')
                        ? form.username
                        : undefined,
                    upstream_password: form.forgetPassword ? '' : form.password || undefined,
                  }
                : {}),
              ...(osMirror.value
                ? {
                    upstream_key: form.upstreamKey.trim() || undefined,
                    upstream_key_url: form.upstreamKeyUrl.trim() || undefined,
                    resign:
                      form.resign !== (props.info.upstream?.resign ?? false)
                        ? form.resign
                        : undefined,
                    signing_key:
                      form.resign && form.signingKey && form.signingKey !== repo.value.signing_key
                        ? form.signingKey
                        : undefined,
                  }
                : {}),
            }),
      })
      if (res.data.repo.name !== repo.value.name) {
        await router.replace({ params: { repo: res.data.repo.id } })
      }
    },
    {
      success:
        form.signingKey !== repo.value.signing_key
          ? 'Saved, every index is signed again with the new key'
          : archesChanged.value
            ? 'Saved, every index is built again for these architectures'
            : 'Repository saved',
      error: 'Failed to save the repository',
      after: () => {
        form.upstreamKey = ''
        form.upstreamKeyUrl = ''
        emit('changed')
      },
    },
  )
}

// Drops everything the mirror cached, each file fetched again of the upstream when next asked for.
function clearCache() {
  return act('clear-cache', () => reposApi.clearCache(repo.value.id), {
    confirm: {
      title: 'Clear cache',
      message: `Drop everything the mirror cached of ${props.info.upstream?.url}? ${cached.value} Every file is fetched from the upstream again when next asked for.`,
      confirmText: 'Clear',
      variant: 'danger',
    },
    success: 'Cache cleared',
    error: 'Failed to clear the cache',
    after: () => emit('changed'),
  })
}

function remove() {
  return act('delete', () => reposApi.remove(repo.value.id), {
    confirm: {
      title: 'Delete repository',
      message: `Delete ${repo.value.name} with its ${repo.value.package_count} packages? Machines pointed at it fail from now on.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Repository deleted',
    error: 'Failed to delete the repository',
    after: () => router.push('/repos'),
  })
}

const SIGN_HINT: Record<SignPackages, string> = {
  all: 'Every rpm and pacman upload is signed with the repository key, an rpm in place of any signature it came with. apt and apk check the signed index alone.',
  unsigned:
    'An rpm is signed only when it came without a signature, a signed one keeps it. pacman packages are signed every time.',
  off: 'Packages are kept as they came, clients check the index alone.',
}
</script>

<template>
  <div>
    <form class="card" @submit.prevent="save">
      <div class="card-body">
        <FormField
          label="Name"
          for="rs-name"
          field="name"
          hint="Changing it changes the repository's address."
        >
          <input
            id="rs-name"
            v-model.trim="form.name"
            class="form-input"
            pattern="[a-z][a-z0-9_\-]*"
            :disabled="!canWrite"
            required
          />
        </FormField>
        <FormField label="Visibility" for="rs-visibility" field="visibility">
          <select
            id="rs-visibility"
            v-model="form.visibility"
            class="form-select"
            :disabled="!canWrite"
          >
            <option value="private">Private, read with an access token</option>
            <option value="public">Public, anyone reads it</option>
          </select>
        </FormField>
        <FormField label="Description" for="rs-description" field="description">
          <input
            id="rs-description"
            v-model="form.description"
            class="form-input"
            :disabled="!canWrite"
          />
        </FormField>
        <template v-if="system">
          <FormField
            label="Signing key"
            for="rs-key"
            field="signing_key"
            hint="Another key signs every index again, machines have to trust the new one."
          >
            <select
              id="rs-key"
              v-model="form.signingKey"
              class="form-select"
              :disabled="!canWrite || keys.length === 0"
            >
              <option v-if="keys.length === 0" :value="repo.signing_key">
                {{ repo.signing_key }}
              </option>
              <option v-for="k in keys" :key="k.id" :value="k.name">
                {{ k.name }} ({{ k.algorithm }})
              </option>
            </select>
          </FormField>
          <FormField
            label="Keep versions"
            for="rs-keep"
            field="keep_versions"
            hint="How many versions of a package each dist keeps, per architecture, the newest by the format's own order. Older ones are deleted when the index is next published. 0 keeps all."
          >
            <input
              id="rs-keep"
              v-model.number="form.keepVersions"
              type="number"
              min="0"
              max="1000"
              class="form-input"
              :disabled="!canWrite"
            />
          </FormField>
          <FormField
            label="Architectures"
            for="rs-arches"
            field="architectures"
            hint="Every dist has an index for each, so a machine of any of them finds the packages built for all architectures. Those of uploaded packages are added. In Debian's words, each format says them its own way: amd64 is x86_64 for rpm, pacman and apk. Empty for amd64 and arm64."
          >
            <input
              id="rs-arches"
              v-model="form.arches"
              class="form-input code-font"
              :placeholder="info.arches.join(', ')"
              spellcheck="false"
              :disabled="!canWrite"
            />
          </FormField>
        </template>
        <template v-else>
          <FormField
            label="Upstream"
            for="rs-upstream"
            field="upstream"
            :hint="
              repo.type === 'npm' || repo.type === 'pypi'
                ? `What the repository does not hold is fetched from it. ${cached} Another address drops the cache, empty serves the repository's own packages alone.`
                : repo.type === 'oci'
                  ? form.upstream
                    ? `The registry the repository mirrors. ${cached} Another address drops the cache.`
                    : 'The repository holds the images pushed to it, a mirror is an OCI repository of its own.'
                  : form.upstream
                    ? `The source the repository mirrors. ${cached} Another address drops the cache.`
                    : 'A private source of the gems pushed to it, a mirror is a gem repository of its own.'
            "
          >
            <input
              id="rs-upstream"
              v-model.trim="form.upstream"
              type="url"
              class="form-input code-font"
              :placeholder="upstreamExample"
              @change="takeUpstreamCredentials"
              :disabled="
                !canWrite ||
                ((repo.type === 'gem' || repo.type === 'oci') &&
                  !info.upstream &&
                  repo.package_count > 0)
              "
            />
          </FormField>
          <template v-if="form.upstream">
            <FormField
              label="Upstream user"
              for="rs-up-user"
              field="upstream_username"
              :hint="CREDENTIALS_HINT"
            >
              <input
                id="rs-up-user"
                v-model.trim="form.username"
                class="form-input"
                autocomplete="off"
                :disabled="!canWrite"
              />
            </FormField>
            <FormField
              label="Upstream password or token"
              for="rs-up-password"
              field="upstream_password"
              :hint="
                info.upstream?.has_password
                  ? 'One is kept, sealed. Type another to replace it.'
                  : 'None is kept. Kept sealed on the server, never shown again.'
              "
            >
              <input
                id="rs-up-password"
                v-model="form.password"
                type="password"
                class="form-input"
                autocomplete="new-password"
                :disabled="!canWrite || form.forgetPassword"
              />
            </FormField>
            <label v-if="info.upstream?.has_password" class="checkbox-label mb-3">
              <input v-model="form.forgetPassword" type="checkbox" :disabled="!canWrite" />
              <span>Forget the password</span>
            </label>
          </template>
          <ProxySelect
            v-if="form.upstream"
            id="rs-proxy"
            v-model="form.proxy"
            :disabled="!canWrite"
            hint="The proxy of the server the upstream is reached through, or none."
          />
          <div v-if="info.upstream" class="form-group">
            <label class="form-label">Cache</label>
            <div class="flex items-center gap-2">
              <span class="text-sm text-muted">{{ cached }}</span>
              <button
                v-if="canWrite && info.cache?.entries"
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="busy === 'clear-cache'"
                @click="clearCache"
              >
                Clear cache
              </button>
            </div>
          </div>
          <template v-if="osMirror">
            <FormField
              label="Upstream signing key"
              for="rs-up-key"
              field="upstream_key"
              :hint="
                info.upstream?.key_fingerprints?.length
                  ? `The upstream signs with ${info.upstream.key_fingerprints.join(', ')}. Paste another to replace it.`
                  : upstreamApk
                    ? 'The RSA public keys the upstream signs its APKINDEX with, PEM. None is kept.'
                    : 'The public keys the upstream signs its indexes with, armored. None is kept.'
              "
            >
              <textarea
                id="rs-up-key"
                v-model="form.upstreamKey"
                class="form-textarea code-font"
                rows="3"
                spellcheck="false"
                :placeholder="
                  upstreamApk
                    ? '-----BEGIN PUBLIC KEY-----'
                    : '-----BEGIN PGP PUBLIC KEY BLOCK-----'
                "
                :disabled="!canWrite || !!form.upstreamKeyUrl.trim()"
              />
            </FormField>
            <FormField
              label="Or fetch it from"
              for="rs-up-key-url"
              field="upstream_key_url"
              hint="Where the upstream publishes its key. The server fetches it through the upstream's proxy, with its credentials on its own origin."
            >
              <input
                id="rs-up-key-url"
                v-model.trim="form.upstreamKeyUrl"
                type="url"
                class="form-input code-font"
                placeholder="https://pkgs.example.com/r/acme/kit/key.gpg"
                spellcheck="false"
                :disabled="!canWrite || !!form.upstreamKey.trim()"
              />
            </FormField>
            <template v-if="canResign">
              <label class="checkbox-label mb-3">
                <input v-model="form.resign" type="checkbox" :disabled="!canWrite" />
                <span>Sign the upstream's indexes again with this repository's key</span>
              </label>
              <p class="text-sm text-muted mt-0 mb-3">
                Each signed index, and each pacman package signature, is checked against the
                upstream's key first, one it did not sign is refused. Machines are set up as for a
                repository of its own, trust this repository's key alone and need no way to the
                upstream.<template v-if="upstreamApk"> apk needs an RSA signing key.</template>
              </p>
              <FormField
                v-if="form.resign"
                label="Signing key"
                for="rs-resign-key"
                field="signing_key"
                hint="The key the indexes are signed with, the project's default when none is set."
              >
                <select
                  id="rs-resign-key"
                  v-model="form.signingKey"
                  class="form-select"
                  :disabled="!canWrite || keys.length === 0"
                >
                  <option v-if="!repo.signing_key" value="">The project default</option>
                  <option v-for="k in keys" :key="k.id" :value="k.name">
                    {{ k.name }} ({{ k.algorithm }})
                  </option>
                </select>
              </FormField>
            </template>
          </template>
          <FormField
            v-if="(repo.type === 'npm' || repo.type === 'pypi') && form.upstream"
            :label="repo.type === 'npm' ? 'Private scopes and names' : 'Private names'"
            for="rs-private"
            field="upstream_private"
            :hint="
              repo.type === 'npm'
                ? 'Never asked of the upstream, held here or not, so a package published there under them never reaches the projects. @acme stands for every name under it.'
                : 'Never asked of the upstream, held here or not, so a project uploaded there under them never reaches the projects. acme-* stands for every name it begins.'
            "
          >
            <input
              id="rs-private"
              v-model="form.private"
              class="form-input code-font"
              :placeholder="repo.type === 'npm' ? '@acme' : 'acme-*'"
              spellcheck="false"
              :disabled="!canWrite"
            />
          </FormField>
        </template>
        <template v-if="repo.type === 'oci' && !info.upstream">
          <FormField
            label="Keep tags"
            for="rs-keep-tags"
            field="keep_versions"
            hint="How many tags each image keeps, the newest pushed. Older ones are dropped by the hourly sweep, then the images nothing names any more once they are a day old. 0 keeps all."
          >
            <input
              id="rs-keep-tags"
              v-model.number="form.keepVersions"
              type="number"
              min="0"
              max="1000"
              class="form-input"
              :disabled="!canWrite"
            />
          </FormField>
          <FormField
            label="Protected tags"
            for="rs-protected"
            field="protected_tags"
            hint="Tags never dropped, whatever Keep tags says, comma separated. A glob as release-* stands for every tag it matches."
          >
            <input
              id="rs-protected"
              v-model="form.protectedTags"
              class="form-input code-font"
              placeholder="latest, release-*"
              spellcheck="false"
              :disabled="!canWrite"
            />
          </FormField>
        </template>
        <template v-if="system">
          <FormField
            label="Browsing"
            for="rs-browse"
            field="browse"
            hint="Lists the repository's directories and files to a browser at its address. A private repository still asks for a token, or a signed-in session."
          >
            <label class="checkbox-label">
              <input id="rs-browse" v-model="form.browse" type="checkbox" :disabled="!canWrite" />
              <span>Show a file listing in the browser</span>
            </label>
          </FormField>
          <FormField
            label="Sign packages"
            for="rs-sign"
            field="sign_packages"
            :hint="SIGN_HINT[form.signPackages]"
          >
            <select
              id="rs-sign"
              v-model="form.signPackages"
              class="form-select"
              :disabled="!canWrite"
            >
              <option value="all">Every upload</option>
              <option value="unsigned">Unsigned rpm uploads only</option>
              <option value="off">Never</option>
            </select>
          </FormField>
        </template>
      </div>
      <div v-if="canWrite" class="card-body pt-0">
        <button type="submit" class="btn btn-primary" :disabled="busy === 'save'">
          {{ busy === 'save' ? 'Saving...' : 'Save' }}
        </button>
      </div>
    </form>

    <DangerFooter
      text="Deleting the repository deletes its packages and indexes. Its address answers nothing after."
      label="Delete repository"
      :allowed="project.can('repos:delete')"
      @remove="remove"
    />
  </div>
</template>
