import api from './client'
import type { AccessToken, TokenPermission } from './types'

export interface CreateTokenPayload {
  name: string
  permission: TokenPermission
  repo?: string
  expires_in_days?: number
}

export const tokensApi = {
  list: () => api.get<{ tokens: AccessToken[] }>('/tokens'),
  create: (payload: CreateTokenPayload) =>
    api.post<{ token: AccessToken; secret: string }>('/tokens', payload),
  remove: (token: string) => api.delete(`/tokens/${encodeURIComponent(token)}`),
}
