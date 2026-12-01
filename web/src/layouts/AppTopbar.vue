<script setup lang="ts">
// The bar above the page: the drawer handle and the account menu.
//
// Assembly, like the shell around it. The account menu owns its own data and its own open state -
// what is left here is placing it and forwarding a click that landed outside it.
import { ref } from 'vue'
import { getIcon } from './icons'
import AccountMenu from '../components/AccountMenu.vue'

const emit = defineEmits<{
  /** The drawer handle was used - only the layout knows what a drawer is. */
  (e: 'open-menu'): void
}>()

const account = ref<InstanceType<typeof AccountMenu> | null>(null)

/**
 * Close the account menu when the click landed outside it.
 *
 * Called by the layout, which owns the document listener. The menu
 * decides for itself whether the click was its own, by asking its own
 * element rather than by matching a class name - so restyling it
 * cannot leave it unable to close.
 */
function onOutsideClick(e: MouseEvent) {
  account.value?.closeIfOutside(e)
}

defineExpose({ onOutsideClick })
</script>

<template>
  <header class="topbar">
    <div class="bar-left">
      <button class="drawer-handle" aria-label="Open menu" @click="emit('open-menu')">
        <span class="bar-glyph" aria-hidden="true" v-html="getIcon('menu')"></span>
      </button>
    </div>

    <div class="bar-right">
      <AccountMenu ref="account" />
    </div>
  </header>
</template>

<style scoped>
.topbar {
  position: sticky;
  top: 0;
  z-index: 30;
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 52px;
  padding: 0 var(--gutter);
  border-bottom: 1px solid var(--border-primary);
  background: var(--bg-primary);
  transition:
    background var(--transition-slow),
    border-color var(--transition-slow);
}

.bar-left {
  display: flex;
  align-items: center;
}

.bar-right {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-left: auto;
}

/* Absent while the rail is on screen, because then there is nothing to
   open - the whole menu is already visible beside the page. */
.drawer-handle {
  display: none;
  align-items: center;
  justify-content: center;
  padding: 6px;
  border: none;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--text-tertiary);
  cursor: pointer;
  transition:
    color var(--transition),
    background var(--transition);
}

.drawer-handle:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

/* The width at which the rail stops being on screen, so from here the
   drawer is the only way to reach a page and this button is the only
   way to the drawer. The rule lives HERE and not in the layout: a
   scoped rule reaches a child component's ROOT element and nothing
   deeper, so the layout's copy of it compiled to a selector carrying
   the LAYOUT's scope id against a button carrying the topbar's, matched
   nothing, and left a narrow window with no navigation at all. */
@media (max-width: 1024px) {
  .drawer-handle {
    display: flex;
  }
}

/* Its own rule: an element here must not depend on the navigation's
   styling to have a size. */
.bar-glyph {
  display: flex;
  width: 18px;
  height: 18px;
}

/* The bar gives back the page gutter on a phone. Written in the
   LAYOUT's media query once and never applied, for the reason above. */
@media (max-width: 640px) {
  .topbar {
    padding: 0 16px;
  }
}
</style>
