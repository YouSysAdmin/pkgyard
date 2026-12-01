<script setup lang="ts">
// The console shell: a navigation rail, a top bar, and the routed page between them.
//
// Assembly and nothing else. The rail and the bar own their own state and their own styling - what
// is left here is what only the shell can know: whether the rail is narrow and whether the drawer
// is open, and an account that owes a second factor is sent to its profile.
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import AppSidebar from './AppSidebar.vue'
import AppTopbar from './AppTopbar.vue'

// The profile refresh runs without holding the first page back, so the news that this account owes
// a second factor can arrive after it.
const auth = useAuthStore()
const router = useRouter()
watch(
  () => auth.secondFactorRequired,
  (owed) => {
    if (owed) void router.replace({ name: 'profile' })
  },
  { immediate: true },
)

const COLLAPSED_KEY = 'pkgyard_sidebar_collapsed'

const collapsed = ref(localStorage.getItem(COLLAPSED_KEY) === 'true')
const drawerOpen = ref(false)

const topbar = ref<InstanceType<typeof AppTopbar> | null>(null)

function toggleCollapsed() {
  collapsed.value = !collapsed.value
  localStorage.setItem(COLLAPSED_KEY, String(collapsed.value))
}

/**
 * Dismiss anything open when the click landed elsewhere.
 *
 * The topbar is asked about its own menu because it owns it. The
 * project switcher and a table's action menu listen for themselves.
 */
function onDocumentClick(e: MouseEvent) {
  topbar.value?.onOutsideClick(e)
}

// The drawer takes the focus while it is open and gives it back to the handle that opened it,
// Escape dismisses it.
let drawerOpener: HTMLElement | null = null

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && drawerOpen.value) drawerOpen.value = false
}

watch(drawerOpen, async (is) => {
  if (is) {
    drawerOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null
    await nextTick()
    document.querySelector<HTMLElement>('.rail.drawer .head-btn')?.focus()
  } else if (drawerOpener?.isConnected) {
    drawerOpener.focus()
    drawerOpener = null
  }
})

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
  <div class="layout" :class="{ 'sidebar-collapsed': collapsed }">
    <AppSidebar :collapsed="collapsed" @toggle="toggleCollapsed" />

    <div class="main-wrapper">
      <AppTopbar ref="topbar" @open-menu="drawerOpen = true" />
      <main class="main-content">
        <router-view />
      </main>
    </div>

    <!-- Mobile sidebar overlay -->
    <Transition name="overlay-fade">
      <div v-if="drawerOpen" class="sidebar-overlay" @click="drawerOpen = false" />
    </Transition>

    <!-- Mobile sidebar -->
    <Transition name="sidebar-slide">
      <AppSidebar
        v-if="drawerOpen"
        drawer
        @close="drawerOpen = false"
        @navigate="drawerOpen = false"
      />
    </Transition>
  </div>
</template>

<style scoped>
.layout {
  display: flex;
  min-height: 100vh;
  background: var(--bg-secondary);
}

.main-wrapper {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-height: 100vh;
  /* A flex item defaults to min-width: auto, so it will not shrink
     below its content. Without this a table wider than the viewport
     props the whole layout open and the PAGE scrolls sideways -
     taking the rail and topbar with it - instead of the table
     scrolling inside its own .table-wrapper. */
  min-width: 0;
  margin-left: 240px;
  transition: margin-left var(--transition-slow);
}

.sidebar-collapsed .main-wrapper {
  margin-left: 64px;
}

.main-content {
  flex: 1;
  padding: var(--gutter);
}

.sidebar-overlay {
  position: fixed;
  inset: 0;
  z-index: 35;
  background: var(--overlay);
  backdrop-filter: blur(4px);
}

/* Leaving is quicker than arriving in both of these: a dismissal should
   be out of the way by the time the eye follows it, where an arrival is
   worth watching. */
.overlay-fade-enter-active {
  transition: opacity 200ms ease;
}

.overlay-fade-leave-active {
  transition: opacity 150ms ease;
}

.overlay-fade-enter-from,
.overlay-fade-leave-to {
  opacity: 0;
}

.sidebar-slide-enter-active {
  transition: transform 200ms ease;
}

.sidebar-slide-leave-active {
  transition: transform 150ms ease;
}

/* These reach the drawer because a transition class lands on the child
   component's ROOT element, which carries this scope id as well as its
   own. Nothing deeper inside it can be styled from here. */
.sidebar-slide-enter-from,
.sidebar-slide-leave-to {
  transform: translateX(-100%);
}

/* The rail is gone from here down - it hides itself, and the topbar
   shows the button that opens the drawer instead. All this side of it
   is the gutter the rail was holding. */
@media (max-width: 1024px) {
  .main-wrapper {
    margin-left: 0 !important;
  }
}

@media (max-width: 640px) {
  .main-content {
    box-sizing: border-box;
    width: 100%;
    max-width: 100vw;
    min-width: 0;
    overflow-x: hidden;
    padding: 20px 16px;
  }
}
</style>
