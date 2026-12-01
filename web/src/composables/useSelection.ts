// Rows ticked in a paged table. The pick holds across pages and filters: the header box ticks or
// clears the rows on screen and leaves the rest of the pick alone.
import { computed, ref, type Ref } from 'vue'

export function useSelection<T>(rows: Ref<T[]>, key: (row: T) => string) {
  const selected = ref<Set<string>>(new Set())
  const allSelected = computed(
    () => rows.value.length > 0 && rows.value.every((r) => selected.value.has(key(r))),
  )

  function toggle(id: string) {
    const next = new Set(selected.value)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    selected.value = next
  }

  function toggleAll() {
    const next = new Set(selected.value)
    for (const r of rows.value) {
      if (allSelected.value) next.delete(key(r))
      else next.add(key(r))
    }
    selected.value = next
  }

  return { selected, allSelected, toggle, toggleAll }
}
