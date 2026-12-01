import api from './client'
import type { SigningKey } from './types'

export interface CreateKeyPayload {
  name: string
  algorithm?: string
  private_key?: string
}

export const keysApi = {
  list: () => api.get<{ keys: SigningKey[] }>('/keys'),
  get: (key: string) => api.get<{ key: SigningKey }>(`/keys/${encodeURIComponent(key)}`),
  create: (payload: CreateKeyPayload) => api.post<{ key: SigningKey }>('/keys', payload),
  remove: (key: string) => api.delete(`/keys/${encodeURIComponent(key)}`),
}
