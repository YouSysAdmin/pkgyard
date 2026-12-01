import api from './client'
import type { User, UserRole } from './types'

export interface CreateUserPayload {
  email: string
  password: string
  role?: UserRole
}

export interface UpdateUserPayload {
  email?: string
  password?: string
  role?: UserRole
  disabled?: boolean
  reset_second_factor?: boolean
}

export const usersApi = {
  list: () => api.get<{ users: User[] }>('/users'),
  create: (payload: CreateUserPayload) => api.post<{ user: User }>('/users', payload),
  update: (id: string, payload: UpdateUserPayload) =>
    api.patch<{ user: User }>(`/users/${id}`, payload),
  remove: (id: string) => api.delete(`/users/${id}`),
}
