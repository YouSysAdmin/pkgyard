import { onScopeDispose, ref, watch, type Ref, type WatchSource } from 'vue'
import { useRoute, useRouter, type LocationQuery, type Router } from 'vue-router'

// List state kept in the URL: filters, search words and the page, so a reload,
// a shared link or coming back from a detail page shows the same list.
//
// Several watchers change the query in one tick (a filter and the page reset it causes).
// Each patch is merged into one pending replace, so none of them writes over another
// from a stale copy of the query.

let pending: Record<string, string | undefined> | null = null

export function patchQuery(router: Router, patch: Record<string, string | undefined>) {
  if (!pending) {
    pending = {}
    queueMicrotask(() => {
      const query: LocationQuery = { ...router.currentRoute.value.query }
      for (const [k, v] of Object.entries(pending ?? {})) {
        if (v === undefined || v === '') delete query[k]
        else query[k] = v
      }
      pending = null
      void router.replace({ query })
    })
  }
  Object.assign(pending, patch)
}

/** A string filter mirrored in ?key=. Empty is absent from the URL. */
export function useQueryRef(key: string, fallback = ''): Ref<string> {
  const route = useRoute()
  const router = useRouter()
  const fromQuery = () => (route.query[key] === undefined ? fallback : String(route.query[key]))
  const v = ref(fromQuery())
  watch(v, (now) => {
    if (now !== fromQuery()) patchQuery(router, { [key]: now === fallback ? undefined : now })
  })
  // Back, Forward or a pasted link change the query under the page: the filter follows it.
  watch(fromQuery, (now) => {
    if (now !== v.value) v.value = now
  })

  return v
}

/** A checkbox mirrored in ?key=true. */
export function useQueryFlag(key: string): Ref<boolean> {
  const route = useRoute()
  const router = useRouter()
  const fromQuery = () => route.query[key] === 'true'
  const v = ref(fromQuery())
  watch(v, (now) => {
    if (now !== fromQuery()) patchQuery(router, { [key]: now ? 'true' : undefined })
  })
  watch(fromQuery, (now) => {
    if (now !== v.value) v.value = now
  })

  return v
}

/**
 * Calls fn once the source has stopped changing for ms, a search box as it is typed into. A pending call is
 * dropped with the component.
 */
export function watchDebounced<T>(source: WatchSource<T>, fn: () => void, ms = 300): void {
  let timer: ReturnType<typeof setTimeout> | undefined
  watch(source, () => {
    if (timer) clearTimeout(timer)
    timer = setTimeout(fn, ms)
  })
  onScopeDispose(() => {
    if (timer) clearTimeout(timer)
  })
}
