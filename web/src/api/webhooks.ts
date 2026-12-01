import api from './client'
import type { Webhook, WebhookDelivery } from './types'

export interface WebhookPayload {
  name?: string
  url?: string
  events?: string[]
  repo?: string
  active?: boolean
  proxy?: string
  rotate_secret?: boolean
}

/** A webhook with its newest deliveries, its secret when one was just made. */
export interface WebhookInfo {
  webhook: Webhook
  deliveries: WebhookDelivery[]
  secret?: string
}

const path = (webhook: string) => `/webhooks/${encodeURIComponent(webhook)}`

export const webhooksApi = {
  list: () => api.get<{ webhooks: Webhook[]; events: string[] }>('/webhooks'),
  get: (webhook: string) => api.get<WebhookInfo>(path(webhook)),
  create: (payload: WebhookPayload) => api.post<WebhookInfo>('/webhooks', payload),
  update: (webhook: string, payload: WebhookPayload) =>
    api.patch<WebhookInfo>(path(webhook), payload),
  remove: (webhook: string) => api.delete(path(webhook)),
  ping: (webhook: string) => api.post<WebhookInfo>(`${path(webhook)}/ping`),
  delivery: (webhook: string, id: string) =>
    api.get<{ delivery: WebhookDelivery; payload: unknown }>(`${path(webhook)}/deliveries/${id}`),
  redeliver: (webhook: string, id: string) =>
    api.post<{ delivery: WebhookDelivery }>(`${path(webhook)}/deliveries/${id}/redeliver`),
}
