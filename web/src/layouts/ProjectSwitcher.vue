<script setup lang="ts">
// Which project the console is in, and how to change it. Not navigation:
// it changes what every other link means.
//
// `narrow` is a prop because a scoped rule in the rail reaches this component's
// root and nothing deeper.
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { useProjectStore } from '../stores/project'
import { getIcon } from './icons'

const props = defineProps<{
  /** Icons only, the tile stands in for the whole control. */
  narrow?: boolean
}>()

const emit = defineEmits<{
  /** Somewhere was navigated to, so a drawer should dismiss itself. */
  (e: 'navigate'): void
}>()

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const project = useProjectStore()
const open = ref(false)
const root = ref<HTMLElement | null>(null)

// The same page in the other project. A page of one object goes to its list, the object belongs to the
// project being left, and the filters go too, they may name its repositories. The project's own
// pages (members, roles) have nothing to show outside one.
function samePage(id: string): string {
  if (!id && route.path.startsWith('/project/')) return router.resolve('/').href

  const path = route.matched.at(-1)?.path ?? '/'
  const param = path.indexOf('/:')

  return router.resolve(param < 0 ? path : path.slice(0, param) || '/').href
}

function choose(id: string) {
  open.value = false
  if (id === project.currentId) return
  project.setProject(id, samePage(id))
}

function manage() {
  open.value = false
  emit('navigate')
}

// Two letters, so projects that start alike still tell apart: the first of two words, web-eu as WE, else
// the first two, web as WE. No colour of its own: colour on this console means a status.
function initial(name: string | undefined): string {
  if (!name) return '*'
  const words = name.split(/[-_.\s]+/).filter(Boolean)
  const letters = words.length > 1 ? words[0]!.charAt(0) + words[1]!.charAt(0) : name.slice(0, 2)

  return letters.toUpperCase()
}

function onDocumentClick(e: MouseEvent) {
  if (open.value && root.value && !root.value.contains(e.target as Node)) open.value = false
}

// Escape closes the menu and leaves the focus on the button that opened it.
function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape' || !open.value) return
  open.value = false
  root.value?.querySelector<HTMLElement>('.picker-open')?.focus()
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div
    v-if="auth.isAdmin || project.projects.length > 0"
    ref="root"
    class="picker"
    :class="{ narrow: props.narrow }"
  >
    <button
      class="picker-open"
      :title="props.narrow ? project.label : ''"
      :aria-label="props.narrow ? `Project: ${project.label}` : undefined"
      :aria-expanded="open"
      @click="open = !open"
    >
      <span class="picker-who">
        <span class="initial" :class="{ all: project.allProjects }">
          {{ initial(project.current?.name) }}
        </span>
        <span v-if="!props.narrow" class="picker-name">{{ project.label }}</span>
      </span>
      <span
        v-if="!props.narrow"
        class="picker-caret"
        aria-hidden="true"
        v-html="getIcon('chevron-down')"
      ></span>
    </button>

    <div v-if="open" class="picker-menu" role="menu">
      <button
        v-if="auth.isAdmin"
        class="picker-row"
        :class="{ on: project.allProjects }"
        role="menuitem"
        @click="choose('')"
      >
        <span class="initial initial-sm all">*</span>
        <span>All projects</span>
      </button>
      <button
        v-for="p in project.projects"
        :key="p.project_id"
        class="picker-row"
        :class="{ on: project.currentId === p.project_id }"
        role="menuitem"
        @click="choose(p.project_id)"
      >
        <span class="initial initial-sm">{{ initial(p.name) }}</span>
        <span class="picker-name">{{ p.name }}</span>
      </button>

      <template v-if="auth.isAdmin">
        <div class="picker-rule"></div>
        <router-link class="picker-row" role="menuitem" to="/admin/projects" @click="manage">
          <span class="picker-glyph" v-html="getIcon('briefcase')"></span>
          <span>Manage projects</span>
        </router-link>
      </template>
    </div>
  </div>
</template>

<style scoped>
.picker {
  position: relative;
  padding: 0 8px 8px;
}

.picker-open {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  padding: 8px 10px;
  border: 1px solid var(--sidebar-border);
  border-radius: var(--radius);
  background: none;
  color: var(--sidebar-text);
  font: inherit;
  cursor: pointer;
  transition:
    background var(--transition),
    color var(--transition);
}

.picker-open:hover {
  background: var(--sidebar-hover);
  color: var(--sidebar-text-active);
}

/* Narrowed there is only the tile left, a frame would be a box around
   a box. */
.picker.narrow .picker-open {
  justify-content: center;
  padding: 8px;
  border: none;
}

.picker-who {
  display: flex;
  overflow: hidden;
  align-items: center;
  gap: 8px;
}

.picker-name {
  overflow: hidden;
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.picker-caret,
.picker-glyph {
  display: flex;
  flex-shrink: 0;
  width: 15px;
  height: 15px;
}

/* The project's first letter, standing in for a logo. */
.initial {
  --tile: 24px;
  display: flex;
  flex-shrink: 0;
  align-items: center;
  justify-content: center;
  width: var(--tile);
  height: var(--tile);
  border-radius: 6px;
  background: var(--primary-600);
  color: var(--text-on-primary);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: -0.02em;
}

/* Every project is not a project, so it is drawn as an outline. */
.initial.all {
  border: 1px dashed currentColor;
  background: none;
  color: inherit;
}

.initial-sm {
  --tile: 20px;
  border-radius: 5px;
  font-size: 9px;
}

.picker-menu {
  position: absolute;
  top: calc(100% + 2px);
  right: 8px;
  left: 8px;
  z-index: 200;
  min-width: 200px;
  max-height: 60vh;
  overflow-y: auto;
  padding: 4px;
  border: 1px solid var(--border-primary);
  border-radius: var(--radius);
  background: var(--bg-popover);
  box-shadow: var(--shadow-lg);
}

.picker-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 8px 10px;
  border: none;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--text-secondary);
  font: inherit;
  font-size: 13px;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
  transition:
    background var(--transition),
    color var(--transition);
}

/* The link among the buttons keeps a button's line box. */
a.picker-row {
  line-height: normal;
}

.picker-row:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.picker-row.on {
  background: var(--bg-active);
  color: var(--accent-fg);
}

.picker-rule {
  height: 1px;
  margin: 4px 6px;
  background: var(--border-primary);
}
</style>
