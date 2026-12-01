<script setup lang="ts">
// The roles of the current project. A role is a set of permissions from the server's catalogue,
// and a member holds one.
import { computed, ref } from 'vue'
import { projectsApi } from '../../api/projects'
import type { PermissionDefinition, ProjectRole } from '../../api/types'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import PermissionGrid from '../../components/PermissionGrid.vue'
import ActionMenu from '../../components/ActionMenu.vue'
import { useLoad } from '../../composables/useLoad'

const project = useProjectStore()
const { form, open, submit, busy, act } = useFormDialog<{
  id?: string
  name: string
  description: string
  permissions: string[]
}>()

const roles = ref<ProjectRole[]>([])
const catalog = ref<PermissionDefinition[]>([])

const canWrite = computed(() => project.can('members:write'))
const canDelete = computed(() => project.can('members:delete'))

const { loading, load } = useLoad(async () => {
  const [r, c] = await Promise.all([projectsApi.roles(), projectsApi.catalogue()])
  roles.value = r.data.roles ?? []
  catalog.value = c.data.resources ?? []
}, 'Failed to load the roles')

/** A role's permissions as a line for the table. */
function summary(r: ProjectRole): string {
  if (r.permissions.includes('*')) return 'everything'
  if (r.permissions.length === 0) return 'nothing'
  const byResource = new Map<string, string[]>()
  for (const p of r.permissions) {
    const [res, act] = p.split(':')
    if (!res || !act) continue
    byResource.set(res, [...(byResource.get(res) ?? []), act])
  }
  const label = (res: string) => catalog.value.find((d) => d.resource === res)?.label ?? res

  return [...byResource].map(([res, acts]) => `${label(res)} ${acts.join('/')}`).join(', ')
}

function create() {
  open({ name: '', description: '', permissions: [] })
}

function edit(r: ProjectRole) {
  open({
    id: r.id,
    name: r.name,
    description: r.description,
    permissions: [...r.permissions],
  })
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      const body = { name: f.name, description: f.description, permissions: f.permissions }
      if (f.id) await projectsApi.updateRole(f.id, body)
      else await projectsApi.createRole(body)
    },
    {
      success: f.id ? 'Role updated' : 'Role created',
      error: 'Failed to save the role',
      after: load,
    },
  )
}

function remove(r: ProjectRole) {
  return act('delete', () => projectsApi.removeRole(r.id), {
    confirm: {
      title: 'Delete role',
      message: `Delete the role ${r.name}? A role members still hold is refused.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Role deleted',
    error: 'Failed to delete the role',
    after: load,
  })
}
</script>

<template>
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Roles</h1>
          <p class="header-sub">
            What members of {{ project.current?.name }} may do. You hand out only what you hold
            yourself.
          </p>
        </div>
      </template>
      <button v-if="canWrite" class="btn btn-primary" @click="create">New role</button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && roles.length === 0" />
      <EmptyState v-else-if="roles.length === 0" title="No roles" />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Permissions</th>
              <th>Members</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in roles" :key="r.id">
              <td class="cell-title">
                {{ r.name }}
                <div v-if="r.description" class="text-muted text-sm">{{ r.description }}</div>
              </td>
              <td class="text-sm">{{ summary(r) }}</td>
              <td>{{ r.members }}</td>
              <td class="text-right table-actions">
                <ActionMenu v-if="canWrite || canDelete">
                  <button v-if="canWrite" class="action-menu-item" @click="edit(r)">Edit</button>
                  <button
                    v-if="canDelete"
                    class="action-menu-item action-menu-item-danger"
                    :disabled="r.members > 0"
                    :title="r.members > 0 ? 'Members still hold it' : ''"
                    @click="remove(r)"
                  >
                    Delete
                  </button>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <BaseModal
      v-if="form"
      :title="form.id ? 'Edit role' : 'New role'"
      size="modal-w640"
      form
      @submit="save"
      @close="form = null"
    >
      <FormField label="Name" for="r-name" field="name" required>
        <input id="r-name" v-model="form.name" class="form-input" autocomplete="off" required />
      </FormField>
      <FormField label="Description" for="r-description" field="description">
        <input
          id="r-description"
          v-model="form.description"
          class="form-input"
          placeholder="What this role is for"
        />
      </FormField>
      <FormField label="Permissions" field="permissions">
        <PermissionGrid v-model="form.permissions" :catalog="catalog" />
      </FormField>
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="form = null">Cancel</button>
        <button
          type="submit"
          class="btn btn-primary"
          :disabled="busy === 'save' || !form.name.trim()"
        >
          {{ busy === 'save' ? 'Saving...' : form.id ? 'Save' : 'Create' }}
        </button>
      </template>
    </BaseModal>
  </div>
</template>
