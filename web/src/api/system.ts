import client from './client'
import type { ConfigSetting, SystemInfo } from './types'

export const systemApi = {
  get: () => client.get<SystemInfo>('/system'),
  config: () => client.get<{ settings: ConfigSetting[] }>('/system/config'),
  /** The names of the server's outbound proxies, what a repository or a webhook may pick. */
  proxies: () => client.get<{ proxies: string[] }>('/outbound/proxies'),
  /** Deletes the stored files nothing names any more, those younger than retention.blob_grace kept. */
  collect: () =>
    client.post<{ deleted: number; freed: number; grace_seconds: number }>('/system/collect'),
}
