<script setup lang="ts">
// What a mirror of an OS repository keeps fresh ahead of any machine: its targets in the format's words and how often,
// with how the last run went. The signed index of each and what a client reads of it are fetched and kept, so
// machines without a way out read an index of today.
import { computed, ref } from 'vue'
import { reposApi, type MirrorRefresh } from '../../api/repos'
import type { RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { formatDate } from '../../composables/formatDate'
import { spanText } from '../../composables/format'
import FormField from '../../components/FormField.vue'
import Notice from '../../components/Notice.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const project = useProjectStore()
const { busy, act } = useAction()
const repo = computed(() => props.info.repo)
const canWrite = computed(() => project.can('repos:write'))
const format = computed(() => props.info.upstream?.format ?? '')

// What a target is in each format's words.
const EXAMPLES: Record<string, string> = {
  apt: 'bookworm/main/amd64\nbookworm-updates/main/amd64',
  rpm: '9/BaseOS/x86_64/os\n9/AppStream/x86_64/os',
  arch: 'core/x86_64\nextra/x86_64',
  apk: 'v3.20/main/x86_64\nv3.20/community/x86_64',
}
const SHAPES: Record<string, string> = {
  apt: 'dist/component/architecture',
  rpm: 'the directory above repodata',
  arch: 'repository/architecture',
  apk: 'branch/repository/architecture',
}

const current = ref<MirrorRefresh | null>(null)
const targets = ref('')
// How often, in minutes or hours, a minute at least, shown in hours when it is whole hours.
const every = ref(6)
const unit = ref<'minutes' | 'hours'>('hours')
const everyMinutes = computed(() => every.value * (unit.value === 'hours' ? 60 : 1))
const { load } = useLoad(async (stale) => {
  const res = (await reposApi.refresh(repo.value.id)).data
  if (stale()) return
  current.value = res.refresh
  if (res.refresh) {
    targets.value = res.refresh.targets.join('\n')
    const minutes = Math.max(1, Math.round(res.refresh.every_seconds / 60))
    unit.value = minutes % 60 === 0 ? 'hours' : 'minutes'
    every.value = unit.value === 'hours' ? minutes / 60 : minutes
  }
}, 'Failed to load the refresh')

const list = computed(() =>
  targets.value
    .split(/[\s,]+/)
    .map((t) => t.trim())
    .filter(Boolean),
)

// A refresh just set or run goes on in the background, it is read again a little later.
function later() {
  emit('changed')
  void load(true)

  return new Promise<void>((done) =>
    setTimeout(() => {
      void load(true)
      done()
    }, 4000),
  )
}

function save() {
  return act(
    'save',
    () =>
      reposApi.setRefresh(repo.value.id, {
        targets: list.value,
        every_minutes: everyMinutes.value,
      }),
    {
      success: 'Saved, the indexes are refreshed now',
      error: 'Failed to save the refresh',
      after: later,
    },
  )
}

function run() {
  return act('run', () => reposApi.runRefresh(repo.value.id), {
    success: 'The indexes are refreshed now',
    error: 'Failed to run the refresh',
    after: later,
  })
}

function stop() {
  return act('stop', () => reposApi.stopRefresh(repo.value.id), {
    confirm: {
      title: 'Stop refreshing',
      message:
        'Stop keeping the indexes fresh? They are fetched as machines ask for them again, and no longer kept from eviction.',
      confirmText: 'Stop',
      variant: 'danger',
    },
    success: 'No longer refreshed',
    error: 'Failed to stop the refresh',
    after: () => {
      current.value = null
      targets.value = ''
      emit('changed')
    },
  })
}
</script>

<template>
  <div>
    <Notice kind="info" class="mb-4">
      An index is fetched when a machine asks for it. Kept fresh, each target's signed index and
      what a client reads of it are fetched on a schedule too, and kept whatever the cache's
      eviction says, so machines without a way out still read an index of today.
    </Notice>

    <div class="card">
      <div class="card-body">
        <div v-if="current" class="mb-4">
          <div class="text-sm text-muted">Last run</div>
          <div v-if="!current.last_run_at">Not run yet</div>
          <div v-else>
            {{ formatDate(current.last_run_at) }}, {{ current.last_fetched }} files
            <div v-if="current.last_error" class="text-sm text-danger">
              {{ current.last_error }}
            </div>
          </div>
          <div class="text-sm text-muted mt-1">
            Every {{ spanText(current.every_seconds) }}, next {{ formatDate(current.next_run_at) }}
          </div>
        </div>
        <FormField
          label="Targets"
          for="rf-targets"
          field="targets"
          :hint="`One a line, ${SHAPES[format] ?? 'in the format\'s words'}.`"
        >
          <textarea
            id="rf-targets"
            v-model="targets"
            class="form-textarea code-font"
            :rows="Math.max(4, targets.split('\n').length)"
            spellcheck="false"
            :placeholder="EXAMPLES[format]"
            :disabled="!canWrite"
          />
        </FormField>
        <FormField
          label="Every"
          for="rf-every"
          field="every_minutes"
          hint="How far apart, a minute at least."
        >
          <div class="flex gap-2">
            <input
              id="rf-every"
              v-model.number="every"
              type="number"
              min="1"
              :max="unit === 'hours' ? 720 : 43200"
              class="form-input"
              :disabled="!canWrite"
            />
            <select v-model="unit" class="form-select" aria-label="Unit" :disabled="!canWrite">
              <option value="minutes">minutes</option>
              <option value="hours">hours</option>
            </select>
          </div>
        </FormField>
        <div v-if="canWrite" class="flex gap-2">
          <button
            class="btn btn-primary btn-sm"
            :disabled="busy === 'save' || list.length === 0 || !(everyMinutes >= 1)"
            @click="save"
          >
            Save
          </button>
          <template v-if="current">
            <button class="btn btn-secondary btn-sm" :disabled="busy === 'run'" @click="run">
              Run now
            </button>
            <button
              class="btn btn-secondary btn-sm ml-auto"
              :disabled="busy === 'stop'"
              @click="stop"
            >
              Stop refreshing
            </button>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>
