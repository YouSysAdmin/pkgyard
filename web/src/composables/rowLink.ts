// A table row that opens what it shows behaves as a link: its title cell is a router-link, so the
// browser's own menu opens it in a new tab, and a click anywhere else on the row goes through here,
// a new tab for a middle click or with Cmd or Option (Alt) held, this tab otherwise. Ctrl opens one too
// except on a Mac, where Ctrl and a click is the context menu.
import { useRouter, type RouteLocationRaw } from 'vue-router'

/** A Mac, where Ctrl and a click opens the context menu. */
const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)

export function useRowLink() {
  const router = useRouter()

  /** For both @click and @auxclick of the row. */
  return (e: MouseEvent, to: RouteLocationRaw) => {
    const target = e.target as HTMLElement
    // Option and a click on a link saves it in Chrome: the title cell's link opens a new tab instead.
    const title = target.closest<HTMLAnchorElement>('a.row-link')
    if (title && e.altKey) {
      e.preventDefault()
      window.open(title.href, '_blank', 'noopener')

      return
    }

    // A link, a checkbox or a button in the row acts on its own.
    if (target.closest('a, button, input, select, label')) return
    // Text being selected is not a click on the row.
    if (window.getSelection()?.toString()) return

    if (e.button === 1 || e.metaKey || e.altKey || (e.ctrlKey && !mac)) {
      window.open(router.resolve(to).href, '_blank', 'noopener')

      return
    }

    if (e.button === 0) void router.push(to)
  }
}
