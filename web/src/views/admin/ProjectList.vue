<script setup lang="ts">
// The platform's projects, an administrator's page.
// Members and roles are managed from inside a project.
import { ref } from 'vue'
import { projectsApi } from '../../api/projects'
import type { Project } from '../../api/types'
import { useAuthStore } from '../../stores/auth'
import { useProjectStore } from '../../stores/project'
import { useFormDialog } from '../../composables/useFormDialog'
import { formatDate } from '../../composables/formatDate'
import PageHeader from '../../components/PageHeader.vue'
import LoadingBlock from '../../components/LoadingBlock.vue'
import EmptyState from '../../components/EmptyState.vue'
import BaseModal from '../../components/BaseModal.vue'
import FormField from '../../components/FormField.vue'
import { useLoad } from '../../composables/useLoad'
import StatusBadge from '../../components/StatusBadge.vue'
import ActionMenu from '../../components/ActionMenu.vue'

const auth = useAuthStore()
const project = useProjectStore()
const { form, open, submit, busy, act } = useFormDialog<{
  id?: string
  name: string
  description: string
}>()

const projects = ref<Project[]>([])

const { loading, load } = useLoad(async () => {
  projects.value = (await projectsApi.list()).data.projects ?? []
}, 'Failed to load the projects')

function create() {
  open({ name: '', description: '' })
}

function edit(p: Project) {
  open({
    id: p.id,
    name: p.name,
    description: p.description,
  })
}

function save() {
  const f = form.value
  if (!f) return

  return submit(
    async () => {
      if (f.id) {
        await projectsApi.update(f.id, { name: f.name, description: f.description })
      } else {
        await projectsApi.create({ name: f.name, description: f.description })
      }
    },
    {
      success: f.id ? 'Project updated' : 'Project created with an Operators role',
      error: 'Failed to save the project',
      after: () => {
        project.reloadNames()

        return Promise.all([load(), auth.loadUser()])
      },
    },
  )
}

function remove(p: Project) {
  return act('delete', () => projectsApi.remove(p.id), {
    confirm: {
      title: 'Delete project',
      message: `Delete ${p.name}? Its roles and memberships go with it. A project that still holds repositories, signing keys or access tokens is refused.`,
      confirmText: 'Delete',
      variant: 'danger',
    },
    success: 'Project deleted',
    error: 'Failed to delete the project',
    after: () => {
      project.reloadNames()

      return Promise.all([load(), auth.loadUser()])
    },
  })
}
</script>

<template>
  <div>
    <PageHeader>
      <template #title>
        <div>
          <h1>Projects</h1>
          <p class="header-sub">
            A project owns its repositories, signing keys and access tokens. Members and roles are
            managed from inside it.
          </p>
        </div>
      </template>
      <button class="btn btn-primary" @click="create">New project</button>
    </PageHeader>

    <div class="card">
      <LoadingBlock v-if="loading && projects.length === 0" />
      <EmptyState
        v-else-if="projects.length === 0"
        title="No projects"
        text="Repositories live in a project. Create one and add its members."
      />

      <div v-else class="table-wrapper">
        <table>
          <thead>
            <tr>
              <th>Name</th>
              <th>Description</th>
              <th>Created</th>
              <th class="text-right"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in projects" :key="p.id">
              <td class="cell-title">
                {{ p.name }}
                <StatusBadge
                  v-if="project.currentId === p.id"
                  status="current"
                  scope="mark"
                  class="ml-2"
                />
              </td>
              <td class="text-muted">{{ p.description }}</td>
              <td class="cell-nowrap">{{ formatDate(p.created_at) }}</td>
              <td class="text-right table-actions">
                <ActionMenu>
                  <button
                    v-if="project.currentId !== p.id"
                    class="action-menu-item"
                    @click="project.setProject(p.id)"
                  >
                    Open
                  </button>
                  <button class="action-menu-item" @click="edit(p)">Edit</button>
                  <button class="action-menu-item action-menu-item-danger" @click="remove(p)">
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
      :title="form.id ? 'Edit project' : 'New project'"
      form
      @submit="save"
      @close="form = null"
      :submit-label="form.id ? 'Save' : 'Create'"
      :busy-label="form.id ? 'Saving...' : 'Creating...'"
      :busy="busy === 'save'"
    >
      <FormField
        label="Name"
        for="p-name"
        field="name"
        hint="Lowercase letters, digits and dashes. The CLI takes it in place of the id."
        required
      >
        <input
          id="p-name"
          v-model="form.name"
          class="form-input"
          autocomplete="off"
          pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?"
          title="Lowercase letters, digits and dashes, not starting or ending with a dash"
          required
        />
      </FormField>
      <FormField label="Description" for="p-description" field="description">
        <input id="p-description" v-model="form.description" class="form-input" />
      </FormField>
    </BaseModal>
  </div>
</template>
