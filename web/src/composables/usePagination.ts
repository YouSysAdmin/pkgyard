import { computed, ref, watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { patchQuery } from './urlState'

export interface Pageable {
  current_page: number
  size: number
  total_pages: number
  total_elements: number
  empty: boolean
}

// Server paging with the page in the URL (?page=3, one based), so a reload,
// a shared link or coming back from a detail page lands on the same page.
// A page change is a history entry, back steps through pages. onChange loads the page,
// a filter change calls resetPage and loads by itself.
export function useUrlPage(size: number, total: Ref<number>, onChange: () => void, key = 'page') {
  const route = useRoute()
  const router = useRouter()
  const path = route.path

  const read = () => Math.max(0, (Number.parseInt(String(route.query[key] ?? ''), 10) || 1) - 1)
  const page = ref(read())
  const offset = computed(() => page.value * size)

  const pageable = computed<Pageable>(() => {
    const pages = Math.max(1, Math.ceil(total.value / size))
    return {
      current_page: Math.min(page.value, pages - 1),
      size,
      total_pages: pages,
      total_elements: total.value,
      empty: total.value === 0,
    }
  })

  function goToPage(p: number) {
    page.value = p
    const query = { ...route.query }
    if (p > 0) query[key] = String(p + 1)
    else delete query[key]
    void router.push({ query })
    onChange()
  }

  function resetPage() {
    if (page.value === 0) return
    page.value = 0
    patchQuery(router, { [key]: undefined })
  }

  // Back and forward change the URL under us. Leaving the page changes it too,
  // which is not a page change.
  watch(
    () => route.query[key],
    () => {
      if (route.path !== path) return
      const p = read()
      if (p !== page.value) {
        page.value = p
        onChange()
      }
    },
  )

  return { page, offset, pageable, goToPage, resetPage }
}
