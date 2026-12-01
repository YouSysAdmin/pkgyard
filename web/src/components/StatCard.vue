<script setup lang="ts">
// One number with a glyph and a line saying what it is measured against.
//
// Its glyphs are drawn for this size: one from the nav grid (18 viewBox, stroke 1.5) reads at a
// visibly thinner weight here.
//
// The CLASSES are the stylesheet's own `.stat-card` family, not a private set: they are global,
// the run report draws its tiles with them too, and a component that reinvented them would be a
// second definition of a card that already exists.
//
// `sub` says what the number is measured against, or why there is none.
import { STAT_ICONS } from './statIcons'

defineProps<{
  label: string
  /** A key in STAT_ICONS. */
  icon: string
  /** Already formatted - separators, a percent sign, or '-'. */
  value: string
  /** What the number is out of, or why there is no number. */
  sub?: string
}>()
</script>

<template>
  <div class="stat-card">
    <div class="stat-header">
      <div class="stat-label">{{ label }}</div>
      <div class="stat-icon">
        <!-- One wrapper for all ten, so the size and stroke cannot drift
             between cards the way they do when each is written by hand. -->
        <svg
          width="20"
          height="20"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="2"
          stroke-linecap="round"
          stroke-linejoin="round"
          aria-hidden="true"
          v-html="STAT_ICONS[icon] ?? ''"
        ></svg>
      </div>
    </div>

    <div class="stat-value">{{ value }}</div>
    <div v-if="sub" class="stat-sub">{{ sub }}</div>
  </div>
</template>
