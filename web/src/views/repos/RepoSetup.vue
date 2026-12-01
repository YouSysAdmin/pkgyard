<script setup lang="ts">
// How a machine is pointed at the repository, for the system and dist chosen, the steps the server gives, the CLI's
// repo setup too. A token typed here is written into them in the page alone, it is never sent anywhere.
import { computed, ref, watch } from 'vue'
import { reposApi, TOKEN_PLACEHOLDER, type RepoSetup } from '../../api/repos'
import type { RepoFormat, RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { FORMATS, MIRRORS, formatInfo } from '../../composables/repoFormats'
import { watchDebounced } from '../../composables/urlState'
import CopyButton from '../../components/CopyButton.vue'
import Notice from '../../components/Notice.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'

const props = defineProps<{ info: RepoInfo }>()

const project = useProjectStore()
const repo = computed(() => props.info.repo)
const isPrivate = computed(() => repo.value.visibility === 'private')

// The formats the repository holds first, the others after, so a machine is set up before the first upload too.
// An npm or gem repository is one format, its steps need no choice.
// A system repository mirroring an OS repository has the one format it mirrors, no dist to choose.
const osMirror = computed(() => repo.value.type === 'system' && !!props.info.upstream)
const system = computed(() => repo.value.type === 'system' && !osMirror.value)
const choices = computed(() =>
  (osMirror.value
    ? FORMATS.filter((f) => f.value === props.info.upstream?.format)
    : system.value
      ? [...FORMATS]
      : MIRRORS.filter((m) => m.value === repo.value.type)
  ).sort(
    (a, b) =>
      Number(!repo.value.formats.includes(a.value)) - Number(!repo.value.formats.includes(b.value)),
  ),
)
const chosen = ref<RepoFormat>(choices.value[0]!.value)
const format = computed(() => formatInfo(chosen.value))
const held = computed(() => props.info.dists.filter((d) => d.format === chosen.value))

const dists = computed(() => [...new Set(held.value.map((d) => d.dist))].filter(Boolean))
const dist = ref(dists.value[0] ?? '')
watch(dists, (list) => {
  if (!list.includes(dist.value)) dist.value = list[0] ?? ''
})

const components = computed(() =>
  [...new Set(held.value.filter((d) => d.dist === dist.value).map((d) => d.component))].filter(
    Boolean,
  ),
)
const component = ref('')
watch(chosen, () => (component.value = ''))
const token = ref('')

const setup = ref<RepoSetup | null>(null)
const { loading, load } = useLoad(async (stale) => {
  const res = (
    await reposApi.setup(repo.value.id, {
      format: system.value ? chosen.value : undefined,
      dist: dist.value || undefined,
      component: component.value || undefined,
    })
  ).data
  if (!stale()) setup.value = res
}, 'Failed to load the steps')

watchDebounced(dist, () => void load(true))
watch([component, chosen], () => void load(true))

const steps = computed(() => {
  const t = token.value.trim()

  return (setup.value?.steps ?? []).map((s) => ({
    title: s.title,
    code: t ? s.code.replaceAll(TOKEN_PLACEHOLDER, t) : s.code,
  }))
})
</script>

<template>
  <div>
    <div v-if="system" class="segmented mb-4" role="tablist" aria-label="System">
      <button
        v-for="f in choices"
        :key="f.value"
        type="button"
        role="tab"
        class="segment"
        :class="{ active: chosen === f.value }"
        :aria-selected="chosen === f.value"
        @click="chosen = f.value"
      >
        <span class="segment-title">{{ f.systems }}</span>
        <span class="segment-sub">{{ f.label.replace(/ \(.*\)$/, '') }}</span>
      </button>
    </div>

    <div class="card mb-4">
      <div class="card-body">
        <div class="form-row">
          <div v-if="format.dist && !osMirror" class="form-group">
            <label class="form-label" for="s-dist">{{ format.dist }}</label>
            <select v-if="dists.length" id="s-dist" v-model="dist" class="form-select">
              <option v-for="d in dists" :key="d" :value="d">{{ d }}</option>
            </select>
            <!-- Nothing of this format yet: the one it will hold is typed, to set a machine up first. -->
            <input
              v-else
              id="s-dist"
              v-model.trim="dist"
              class="form-input"
              :placeholder="format.distExample"
            />
          </div>
          <div v-if="chosen === 'apk' && !osMirror" class="form-group">
            <label class="form-label" for="s-component">{{ format.component }}</label>
            <select id="s-component" v-model="component" class="form-select">
              <option value="">{{ components[0] || format.componentDefault }}</option>
              <option v-for="c in components.slice(1)" :key="c" :value="c">{{ c }}</option>
            </select>
          </div>
          <div v-if="isPrivate" class="form-group">
            <label class="form-label" for="s-token">Access token</label>
            <input
              id="s-token"
              v-model="token"
              class="form-input code-font"
              placeholder="pkgyard_at_..."
              autocomplete="off"
              spellcheck="false"
            />
          </div>
        </div>
        <p v-if="isPrivate" class="text-sm text-muted m-0">
          The repository is private: a machine reads it with an access token of the project.
          <router-link v-if="project.can('tokens:write')" to="/tokens">Make one</router-link> with
          the read permission and paste it above to have it written into the commands. It stays in
          this page.
        </p>
      </div>
    </div>

    <Notice v-if="system && !held.length" kind="info" class="mb-4">
      The repository holds no {{ format.accept }} packages yet, this index appears with the first
      one.
    </Notice>

    <LoadingBlock v-if="loading && !setup" />
    <div v-for="(s, i) in steps" :key="s.title" class="card mb-4">
      <div class="card-header">
        <h2>{{ i + 1 }}. {{ s.title }}</h2>
        <CopyButton :value="s.code" />
      </div>
      <pre class="code-block m-0 setup-code">{{ s.code }}</pre>
    </div>

    <p v-if="system" class="text-sm text-muted">
      Signed with key {{ repo.signing_key }},
      <span class="code-font">{{ repo.signing_key_fingerprint }}</span>. Its public half is at
      <a :href="`${info.url}key.asc`">key.asc</a>.
    </p>
  </div>
</template>

<style scoped>
.segmented {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.segment {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  padding: 8px 14px;
  border: 1px solid var(--border-primary);
  border-radius: var(--radius);
  background: var(--bg-primary);
  color: var(--text-primary);
  cursor: pointer;
  text-align: left;
}

.segment:hover {
  background: var(--bg-hover);
}

.segment.active {
  border-color: var(--text-primary);
  box-shadow: inset 0 0 0 1px var(--text-primary);
}

.segment-title {
  font-weight: 500;
  font-size: 13px;
}

.segment-sub {
  color: var(--text-muted);
  font-size: 12px;
}

.setup-code {
  border: 0;
  border-radius: 0 0 var(--radius) var(--radius);
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
