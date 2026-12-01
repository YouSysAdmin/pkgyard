import { onMounted, onUnmounted } from 'vue'
import { storedProject } from './client'

// Live repository activity over server-sent events.
//
// EventSource authenticates with the session cookie, which the browser attaches to same-origin
// requests automatically. It cannot send the project header, so the project travels as ?project=.

export type StreamEventType =
  | 'system.connected'
  | 'repo.created'
  | 'repo.changed'
  | 'repo.deleted'
  | 'repo.published'
  | 'package.uploaded'
  | 'package.deleted'
  | 'passkey.changed'

export interface StreamEvent {
  type: StreamEventType
  at?: string
  repo_id?: string
  repo?: string
  payload?: Record<string, unknown>
}

const TYPES: StreamEventType[] = [
  'system.connected',
  'repo.created',
  'repo.changed',
  'repo.deleted',
  'repo.published',
  'package.uploaded',
  'package.deleted',
  'passkey.changed',
]

export type StreamHandler = (e: StreamEvent) => void

// One connection per tab carries the events to every subscriber. A browser allows six connections
// to an origin over HTTP/1.1, all tabs together, so a connection per subscriber would leave a few
// open tabs unable to make a request.

/** How long the shared stream outlives its last subscriber, so a route change does not reopen it. */
const GRACE_MS = 3000

let source: EventSource | null = null
let closing: ReturnType<typeof setTimeout> | undefined
const subscribers = new Set<StreamHandler>()

// Opens the feed. The browser reconnects on its own after a drop, so there is no retry loop here.
// The project is read when the stream opens: a change of project is a new document.
function connect() {
  const project = storedProject()
  const qs = project ? `?${new URLSearchParams({ project })}` : ''
  source = new EventSource(`/app/api/events${qs}`, { withCredentials: true })
  for (const t of TYPES) {
    source.addEventListener(t, (ev) => {
      let event: StreamEvent
      try {
        event = { ...JSON.parse((ev as MessageEvent).data), type: t }
      } catch {
        // A frame we cannot parse is not worth breaking the stream over.
        return
      }

      // Over a copy, and asked again before each call: a handler may end another's subscription.
      for (const h of [...subscribers]) {
        if (!subscribers.has(h)) continue
        try {
          h(event)
        } catch (err) {
          // One page's handler failing must not keep the event from the others.
          console.error(err)
        }
      }
    })
  }
}

function subscribe(handler: StreamHandler): () => void {
  if (typeof window === 'undefined' || typeof EventSource === 'undefined') {
    return () => {}
  }

  clearTimeout(closing)
  closing = undefined
  subscribers.add(handler)
  // The browser gives up on a stream the server refused for good and never retries it.
  if (!source || source.readyState === EventSource.CLOSED) connect()

  return () => {
    if (!subscribers.delete(handler) || subscribers.size > 0) return
    // The page a route change opens next subscribes within the grace and takes the same connection.
    closing = setTimeout(() => {
      if (subscribers.size > 0) return
      source?.close()
      source = null
    }, GRACE_MS)
  }
}

/** Subscribes the component to the stream while it is mounted. */
export function useEventStream(onEvent: StreamHandler): void {
  let close: (() => void) | null = null
  onMounted(() => {
    close = subscribe(onEvent)
  })
  onUnmounted(() => {
    close?.()
    close = null
  })
}
