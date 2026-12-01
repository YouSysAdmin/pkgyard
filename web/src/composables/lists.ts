// Small edits of an ordered list a form holds. Each answers a new list, so the form's ref sees
// the change.

/** The list with the item at i moved by delta places, the list itself when it cannot move. */
export function moved<T>(list: T[], i: number, delta: number): T[] {
  const j = i + delta
  if (i < 0 || i >= list.length || j < 0 || j >= list.length) return list
  const next = [...list]
  ;[next[i], next[j]] = [next[j]!, next[i]!]
  return next
}

/** The list without the item when it holds it, with it at the end otherwise. */
export function toggled<T>(list: T[], item: T): T[] {
  return list.includes(item) ? list.filter((x) => x !== item) : [...list, item]
}
