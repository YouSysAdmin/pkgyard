// What each webhook event is, in words, for the forms and the delivery lists.
export const EVENT_LABELS: Record<string, string> = {
  'package.uploaded': 'A package is uploaded',
  'package.deleted': 'A package is deleted, by hand or by retention',
  'repo.published': 'An index is published',
  'repo.publish_failed': 'An index fails to publish',
  'repo.created': 'A repository is created',
  'repo.changed': 'A repository is changed',
  'repo.deleted': 'A repository is deleted',
  ping: 'A test delivery',
}

/** The events a webhook takes, in a few words. */
export function eventsSummary(events: string[]): string {
  if (events.length === 0) return 'Every event'
  if (events.length <= 2) return events.join(', ')

  return `${events.length} events`
}
