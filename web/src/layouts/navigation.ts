// What the sidebar offers, and to whom. The menu is DATA plus two rules:
// an admin group appears for administrators only, and an entry with a permission appears
// where the current project allows it.
import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { useProjectStore } from '../stores/project'

export interface NavEntry {
  label: string
  path: string
  /** Key into the icon map - see icons.ts. */
  icon: string
  /** The resource:action the entry needs in the current project. */
  perm?: string
}

export interface NavGroup {
  id: string
  title: string
  entries: NavEntry[]
  /** Administrators only. */
  admin?: boolean
  /** Only inside a project, not in the administrator's every project view. */
  inProject?: boolean
  openByDefault?: boolean
}

export const NAV_GROUPS: NavGroup[] = [
  {
    id: 'overview',
    title: 'Overview',
    entries: [{ label: 'Dashboard', path: '/', icon: 'grid' }],
  },
  {
    id: 'repositories',
    title: 'Repositories',
    entries: [
      { label: 'Repositories', path: '/repos', icon: 'archive', perm: 'repos:read' },
      { label: 'Signing keys', path: '/keys', icon: 'key', perm: 'keys:read' },
      { label: 'Access tokens', path: '/tokens', icon: 'ticket', perm: 'tokens:read' },
      { label: 'Webhooks', path: '/webhooks', icon: 'send', perm: 'webhooks:read' },
    ],
  },
  {
    id: 'project',
    title: 'Project',
    inProject: true,
    entries: [
      { label: 'Members', path: '/project/members', icon: 'user-plus', perm: 'members:read' },
      { label: 'Roles', path: '/project/roles', icon: 'id-card', perm: 'members:read' },
    ],
  },
  {
    id: 'admin',
    title: 'Admin',
    admin: true,
    entries: [
      { label: 'Projects', path: '/admin/projects', icon: 'briefcase' },
      { label: 'Users', path: '/admin/users', icon: 'users' },
      { label: 'Audit', path: '/admin/audit', icon: 'list' },
      { label: 'System', path: '/admin/system', icon: 'settings' },
    ],
  },
]

const OPEN_GROUPS_KEY = 'pkgyard_nav_sections'

export function useNavigation() {
  const route = useRoute()
  const auth = useAuthStore()

  function isCurrent(entry: NavEntry): boolean {
    if (entry.path === '/') return route.path === '/'

    return route.path === entry.path || route.path.startsWith(`${entry.path}/`)
  }

  const project = useProjectStore()

  const groups = computed(() =>
    NAV_GROUPS.filter((g) => !g.admin || auth.isAdmin)
      .filter((g) => !g.inProject || !!project.current)
      .map((g) => ({ ...g, entries: g.entries.filter((e) => !e.perm || project.can(e.perm)) }))
      .filter((g) => g.entries.length > 0),
  )

  const open = ref<Record<string, boolean>>(readOpenGroups())

  function readOpenGroups(): Record<string, boolean> {
    const defaults: Record<string, boolean> = {}
    NAV_GROUPS.forEach((g) => {
      defaults[g.id] = g.openByDefault !== false
    })

    try {
      return { ...defaults, ...JSON.parse(localStorage.getItem(OPEN_GROUPS_KEY) ?? '{}') }
    } catch {
      return defaults
    }
  }

  function toggleGroup(id: string) {
    open.value[id] = !open.value[id]
    localStorage.setItem(OPEN_GROUPS_KEY, JSON.stringify(open.value))
  }

  return { groups, open, toggleGroup, isCurrent }
}
