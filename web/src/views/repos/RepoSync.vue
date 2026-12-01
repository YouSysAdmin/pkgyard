<script setup lang="ts">
// An OCI mirror's sync rules: images of the upstream fetched ahead of any pull, on a schedule, and kept whatever
// eviction says, so machines without a way out still pull them. Each with how its last run went.
import { computed, ref } from 'vue'
import { reposApi, type SyncRule } from '../../api/repos'
import type { RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { useFormDialog } from '../../composables/useFormDialog'
import { formatDate } from '../../composables/formatDate'
import { spanText } from '../../composables/format'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import EmptyState from '../../components/EmptyState.vue'
import Notice from '../../components/Notice.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const project = useProjectStore()
const { busy, act } = useAction()
const repo = computed(() => props.info.repo)
const canWrite = computed(() => project.can('repos:write'))

const rules = ref<SyncRule[]>([])
const { load } = useLoad(async (stale) => {
  const res = (await reposApi.syncRules(repo.value.id)).data.rules ?? []
  if (!stale()) rules.value = res
}, 'Failed to load the sync rules')

const form = useFormDialog<{
  id: string
  image: string
  tags: string
  keep: number
  platforms: string
  every: number
}>()

function openAdd() {
  form.open({
    id: '',
    image: '',
    tags: '',
    keep: 5,
    platforms: 'linux/amd64, linux/arm64',
    every: 6,
  })
}

function openEdit(r: SyncRule) {
  form.open({
    id: r.id,
    image: r.image,
    tags: r.tags,
    keep: r.keep,
    platforms: r.platforms.join(', '),
    every: Math.max(1, Math.round(r.every_seconds / 3600)),
  })
}

const isGlob = computed(() => /[*?[]/.test(form.form.value?.tags ?? ''))

function add() {
  const f = form.form.value
  if (!f) return

  const body = {
    image: f.image,
    tags: f.tags,
    keep: f.keep,
    platforms: f.platforms
      .split(/[\s,]+/)
      .map((p) => p.trim())
      .filter(Boolean),
    every_hours: f.every,
  }

  return form.submit(
    () =>
      f.id
        ? reposApi.updateSync(repo.value.id, f.id, body)
        : reposApi.createSync(repo.value.id, body),
    {
      success: f.id ? 'Sync rule changed, it runs now' : 'Sync rule added, it runs now',
      error: f.id ? 'Failed to change the sync rule' : 'Failed to add the sync rule',
      after: () => {
        emit('changed')
        return later()
      },
    },
  )
}

// A rule just added or run is fetched in the background, the list is read again a little later.
function later() {
  void load(true)

  return new Promise<void>((done) =>
    setTimeout(() => {
      void load(true)
      done()
    }, 3000),
  )
}

function run(r: SyncRule) {
  return act(`run-${r.id}`, () => reposApi.runSync(repo.value.id, r.id), {
    success: 'The rule runs now',
    error: 'Failed to run the rule',
    after: later,
  })
}

function remove(r: SyncRule) {
  return act(`remove-${r.id}`, () => reposApi.deleteSync(repo.value.id, r.id), {
    confirm: {
      title: 'Remove sync rule',
      message: `Stop syncing ${r.image}:${r.tags}? What it fetched stays cached, no longer kept from eviction.`,
      confirmText: 'Remove',
      variant: 'danger',
    },
    success: 'Sync rule removed',
    error: 'Failed to remove the sync rule',
    after: () => {
      emit('changed')
      return load(true)
    },
  })
}

function result(r: SyncRule): string {
  if (!r.last_run_at) return 'Not run yet'
  if (r.last_error) return r.last_error

  return r.last_fetched.length ? `Fetched ${r.last_fetched.join(', ')}` : 'Nothing matched'
}
</script>

<template>
  <div>
    <Notice kind="info" class="mb-4">
      A rule fetches an image of {{ info.upstream?.url }} ahead of any pull and again on its
      schedule: a tag, or the newest tags a glob matches. What it fetches is kept whatever the
      cache's eviction says, so machines without a way out still pull it.
    </Notice>

    <div class="card">
      <div class="card-header">
        <h2>Sync rules</h2>
        <button v-if="canWrite" class="btn btn-primary btn-sm ml-auto" @click="openAdd">
          Add rule
        </button>
      </div>
      <EmptyState
        v-if="rules.length === 0"
        title="No sync rules"
        text="Images are cached as they are pulled until a rule fetches them ahead."
      />
      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Image</th>
              <th>Platforms</th>
              <th>Every</th>
              <th>Last run</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rules" :key="r.id">
              <td class="code-font">
                <span class="text-nowrap">{{ r.image }}:{{ r.tags }}</span>
                <div v-if="/[*?[]/.test(r.tags)" class="text-sm text-muted">
                  the newest {{ r.keep }} matching
                </div>
              </td>
              <td class="text-sm">{{ r.platforms.join(', ') }}</td>
              <td>{{ spanText(r.every_seconds) }}</td>
              <td>
                {{ formatDate(r.last_run_at) }}
                <div class="text-sm" :class="r.last_error ? 'text-danger' : 'text-muted'">
                  {{ result(r) }}
                </div>
              </td>
              <td class="text-right table-actions">
                <ActionMenu v-if="canWrite">
                  <button class="action-menu-item" @click="openEdit(r)">Edit</button>
                  <button
                    class="action-menu-item"
                    :disabled="busy === `run-${r.id}`"
                    @click="run(r)"
                  >
                    Run now
                  </button>
                  <button
                    class="action-menu-item action-menu-item-danger"
                    :disabled="busy === `remove-${r.id}`"
                    @click="remove(r)"
                  >
                    Remove
                  </button>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="form.form.value"
      :title="form.form.value.id ? 'Edit sync rule' : 'Add sync rule'"
      form
      :submit-label="form.form.value.id ? 'Save' : 'Add'"
      :busy-label="form.form.value.id ? 'Saving...' : 'Adding...'"
      :busy="form.busy.value === 'save'"
      @submit="add"
      @close="form.form.value = null"
    >
      <FormField
        label="Image"
        for="s-image"
        field="image"
        hint="As the upstream names it, as library/nginx. Docker Hub's own images take library/ without it."
        required
      >
        <input
          id="s-image"
          v-model.trim="form.form.value.image"
          class="form-input code-font"
          placeholder="library/nginx"
          required
        />
      </FormField>
      <FormField
        label="Tags"
        for="s-tags"
        field="tags"
        hint="A tag, as 1.27, or a glob of tags, as 1.27.*"
        required
      >
        <input
          id="s-tags"
          v-model.trim="form.form.value.tags"
          class="form-input code-font"
          placeholder="1.27.*"
          required
        />
      </FormField>
      <FormField
        v-if="isGlob"
        label="Keep"
        for="s-keep"
        field="keep"
        hint="How many of the newest matching tags are fetched, by a version sort."
      >
        <input
          id="s-keep"
          v-model.number="form.form.value.keep"
          type="number"
          min="1"
          max="100"
          class="form-input"
        />
      </FormField>
      <FormField
        label="Platforms"
        for="s-platforms"
        field="platforms"
        hint="Those of a multi-architecture image to fetch, os/arch, comma separated, all for every one."
      >
        <input
          id="s-platforms"
          v-model="form.form.value.platforms"
          class="form-input code-font"
          spellcheck="false"
        />
      </FormField>
      <FormField
        label="Every"
        for="s-every"
        field="every_hours"
        hint="How many hours apart it runs."
      >
        <input
          id="s-every"
          v-model.number="form.form.value.every"
          type="number"
          min="1"
          max="720"
          class="form-input"
        />
      </FormField>
    </BaseModal>
  </div>
</template>
