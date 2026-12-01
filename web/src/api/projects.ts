import api from './client'
import type { PermissionDefinition, Project, ProjectMember, ProjectRole } from './types'

export interface RoleInput {
  name: string
  description: string
  permissions: string[]
}

export const projectsApi = {
  list: () => api.get<{ projects: Project[] }>('/projects'),
  create: (body: { name: string; description: string }) =>
    api.post<{ project: Project }>('/projects', body),
  update: (id: string, body: { name?: string; description?: string }) =>
    api.patch<{ project: Project }>(`/projects/${id}`, body),
  remove: (id: string) => api.delete(`/projects/${id}`),
  catalogue: () => api.get<{ resources: PermissionDefinition[] }>('/permissions'),

  // These act on the project the console is in, sent in the header.
  roles: () => api.get<{ roles: ProjectRole[] }>('/project/roles'),
  createRole: (body: RoleInput) => api.post<{ role: ProjectRole }>('/project/roles', body),
  updateRole: (id: string, body: Partial<RoleInput>) =>
    api.patch<{ role: ProjectRole }>(`/project/roles/${id}`, body),
  removeRole: (id: string) => api.delete(`/project/roles/${id}`),
  members: () => api.get<{ members: ProjectMember[] }>('/project/members'),
  putMember: (user: string, body: { role: string; owner: boolean }) =>
    api.put<{ member: ProjectMember }>(`/project/members/${encodeURIComponent(user)}`, body),
  removeMember: (user: string) => api.delete(`/project/members/${encodeURIComponent(user)}`),
}
