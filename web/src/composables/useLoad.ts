// A page's load that is not paged: marked loading while it runs, a toast when it fails. The fetch
// puts what it read into the page's own refs. The unpaged sibling of useListPage.
import { onMounted, ref, watch, type WatchSource } from 'vue'
import { useRoute } from 'vue-router'
import { apiErrorMessage } from '../api/client'
import { useNotificationStore } from '../stores/notification'

export interface LoadOptions {
  /** Loads when the page mounts, the default. Off for a page that loads when asked. */
  mount?: boolean
  /** Only the first load is marked loading, a reload leaves what is shown in place. */
  quiet?: boolean
  /** Loads again when it changes, the id of the route a detail page shows. */
  watch?: WatchSource<unknown>
}

/**
 * The fetch is given stale, true once a later load started: a fetch that awaits more than once
 * asks it before it writes, so a slower earlier answer does not land over a later one.
 */
export function useLoad(
  fetch: (stale: () => boolean) => Promise<unknown>,
  error: string,
  o: LoadOptions = {},
) {
  const notify = useNotificationStore()
  const loading = ref(true)

  let seq = 0
  /** Loads, with true quietly: no spinner and no toast, for a refresh or a live event. */
  async function load(quiet: unknown = false) {
    const mine = ++seq
    const silent = quiet === true
    if (!silent && !o.quiet) loading.value = true
    try {
      await fetch(() => mine !== seq)
    } catch (e) {
      if (mine === seq && !silent) notify.error(apiErrorMessage(e, error))
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  if (o.mount ?? true) onMounted(() => load())
  if (o.watch) {
    // Leaving the page changes the route's id too, which is not another object to load.
    const route = useRoute()
    const page = route.name
    watch(o.watch, () => {
      if (route.name === page) void load()
    })
  }

  return { loading, load }
}
