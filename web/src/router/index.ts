import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { useProjectStore } from '../stores/project'
import { safeReturnPath } from '../composables/useReturnPath'

const APP_NAME = 'PkgYard'
const DEFAULT_TITLE = 'PkgYard - Package Repositories'

const routes = [
  {
    path: '/login',
    name: 'login',
    component: () => import('../views/auth/Login.vue'),
    meta: { guest: true, title: 'Sign in' },
  },
  {
    path: '/',
    component: () => import('../layouts/DashboardLayout.vue'),
    meta: { auth: true },
    children: [
      {
        path: '',
        name: 'dashboard',
        component: () => import('../views/dashboard/Dashboard.vue'),
        meta: { title: 'Dashboard' },
      },
      {
        path: 'repos',
        name: 'repos',
        component: () => import('../views/repos/RepoList.vue'),
        meta: { title: 'Repositories', perm: 'repos:read' },
      },
      {
        path: 'repos/:repo',
        name: 'repo',
        component: () => import('../views/repos/RepoDetail.vue'),
        meta: { title: 'Repository', perm: 'repos:read' },
      },
      {
        path: 'repos/:repo/packages/:id',
        name: 'package',
        component: () => import('../views/repos/PackageDetail.vue'),
        meta: { title: 'Package', perm: 'packages:read' },
      },
      {
        path: 'keys',
        name: 'keys',
        component: () => import('../views/keys/KeyList.vue'),
        meta: { title: 'Signing keys', perm: 'keys:read' },
      },
      {
        path: 'tokens',
        name: 'tokens',
        component: () => import('../views/tokens/TokenList.vue'),
        meta: { title: 'Access tokens', perm: 'tokens:read' },
      },
      {
        path: 'webhooks',
        name: 'webhooks',
        component: () => import('../views/webhooks/WebhookList.vue'),
        meta: { title: 'Webhooks', perm: 'webhooks:read' },
      },
      {
        path: 'webhooks/:webhook',
        name: 'webhook',
        component: () => import('../views/webhooks/WebhookDetail.vue'),
        meta: { title: 'Webhook', perm: 'webhooks:read' },
      },
      {
        path: 'profile',
        name: 'profile',
        component: () => import('../views/auth/Profile.vue'),
        meta: { title: 'Your account' },
      },
      {
        path: 'project/members',
        name: 'project-members',
        component: () => import('../views/project/ProjectMembers.vue'),
        meta: { title: 'Members', perm: 'members:read' },
      },
      {
        path: 'project/roles',
        name: 'project-roles',
        component: () => import('../views/project/ProjectRoles.vue'),
        meta: { title: 'Roles', perm: 'members:read' },
      },
      {
        path: 'admin/projects',
        name: 'admin-projects',
        component: () => import('../views/admin/ProjectList.vue'),
        meta: { title: 'Projects', admin: true },
      },
      {
        path: 'admin/users',
        name: 'admin-users',
        component: () => import('../views/admin/UserList.vue'),
        meta: { title: 'Users', admin: true },
      },
      {
        path: 'admin/audit',
        name: 'admin-audit',
        component: () => import('../views/admin/AuditList.vue'),
        meta: { title: 'Audit', admin: true },
      },
      {
        path: 'admin/system',
        name: 'admin-system',
        component: () => import('../views/admin/SystemPage.vue'),
        meta: { title: 'System', admin: true },
      },
    ],
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('../views/NotFound.vue'),
    meta: { title: 'Not found' },
  },
]

const router = createRouter({
  // The same '/app/' vite is configured with, read from the build.
  history: createWebHistory(import.meta.env.BASE_URL),
  routes,
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()

  // First navigation with no cached user: ask the backend once.
  if (to.meta.auth && !auth.isAuthenticated) {
    await auth.fetchUser()
  }

  // With a cached one, ask ANYWAY, once per document, so a revoked administrator loses the Admin
  // section. Waited for only until the projects are known, every request names one.
  if (to.meta.auth) {
    const refresh = auth.refreshOnce()
    if (!auth.projectsLoaded) await refresh
  }

  if (to.meta.auth && !auth.isAuthenticated) {
    // next is a document path, as /docs sends it, so the router's own path gets the base.
    return { name: 'login', query: to.fullPath !== '/' ? { next: router.resolve(to).href } : {} }
  }
  if (to.meta.guest && auth.isAuthenticated) {
    const next = safeReturnPath(to.query.next)
    if (next) {
      window.location.href = next
      return false
    }
    return { name: 'dashboard' }
  }
  if (to.meta.admin && !auth.isAdmin) {
    return { name: 'dashboard' }
  }
  if (typeof to.meta.perm === 'string' && !useProjectStore().can(to.meta.perm)) {
    return { name: 'dashboard' }
  }
  // An account owing a second factor reaches only its account page.
  if (to.meta.auth && auth.secondFactorRequired && to.name !== 'profile') {
    return { name: 'profile' }
  }
})

const CHUNK_RELOAD = 'pkgyard:chunk-reload'

router.afterEach((to, _from, failure) => {
  if (failure) return

  const pageTitle = to.meta.title as string | undefined
  document.title = pageTitle ? `${pageTitle} - ${APP_NAME}` : DEFAULT_TITLE

  sessionStorage.removeItem(CHUNK_RELOAD)
})

// Every view is lazy, so after an upgrade the file this document names is gone and a click
// does nothing. Reload the tab, once.
router.onError((err, to) => {
  const message = String((err as Error)?.message ?? err)
  if (!/module script failed|dynamically imported module/i.test(message)) return
  if (sessionStorage.getItem(CHUNK_RELOAD)) return
  sessionStorage.setItem(CHUNK_RELOAD, '1')
  window.location.assign(router.resolve(to).href)
})

export default router
