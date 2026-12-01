<script setup lang="ts">
// Who belongs to the current project and with which role.
// An owner holds everything and is the one who makes other owners. Owners and administrators
// also manage the project's service accounts here.
import { computed, ref } from 'vue'
import { projectsApi } from '../../api/projects'
import type { ProjectMember, ProjectRole } from '../../api/types'
import { useAuthStore } from '../../stores/auth'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import { formatDate } from '../../composables/formatDate'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import ServiceAccountsCard from './ServiceAccountsCard.vue'
import { useLoad } from '../../composables/useLoad'
import StatusBadge from '../../components/StatusBadge.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const auth = useAuthStore()
const project = useProjectStore()
const { form, open, submit, busy, act } = useFormDialog<{
  user: string
  role: string
  owner: boolean
  existing: boolean
}>()

const members = ref<ProjectMember[]>([])
const roles = ref<ProjectRole[]>([])

const canWrite = computed(() => project.can('members:write'))
const canDelete = computed(() => project.can('members:delete'))

const { loading, load } = useLoad(async () => {
  const [m, r] = await Promise.all([projectsApi.members(), projectsApi.roles()])
  members.value = m.data.members ?? []
  roles.value = r.data.roles ?? []
}, 'Failed to load the members')

function add() {
  open({ user: '', role: roles.value[0]?.id ?? '', owner: false, existing: false })
}

function edit(m: ProjectMember) {
  open({ user: m.email, role: m.role_id ?? '', owner: m.owner, existing: true })
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      await projectsApi.putMember(f.user.trim(), { role: f.role, owner: f.owner })
    },
    {
      success: f.existing ? 'Member updated' : 'Member added',
      error: 'Failed to save the member',
      after: load,
    },
  )
}

function remove(m: ProjectMember) {
  const self = m.user_id === auth.user?.id

  return act('remove', () => projectsApi.removeMember(m.user_id), {
    confirm: {
      title: self ? 'Leave project' : 'Remove member',
      message: self
        ? `Leave ${project.current?.name}? You lose access to it at once.`
        : `Remove ${m.email} from ${project.current?.name}?`,
      confirmText: self ? 'Leave' : 'Remove',
      variant: 'danger',
    },
    success: self ? 'You left the project' : 'Member removed',
    error: 'Failed to remove the member',
    after: () => (self ? project.setProject('') : load()),
  })
}
</script>

<template>
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Members</h1>
          <p class="header-sub">Who works in {{ project.current?.name }} and with which role.</p>
        </div>
      </template>
      <button v-if="project.isOwner" class="btn btn-primary" :disabled="loading" @click="add">
        Add member
      </button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && members.length === 0" />
      <EmptyState
        v-else-if="members.length === 0"
        title="No members"
        text="Administrators reach every project. Add the accounts that work in this one."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Email</th>
              <th>Role</th>
              <th>Since</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="m in members" :key="m.user_id">
              <td class="cell-title">
                {{ m.email }}
                <StatusBadge
                  v-if="m.user_id === auth.user?.id"
                  status="you"
                  scope="mark"
                  class="ml-2"
                />
              </td>
              <td>
                <StatusBadge v-if="m.owner" status="owner" scope="mark" />
                <span v-else>{{ m.role_name || '-' }}</span>
              </td>
              <td class="cell-nowrap">{{ formatDate(m.created_at) }}</td>
              <td class="text-right table-actions">
                <ActionMenu v-if="canWrite || canDelete">
                  <button v-if="canWrite" class="action-menu-item" @click="edit(m)">Edit</button>
                  <button
                    v-if="canDelete"
                    class="action-menu-item action-menu-item-danger"
                    @click="remove(m)"
                  >
                    {{ m.user_id === auth.user?.id ? 'Leave' : 'Remove' }}
                  </button>
                </ActionMenu>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <ServiceAccountsCard
      v-if="project.isOwner && project.current"
      :project-id="project.current.project_id"
      :project-name="project.current.name"
      :roles="roles"
    />

    <BaseModal
      v-if="form"
      :title="form.existing ? 'Edit member' : 'Add member'"
      form
      @submit="save"
      @close="form = null"
      :submit-label="form.existing ? 'Save' : 'Add'"
      :busy-label="form.existing ? 'Saving...' : 'Adding...'"
      :busy="busy === 'save'"
    >
      <FormField
        label="Email"
        for="m-user"
        field="user"
        hint="The account must exist. An administrator creates it under Users."
        required
      >
        <input
          id="m-user"
          v-model="form.user"
          type="email"
          class="form-input"
          autocomplete="off"
          :disabled="form.existing"
          required
        />
      </FormField>
      <FormField
        label="Role"
        for="m-role"
        field="role"
        :hint="form.owner ? 'An owner holds every permission, the role waits until that ends.' : ''"
      >
        <select id="m-role" v-model="form.role" class="form-select">
          <option v-for="r in roles" :key="r.id" :value="r.id">{{ r.name }}</option>
        </select>
      </FormField>
      <label v-if="project.isOwner" class="checkbox-label">
        <input v-model="form.owner" type="checkbox" />
        <span>Owner, holds everything and makes other owners</span>
      </label>
    </BaseModal>
  </div>
</template>
