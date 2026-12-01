import { appApi } from './client'
import type { UserSession } from './types'

export const sessionsApi = {
  list: () => appApi.get<{ sessions: UserSession[] }>('/auth/sessions'),
  revoke: (id: string) => appApi.delete(`/auth/sessions/${id}`),
}
