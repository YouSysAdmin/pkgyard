<script setup lang="ts">
// The Refresh button and the Auto switch, for every page whose rows are written by something
// other than the person reading them.
//
// One component because it is one control, worded the same on every page.
// The behaviour lives in composables/useAutoRefresh - this is only what it looks like, drawn from
// what that composable returns, so the tooltip cannot claim a cadence the page does not poll at.
import type { AutoRefresh } from '../composables/useAutoRefresh'

const props = defineProps<{ refresher: AutoRefresh }>()

const hint = () =>
  `Refreshes every ${props.refresher.everySeconds} seconds while this page is open and in front. ` +
  `A background tab does not poll.`

function setAuto(e: Event) {
  props.refresher.auto.value = (e.target as HTMLInputElement).checked
}
</script>

<template>
  <div class="refresh-control">
    <span
      v-if="refresher.auto.value && refresher.paused.value"
      class="text-sm text-muted"
      title="Older pages are left alone so a refresh cannot pull you back to the newest one."
    >
      Auto paused
    </span>
    <label class="refresh-auto" :title="hint()">
      <input type="checkbox" :checked="refresher.auto.value" @change="setAuto" />
      <span>Auto</span>
    </label>
    <button
      class="btn btn-secondary btn-sm"
      :disabled="refresher.refreshing.value"
      @click="refresher.refresh()"
    >
      {{ refresher.refreshing.value ? 'Refreshing...' : 'Refresh' }}
    </button>
  </div>
</template>

<style scoped>
.refresh-control {
  display: flex;
  align-items: center;
  gap: 10px;
}
.refresh-auto {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  cursor: pointer;
  white-space: nowrap;
}
</style>
