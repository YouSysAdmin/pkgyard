<script setup lang="ts">
// A system repository's dists, each format's: how many packages, which are snapshots of what, and promoting packages
// between them, freezing one as a snapshot, deleting a snapshot.
import { computed, ref } from 'vue'
import { reposApi, type Snapshot } from '../../api/repos'
import type { RepoFormat, RepoInfo } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useLoad } from '../../composables/useLoad'
import { useAction } from '../../composables/useAction'
import { useFormDialog } from '../../composables/useFormDialog'
import { formatDate } from '../../composables/formatDate'
import { formatLabel } from '../../composables/repoFormats'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import EmptyState from '../../components/EmptyState.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const props = defineProps<{ info: RepoInfo }>()
const emit = defineEmits<{ changed: [] }>()

const project = useProjectStore()
const { busy, act } = useAction()
const repo = computed(() => props.info.repo)
const canWrite = computed(() => project.can('packages:write'))

const snapshots = ref<Snapshot[]>([])
const { load } = useLoad(async (stale) => {
  const res = (await reposApi.snapshots(repo.value.id)).data.snapshots ?? []
  if (!stale()) snapshots.value = res
}, 'Failed to load the snapshots')

// Every dist with packages, pacman's none, a snapshot marked with what it was made of.
interface Row {
  format: RepoFormat
  dist: string
  packages: number
  snapshot?: Snapshot
}
const rows = computed<Row[]>(() => {
  const by = new Map<string, Row>()
  for (const d of props.info.dists) {
    if (!d.dist) continue
    const key = `${d.format}/${d.dist}`
    const row = by.get(key) ?? { format: d.format, dist: d.dist, packages: 0 }
    row.packages += d.packages
    by.set(key, row)
  }
  for (const s of snapshots.value) {
    const key = `${s.format}/${s.dist}`
    const row = by.get(key) ?? { format: s.format, dist: s.dist, packages: s.packages }
    row.snapshot = s
    by.set(key, row)
  }

  return [...by.values()].sort((a, b) =>
    a.format === b.format ? a.dist.localeCompare(b.dist) : a.format.localeCompare(b.format),
  )
})

const promoteForm = useFormDialog<{
  format: RepoFormat
  from: string
  to: string
  packages: string
  replace: boolean
}>()
const snapshotForm = useFormDialog<{ format: RepoFormat; dist: string; name: string }>()

function stamp(): string {
  const d = new Date()

  return `${d.getUTCFullYear()}.${String(d.getUTCMonth() + 1).padStart(2, '0')}.${String(d.getUTCDate()).padStart(2, '0')}`
}

function openPromote(r: Row) {
  promoteForm.open({ format: r.format, from: r.dist, to: '', packages: '', replace: false })
}

function openSnapshot(r: Row) {
  snapshotForm.open({ format: r.format, dist: r.dist, name: `${r.dist}-${stamp()}` })
}

function promote() {
  const f = promoteForm.form.value
  if (!f) return

  let done = ''

  return promoteForm.submit(
    async () => {
      const res = await reposApi.promote(repo.value.id, {
        format: f.format,
        from: f.from,
        to: f.to,
        packages: f.packages
          .split(/[\s,]+/)
          .map((p) => p.trim())
          .filter(Boolean),
        replace: f.replace,
      })
      const r = res.data
      done = `${r.copied} copied, ${r.skipped} there already, ${r.removed} removed`
    },
    {
      success: () => done,
      error: 'Failed to promote',
      after: () => emit('changed'),
    },
  )
}

function snapshot() {
  const f = snapshotForm.form.value
  if (!f) return

  return snapshotForm.submit(
    () => reposApi.createSnapshot(repo.value.id, { format: f.format, dist: f.dist, name: f.name }),
    {
      success: `Snapshot ${f.name} made`,
      error: 'Failed to make the snapshot',
      after: () => {
        emit('changed')
        return load(true)
      },
    },
  )
}

