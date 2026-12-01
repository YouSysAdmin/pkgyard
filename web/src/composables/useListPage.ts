// A list paged on the server with its page in the URL. The rows and the total, a load that is quiet
// when a refresh or a live event asked for it (no spinner, no toast), filters that start over at the
// first page, a search box that does the same once typing stops, and an auto refresh and an event
// feed that leave an older page alone while somebody reads it. Every paged view wrote this by hand.
import { computed, onMounted, ref, watch, type ComputedRef, type Ref, type WatchSource } from 'vue'
import { useRoute } from 'vue-router'
import { apiErrorMessage } from '../api/client'
import type { Page } from '../api/types'
import { useEventStream, type StreamEvent } from '../api/eventstream'
import { useNotificationStore } from '../stores/notification'
import { useAutoRefresh, type AutoRefresh } from './useAutoRefresh'
import { useUrlPage, type Pageable } from './usePagination'
import { watchDebounced } from './urlState'

export type { Page } from '../api/types'

export interface RefreshOptions {
  /** Where the Auto choice is remembered. */
  storageKey: string
  /** Whether Auto starts on for a person who never chose. */
  autoDefault: boolean
}

export interface ListPageOptions<T> {
  /** Rows per page. */
  size: number
  /** Fetches one page, the rows and how many there are in all. */
  fetch: (page: Page) => Promise<{ items: T[]; total: number }>
  /** The toast when a load fails, never on a quiet one. */
  error: string
  /** The query key the page lives under, page by default. */
  pageKey?: string
  /** A change of any of these starts over at the first page, with the spinner. */
  filters?: WatchSource<unknown>[]
  /** Typed into, so the same happens once typing stops, quietly. */
  search?: WatchSource<unknown>
  /** Offers the Auto refresh, which skips ticks while an older page is read. */
  refresh?: RefreshOptions
  /** Reads the event feed: true for an event that reloads the first page quietly. */
  events?: (e: StreamEvent) => boolean | void
  /** Reloads on an event whatever the page, for a list whose rows leave it from elsewhere. */
  eventsEveryPage?: boolean
}

export interface ListPage<T> {
  loading: Ref<boolean>
  items: Ref<T[]>
  total: Ref<number>
  offset: ComputedRef<number>
  pageable: ComputedRef<Pageable>
  goToPage: (p: number) => void
  resetPage: () => void
  /** Loads the page, quiet when it should not interrupt the reader. */
  load: (quiet?: boolean) => Promise<void>
}

export function useListPage<T>(
  o: ListPageOptions<T> & { refresh: RefreshOptions },
): ListPage<T> & { refresher: AutoRefresh }
export function useListPage<T>(o: ListPageOptions<T>): ListPage<T>
export function useListPage<T>(o: ListPageOptions<T>): ListPage<T> & { refresher?: AutoRefresh } {
  const notify = useNotificationStore()
  const loading = ref(true)
  const items = ref<T[]>([]) as Ref<T[]>
  const total = ref(0)
  const { offset, pageable, goToPage, resetPage } = useUrlPage(
    o.size,
    total,
    () => void load(),
    o.pageKey,
  )
  const firstPage = computed(() => offset.value === 0)

  // A slower earlier answer must not land over a later one, a refresh in flight under a new filter.
  let seq = 0
  async function load(quiet = false) {
    const mine = ++seq
    if (!quiet) loading.value = true
    try {
      const res = await o.fetch({ limit: o.size, offset: offset.value })
      if (mine !== seq) return
      items.value = res.items
      total.value = res.total
    } catch (e) {
      if (mine === seq && !quiet) notify.error(apiErrorMessage(e, o.error))
    } finally {
      if (mine === seq) loading.value = false
    }
  }

  // A filter read from the route, a package's name, changes when the page is left too, which is no
  // new filter: the reset would land in the next page's query and the load would ask for nothing.
  const route = useRoute()
  const page = route.name
  const here = () => route.name === page

  if (o.filters?.length) {
    watch(o.filters, () => {
      if (!here()) return
      resetPage()
      void load()
    })
  }

  if (o.search) {
    watchDebounced(o.search, () => {
      if (!here()) return
      resetPage()
      void load(true)
    })
  }

  // Refreshing under somebody reading an older page would yank them back to the newest.
  const refresher = o.refresh
    ? useAutoRefresh(() => load(true), { ...o.refresh, pauseWhen: () => !firstPage.value })
    : undefined

  if (o.events) {
    const reloads = o.events
    useEventStream((e) => {
      if (reloads(e) && (firstPage.value || o.eventsEveryPage)) void load(true)
    })
  }

  onMounted(() => void load())

  return { loading, items, total, offset, pageable, goToPage, resetPage, load, refresher }
}
