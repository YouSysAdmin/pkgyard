import api from './client'
import type { ServiceAccount, ServiceAccountToken } from './types'

export interface ServiceAccountInput {
  name: string
  description: string
  role: string
}

// The project is in the path, by id, managed by its owners and administrators.
const base = (project: string) => `/projects/${encodeURIComponent(project)}/service-accounts`

export const serviceAccountsApi = {
  list: (project: string) => api.get<{ service_accounts: ServiceAccount[] }>(base(project)),
  create: (project: string, body: ServiceAccountInput) =>
    api.post<{ service_account: ServiceAccount }>(base(project), body),
  update: (project: string, id: string, body: { description?: string; role?: string }) =>
    api.patch<{ service_account: ServiceAccount }>(`${base(project)}/${id}`, body),
  remove: (project: string, id: string) => api.delete(`${base(project)}/${id}`),
  createToken: (project: string, id: string, body: { name: string; expires_in_days: number }) =>
    api.post<{ token: ServiceAccountToken; secret: string }>(`${base(project)}/${id}/tokens`, body),
  revokeToken: (project: string, id: string, token: string) =>
    api.delete(`${base(project)}/${id}/tokens/${token}`),
}