function removeSnapshot(s: Snapshot) {
  return act(
    `delete-${s.format}-${s.dist}`,
    () => reposApi.deleteSnapshot(repo.value.id, s.format, s.dist),
    {
      confirm: {
        title: 'Delete snapshot',
        message: `Delete ${s.dist} with its ${s.packages} packages? Machines pointed at it fail from now on.`,
        confirmText: 'Delete',
        variant: 'danger',
      },
      success: 'Snapshot deleted',
      error: 'Failed to delete the snapshot',
      after: () => {
        emit('changed')
        return load(true)
      },
    },
  )
}
</script>

<template>
  <div>
    <p class="text-sm text-muted mt-0">
      Promote copies packages from one dist to another, the files shared. A snapshot freezes a dist
      as a new one machines can point at: nothing writes to it, and promoting it back with replace
      rolls the dist back. pacman has no dists.
    </p>

    <div class="card">
      <EmptyState
        v-if="rows.length === 0"
        title="No dists yet"
        text="They come with the first upload."
      />
      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Format</th>
              <th>Dist</th>
              <th class="text-right">Packages</th>
              <th>Snapshot</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="`${r.format}/${r.dist}`">
              <td>{{ formatLabel(r.format) }}</td>
              <td class="code-font">{{ r.dist }}</td>
              <td class="text-right">{{ r.packages }}</td>
              <td>
                <template v-if="r.snapshot">
                  <span class="badge badge-neutral">frozen</span>
                  <span class="text-sm text-muted ml-2"
                    >of {{ r.snapshot.source }}, {{ formatDate(r.snapshot.created_at) }}</span
                  >
                </template>
              </td>
              <td class="text-right table-actions">
                <ActionMenu v-if="canWrite || (r.snapshot && project.can('packages:delete'))">
                  <template v-if="canWrite">
                    <button class="action-menu-item" @click="openPromote(r)">Promote</button>
                    <button v-if="!r.snapshot" class="action-menu-item" @click="openSnapshot(r)">
                      Snapshot
                    </button>
                  </template>
                  <button
                    v-if="r.snapshot && project.can('packages:delete')"
                    class="action-menu-item action-menu-item-danger"
                    :disabled="busy === `delete-${r.format}-${r.dist}`"
                    @click="removeSnapshot(r.snapshot)"
                  >
                    Delete snapshot
                  </button>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="promoteForm.form.value"
      :title="`Promote from ${promoteForm.form.value.from}`"
      form
      submit-label="Promote"
      busy-label="Promoting..."
      :busy="promoteForm.busy.value === 'save'"
      @submit="promote"
      @close="promoteForm.form.value = null"
    >
      <FormField
        label="To"
        for="p-to"
        field="to"
        hint="The dist the packages go to, a new one or one there is."
        required
      >
        <input
          id="p-to"
          v-model.trim="promoteForm.form.value.to"
          class="form-input code-font"
          required
        />
      </FormField>
      <FormField
        label="Packages"
        for="p-packages"
        field="packages"
        hint="name for every version of it, name@version for one, comma separated. Empty promotes every package."
      >
        <input
          id="p-packages"
          v-model="promoteForm.form.value.packages"
          class="form-input code-font"
        />
      </FormField>
      <label class="checkbox-label">
        <input v-model="promoteForm.form.value.replace" type="checkbox" />
        <span>Replace: the target holds what is promoted alone afterwards, the rest removed</span>
      </label>
    </BaseModal>

    <BaseModal
      v-if="snapshotForm.form.value"
      :title="`Snapshot of ${snapshotForm.form.value.dist}`"
      form
      submit-label="Make"
      busy-label="Making..."
      :busy="snapshotForm.busy.value === 'save'"
      @submit="snapshot"
      @close="snapshotForm.form.value = null"
    >
      <FormField
        label="Name"
        for="s-name"
        field="name"
        hint="A new dist, what machines name in their sources to stay on it."
        required
      >
        <input
          id="s-name"
          v-model.trim="snapshotForm.form.value.name"
          class="form-input code-font"
          required
        />
      </FormField>
    </BaseModal>
  </div>
</template>
