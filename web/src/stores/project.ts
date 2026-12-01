import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import { rememberProject, storedProject } from '../api/client'
import { projectsApi } from '../api/projects'
import { useAuthStore } from './auth'

// The project the console is in. Every request carries it in a header (api/client.ts),
// and the server decides from it what is visible and what may change.
// What this store says is for showing and hiding only, the server checks every request again.
export const useProjectStore = defineStore('project', () => {
  const auth = useAuthStore()
  const currentId = ref(storedProject())

  const projects = computed(() => auth.projects)
  const current = computed(
    () => projects.value.find((p) => p.project_id === currentId.value) ?? null,
  )

  // An administrator with no project selected sees every project.
  const allProjects = computed(() => auth.isAdmin && !current.value)
  const label = computed(
    () => current.value?.name ?? (auth.isAdmin ? 'All projects' : 'No project'),
  )
  const hasNoProjects = computed(
    () => auth.projectsLoaded && !auth.isAdmin && projects.value.length === 0,
  )

  /** Whether the current project allows resource:action. */
  function can(perm: string): boolean {
    if (auth.isAdmin) return true
    const held = current.value?.permissions ?? []
    if (current.value?.owner || held.includes('*')) return true

    return held.includes(perm)
  }

  /**
   * Whether an object of projectId may be changed here: one of the
   * current project, or anything for an administrator. A shared object
   * is an administrator's.
   */
  function owns(projectId: string | undefined): boolean {
    if (auth.isAdmin) return true

    return !!projectId && projectId === currentId.value
  }

  /** can, for an object of projectId: the permission, and the object the caller's to change. */
  function canOn(perm: string, projectId: string | undefined): boolean {
    return can(perm) && owns(projectId)
  }

  const isOwner = computed(() => auth.isAdmin || !!current.value?.owner)

  // Project names by id, for the lists that show whose an object is while an administrator looks
  // at every project. Loaded once, on first use.
  const names = ref<Record<string, string>>({})
  let namesLoading: Promise<void> | null = null
  function loadNames() {
    namesLoading ??= projectsApi
      .list()
      .then((r) => {
        names.value = Object.fromEntries((r.data.projects ?? []).map((p) => [p.id, p.name]))
      })
      .catch(() => {
        namesLoading = null
      })
  }

  /** Reads the names again, after a project was created, renamed or deleted. The old ones stay meanwhile. */
  function reloadNames() {
    namesLoading = null
    loadNames()
  }

  /** The name of a project by id, the id's start until names arrive. */
  function nameOf(id: string | undefined): string {
    if (!id) return ''
    if (!(id in names.value)) loadNames()

    return names.value[id] ?? id.slice(0, 8)
  }

  function remember(id: string) {
    rememberProject(id)
    currentId.value = id
  }

  /**
   * Switch project and open href, the dashboard unless told. A new document, like a change of
   * account: every page and store loaded data of the project being left.
   */
  function setProject(id: string, href = '/app/') {
    remember(id)
    window.location.assign(href)
  }

  // A stored project the account no longer reaches falls to the first it does,
  // and a member never stays in none while it has one.
  watch(
    () => [auth.projectsLoaded, projects.value] as const,
    ([loaded]) => {
      if (!loaded) return
      if (currentId.value && current.value) return
      if (currentId.value && !current.value) remember('')
      if (!auth.isAdmin && projects.value.length > 0) remember(projects.value[0]!.project_id)
    },
    { immediate: true },
  )

  return {
    currentId,
    current,
    projects,
    allProjects,
    label,
    hasNoProjects,
    isOwner,
    can,
    canOn,
    nameOf,
    reloadNames,
    setProject,
  }
})
