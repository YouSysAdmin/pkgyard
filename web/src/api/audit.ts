import api from './client'
import type { AuditEntry, Page } from './types'

export interface AuditFilter extends Partial<Page> {
  user_id?: string
  action?: string
  target?: string
  outcome?: string
  /** The project id the request was made in. */
  project?: string
}

export const auditApi = {
  list: (params: AuditFilter = {}) =>
    api.get<{ entries: AuditEntry[]; total: number }>('/audit', { params }),
}
